package gui

import (
	"math"
	"strconv"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/netimage"
	"github.com/mudkipme/maibooru/internal/oxibooru"
	"github.com/mudkipme/maibooru/internal/settings"
)

// The ways the library lays its posts out (Settings.Layout).
const (
	layoutGrid      = ""
	layoutJustified = "justified"
	layoutMasonry   = "masonry"
	layoutList      = "list"
)

var layouts = []struct {
	id, label string
	icon      *ui.SVG
}{
	{layoutGrid, "Grid", iconLayoutGrid},
	{layoutJustified, "Justified", iconLayoutRows},
	{layoutMasonry, "Masonry", iconMasonry},
	{layoutList, "List", iconList},
}

// layoutMenu chooses how the library lays its posts out.
func (a *App) layoutMenu() {
	icon := func() *ui.SVG {
		for _, l := range layouts {
			if l.id == a.conf().Layout {
				return l.icon
			}
		}
		return layouts[0].icon
	}
	menuButton(icon, func() string { return "" }, "Layout", func(m *ui.Menu) {
		cur := a.cfg.Peek().Layout
		for _, l := range layouts {
			m.Item(l.label).Radio(l.id == cur).OnClick(func() {
				a.setting(func(st *settings.Settings) { st.Layout = l.id })
			})
		}
	})
}

// aspect is a post's width over its height, 1 when unknown.
func aspect(p *oxibooru.Post) float32 {
	if p == nil || p.CanvasWidth <= 0 || p.CanvasHeight <= 0 {
		return 1
	}
	return float32(p.CanvasWidth) / float32(p.CanvasHeight)
}

func clamp32(v, lo, hi float32) float32 { return min(max(v, lo), hi) }

// justify lays items of the aspects given out in rows filling width, about
// height high, gap apart: the last row, short of the width, keeps the
// height. It returns their places and how high they reach.
func justify(aspects []float32, width, height, gap float32) ([]ui.Rect, float32) {
	rects := make([]ui.Rect, len(aspects))
	var y float32
	for start := 0; start < len(aspects); {
		var sum float32
		end, full := start, false
		for end < len(aspects) && !full {
			sum += clamp32(aspects[end], 0.25, 4)
			end++
			full = sum*height+gap*float32(end-start-1) >= width
		}
		h := height
		if full {
			h = (width - gap*float32(end-start-1)) / sum
		}
		var x float32
		for i := start; i < end; i++ {
			w := clamp32(aspects[i], 0.25, 4) * h
			if full && i == end-1 {
				w = width - x
			}
			rects[i] = ui.Rect{X: x, Y: y, W: w, H: h}
			x += w + gap
		}
		y += h + gap
		start = end
	}
	return rects, max(y-gap, 0)
}

// masonry lays items of the aspects given out in columns about width wide,
// filling width, each item going to the shortest column.
func masonry(aspects []float32, width, colWidth, gap float32) ([]ui.Rect, float32) {
	cols := max(1, int(math.Floor(float64((width+gap)/(colWidth+gap)))))
	w := (width - gap*float32(cols-1)) / float32(cols)
	heights := make([]float32, cols)
	rects := make([]ui.Rect, len(aspects))
	for i, a := range aspects {
		col := 0
		for j, h := range heights {
			if h < heights[col]-0.5 {
				col = j
			}
		}
		h := w / clamp32(a, 0.33, 3)
		rects[i] = ui.Rect{X: float32(col) * (w + gap), Y: heights[col], W: w, H: h}
		heights[col] += h + gap
	}
	var bottom float32
	for _, h := range heights {
		bottom = max(bottom, h-gap)
	}
	return rects, bottom
}

// neighbor returns the item key moves to from item at among rects: the
// one before or after it, the first or the last, or the nearest above or
// below that it overlaps sideways, -1 for none.
func neighbor(rects []ui.Rect, at int, key ui.Key) int {
	n := len(rects)
	if at < 0 || at >= n {
		return 0
	}
	switch key {
	case ui.KeyLeft:
		return max(at-1, 0)
	case ui.KeyRight:
		return min(at+1, n-1)
	case ui.KeyHome:
		return 0
	case ui.KeyEnd:
		return n - 1
	}
	cur := rects[at]
	mid := cur.X + cur.W/2
	best := -1
	var bestOverlap bool
	var bestV, bestH float32
	for j, r := range rects {
		var v float32
		switch {
		case key == ui.KeyUp && r.Y+r.H <= cur.Y+1:
			v = cur.Y - (r.Y + r.H)
		case key == ui.KeyDown && r.Y >= cur.Y+cur.H-1:
			v = r.Y - (cur.Y + cur.H)
		default:
			continue
		}
		overlap := r.X < cur.X+cur.W && cur.X < r.X+r.W
		h := float32(math.Abs(float64(r.X + r.W/2 - mid)))
		better := best < 0 || overlap && !bestOverlap
		if !better && overlap == bestOverlap {
			better = v < bestV-1 || v <= bestV+1 && h < bestH
		}
		if better {
			best, bestOverlap, bestV, bestH = j, overlap, v, h
		}
	}
	if best < 0 {
		return at
	}
	return best
}

// tableSorts are the sorts of the search the list's columns stand for.
var tableSorts = map[string]string{
	"post": "id", "tags": "tag-count", "type": "type", "dimensions": "area", "size": "file-size",
	"safety": "safety", "score": "score", "favorites": "fav-count", "posted": "date",
}

// sortOrderOf returns the list's column the query sorts by.
func sortOrderOf(q string) ui.SortOrder {
	v := oxibooru.TokenValue(q, "sort")
	if v == "" {
		return ui.SortOrder{Column: "post", Descending: true}
	}
	token, dir, _ := strings.Cut(v, ",")
	for col, s := range tableSorts {
		if s == token {
			return ui.SortOrder{Column: col, Descending: dir != "asc"}
		}
	}
	return ui.SortOrder{}
}

// flowLayout is where a justified or masonry layout puts the posts.
type flowLayout struct {
	rects  []ui.Rect
	at     map[int64]int
	height float32
}

// flowView shows the feed's posts laid out as layout says, justified or
// masonry, making only those near the view.
func (a *App) flowView(f *feed, layout string) {
	gap, pad := float32(8), float32(4)
	items := ui.NewMemoFunc(f.withPlaceholders, nil)
	sc := ui.ScrollView().Focusable().Label("Posts").Style(fill)
	size := sc.Size()
	f.flow = ui.NewMemoFunc(func() flowLayout {
		posts := items.Get()
		width := size.Get().Width - 2*pad
		thumb := float32(a.conf().ThumbnailSize)
		if width <= 0 {
			return flowLayout{}
		}
		aspects := make([]float32, len(posts))
		at := make(map[int64]int, len(posts))
		for i := range posts {
			aspects[i] = 1
			if posts[i].ID > 0 {
				aspects[i] = aspect(&posts[i])
			}
			at[posts[i].ID] = i
		}
		var l flowLayout
		if layout == layoutMasonry {
			l.rects, l.height = masonry(aspects, width, thumb, gap)
		} else {
			l.rects, l.height = justify(aspects, width, thumb, gap)
		}
		l.at = at
		return l
	}, nil)
	shown := ui.NewMemoFunc(func() []oxibooru.Post {
		l, posts := f.flow.Get(), items.Get()
		margin := float32(a.conf().ThumbnailSize)
		top, bottom := f.scroll.Y()-margin, f.scroll.Y()+size.Get().Height+margin
		var out []oxibooru.Post
		for i, r := range l.rects {
			if i < len(posts) && r.Y+r.H >= top && r.Y <= bottom {
				out = append(out, posts[i])
			}
		}
		return out
	}, nil)
	rect := func(id int64) ui.Rect {
		l := f.flow.Get()
		if i, ok := l.at[id]; ok && i < len(l.rects) {
			return l.rects[i]
		}
		return ui.Rect{}
	}
	f.reveal = func(i int) {
		rects := f.flow.Peek().rects
		if i < 0 || i >= len(rects) {
			return
		}
		r, view := rects[i], size.Peek().Height
		if y := f.scroll.Y(); r.Y < y {
			f.scroll.ScrollTo(0, r.Y)
		} else if bottom := r.Y + r.H + 2*pad; bottom > y+view {
			f.scroll.ScrollTo(0, bottom-view)
		}
	}
	sc.TrackScroll(f.scroll).OnKey(func(ev ui.KeyEvent) bool { return a.flowKey(f, ev) }).Children(func() {
		ui.Box().Style(noShrink, s.Width(s.Fill), s.Height(func() float32 { return f.flow.Get().height + 2*pad })).Children(func() {
			ui.For(shown, postKey, func(p oxibooru.Post) {
				cell := ui.Column().Style(
					s.Position(s.Absolute), s.Align(s.Stretch),
					s.Top(func() float32 { return rect(p.ID).Y + pad }),
					s.Left(func() float32 { return rect(p.ID).X + pad }),
					s.Width(func() float32 { return rect(p.ID).W }),
					s.Height(func() float32 { return rect(p.ID).H }),
				)
				if p.ID > 0 {
					cell.OnPointer(func(ev ui.PointerEvent) {
						if ev.Kind != ui.PointerPress || ev.Button != 0 {
							return
						}
						f.click(p.ID, ev.Mods)
						if ev.Clicks == 2 {
							a.openPost(f, p.ID)
						}
					})
				}
				cell.Children(func() {
					// Sizes in steps, so that reflowing rows keep the pictures
					// loaded.
					r := ui.Untrack(func() ui.Rect { return rect(p.ID) })
					a.thumbnail(f, p, float32(math.Ceil(float64(max(r.W, r.H, 64))/64)*64))
				})
			})
		})
	})
	a.postKeys(f, sc)
}

// click chooses post id as a click does in a grid: Cmd adds it or takes it
// out, Shift chooses the posts from the one clicked before.
func (f *feed) click(id int64, mods ui.Modifiers) {
	switch {
	case mods&ui.Shift != 0 && f.index(f.anchor) >= 0:
		f.chooseRange(f.index(id))
	case mods&ui.Cmd != 0:
		f.chosen.Toggle(id)
		f.anchor = id
	default:
		f.chosen.Replace(id)
		f.anchor = id
	}
	f.cursor.Set(id)
	if f.view.Valid() {
		f.view.Focus()
	}
}

// chooseRange chooses the posts from the anchor to post i.
func (f *feed) chooseRange(i int) {
	posts := f.posts.Peek()
	from := f.index(f.anchor)
	var ids []int64
	for j := min(from, i); j <= max(from, i); j++ {
		ids = append(ids, posts[j].ID)
	}
	f.chosen.Replace(ids...)
}

// flowKey moves the cursor of a justified or masonry layout with the
// arrows, Home and End, Shift choosing the posts from the anchor, and opens
// the post with Enter.
func (a *App) flowKey(f *feed, ev ui.KeyEvent) bool {
	posts := f.posts.Peek()
	n := len(posts)
	if n == 0 {
		return false
	}
	at := f.index(f.cursor.Peek())
	switch {
	case ev.Key == ui.KeyA && ev.Mods == ui.Cmd:
		ids := make([]int64, n)
		for i, p := range posts {
			ids[i] = p.ID
		}
		f.chosen.Replace(ids...)
		return true
	case ev.Key == ui.KeyEnter && ev.Mods == 0:
		if at >= 0 {
			a.openPost(f, posts[at].ID)
			return true
		}
		return false
	case ev.Mods&^ui.Shift != 0:
		return false
	}
	switch ev.Key {
	case ui.KeyLeft, ui.KeyRight, ui.KeyUp, ui.KeyDown, ui.KeyHome, ui.KeyEnd:
	default:
		return false
	}
	rects := f.flow.Peek().rects
	if len(rects) < n {
		return false
	}
	to := neighbor(rects[:n], at, ev.Key)
	if to < 0 {
		return true
	}
	if ev.Mods == ui.Shift && f.index(f.anchor) >= 0 {
		f.chooseRange(to)
	} else {
		f.chosen.Replace(posts[to].ID)
		f.anchor = posts[to].ID
	}
	f.cursor.Set(posts[to].ID)
	f.reveal(to)
	return true
}

// tableView shows the feed's posts in a table of their details.
func (a *App) tableView(f *feed) {
	sess := a.session()
	cols := []ui.TableColumn{
		{ID: "thumb", Width: 52, Fixed: true},
		{Title: "Post", ID: "post", Width: 72, Sortable: true},
		{Title: "Tags", ID: "tags", MinWidth: 120, Sortable: true},
		{Title: "Type", ID: "type", Width: 60, Sortable: true},
		{Title: "Dimensions", ID: "dimensions", Width: 96, Sortable: true},
		{Title: "Size", ID: "size", Width: 80, Align: s.End, Sortable: true},
	}
	if sess.safetyEnabled() {
		cols = append(cols, ui.TableColumn{Title: "Safety", ID: "safety", Width: 72, Sortable: true})
	}
	cols = append(cols,
		ui.TableColumn{Title: "Favorites", ID: "favorites", Width: 80, Align: s.End, Sortable: true},
		ui.TableColumn{Title: "Posted", ID: "posted", Width: 100, Sortable: true},
	)
	sort := ui.NewSignal(sortOrderOf(f.query))
	ui.Watch(sort.Get, func(order, _ ui.SortOrder) {
		if order == sortOrderOf(f.query) || order.Column == "" {
			return
		}
		token := tableSorts[order.Column]
		if !order.Descending {
			token += ",asc"
		}
		if token == "id" {
			token = ""
		}
		a.router.Replace(postsURL(oxibooru.SetToken(f.query, "sort", token)))
	})
	posts := func() []oxibooru.Post { return f.posts.Get() }
	tbl := ui.Table(posts, postKey, cols, func(p oxibooru.Post, col int) {
		// Chosen rows show in the accent color, which the muted text
		// would be lost on.
		tint := func(e ui.Element, color s.Color) {
			e.Style(s.When(func() bool { return !f.chosen.Has(p.ID) }, s.TextColor(color)))
		}
		switch cols[col].ID {
		case "thumb":
			cell := ui.Box().Style(s.Size(36), s.Radius(4), s.Overflow(s.Clip))
			a.dragOut(cell, func() []*oxibooru.Post { return a.actionPosts(f, &p) })
			cell.Children(func() {
				img := netimage.Image(sess.client.DataURL(p.ThumbnailURL), netimage.Options{MaxSide: 96, Fit: ui.Cover}).Style(fill)
				if p.Safety == oxibooru.Unsafe {
					img.Style(s.When(func() bool { return a.conf().BlurUnsafe }, s.Blur(6)))
				}
			})
		case "post":
			ui.Text("#" + strconv.FormatInt(p.ID, 10)).Style(tnum)
		case "tags":
			ui.Row().Style(s.Gap(6), s.Overflow(s.Clip)).Children(func() {
				for _, tag := range p.Tags {
					tint(ui.Text(a.tagLabel(tag.Name())).Style(oneLine, noShrink), sess.tagColor(tag.Category))
				}
			})
		case "type":
			tint(ui.Text(strings.ToUpper(strings.TrimPrefix(extOf(&p), "."))), s.Palette.TextMuted)
		case "dimensions":
			if p.CanvasWidth > 0 {
				tint(ui.Text(strconv.Itoa(p.CanvasWidth)+" × "+strconv.Itoa(p.CanvasHeight)).Style(tnum), s.Palette.TextMuted)
			}
		case "size":
			if p.FileSize > 0 {
				tint(ui.Text(formatBytes(p.FileSize)).Style(oneLine, tnum), s.Palette.TextMuted)
			}
		case "safety":
			tint(ui.Text(safetyLabel(p.Safety)), safetyColor(p.Safety))
		case "favorites":
			ui.Text(formatCount(p.FavoriteCount)).Style(tnum)
		case "posted":
			tint(ui.Text(formatTime(p.CreationTime)).Style(oneLine), s.Palette.TextMuted)
		}
	}).Sort(sort).Select(f.cursor).SelectMany(f.chosen).RowHeight(44).RowLabel(postLabel).
		OnActivate(func(p oxibooru.Post) { a.openPost(f, p.ID) }).
		CellMenu(func(m *ui.Menu, p oxibooru.Post, _ int) { a.postsMenu(m, f, a.actionPosts(f, &p)) }).
		Label("Posts").Style(fill)
	f.reveal = func(i int) {
		y, view := float32(i)*44, tbl.Size().Peek().Height-44
		if y < f.scroll.Y() {
			f.scroll.ScrollTo(0, y)
		} else if y+44 > f.scroll.Y()+view {
			f.scroll.ScrollTo(0, y+44-view)
		}
	}
	a.postKeys(f, tbl.TrackScroll(f.scroll))
}
