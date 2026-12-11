package gui

import (
	"context"
	"fmt"
	"maps"
	"net/url"
	"slices"
	"strconv"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/netimage"
	"github.com/mudkipme/maibooru/internal/oxibooru"
	"github.com/mudkipme/maibooru/internal/settings"
)

// draftValues is what the inspector edits of a post, before it saves it.
type draftValues struct {
	tags        []string
	safety      oxibooru.Safety
	source      string
	description string
	loop, sound bool
	relations   []int64
}

func draftOf(p *oxibooru.Post) draftValues {
	return draftValues{
		tags:        p.TagNames(),
		safety:      p.Safety,
		source:      p.Source,
		description: p.Description,
		loop:        p.HasFlag(oxibooru.FlagLoop),
		sound:       p.HasFlag(oxibooru.FlagSound),
		relations:   p.RelationIDs(),
	}
}

// fields returns what the draft changes of the post, nil when nothing.
func (d *draftValues) fields(p *oxibooru.Post) *oxibooru.PostFields {
	f := &oxibooru.PostFields{Version: p.Version}
	changed := false
	if tags := uniq(d.tags); !slices.Equal(tags, p.TagNames()) {
		f.Tags, changed = &tags, true
	}
	if d.safety != p.Safety && d.safety != "" {
		f.Safety, changed = &d.safety, true
	}
	if d.source != p.Source {
		src := d.source
		f.Source, changed = &src, true
	}
	if d.description != p.Description {
		desc := d.description
		f.Description, changed = &desc, true
	}
	if d.loop != p.HasFlag(oxibooru.FlagLoop) || d.sound != p.HasFlag(oxibooru.FlagSound) {
		flags := []string{}
		if d.loop {
			flags = append(flags, oxibooru.FlagLoop)
		}
		if d.sound {
			flags = append(flags, oxibooru.FlagSound)
		}
		f.Flags, changed = &flags, true
	}
	if rel := d.relations; !slices.Equal(rel, p.RelationIDs()) {
		rel = slices.Clone(rel)
		f.Relations, changed = &rel, true
	}
	if !changed {
		return nil
	}
	return f
}

// postDraft holds the fields of a post being edited, which the fields of
// the editor bind.
type postDraft struct {
	tags                *ui.Signal[[]string]
	safety              *ui.Signal[oxibooru.Safety]
	source, description *ui.Signal[string]
	loop, sound         *ui.Signal[bool]
	relations           *ui.Signal[[]int64]
}

func newPostDraft() postDraft {
	return postDraft{
		tags:        ui.NewSignalFunc[[]string](nil, slices.Equal),
		safety:      ui.NewSignal[oxibooru.Safety](""),
		source:      ui.NewSignal(""),
		description: ui.NewSignal(""),
		loop:        ui.NewSignal(false),
		sound:       ui.NewSignal(false),
		relations:   ui.NewSignalFunc[[]int64](nil, slices.Equal),
	}
}

func (d postDraft) set(v draftValues) {
	d.tags.Set(v.tags)
	d.safety.Set(v.safety)
	d.source.Set(v.source)
	d.description.Set(v.description)
	d.loop.Set(v.loop)
	d.sound.Set(v.sound)
	d.relations.Set(v.relations)
}

// get returns the draft, followed by the binding reading it.
func (d postDraft) get() draftValues {
	return draftValues{d.tags.Get(), d.safety.Get(), d.source.Get(), d.description.Get(), d.loop.Get(), d.sound.Get(), d.relations.Get()}
}

func (d postDraft) peek() draftValues {
	return draftValues{d.tags.Peek(), d.safety.Peek(), d.source.Peek(), d.description.Peek(), d.loop.Peek(), d.sound.Peek(), d.relations.Peek()}
}

// inspector shows and edits a post: the one chosen in the library, or the
// one the viewer shows.
type inspector struct {
	id      *ui.Signal[int64]
	post    *ui.Signal[*oxibooru.Post]
	loading *ui.Signal[bool]
	err     *ui.Signal[error]
	gen     int

	draft     postDraft
	saving    *ui.Signal[bool]
	tags      *completer
	tagInput  *ui.TextInputElement
	suggested *ui.Signal[[]string]
	relation  *ui.Signal[string]

	bulkAdd  *ui.Signal[[]string]
	bulkTags *completer
	bulkBusy *ui.Signal[bool]
}

func newInspector() *inspector {
	return &inspector{
		id:        ui.NewSignal[int64](0),
		post:      ui.NewSignal[*oxibooru.Post](nil),
		loading:   ui.NewSignal(false),
		err:       ui.NewSignal[error](nil),
		draft:     newPostDraft(),
		saving:    ui.NewSignal(false),
		tags:      newCompleter(),
		suggested: ui.NewSignalFunc[[]string](nil, slices.Equal),
		relation:  ui.NewSignal(""),
		bulkAdd:   ui.NewSignalFunc[[]string](nil, slices.Equal),
		bulkTags:  newCompleter(),
		bulkBusy:  ui.NewSignal(false),
	}
}

// edited reports whether the draft changes the post, followed by the
// binding reading it.
func (in *inspector) edited() bool {
	p := in.post.Get()
	d := in.draft.get()
	return p != nil && d.fields(p) != nil
}

// follow shows post id, 0 for none, saving the one shown before when it was
// changed.
func (in *inspector) follow(a *App, id int64) {
	if id == in.id.Peek() {
		return
	}
	in.leave(a)
	in.id.Set(id)
	in.post.Set(nil)
	in.err.Set(nil)
	in.suggested.Set(nil)
	in.tags.query.Set("")
	in.relation.Set("")
	in.gen++
	if id != 0 {
		in.load(a)
	}
}

// leave saves the post shown, if changed.
func (in *inspector) leave(a *App) {
	if p := in.post.Peek(); p != nil {
		if d := in.draft.peek(); d.fields(p) != nil {
			in.save(a)
		}
	}
}

func (in *inspector) load(a *App) {
	id, gen := in.id.Peek(), in.gen
	in.loading.Set(true)
	async(a, func(ctx context.Context, c *oxibooru.Client) (*oxibooru.Post, error) {
		return c.Post(ctx, id)
	}, func(p *oxibooru.Post, err error) {
		if gen != in.gen {
			return
		}
		in.loading.Set(false)
		if err != nil {
			in.err.Set(err)
			return
		}
		in.shown(p)
		a.prefetch(p)
	})
}

// shown takes a post loaded or saved, dropping the draft.
func (in *inspector) shown(p *oxibooru.Post) {
	in.draft.set(draftOf(p))
	in.post.Set(p)
}

// reload loads the post shown again, dropping the changes not saved.
func (in *inspector) reload(a *App) {
	if in.id.Peek() != 0 {
		in.gen++
		in.err.Set(nil)
		in.load(a)
	}
}

// changed takes a post's new state, keeping the edits of fields it didn't
// change.
func (in *inspector) changed(p *oxibooru.Post) {
	cur := in.post.Peek()
	if cur == nil || cur.ID != p.ID {
		return
	}
	old := draftOf(cur)
	merged := *cur
	mergePost(&merged, p)
	if p.Relations != nil {
		merged.Relations = p.Relations
	}
	if p.Description != "" || p.LastEditTime.After(merged.LastEditTime) {
		merged.Description = p.Description
	}
	if p.Comments != nil {
		merged.Comments = p.Comments
	}
	if p.Pools != nil {
		merged.Pools = p.Pools
	}
	merged.LastEditTime = p.LastEditTime
	fresh := draftOf(&merged)
	d := in.draft.peek()
	// Fields the user did not touch follow the server.
	if slices.Equal(d.tags, old.tags) {
		d.tags = fresh.tags
	}
	if d.safety == old.safety {
		d.safety = fresh.safety
	}
	if d.source == old.source {
		d.source = fresh.source
	}
	if d.description == old.description {
		d.description = fresh.description
	}
	if d.loop == old.loop && d.sound == old.sound {
		d.loop, d.sound = fresh.loop, fresh.sound
	}
	if slices.Equal(d.relations, old.relations) {
		d.relations = fresh.relations
	}
	in.draft.set(d)
	in.post.Set(&merged)
}

func (in *inspector) deleted(ids []int64) {
	if slices.Contains(ids, in.id.Peek()) {
		in.id.Set(0)
		in.post.Set(nil)
		in.gen++
	}
}

// save sends the draft's changes.
func (in *inspector) save(a *App) {
	p := in.post.Peek()
	if p == nil || in.saving.Peek() {
		// A save on its way has the version the next one needs.
		return
	}
	d := in.draft.peek()
	f := d.fields(p)
	if f == nil {
		return
	}
	in.saving.Set(true)
	id := p.ID
	added := []string{}
	if f.Tags != nil {
		for _, t := range *f.Tags {
			if !slices.Contains(p.TagNames(), t) {
				added = append(added, t)
			}
		}
	}
	profile := a.session().profile.ID
	async(a, func(ctx context.Context, c *oxibooru.Client) (*oxibooru.Post, error) {
		return c.UpdatePost(ctx, id, *f)
	}, func(np *oxibooru.Post, err error) {
		in.saving.Set(false)
		if err != nil {
			a.fail(err)
			return
		}
		if len(added) > 0 {
			a.cfg.Update(func(st *settings.Settings) { st.AddRecentTags(profile, added...) })
			a.save()
		}
		if cur := in.post.Peek(); cur != nil && cur.ID == np.ID {
			in.shown(np)
		}
		a.postChanged(np)
	})
}

// prefetch downloads a post's content in the background, so that it can be
// dragged out of the app as a file.
func (a *App) prefetch(p *oxibooru.Post) {
	const limit = 64 << 20
	if p.FileSize > limit || p.ContentURL == "" || a.opts.Cache == nil {
		return
	}
	post := *p
	sess := a.session()
	go a.opts.Cache.Fetch(sess.ctx, sess.client, &post, nil)
}

func (a *App) inspectorView(f *feed) {
	in := a.insp
	ui.Shortcut(ui.Cmd, ui.KeyS, func() {
		if a.router.Path() == "/posts" {
			in.save(a)
		}
	})
	mode := func() string {
		switch {
		case f.chosen.Len() > 1:
			return "bulk"
		case in.id.Get() == 0:
			return "none"
		case in.post.Get() == nil && in.err.Get() != nil:
			return "error"
		case in.post.Get() == nil:
			return "loading"
		}
		return "post"
	}
	ui.ScrollView().Style(grow, s.Width(s.Fill)).Children(func() {
		ui.Column().Style(s.Padding(14), s.Gap(14)).Children(func() {
			ui.DynamicOn(mode, func(m string) {
				switch m {
				case "bulk":
					a.bulkView(f)
				case "none":
					ui.Column().Style(s.Padding(40, 0), s.Gap(8), s.Align(s.Center)).Children(func() {
						ui.Icon(iconInfo).Style(s.FontSize(28), muted)
						ui.Text("Choose a post to see and edit it").Style(muted, s.TextAlign(s.Center))
						ui.Text("Shift and Ctrl choose several").Style(small, muted)
					})
				case "error":
					ui.Text(func() string {
						if err := in.err.Get(); err != nil {
							return err.Error()
						}
						return ""
					}).Style(s.TextColor(s.Palette.Danger))
					ui.Button("Try Again").OnClick(func() { in.reload(a) })
				case "loading":
					if p := f.current(); p != nil {
						a.previewBox(f, *p)
					}
					ui.Spinner()
				default:
					ui.DynamicOn(func() int64 { return in.id.Get() }, func(int64) { a.postEditor(in, f, true) })
				}
			})
		})
	})
	a.draftBar(in)
}

// draftBar saves or reverts the edits of the post the inspector shows.
func (a *App) draftBar(in *inspector) {
	ui.Show(in.edited, func() {
		ui.Row().Style(s.Padding(10, 14), s.Gap(8), s.Align(s.Center), topBorder, s.Background(s.Palette.Surface)).Children(func() {
			ui.Text("Edited").Style(small, muted, grow)
			ui.Button("Revert").Disabled(in.saving.Get).OnClick(func() {
				if p := in.post.Peek(); p != nil {
					in.draft.set(draftOf(p))
				}
			})
			ui.PrimaryButton("Save").Disabled(in.saving.Get).KeyShortcuts(ui.Cmd, ui.KeyS).OnClick(func() { in.save(a) })
		})
	})
}

// previewBox shows a post's thumbnail at the inspector's width, opening the
// viewer on a click.
func (a *App) previewBox(f *feed, p oxibooru.Post) {
	ratio := float32(1)
	if p.CanvasWidth > 0 && p.CanvasHeight > 0 {
		ratio = max(0.5, min(2.5, float32(p.CanvasWidth)/float32(p.CanvasHeight)))
	}
	box := ui.ButtonBase().Label("Open post").Style(s.Width(s.Fill), s.AspectRatio(ratio), s.Radius(radius+2), s.Overflow(s.Clip),
		s.Background(s.Palette.Surface)).OnClick(func() { a.openPost(f, p.ID) })
	a.dragOut(box, func() []*oxibooru.Post { return []*oxibooru.Post{&p} })
	box.Children(func() {
		netimage.Image(a.session().client.DataURL(p.ThumbnailURL), netimage.Options{MaxSide: 900, Fit: ui.Contain}).Style(fill)
	})
}

// postEditor shows the details of the post in shows, editing what the user
// may.
func (a *App) postEditor(in *inspector, f *feed, preview bool) {
	sess := a.session()
	d := in.draft
	post := func() oxibooru.Post {
		if p := in.post.Get(); p != nil {
			return *p
		}
		return oxibooru.Post{}
	}
	if preview {
		ui.DynamicOn(func() string { return post().ThumbnailURL }, func(string) { a.previewBox(f, ui.Untrack(post)) })
	}

	ui.Row().Style(s.Gap(4), s.Align(s.Center)).Children(func() {
		if sess.me() != nil && sess.can("post_favorite") {
			ui.ButtonBase().Label("Favorite").Tooltip("Favorite (L)").Style(
				s.Direction(s.Horizontal), s.Height(30), s.Padding(0, 8), s.Gap(5), s.Radius(radius), s.Align(s.Center),
				s.Hover(s.Background(s.Palette.SurfaceHover)),
				s.When(func() bool { return post().OwnFavorite }, s.TextColor(s.Palette.Danger)),
			).OnClick(func() {
				p := ui.Untrack(post)
				a.toggleFavorites([]*oxibooru.Post{&p})
			}).Children(func() {
				ui.Icon(func() *ui.SVG {
					if post().OwnFavorite {
						return iconHeartFilled
					}
					return iconHeart
				}).Style(s.FontSize(16))
				ui.Text(func() string { return strconv.Itoa(post().FavoriteCount) }).Style(tnum)
			})
		}
		if sess.me() != nil && sess.can("post_score") {
			on(iconButton(iconThumbUp, "Like"), func() bool { return post().OwnScore > 0 }).OnClick(func() {
				p := ui.Untrack(post)
				a.ratePost(p.ID, map[bool]int{true: 0, false: 1}[p.OwnScore > 0])
			})
			ui.Text(func() string { return strconv.Itoa(post().Score) }).Style(tnum, s.MinWidth(16), s.TextAlign(s.Center))
			iconButton(iconThumbDown, "Dislike").Style(s.When(func() bool { return post().OwnScore < 0 }, s.TextColor(s.Palette.Danger))).OnClick(func() {
				p := ui.Untrack(post)
				a.ratePost(p.ID, map[bool]int{true: 0, false: -1}[p.OwnScore < 0])
			})
		}
		ui.Spacer()
		iconButton(iconExternal, "Open in default app").OnClick(func() {
			p := ui.Untrack(post)
			a.openExternally(&p)
		})
		iconButton(iconDownload, "Save as…").OnClick(func() {
			p := ui.Untrack(post)
			a.export([]*oxibooru.Post{&p})
		})
		iconButton(iconMore, "More").PopoverMenuButton(func(m *ui.Menu) {
			p := ui.Untrack(post)
			a.postsMenu(m, f, []*oxibooru.Post{&p})
		}, ui.PopoverMenuButtonOptions{Placement: ui.Placement{Side: ui.SideBottom, Align: s.End}})
	})

	editTags := sess.can("post_edit_tag")
	section("Tags", func() {
		var remove func(string)
		if editTags {
			remove = func(name string) {
				d.tags.Update(func(tags []string) []string {
					return slices.DeleteFunc(slices.Clone(tags), func(t string) bool { return t == name })
				})
			}
		}
		a.tagChips(d.tags.Get, remove)
		if editTags {
			in.tagInput = a.addTagInput(d.tags, in.tags, in.suggested)
		}
	})

	if sess.safetyEnabled() {
		section("Safety", func() {
			i := ui.NewSignal(slices.Index(oxibooru.Safeties, d.safety.Peek()))
			ui.Watch(d.safety.Get, func(sf, _ oxibooru.Safety) { i.Set(slices.Index(oxibooru.Safeties, sf)) })
			ui.Watch(i.Get, func(v, _ int) {
				if v >= 0 {
					d.safety.Set(oxibooru.Safeties[v])
				}
			})
			ui.Segmented(i, "Safe", "Sketchy", "Unsafe").FillEqually().Label("Safety").Disabled(!sess.can("post_edit_safety"))
		})
	}

	section("Source", func() {
		ui.TextArea(d.source).Placeholder("Where it comes from, a link a line").Lines(1, 6).
			ReadOnly(!sess.can("post_edit_source")).Label("Source")
		ui.Dynamic(func() {
			for line := range strings.SplitSeq(d.source.Get(), "\n") {
				line = strings.TrimSpace(line)
				if u, err := url.Parse(line); err == nil && (u.Scheme == "http" || u.Scheme == "https") {
					ui.Link(u.Host+u.Path, line).Style(oneLine, small)
				}
			}
		})
	})

	if !sess.info.Config.Szurubooru() {
		section("Description", func() {
			ui.TextArea(d.description).Placeholder("Markdown").Lines(2, 12).
				ReadOnly(!sess.can("post_edit_description")).Label("Description")
		})
	}

	if t := ui.Untrack(post).Type; t == oxibooru.TypeVideo || t == oxibooru.TypeAnimation {
		section("Flags", func() {
			ui.Row().Style(s.Gap(16)).Children(func() {
				ui.Checkbox(d.loop, "Loops").Disabled(!sess.can("post_edit_flag"))
				ui.Checkbox(d.sound, "Has sound").Disabled(!sess.can("post_edit_flag"))
			})
		})
	}

	section("Related Posts", func() {
		a.relationsEditor(d.relations, in.relation, sess.can("post_edit_relation"))
	})

	section("Pools", func() {
		ui.Dynamic(func() {
			for _, pool := range post().Pools {
				ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
					ui.Icon(iconLayers).Style(muted)
					ui.Link(pool.Name(), "").Style(oneLine).OnClick(func() {
						a.router.Push("/pool/" + strconv.FormatInt(pool.ID, 10))
					})
					ui.Text(pluralize(pool.PostCount, "post", "posts")).Style(small, muted)
				})
			}
		})
		if sess.can("pool_edit_post") || sess.can("pool_create") {
			ui.Button("Add to Pool…").Style(s.AlignSelf(s.Start)).OnClick(func() { a.pickPool([]int64{in.id.Peek()}) })
		}
	})

	section("Details", func() {
		ui.Dynamic(func() {
			p := post()
			info := [][2]string{
				{"ID", strconv.FormatInt(p.ID, 10)},
				{"Type", typeLabel(&p)},
				{"Size", fmt.Sprintf("%d × %d · %s", p.CanvasWidth, p.CanvasHeight, formatBytes(p.FileSize))},
				{"Uploaded", formatTime(p.CreationTime)},
				{"Edited", formatTime(p.LastEditTime)},
			}
			if p.User != nil {
				info = append(info, [2]string{"Uploader", p.User.Name})
			}
			info = append(info,
				[2]string{"Comments", strconv.Itoa(p.CommentCount)},
				[2]string{"Notes", strconv.Itoa(p.NoteCount)},
				[2]string{"Featured", pluralize(p.FeatureCount, "time", "times")},
				[2]string{"Checksum", p.Checksum},
			)
			grid2(12, 6).Children(func() {
				for _, row := range info {
					ui.Text(row[0]).Style(small, muted)
					v := ui.Text(row[1]).Selectable().Style(small, s.MinWidth(0))
					if row[0] == "Checksum" {
						v.TruncateMiddle()
					}
				}
			})
		})
	})
}

// section is a titled part of a panel.
func section(title string, fn func()) {
	ui.Column().Style(s.Gap(6)).Children(func() {
		ui.Text(strings.ToUpper(title)).Style(s.FontSize(11), bold, muted, s.LetterSpacing(0.4))
		fn()
	})
}

func typeLabel(p *oxibooru.Post) string {
	label := map[oxibooru.PostType]string{
		oxibooru.TypeImage: "Image", oxibooru.TypeAnimation: "Animation", oxibooru.TypeVideo: "Video",
		oxibooru.TypeFlash: "Flash", oxibooru.TypeDocument: "Document",
	}[p.Type]
	if label == "" {
		label = string(p.Type)
	}
	if p.MimeType != "" {
		label += " · " + p.MimeType
	}
	return label
}

// tagChips shows tags in the colors of their categories, grouped by them,
// each searching for its posts when clicked and taken out by remove, unless
// nil.
func (a *App) tagChips(tags func() []string, remove func(name string)) {
	sess := a.session()
	ui.Dynamic(func() {
		names := uniq(tags())
		if len(names) == 0 {
			ui.Text("No tags").Style(small, muted)
			return
		}
		cats := a.tagCategoriesOf(names)
		sorted := sortTags(names, cats, sess)
		ui.Row().Style(s.Wrap(true), s.Gap(4)).Children(func() {
			for _, name := range sorted {
				color := sess.tagColor(cats[name])
				ui.Row().Style(s.Gap(2), s.Padding(2, 4, 2, 8), s.Radius(999), s.Align(s.Center),
					s.Background(color.Alpha(0.14)), s.BorderWidth(1), s.BorderColor(color.Alpha(0.35))).Children(func() {
					ui.ButtonBase().Label("Search " + name).Tooltip(cmpOr(cats[name], "new tag")).OnClick(func() {
						a.router.Push(postsURL(tagQuery(name)))
					}).ContextMenu(func(m *ui.Menu) {
						m.Item("Search “" + name + "”").OnClick(func() { a.router.Push(postsURL(tagQuery(name))) })
						m.Item("Edit Tag…").OnClick(func() { a.showTag(name) })
						m.Item("Copy Name").OnClick(func() { a.copyText(name) })
						if remove != nil {
							m.Separator()
							m.Item("Remove").Danger().OnClick(func() { remove(name) })
						}
					}).Children(func() {
						ui.Text(a.tagLabel(name)).Style(small, s.TextColor(color), oneLine)
					})
					if remove != nil {
						ui.ButtonBase().Label("Remove "+name).Style(s.Size(16), s.Radius(8), centered,
							s.Hover(s.Background(color.Alpha(0.2)))).OnClick(func() { remove(name) }).Children(func() {
							ui.Icon(iconClose).Style(s.FontSize(10), s.TextColor(color))
						})
					} else {
						ui.Box().Style(s.Width(4))
					}
				})
			}
		})
	})
}

// tagLabel shows a tag's name as the settings ask: its underscores as
// spaces, or as they are.
func (a *App) tagLabel(name string) string {
	if a.conf().UnderscoresAsSpaces {
		return strings.ReplaceAll(name, "_", " ")
	}
	return name
}

func cmpOr(v, def string) string {
	if v == "" {
		return def
	}
	return v
}

// tagCategoriesOf returns the categories of tags, as the posts shown and
// the completers know them.
func (a *App) tagCategoriesOf(tags []string) map[string]string {
	out := map[string]string{}
	add := func(mt []oxibooru.MicroTag) {
		for _, tag := range mt {
			for _, n := range tag.Names {
				if slices.Contains(tags, n) {
					out[n] = tag.Category
				}
			}
		}
	}
	if p := a.insp.post.Get(); p != nil {
		add(p.Tags)
	}
	if p := a.viewer.ed.post.Get(); p != nil {
		add(p.Tags)
	}
	add(a.insp.tags.found.Get())
	add(a.insp.bulkTags.found.Get())
	add(a.viewer.ed.tags.found.Get())
	add(a.up.tc.found.Get())
	for _, f := range a.feeds {
		if p := f.current(); p != nil {
			add(p.Tags)
		}
	}
	for n, cat := range a.knownTags {
		if _, ok := out[n]; !ok && slices.Contains(tags, n) {
			out[n] = cat
		}
	}
	maps.Copy(a.knownTags, out)
	return out
}

// sortTags orders tags by their categories' order, then by name.
func sortTags(tags []string, cats map[string]string, sess *session) []string {
	order := map[string]int{}
	for i, c := range sess.tagCats.Get() {
		order[c.Name] = i
	}
	out := slices.Clone(tags)
	slices.SortStableFunc(out, func(x, y string) int {
		ox, okx := order[cats[x]]
		oy, oky := order[cats[y]]
		if !okx {
			ox = len(order)
		}
		if !oky {
			oy = len(order)
		}
		if ox != oy {
			return ox - oy
		}
		return strings.Compare(x, y)
	})
	return out
}

// addTagInput adds the tags typed, with what they imply, and suggests what
// they suggest.
func (a *App) addTagInput(tags *ui.Signal[[]string], tc *completer, suggested *ui.Signal[[]string]) *ui.TextInputElement {
	tc.follow(a)
	suggestions := func() []string {
		if strings.TrimSpace(tc.query.Get()) == "" {
			have := tags.Get()
			return slices.DeleteFunc(slices.Clone(a.recentTags()), func(t string) bool { return slices.Contains(have, t) })
		}
		return tc.names()
	}
	add := func() {
		var added []string
		cur := slices.Clone(tags.Peek())
		for _, name := range strings.FieldsFunc(tc.query.Peek(), func(r rune) bool { return r == ' ' || r == ',' }) {
			if !slices.Contains(cur, name) {
				cur = append(cur, name)
				added = append(added, name)
			}
		}
		tc.query.Set("")
		if len(added) > 0 {
			tags.Set(cur)
			a.implications(added, tags, suggested)
		}
	}
	in := ui.Autocomplete(tc.query, suggestions).Placeholder("Add tags…").OnSubmit(add)
	in.OnChange(func() {
		if slices.Contains(ui.Untrack(suggestions), tc.query.Peek()) {
			add()
		}
	})
	in.Label("Add tags")
	ui.Dynamic(func() {
		have := tags.Get()
		var sugg []string
		for _, t := range suggested.Get() {
			if !slices.Contains(have, t) {
				sugg = append(sugg, t)
			}
		}
		if len(sugg) == 0 {
			return
		}
		ui.Row().Style(s.Wrap(true), s.Gap(4), s.Align(s.Center)).Children(func() {
			ui.Text("Suggested:").Style(small, muted)
			for _, t := range sugg {
				ui.Link("+"+t, "").Style(small).OnClick(func() {
					tags.Set(append(slices.Clone(tags.Peek()), t))
					a.implications([]string{t}, tags, suggested)
				})
			}
		})
	})
	return in
}

// implications adds to tags what the tags added imply, and notes what they
// suggest.
func (a *App) implications(added []string, tags, suggested *ui.Signal[[]string]) {
	async(a, func(ctx context.Context, c *oxibooru.Client) ([]*oxibooru.Tag, error) {
		var out []*oxibooru.Tag
		for _, name := range added {
			tag, err := c.Tag(ctx, name)
			if err != nil {
				continue // a new tag
			}
			out = append(out, tag)
		}
		return out, nil
	}, func(found []*oxibooru.Tag, _ error) {
		cur, sugg := slices.Clone(tags.Peek()), slices.Clone(suggested.Peek())
		for _, tag := range found {
			a.knownTags[tag.Name()] = tag.Category
			for _, imp := range tag.Implications {
				if n := imp.Name(); !slices.Contains(cur, n) {
					cur = append(cur, n)
					a.knownTags[n] = imp.Category
				}
			}
			for _, sg := range tag.Suggestions {
				if n := sg.Name(); !slices.Contains(sugg, n) {
					sugg = append(sugg, n)
					a.knownTags[n] = sg.Category
				}
			}
		}
		tags.Set(cur)
		suggested.Set(sugg)
	})
}

// relationsEditor shows related posts as thumbnails, and adds them by ID.
func (a *App) relationsEditor(rel *ui.Signal[[]int64], input *ui.Signal[string], editable bool) {
	sess := a.session()
	thumbs := func() map[int64]string {
		out := map[int64]string{}
		for _, p := range []*oxibooru.Post{a.insp.post.Get(), a.viewer.ed.post.Get()} {
			if p != nil {
				for _, r := range p.Relations {
					out[r.ID] = r.ThumbnailURL
				}
			}
		}
		return out
	}
	ui.Dynamic(func() {
		ids := rel.Get()
		if len(ids) == 0 {
			ui.Text("None").Style(small, muted)
			return
		}
		urls := thumbs()
		ui.Row().Style(s.Wrap(true), s.Gap(6)).Children(func() {
			for _, id := range ids {
				label := "Post " + strconv.FormatInt(id, 10)
				ui.Box().Style(s.Size(64)).Children(func() {
					ui.ButtonBase().Label(label).Tooltip(label).Style(fill, s.Radius(radius), s.Overflow(s.Clip), s.Background(s.Palette.Surface)).
						OnClick(func() { a.openPost(nil, id) }).Children(func() {
						if u := urls[id]; u != "" {
							netimage.Image(sess.client.DataURL(u), netimage.Options{MaxSide: 160}).Style(fill)
						} else {
							ui.Text("#"+strconv.FormatInt(id, 10)).Style(s.FontSize(11), s.Margin(s.AutoMargin))
						}
					})
					if editable {
						ui.ButtonBase().Label("Remove relation").Style(s.Position(s.Absolute), s.Top(2), s.Right(2), s.Size(18), s.Radius(9),
							centered, s.Background(s.RGBA(0, 0, 0, 0.6))).OnClick(func() {
							rel.Set(slices.DeleteFunc(slices.Clone(rel.Peek()), func(x int64) bool { return x == id }))
						}).Children(func() {
							ui.Icon(iconClose).Style(s.FontSize(11), s.TextColor(s.RGB(255, 255, 255)))
						})
					}
				})
			}
		})
	})
	if editable {
		ui.TextInput(input).Placeholder("Add by post ID…").OnSubmit(func() {
			cur := slices.Clone(rel.Peek())
			for _, part := range strings.FieldsFunc(input.Peek(), func(r rune) bool { return r == ' ' || r == ',' }) {
				id, err := strconv.ParseInt(strings.TrimPrefix(part, "#"), 10, 64)
				if err == nil && id > 0 && !slices.Contains(cur, id) {
					cur = append(cur, id)
				}
			}
			rel.Set(cur)
			input.Set("")
		}).Label("Add a related post")
	}
}

func (a *App) bulkView(f *feed) {
	sess := a.session()
	in := a.insp
	chosen := func() []*oxibooru.Post {
		f.chosen.Len()
		f.posts.Get()
		return f.chosenPosts()
	}
	ui.Text(func() string { return pluralize(len(chosen()), "post", "posts") + " chosen" }).Style(s.FontSize(16), bold)
	ui.Dynamic(func() {
		posts := chosen()
		ui.Row().Style(s.Wrap(true), s.Gap(4)).Children(func() {
			for i, p := range posts {
				if i >= 12 {
					ui.Box().Style(s.Size(44), s.Radius(radius), centered, s.Background(s.Palette.Surface)).Children(func() {
						ui.Text(fmt.Sprintf("+%d", len(posts)-12)).Style(small)
					})
					break
				}
				netimage.Image(sess.client.DataURL(p.ThumbnailURL), netimage.Options{MaxSide: 120}).Style(s.Size(44), s.Radius(radius))
			}
		})
	})

	if sess.can("post_edit_tag") {
		section("Tags All Have", func() {
			// The tags every post chosen has, taken out of all by their
			// buttons.
			shared := func() []string {
				posts := chosen()
				common := map[string]int{}
				for _, p := range posts {
					for _, n := range p.TagNames() {
						common[n]++
					}
				}
				var out []string
				for n, k := range common {
					if k == len(posts) {
						out = append(out, n)
					}
				}
				slices.Sort(out)
				return out
			}
			a.tagChips(shared, func(name string) {
				if !in.bulkBusy.Peek() {
					a.bulkEdit(ui.Untrack(chosen), bulkChange{remove: []string{name}})
				}
			})
		})
		section("Add Tags to All", func() {
			a.tagField(in.bulkAdd, in.bulkTags, "Tags to add")
			ui.PrimaryButton("Add Tags").Style(s.AlignSelf(s.Start)).
				Disabled(func() bool { return len(in.bulkAdd.Get()) == 0 || in.bulkBusy.Get() }).OnClick(func() {
				a.bulkEdit(ui.Untrack(chosen), bulkChange{add: uniq(in.bulkAdd.Peek())})
				in.bulkAdd.Set(nil)
			})
		})
	}
	if sess.safetyEnabled() && sess.can("post_edit_safety") {
		section("Safety", func() {
			ui.Row().Style(s.Gap(6)).Children(func() {
				for _, sf := range oxibooru.Safeties {
					ui.Button(safetyLabel(sf)).Disabled(in.bulkBusy.Get).OnClick(func() {
						a.bulkEdit(ui.Untrack(chosen), bulkChange{safety: sf})
					})
				}
			})
		})
	}
	section("Actions", func() {
		ui.Column().Style(s.Gap(6), s.Align(s.Start)).Children(func() {
			if sess.me() != nil {
				ui.Button("Add to Favorites").OnClick(func() {
					var notFav []*oxibooru.Post
					for _, p := range ui.Untrack(chosen) {
						if !p.OwnFavorite {
							notFav = append(notFav, p)
						}
					}
					a.toggleFavorites(notFav)
				})
			}
			if sess.can("pool_edit_post") || sess.can("pool_create") {
				ui.Button("Add to Pool…").OnClick(func() { a.pickPool(postIDs(ui.Untrack(chosen))) })
			}
			ui.Button("Save to Folder…").OnClick(func() { a.export(ui.Untrack(chosen)) })
			if sess.can("post_delete") {
				ui.Button("Delete…").Style(s.TextColor(s.Palette.Danger)).OnClick(func() { a.deletePosts(ui.Untrack(chosen)) })
			}
		})
	})
	ui.Show(in.bulkBusy, func() {
		ui.Row().Style(s.Gap(8)).Children(func() {
			ui.Spinner()
			ui.Text("Saving…").Style(muted)
		})
	})
}
