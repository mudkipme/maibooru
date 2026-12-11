package gui

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"unicode"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/mudkipme/maibooru/internal/oxibooru"
)

// palette goes to a pool, a saved search or a tag by a fuzzy search of
// their names.
type palette struct {
	open   *ui.Signal[bool]
	query  *ui.Signal[string]
	cursor *ui.Signal[int]
	asked  *ui.Signal[string]
	pools  *ui.Signal[[]oxibooru.Pool]
	tags   *ui.Signal[[]oxibooru.MicroTag]
}

func newPalette() *palette {
	return &palette{
		open: ui.NewSignal(false), query: ui.NewSignal(""), cursor: ui.NewSignal(0), asked: ui.NewSignal(""),
		pools: ui.NewSignalFunc[[]oxibooru.Pool](nil, nil), tags: ui.NewSignalFunc[[]oxibooru.MicroTag](nil, nil),
	}
}

type paletteItem struct {
	name string
	// alias is the other name of a pool or tag that matched, which hits
	// are then of.
	alias string
	hits  []int
	score int
	count int
	icon  *ui.SVG
	color s.Color
	url   string
}

type paletteGroup struct {
	title string
	items []paletteItem
}

func (a *App) openPalette() {
	p := a.pal
	p.query.Set("")
	p.cursor.Set(0)
	p.asked.Set("")
	p.pools.Set(nil)
	p.tags.Set(nil)
	p.open.Set(true)
}

// paletteFind looks the pools and tags up on the server: those starting
// with term, and those having its letters in order, which the palette then
// ranks.
func (a *App) paletteFind(term string) {
	p := a.pal
	p.asked.Set(term)
	if term == "" {
		p.pools.Set(nil)
		p.tags.Set(nil)
		return
	}
	var fuzzy strings.Builder
	fuzzy.WriteByte('*')
	for _, r := range term {
		fuzzy.WriteString(oxibooru.Escape(string(r)))
		fuzzy.WriteByte('*')
	}
	queries := []string{oxibooru.Escape(term) + "*", fuzzy.String()}
	async(a, func(ctx context.Context, cl *oxibooru.Client) ([]oxibooru.MicroTag, error) {
		var out []oxibooru.MicroTag
		for i, q := range queries {
			page, err := cl.Tags(ctx, oxibooru.Search{Query: q + " sort:usages", Limit: 10 + 15*i, Fields: []string{"names", "category", "usages"}})
			if err != nil {
				return nil, err
			}
			for _, t := range page.Results {
				if !slices.ContainsFunc(out, func(o oxibooru.MicroTag) bool { return o.Name() == t.Name() }) {
					out = append(out, t.Micro())
				}
			}
		}
		return out, nil
	}, func(tags []oxibooru.MicroTag, err error) {
		if err == nil && p.asked.Peek() == term {
			p.tags.Set(tags)
		}
	})
	async(a, func(ctx context.Context, cl *oxibooru.Client) ([]oxibooru.Pool, error) {
		var out []oxibooru.Pool
		for i, q := range queries {
			page, err := cl.Pools(ctx, oxibooru.Search{Query: q + " sort:post-count", Limit: 10 + 15*i, Fields: []string{"id", "names", "category", "postCount"}})
			if err != nil {
				return nil, err
			}
			for _, pl := range page.Results {
				if !slices.ContainsFunc(out, func(o oxibooru.Pool) bool { return o.ID == pl.ID }) {
					out = append(out, pl)
				}
			}
		}
		return out, nil
	}, func(pools []oxibooru.Pool, err error) {
		if err == nil && p.asked.Peek() == term {
			p.pools.Set(pools)
		}
	})
}

// paletteTerm is the query as the palette looks it up.
func paletteTerm(q string) string { return strings.Join(strings.Fields(q), "") }

// paletteGroups returns what the palette finds for its query, best first:
// with none, the saved searches and the tags used last.
func (a *App) paletteGroups() []paletteGroup {
	p := a.pal
	sess := a.session()
	q := paletteTerm(p.query.Get())
	var saved, pools, tags []paletteItem
	for _, ss := range a.savedList() {
		it := paletteItem{name: ss.Name, count: -1, icon: searchIcon(ss.Icon), color: s.Palette.Accent, url: postsURL(ss.Query)}
		if col, ok := searchColor(ss.Color); ok {
			it.color = col
		}
		if n, ok := a.postCount(ss.Query); ok {
			it.count = n
		}
		if it.score, it.hits = fuzzyMatch(ss.Name, q); it.score > 0 {
			saved = append(saved, it)
		}
	}
	match := func(it *paletteItem, names []string) bool {
		for i, n := range names {
			score, hits := fuzzyMatch(n, q)
			if score > it.score {
				it.score, it.hits, it.alias = score, hits, ""
				if i > 0 {
					it.alias = n
				}
			}
		}
		return it.score > 0
	}
	for _, tg := range p.tags.Get() {
		it := paletteItem{name: tg.Name(), count: tg.Usages, icon: iconTag, color: sess.tagColor(tg.Category), url: postsURL(tagQuery(tg.Name()))}
		if match(&it, tg.Names) {
			tags = append(tags, it)
		}
	}
	for _, name := range a.recentTags() {
		it := paletteItem{name: name, count: -1, icon: iconTag, color: sess.tagColor(a.knownTags[name]), url: postsURL(tagQuery(name))}
		if !slices.ContainsFunc(tags, func(o paletteItem) bool { return o.name == name }) && match(&it, []string{name}) {
			tags = append(tags, it)
		}
	}
	for _, pl := range p.pools.Get() {
		it := paletteItem{name: pl.Name(), count: pl.PostCount, icon: iconLayers, color: a.poolColor(pl.Category), url: "/pool/" + strconv.FormatInt(pl.ID, 10)}
		if match(&it, pl.Names) {
			pools = append(pools, it)
		}
	}
	best := func(items []paletteItem, n int) []paletteItem {
		slices.SortStableFunc(items, func(x, y paletteItem) int {
			return cmp.Or(y.score-x.score, y.count-x.count, strings.Compare(x.name, y.name))
		})
		return items[:min(n, len(items))]
	}
	var groups []paletteGroup
	for _, g := range []paletteGroup{{"Saved Searches", best(saved, 5)}, {"Pools", best(pools, 5)}, {"Tags", best(tags, 8)}} {
		if len(g.items) > 0 {
			groups = append(groups, g)
		}
	}
	return groups
}

// paletteRow is a row of the palette: a group's title, or an item at index.
type paletteRow struct {
	title string
	item  paletteItem
	index int
}

func (a *App) paletteView() {
	p := a.pal
	ui.Dialog(p.open, func(ui.Element) {
		groups := ui.NewMemoFunc(a.paletteGroups, nil)
		items := ui.NewMemoFunc(func() []paletteItem {
			var items []paletteItem
			for _, g := range groups.Get() {
				items = append(items, g.items...)
			}
			return items
		}, nil)
		rows := ui.NewMemoFunc(func() []paletteRow {
			var rows []paletteRow
			i := 0
			for _, g := range groups.Get() {
				title := g.title
				if title == "Tags" && strings.TrimSpace(p.query.Get()) == "" {
					title = "Recent Tags"
				}
				rows = append(rows, paletteRow{title: title})
				for _, it := range g.items {
					rows = append(rows, paletteRow{item: it, index: i})
					i++
				}
			}
			return rows
		}, nil)
		cancel := func() {}
		ui.Watch(func() string { return paletteTerm(p.query.Get()) }, func(term, _ string) {
			p.cursor.Set(0)
			cancel()
			cancel = ui.Current().After(typingPause, func() { a.paletteFind(term) })
		})
		ui.OnCleanup(func() { cancel() })
		move := func(by int) {
			p.cursor.Set(max(0, min(p.cursor.Peek()+by, len(items.Peek())-1)))
		}
		ui.Column().Style(s.Gap(8), s.Width(520)).Children(func() {
			in := ui.TextInput(p.query).Search().Placeholder("Go to a pool, saved search or tag").OnSubmit(func() {
				if its := items.Peek(); len(its) > 0 {
					a.paletteGo(its[min(p.cursor.Peek(), len(its)-1)])
				}
			}).Label("Go to").AutoFocus()
			in.OnShortcut(0, ui.KeyDown, func() { move(1) })
			in.OnShortcut(0, ui.KeyUp, func() { move(-1) })
			ui.Show(func() bool { return len(items.Get()) == 0 }, func() {
				ui.Show(func() bool {
					q := strings.TrimSpace(p.query.Get())
					return q != "" && p.asked.Get() == paletteTerm(q)
				}, func() {
					ui.Text("Nothing has this name").Style(small, muted, s.Padding(8))
				})
			}, func() {
				ui.ScrollView().Style(s.MaxHeight(440)).Children(func() {
					ui.Column().Style(s.Gap(2)).Children(func() {
						ui.For(rows, func(r paletteRow) string {
							if r.title != "" {
								return "#" + r.title
							}
							return fmt.Sprintf("%s|%s|%v|%d|%d", r.item.url, r.item.alias, r.item.hits, r.item.count, r.index)
						}, func(r paletteRow) {
							if r.title != "" {
								ui.Text(r.title).Style(s.FontSize(11), s.FontWeight(600), muted, s.Padding(6, 10, 2))
								return
							}
							a.paletteItemRow(r)
						})
					})
				})
			})
		})
	})
}

func (a *App) paletteItemRow(r paletteRow) {
	p := a.pal
	it := r.item
	current := func() bool { return p.cursor.Get() == r.index }
	row := ui.ButtonBase().Label(it.name).Style(s.Direction(s.Horizontal), s.Padding(6, 10), s.Gap(10), s.Radius(radius), s.Align(s.Center),
		s.Hover(s.Background(s.Palette.SurfaceHover)), s.When(current, s.Background(s.Palette.Accent.Alpha(0.16)))).
		OnClick(func() { a.paletteGo(it) })
	ui.Watch(current, func(on, _ bool) {
		if on {
			row.ScrollIntoView(ui.ScrollIntoViewOptions{})
		}
	})
	row.Children(func() {
		ui.Icon(it.icon).Style(s.TextColor(it.color))
		if it.alias == "" {
			ui.Spans(highlight(it.name, it.hits)).Style(oneLine, s.Shrink(1), s.MinWidth(0))
		} else {
			ui.Text(it.name).Style(oneLine, s.Shrink(1), s.MinWidth(0))
			ui.Spans(highlight(it.alias, it.hits)).Style(small, muted, oneLine, s.Shrink(1), s.MinWidth(0))
		}
		ui.Spacer()
		if it.count >= 0 {
			ui.Text(formatCount(it.count)).Style(small, tnum, muted, oneLine)
		}
	})
}

func (a *App) paletteGo(it paletteItem) {
	a.pal.open.Set(false)
	a.router.Push(it.url)
}

// highlight makes spans of a name, bold at the runes hit.
func highlight(name string, hits []int) []ui.Span {
	var spans []ui.Span
	var weights []bool
	i := 0
	for _, r := range name {
		hit := slices.Contains(hits, i)
		if n := len(spans); n > 0 && weights[n-1] == hit {
			spans[n-1].Text += string(r)
		} else {
			sp := ui.Span{Text: string(r)}
			if hit {
				sp.Style = s.Of(bold)
			}
			spans = append(spans, sp)
			weights = append(weights, hit)
		}
		i++
	}
	return spans
}

// fuzzyMatch scores how well q matches name, 0 for not at all, and returns
// the runes of name it hit. Its letters must come in order; whole names,
// their starts, their words' starts and runs of letters score higher. An
// empty q matches every name a little.
func fuzzyMatch(name, q string) (int, []int) {
	if q == "" {
		return 1, nil
	}
	n := []rune(strings.ToLower(name))
	qr := []rune(strings.ToLower(q))
	if i := runeIndex(n, qr); i >= 0 {
		hits := make([]int, len(qr))
		for k := range hits {
			hits[k] = i + k
		}
		switch {
		case len(n) == len(qr):
			return 1000, hits
		case i == 0:
			return 900 - len(n), hits
		case wordStart(n, i):
			return 800 - len(n), hits
		}
		return 700 - i - len(n), hits
	}
	var best []int
	score := 0
	for _, words := range []bool{false, true} {
		if hits := subsequence(n, qr, words); hits != nil {
			if sc := subsequenceScore(n, hits); sc > score {
				best, score = hits, sc
			}
		}
	}
	return score, best
}

// subsequence returns where the runes of q come in order in n, nil when
// they don't: the first of each, or the first starting a word when the
// rest still follow it.
func subsequence(n, q []rune, words bool) []int {
	hits := make([]int, 0, len(q))
	at := 0
	for k, r := range q {
		j := slices.Index(n[at:], r)
		if j < 0 {
			return nil
		}
		j += at
		if words && !wordStart(n, j) {
			for w := j + 1; w < len(n); w++ {
				if n[w] == r && wordStart(n, w) && subsequence(n[w+1:], q[k+1:], false) != nil {
					j = w
					break
				}
			}
		}
		hits = append(hits, j)
		at = j + 1
	}
	return hits
}

func subsequenceScore(n []rune, hits []int) int {
	score, prev := 100, -2
	for _, i := range hits {
		switch {
		case i == prev+1:
			score += 8
		case wordStart(n, i):
			score += 6
		default:
			score -= min(i-prev, 6)
		}
		prev = i
	}
	return max(score-len(n)/4, 2)
}

func runeIndex(s, sub []rune) int {
	for i := 0; i+len(sub) <= len(s); i++ {
		if slices.Equal(s[i:i+len(sub)], sub) {
			return i
		}
	}
	return -1
}

func wordStart(s []rune, i int) bool {
	return i == 0 || !unicode.IsLetter(s[i-1]) && !unicode.IsDigit(s[i-1])
}
