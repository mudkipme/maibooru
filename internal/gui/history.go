package gui

import (
	"context"
	"encoding/json/v2"
	"fmt"
	"slices"
	"strconv"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/mudkipme/maibooru/internal/oxibooru"
)

type historyPage struct {
	kind *ui.Signal[string]
	op   *ui.Signal[string]
	user *ui.Signal[string]
	pg   *pager[oxibooru.Snapshot]
}

func newHistoryPage() *historyPage {
	return &historyPage{
		kind: ui.NewSignal(snapshotKinds[0].label),
		op:   ui.NewSignal(snapshotOps[0]),
		user: ui.NewSignal(""),
		pg: newPager(func(ctx context.Context, cl *oxibooru.Client, s oxibooru.Search) (*oxibooru.Page[oxibooru.Snapshot], error) {
			return cl.Snapshots(ctx, s)
		}),
	}
}

func (hp *historyPage) reload(a *App) { hp.pg.reload(a) }

var snapshotKinds = []struct{ label, value string }{
	{"Everything", ""}, {"Posts", "post"}, {"Tags", "tag"}, {"Tag Categories", "tag_category"},
	{"Pools", "pool"}, {"Pool Categories", "pool_category"},
}

var snapshotOps = []string{"Any Change", "created", "modified", "deleted", "merged"}

func (hp *historyPage) query() string {
	var q []string
	for _, k := range snapshotKinds {
		if k.label == hp.kind.Get() && k.value != "" {
			q = append(q, "type:"+k.value)
		}
	}
	if op := hp.op.Get(); op != "" && op != snapshotOps[0] {
		q = append(q, "operation:"+op)
	}
	if u := strings.TrimSpace(hp.user.Get()); u != "" {
		q = append(q, "user:"+oxibooru.Escape(u))
	}
	return strings.Join(q, " ")
}

func (a *App) historyView() {
	hp := a.history
	ui.Watch(hp.query, func(q, _ string) { hp.pg.search(a, q) })
	hp.pg.follow(a)
	ui.Column().Style(fill).Children(func() {
		ui.Row().Style(s.Padding(8, 12), s.Gap(8), s.Align(s.Center), s.BorderWidth(s.Pad(0, 0, 1, 0)), s.BorderColor(s.Palette.Border)).Children(func() {
			labels := make([]string, len(snapshotKinds))
			for i, k := range snapshotKinds {
				labels[i] = k.label
			}
			ui.Select(hp.kind, labels).Label("Kind")
			ui.Select(hp.op, snapshotOps).Label("Change")
			ui.TextInput(hp.user).Search().Placeholder("By user").Label("By user").Style(s.Width(180))
			ui.Spacer()
			ui.Text(func() string { return pluralize(hp.pg.total.Get(), "change", "changes") }).Style(muted, oneLine)
		})
		ui.Show(func() bool { return hp.pg.err.Get() != nil && len(hp.pg.items.Get()) == 0 }, func() {
			ui.Text(func() string {
				if err := hp.pg.err.Get(); err != nil {
					return err.Error()
				}
				return ""
			}).Style(s.TextColor(s.Palette.Danger), s.Padding(16))
		}, func() {
			key := func(sn oxibooru.Snapshot) string {
				return sn.Type + "/" + sn.ResourceID() + "@" + sn.Time.String() + sn.Operation
			}
			ui.List(hp.pg.items, key, func(sn oxibooru.Snapshot, _ ui.ListRow) {
				a.snapshotRow(&sn)
			}).Label("Changes").Style(grow).TrackScroll(hp.pg.scroll)
		})
	})
}

func (a *App) snapshotRow(sn *oxibooru.Snapshot) {
	ui.Column().Style(s.Padding(10, 16), s.Gap(4), s.BorderWidth(s.Pad(0, 0, 1, 0)), s.BorderColor(s.Palette.Border)).Children(func() {
		ui.Row().Style(s.Gap(6), s.Align(s.Baseline)).Children(func() {
			who := "Someone"
			if sn.User != nil {
				who = sn.User.Name
			}
			ui.Text(who).Style(bold)
			ui.Text(sn.Operation).Style(s.TextColor(opColor(sn.Operation)))
			id := sn.ResourceID()
			ui.Text(strings.ReplaceAll(sn.Type, "_", " ")).Style(muted)
			switch sn.Type {
			case "post":
				ui.Link("#"+id, "/post/"+id)
			case "pool":
				ui.Link("#"+id, "/pool/"+id)
			case "tag":
				ui.Link(id, postsURL(tagQuery(id)))
			default:
				ui.Text(id)
			}
			ui.Spacer()
			ui.Text(formatTime(sn.Time)).Style(small, muted)
		})
		for _, line := range describeSnapshot(sn) {
			ui.Text(line).Style(small, muted, s.MaxLines(3))
		}
	})
}

func opColor(op string) s.Color {
	switch op {
	case "created":
		return s.Palette.Success
	case "deleted":
		return s.Palette.Danger
	case "merged":
		return s.Palette.Warning
	}
	return s.Palette.Accent
}

// describeSnapshot writes what a snapshot changed, a line a field.
func describeSnapshot(s *oxibooru.Snapshot) []string {
	var data any
	if len(s.Data) == 0 || json.Unmarshal(s.Data, &data) != nil {
		return nil
	}
	switch s.Operation {
	case "modified":
		obj, ok := data.(map[string]any)
		if !ok {
			return nil
		}
		value, _ := obj["value"].(map[string]any)
		var lines []string
		for _, k := range sortedKeys(value) {
			lines = append(lines, k+": "+describeDiff(value[k]))
		}
		return lines
	case "merged":
		if arr, ok := data.([]any); ok && len(arr) == 2 {
			return []string{fmt.Sprintf("into %v %v", arr[0], formatValue(arr[1]))}
		}
	case "created", "deleted":
		obj, ok := data.(map[string]any)
		if !ok {
			return nil
		}
		var lines []string
		for _, k := range sortedKeys(obj) {
			v := formatValue(obj[k])
			if v == "" || v == "[]" || v == `""` || v == "none" || v == "false" || k == "checksum" || k == "notes" {
				continue
			}
			lines = append(lines, k+": "+v)
		}
		return lines
	}
	return nil
}

func describeDiff(d any) string {
	m, ok := d.(map[string]any)
	if !ok {
		return formatValue(d)
	}
	switch m["type"] {
	case "primitive change":
		return formatValue(m["old-value"]) + " → " + formatValue(m["new-value"])
	case "list change":
		var parts []string
		if added, _ := m["added"].([]any); len(added) > 0 {
			parts = append(parts, "+"+joinValues(added, " +"))
		}
		if removed, _ := m["removed"].([]any); len(removed) > 0 {
			parts = append(parts, "−"+joinValues(removed, " −"))
		}
		return strings.Join(parts, " ")
	case "added property":
		return "+" + formatValue(m["value"])
	case "deleted property":
		return "−" + formatValue(m["value"])
	case "object change":
		v, _ := m["value"].(map[string]any)
		var parts []string
		for _, k := range sortedKeys(v) {
			parts = append(parts, k+" "+describeDiff(v[k]))
		}
		return strings.Join(parts, "; ")
	}
	return formatValue(d)
}

func joinValues(vs []any, sep string) string {
	parts := make([]string, len(vs))
	for i, v := range vs {
		parts[i] = formatValue(v)
	}
	return strings.Join(parts, sep)
}

func formatValue(v any) string {
	switch v := v.(type) {
	case nil:
		return "none"
	case string:
		if v == "" {
			return "\"\""
		}
		if len(v) > 80 {
			return v[:77] + "…"
		}
		return v
	case float64:
		return strconv.FormatFloat(v, 'f', -1, 64)
	case bool:
		return strconv.FormatBool(v)
	case []any:
		return "[" + joinValues(v, ", ") + "]"
	case map[string]any:
		if text, ok := v["text"].(string); ok {
			return "note “" + formatValue(text) + "”"
		}
		return fmt.Sprintf("{%d fields}", len(v))
	}
	return fmt.Sprint(v)
}

func sortedKeys(m map[string]any) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}
