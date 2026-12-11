package gui

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/netimage"
	"github.com/mudkipme/maibooru/internal/oxibooru"
	"github.com/mudkipme/maibooru/internal/settings"
)

// gridFields are the fields of posts the library shows and edits in bulk.
var gridFields = []string{
	"id", "version", "thumbnailUrl", "contentUrl", "type", "mimeType", "safety", "canvasWidth", "canvasHeight",
	"fileSize", "tags", "score", "ownScore", "ownFavorite", "favoriteCount", "commentCount", "noteCount", "flags",
	"checksum", "checksumMD5", "creationTime", "source",
}

// feed is the posts a query finds, loaded a page at a time as they scroll
// into view.
type feed struct {
	query   string
	posts   *ui.Signal[[]oxibooru.Post]
	total   *ui.Signal[int]
	loading *ui.Signal[bool]
	done    *ui.Signal[bool]
	err     *ui.Signal[error]
	gen     int

	// cursor is the post the keyboard is on, 0 for none.
	cursor *ui.Signal[int64]
	chosen *ui.Set[int64]
	// anchor is the post Shift-click chooses from in a flow layout.
	anchor int64
	scroll *ui.ScrollState
	view   ui.Element
	// reveal scrolls the posts' view to post i.
	reveal func(i int)
	// flow is where a justified or masonry layout put the posts.
	flow *ui.Memo[flowLayout]
}

const keepFeeds = 6

// feedOf returns the feed of a query, if one is open.
func (a *App) feedOf(q string) *feed {
	for _, f := range a.feeds {
		if f.query == q {
			return f
		}
	}
	return nil
}

// openFeed returns the feed of a query, opening it when none is.
func (a *App) openFeed(q string) *feed {
	if i := slices.IndexFunc(a.feeds, func(f *feed) bool { return f.query == q }); i >= 0 {
		f := a.feeds[i]
		if i != len(a.feeds)-1 {
			a.feeds = append(slices.Delete(a.feeds, i, i+1), f)
		}
		return f
	}
	f := &feed{
		query:   q,
		posts:   ui.NewSignalFunc[[]oxibooru.Post](nil, nil),
		total:   ui.NewSignal(0),
		loading: ui.NewSignal(true),
		done:    ui.NewSignal(false),
		err:     ui.NewSignal[error](nil),
		cursor:  ui.NewSignal[int64](0),
		chosen:  ui.NewSet[int64](),
		scroll:  ui.NewScrollState(),
	}
	a.feeds = append(a.feeds, f)
	if len(a.feeds) > keepFeeds {
		a.feeds = slices.Delete(a.feeds, 0, 1)
	}
	f.fetch(a)
	return f
}

// loadMore loads the next page of the feed.
func (f *feed) loadMore(a *App) {
	if f.loading.Peek() || f.done.Peek() {
		return
	}
	f.loading.Set(true)
	f.err.Set(nil)
	f.fetch(a)
}

func (f *feed) fetch(a *App) {
	gen, offset, q := f.gen, len(f.posts.Peek()), f.query
	limit := a.cfg.Peek().PageSize
	async(a, func(ctx context.Context, c *oxibooru.Client) (*oxibooru.Page[oxibooru.Post], error) {
		return c.Posts(ctx, oxibooru.Search{Query: q, Offset: offset, Limit: limit, Fields: gridFields})
	}, func(page *oxibooru.Page[oxibooru.Post], err error) {
		if gen != f.gen {
			return
		}
		f.loading.Set(false)
		if err != nil {
			f.err.Set(err)
			return
		}
		posts := f.posts.Peek()
		seen := make(map[int64]bool, len(posts))
		for _, p := range posts {
			seen[p.ID] = true
		}
		posts = slices.Clip(posts)
		for _, p := range page.Results {
			// Posts added meanwhile move the pages along: skip what came
			// already.
			if !seen[p.ID] {
				posts = append(posts, p)
			}
		}
		f.posts.Set(posts)
		f.total.Set(page.Total)
		a.noteCount(q, page.Total)
		f.done.Set(len(page.Results) == 0 || len(posts) >= page.Total)
	})
}

// reload loads the feed again from its start, keeping the posts chosen.
func (f *feed) reload(a *App) {
	f.gen++
	f.posts.Set(nil)
	f.total.Set(0)
	f.done.Set(false)
	f.err.Set(nil)
	f.loading.Set(true)
	f.fetch(a)
}

// index returns the place of a post in the feed, -1 when not there.
func (f *feed) index(id int64) int {
	return slices.IndexFunc(f.posts.Peek(), func(p oxibooru.Post) bool { return p.ID == id })
}

// chosenPosts returns the posts chosen, in their order.
func (f *feed) chosenPosts() []*oxibooru.Post {
	var out []*oxibooru.Post
	posts := f.posts.Peek()
	for i := range posts {
		if f.chosen.PeekHas(posts[i].ID) {
			out = append(out, &posts[i])
		}
	}
	return out
}

// current returns the post the cursor is on, nil for none.
func (f *feed) current() *oxibooru.Post {
	if i := f.index(f.cursor.Peek()); i >= 0 {
		return &f.posts.Peek()[i]
	}
	return nil
}

// choose moves the cursor to post id, choosing it alone.
func (f *feed) choose(id int64) {
	f.chosen.Replace(id)
	f.cursor.Set(id)
	f.anchor = id
}

// postChanged puts a post's new state everywhere it shows.
func (a *App) postChanged(p *oxibooru.Post) {
	for _, f := range a.feeds {
		if i := f.index(p.ID); i >= 0 {
			posts := slices.Clone(f.posts.Peek())
			mergePost(&posts[i], p)
			f.posts.Set(posts)
		}
	}
	a.insp.changed(p)
	a.viewer.changed(p)
}

// mergePost takes into dst the fields of the grid that src has.
func mergePost(dst, src *oxibooru.Post) {
	dst.Version = src.Version
	dst.ThumbnailURL, dst.ContentURL = src.ThumbnailURL, src.ContentURL
	dst.Type, dst.MimeType, dst.Safety = src.Type, src.MimeType, src.Safety
	dst.CanvasWidth, dst.CanvasHeight, dst.FileSize = src.CanvasWidth, src.CanvasHeight, src.FileSize
	dst.Tags, dst.Flags, dst.Source, dst.Checksum = src.Tags, src.Flags, src.Source, src.Checksum
	dst.Score, dst.OwnScore, dst.OwnFavorite = src.Score, src.OwnScore, src.OwnFavorite
	dst.FavoriteCount, dst.CommentCount, dst.NoteCount = src.FavoriteCount, src.CommentCount, src.NoteCount
	dst.TagCount = src.TagCount
	dst.HasCustomThumbnail = src.HasCustomThumbnail
}

// postsDeleted takes posts out of every feed.
func (a *App) postsDeleted(ids ...int64) {
	for _, f := range a.feeds {
		before := f.posts.Peek()
		after := slices.DeleteFunc(slices.Clone(before), func(p oxibooru.Post) bool { return slices.Contains(ids, p.ID) })
		if len(after) == len(before) {
			continue
		}
		f.posts.Set(after)
		f.total.Set(f.total.Peek() - (len(before) - len(after)))
		for _, id := range ids {
			f.chosen.Delete(id)
		}
		if slices.Contains(ids, f.cursor.Peek()) {
			f.cursor.Set(0)
		}
	}
	a.insp.deleted(ids)
}

// postsAdded shows new posts at the start of the feeds of the latest posts.
func (a *App) postsAdded() {
	for _, f := range a.feeds {
		if q := strings.TrimSpace(f.query); q == "" || !strings.Contains(q, "sort:") {
			f.reload(a)
		}
	}
	a.home.stale()
}

// libraryView shows the posts the route's query finds, in a grid beside
// the inspector.
func (a *App) libraryView(r *ui.Route) {
	here := func() bool { return a.router.Path() == "/posts" }
	ui.Shortcut(0, ui.KeyI, func() {
		if here() && a.keys() {
			a.setting(func(st *settings.Settings) { st.HideInspector = !st.HideInspector })
		}
	})
	ui.Shortcut(0, ui.KeyP, func() {
		if !here() || !a.keys() {
			return
		}
		if f := a.feedOf(a.router.Query("q")); f != nil && len(f.posts.Peek()) > 0 {
			f.choose(f.posts.Peek()[0].ID)
			f.scroll.ScrollTo(0, 0)
			f.view.Focus()
		}
	})
	inspW := settingSignal(a, func(st *settings.Settings) *float32 { return &st.InspectorWidth }, true)
	showInsp := a.cfg.Select(func(st *settings.Settings) bool { return !st.HideInspector })
	ui.DynamicOn(func() string { return r.Query("q") }, func(q string) {
		f := a.openFeed(q)
		ui.Watch(func() int64 {
			if f.chosen.Len() > 1 {
				return 0
			}
			return f.cursor.Get()
		}, func(id, _ int64) { a.insp.follow(a, id) })
		ui.Column().Style(fill).Children(func() {
			a.libraryBar(f)
			ui.Show(a.cfg.Select(func(st *settings.Settings) bool { return st.ShowFilters }), func() { a.filterBar(f.query) })
			ui.Box().Style(grow, s.MinHeight(0), s.Width(s.Fill)).Children(func() {
				ui.Show(showInsp, func() {
					ui.Split(inspW, func() { a.grid(f) }, func() {
						ui.Column().Style(fill, s.BorderWidth(s.Pad(0, 0, 0, 1)), s.BorderColor(s.Palette.Border)).Children(func() {
							a.inspectorView(f)
						})
					}).Second().Limits(ui.SplitLimits{SecondMin: 260, SecondMax: 640}).Gap(0).Style(fill)
				}, func() { a.grid(f) })
			})
		})
	})
}

var sortOptions = []struct{ label, token string }{
	{"Newest", ""},
	{"Oldest", "id,asc"},
	{"Recently Edited", "edit-date"},
	{"Highest Score", "score"},
	{"Most Favorited", "fav-count"},
	{"Most Tags", "tag-count"},
	{"Fewest Tags", "tag-count,asc"},
	{"Largest Files", "file-size"},
	{"Largest Images", "area"},
	{"Random", "random"},
}

var typeFilters = []struct{ label, value string }{
	{"All", ""}, {"Images", "image"}, {"Animations", "animation"}, {"Videos", "video"}, {"Other", "flash,document"},
}

// libraryBar shows how many posts the query finds, and filters and sorts
// them.
func (a *App) libraryBar(f *feed) {
	q := f.query
	sess := a.session()
	ui.Row().Style(s.Padding(6, 12), s.Gap(10), s.Align(s.Center), s.BorderWidth(s.Pad(0, 0, 1, 0)), s.BorderColor(s.Palette.Border)).Children(func() {
		ui.Text(func() string {
			total := pluralize(f.total.Get(), "post", "posts")
			switch {
			case f.chosen.Len() > 1:
				return fmt.Sprintf("%d of %s chosen", f.chosen.Len(), total)
			case f.err.Get() != nil && len(f.posts.Get()) == 0:
				return "Couldn't load"
			case f.loading.Get() && len(f.posts.Get()) == 0:
				return "Loading…"
			}
			return total
		}).Style(muted, oneLine, tnum)

		ui.Spacer()

		cur := oxibooru.TokenValue(q, "type")
		if cur == "flash" {
			cur = "flash,document"
		}
		typ := ui.NewSignal(0)
		labels := make([]string, len(typeFilters))
		for i, tf := range typeFilters {
			labels[i] = tf.label
			if tf.value == cur {
				typ = ui.NewSignal(i)
			}
		}
		ui.Segmented(typ, labels...).Label("Type")
		ui.Watch(typ.Get, func(i, _ int) {
			value := typeFilters[i].value
			if value == cur {
				return
			}
			if value == "flash,document" && sess.info.Config.Szurubooru() {
				value = "flash" // Szurubooru keeps no documents
			}
			a.router.Replace(postsURL(oxibooru.SetToken(q, "type", value)))
		})

		if sess.safetyEnabled() {
			a.safetyFilter(q)
		}

		sortLabel := "Newest"
		curSort := oxibooru.TokenValue(q, "sort")
		for _, so := range sortOptions {
			if so.token == curSort {
				sortLabel = so.label
			}
		}
		if curSort != "" && sortLabel == "Newest" {
			sortLabel = curSort
		}
		menuButton(func() *ui.SVG { return iconSort }, func() string { return sortLabel }, "Sort", func(m *ui.Menu) {
			for _, so := range sortOptions {
				m.Item(so.label).Radio(so.token == curSort).OnClick(func() {
					a.router.Replace(postsURL(oxibooru.SetToken(q, "sort", so.token)))
				})
			}
		})

		active := filtersActive(q)
		on(iconButton(iconFilter, "Show or hide filters"), func() bool { return active || a.conf().ShowFilters }).OnClick(func() {
			a.setting(func(st *settings.Settings) { st.ShowFilters = !st.ShowFilters })
		})

		if strings.TrimSpace(q) != "" {
			iconButton(iconBookmark, "Save this search in the sidebar").OnClick(func() {
				a.editSearch(-1, settings.SavedSearch{Name: q, Query: q})
			})
		}

		a.layoutMenu()
		ui.Show(func() bool { return a.conf().Layout != layoutList }, func() {
			size := settingSignal(a, func(st *settings.Settings) *float64 { return &st.ThumbnailSize }, true)
			ui.Slider(size, 100, 360).Label("Thumbnail size").Tooltip("Thumbnail size").Style(s.Width(110))
		})

		on(iconButton(iconPanelRight, "Show or hide the inspector (I)"), func() bool { return !a.conf().HideInspector }).OnClick(func() {
			a.setting(func(st *settings.Settings) { st.HideInspector = !st.HideInspector })
		})
	})
}

// safetyFilter toggles the safeties the query keeps.
func (a *App) safetyFilter(q string) {
	cur := oxibooru.TokenValue(q, "safety")
	if cur == "" {
		cur = oxibooru.TokenValue(q, "rating")
	}
	shown := map[oxibooru.Safety]bool{}
	for _, sf := range oxibooru.Safeties {
		shown[sf] = cur == ""
	}
	for sf := range strings.SplitSeq(cur, ",") {
		shown[oxibooru.Safety(sf)] = true
	}
	on := map[oxibooru.Safety]*ui.Signal[bool]{}
	ui.ToggleGroup(func() {
		for _, sf := range oxibooru.Safeties {
			on[sf] = ui.NewSignal(shown[sf])
			ui.Toggle(on[sf], safetyLabel(sf)).Tooltip("Show " + string(sf) + " posts")
		}
	}).Label("Safety")
	ui.Watch(func() string {
		var keep []string
		for _, sf := range oxibooru.Safeties {
			if on[sf].Get() {
				keep = append(keep, string(sf))
			}
		}
		if len(keep) == len(oxibooru.Safeties) {
			return ""
		}
		return strings.Join(keep, ",")
	}, func(value, _ string) {
		if value == cur || (value == "" && cur == "") {
			return
		}
		next := oxibooru.SetToken(q, "rating", "")
		a.router.Replace(postsURL(oxibooru.SetToken(next, "safety", value)))
	})
}

func safetyLabel(sf oxibooru.Safety) string {
	switch sf {
	case oxibooru.Safe:
		return "Safe"
	case oxibooru.Sketchy:
		return "Sketchy"
	case oxibooru.Unsafe:
		return "Unsafe"
	}
	return string(sf)
}

// safetyColor is the color that marks a safety.
func safetyColor(sf oxibooru.Safety) s.Color {
	switch sf {
	case oxibooru.Sketchy:
		return s.Palette.Warning
	case oxibooru.Unsafe:
		return s.Palette.Danger
	}
	return s.Palette.Success
}

// placeholders are the cells of the posts of the next page, which load it
// as they show.
func (f *feed) withPlaceholders() []oxibooru.Post {
	posts := f.posts.Get()
	if f.done.Get() || f.err.Get() != nil {
		return posts
	}
	n := max(0, min(f.total.Get()-len(posts), 12))
	out := slices.Grow(slices.Clip(posts), n)
	for i := range n {
		out = append(out, oxibooru.Post{ID: -int64(i) - 1})
	}
	return out
}

// grid shows the feed's posts, loading more as they scroll into view.
func (a *App) grid(f *feed) {
	nearEnd(f.scroll, 1600, func() { f.loadMore(a) })
	failed := func() bool { return f.err.Get() != nil && len(f.posts.Get()) == 0 }
	empty := func() bool { return !f.loading.Get() && f.done.Get() && len(f.posts.Get()) == 0 }
	ui.Box().Style(fill).Children(func() {
		ui.Show(failed, func() {
			ui.Column().Style(fill, centered, s.Gap(10)).Children(func() {
				ui.Icon(iconAlert).Style(s.FontSize(32), s.TextColor(s.Palette.Danger))
				ui.Text(func() string {
					if err := f.err.Get(); err != nil {
						return err.Error()
					}
					return ""
				}).Style(s.Wrap(true), s.MaxWidth(420), s.TextAlign(s.Center))
				ui.Button("Try Again").OnClick(func() { f.reload(a) })
			})
		}, func() {
			ui.Show(empty, func() {
				ui.Column().Style(fill, centered, s.Gap(10)).Children(func() {
					ui.Icon(iconImage).Style(s.FontSize(40), muted)
					if strings.TrimSpace(f.query) == "" {
						ui.Text("No posts yet").Style(s.FontSize(18), bold)
						ui.Text("Drop files here, paste them, or click Upload.").Style(muted)
					} else {
						ui.Text("Nothing matches “"+f.query+"”").Style(s.FontSize(16), bold)
					}
				})
			}, func() {
				ui.DynamicOn(func() string { return a.conf().Layout }, func(layout string) {
					switch layout {
					case layoutList:
						a.tableView(f)
					case layoutJustified, layoutMasonry:
						a.flowView(f, layout)
					default:
						a.gridView(f)
					}
				})
			})
		})
		ui.Show(func() bool { return f.loading.Get() && len(f.posts.Get()) == 0 }, func() {
			ui.Row().Style(s.Position(s.Absolute), s.Top(12), s.Left(12)).Children(func() { ui.Spinner() })
		})
	})
}

// postKeys gives the posts' view its keys, and keeps it to focus it.
func (a *App) postKeys(f *feed, view ui.Element) {
	f.view = view
	remove := func() { a.deletePosts(a.actionPosts(f, nil)) }
	view.OnShortcut(0, ui.KeyDelete, remove).
		OnShortcut(0, ui.KeyBackspace, remove).
		OnShortcut(0, ui.KeyL, func() {
			if a.keys() {
				a.toggleFavorites(a.actionPosts(f, nil))
			}
		}).
		OnShortcut(ui.Cmd, ui.KeyC, func() {
			if p := f.current(); p != nil {
				a.copyText(a.postLink(p.ID))
			}
		})
}

// gridView lays the feed's posts out in a grid of squares.
func (a *App) gridView(f *feed) {
	ui.DynamicOn(func() float64 { return a.conf().ThumbnailSize }, func(size float64) {
		g := ui.GridView(f.withPlaceholders, postKey, func(p oxibooru.Post, _ ui.ListRow) {
			a.thumbnail(f, p, float32(size))
		}).CellSize(float32(size), float32(size)).Select(f.cursor).SelectMany(f.chosen).
			ItemLabel(postLabel).OnActivate(func(p oxibooru.Post) { a.openPost(f, p.ID) }).
			Label("Posts").Style(fill)
		f.reveal = func(i int) { g.ScrollTo(i, 0) }
		a.postKeys(f, g.TrackScroll(f.scroll))
	})
}

func postKey(p oxibooru.Post) int64 { return p.ID }

func postLabel(p oxibooru.Post) string {
	if p.ID < 0 {
		return ""
	}
	return "Post " + strconv.FormatInt(p.ID, 10)
}

// thumbnail is the cell of a post in the grid.
func (a *App) thumbnail(f *feed, p oxibooru.Post, size float32) {
	if p.ID < 0 {
		ui.Box().Style(fill, s.Radius(radius), s.Background(s.Palette.Surface))
		return
	}
	sess := a.session()
	cell := ui.Box().Style(fill, s.Radius(radius-1), s.Overflow(s.Clip))
	cell.ContextMenu(func(m *ui.Menu) {
		if !f.chosen.PeekHas(p.ID) {
			f.choose(p.ID)
		}
		a.postsMenu(m, f, a.actionPosts(f, &p))
	})
	a.dragOut(cell, func() []*oxibooru.Post { return a.actionPosts(f, &p) })
	cell.Children(func() {
		img := netimage.Image(sess.client.DataURL(p.ThumbnailURL), netimage.Options{MaxSide: int(size * 2), Fit: ui.Cover}).Style(fill)
		if p.Safety == oxibooru.Unsafe {
			img.Style(s.When(func() bool { return a.conf().BlurUnsafe }, s.Blur(14)))
		}
		ui.Row().PassThrough(true).Style(s.Position(s.Absolute), s.Left(6), s.Bottom(6), s.Gap(4)).Children(func() {
			badge := func(ic *ui.SVG, label string) {
				ui.Row().Style(s.Gap(3), s.Padding(2, 5), s.Radius(6), s.Background(s.RGBA(0, 0, 0, 0.6)),
					s.TextColor(s.RGB(255, 255, 255)), s.Align(s.Center)).Children(func() {
					ui.Icon(ic).Style(s.FontSize(12))
					if label != "" {
						ui.Text(label).Style(s.FontSize(11), oneLine)
					}
				})
			}
			switch p.Type {
			case oxibooru.TypeVideo:
				badge(iconVideo, "")
			case oxibooru.TypeAnimation:
				badge(iconPlay, "GIF")
			case oxibooru.TypeFlash, oxibooru.TypeDocument:
				badge(iconFile, strings.ToUpper(strings.TrimPrefix(extOf(&p), ".")))
			}
			if p.OwnFavorite {
				badge(iconHeartFilled, "")
			}
			if p.NoteCount > 0 {
				badge(iconNote, "")
			}
		})
		ui.Show(func() bool { return f.chosen.Has(p.ID) }, func() {
			ui.Box().PassThrough(true).Style(overlay, s.Radius(radius-1), s.BorderWidth(3), s.BorderColor(s.Palette.Accent))
			ui.Box().PassThrough(true).Style(s.Position(s.Absolute), s.Top(6), s.Left(6), s.Size(20), s.Radius(10), centered,
				s.Background(s.Palette.Accent)).Children(func() {
				ui.Icon(iconCheck).Style(s.FontSize(12), s.TextColor(s.Palette.AccentText))
			})
		})
		if sess.safetyEnabled() && p.Safety != oxibooru.Safe && p.Safety != "" {
			ui.Box().PassThrough(true).Style(s.Position(s.Absolute), s.Top(6), s.Right(6), s.Size(10), s.Radius(5),
				s.Background(safetyColor(p.Safety)), s.BorderWidth(1.5), s.BorderColor(s.RGBA(255, 255, 255, 0.85)))
		}
	})
}

// actionPosts returns the posts an action on post p (the one the cursor is
// on when nil) applies to: those chosen, when p is one of them.
func (a *App) actionPosts(f *feed, p *oxibooru.Post) []*oxibooru.Post {
	if p == nil {
		p = f.current()
	}
	chosen := f.chosenPosts()
	if p == nil {
		return chosen
	}
	if f.chosen.PeekHas(p.ID) && len(chosen) > 0 {
		return chosen
	}
	return []*oxibooru.Post{p}
}

// openPost shows a post in the viewer, going through the feed's posts.
func (a *App) openPost(f *feed, id int64) {
	if id <= 0 {
		return
	}
	target := "/post/" + strconv.FormatInt(id, 10)
	if f != nil && f.query != "" {
		target += "?q=" + urlQueryEscape(f.query)
	}
	a.router.Push(target)
}

// postLink returns the address of a post in the server's web client.
func (a *App) postLink(id int64) string {
	return strings.TrimSuffix(a.session().client.SiteURL(), "/") + "/post/" + strconv.FormatInt(id, 10)
}

func extOf(p *oxibooru.Post) string {
	if i := strings.LastIndexByte(p.ContentURL, '.'); i >= 0 && len(p.ContentURL)-i <= 6 {
		return p.ContentURL[i:]
	}
	return ""
}
