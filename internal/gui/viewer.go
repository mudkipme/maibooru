package gui

import (
	"bytes"
	"context"
	"fmt"
	"math"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/netimage"
	"github.com/egoist/mygo/ui/video"
	"github.com/mudkipme/maibooru/internal/oxibooru"
	"github.com/mudkipme/maibooru/internal/settings"
)

// viewer shows a post at its size, with its details and comments beside
// it.
type viewer struct {
	id    *ui.Signal[int64]
	query string
	ed    *inspector

	media     *ui.Signal[*media]
	zoom      *ui.Signal[float32] // 0 fits the window
	fit       *ui.Signal[int]
	scroll    *ui.ScrollState
	stage     ui.Element
	panelTab  *ui.Signal[int]
	showPanel *ui.Signal[bool]
	around    *ui.Signal[*oxibooru.Around]
	aroundOf  int64

	notes       *noteEditor
	commentTab  *ui.Signal[int]
	editTab     *ui.Signal[int]
	comment     *ui.Signal[string]
	editing     *ui.Signal[int64]
	editText    *ui.Signal[string]
	commentBusy *ui.Signal[bool]
}

func newViewer() *viewer {
	return &viewer{
		id:          ui.NewSignal[int64](0),
		ed:          newInspector(),
		media:       ui.NewSignalFunc[*media](nil, nil),
		zoom:        ui.NewSignal[float32](0),
		fit:         ui.NewSignal(fitNone),
		scroll:      ui.NewScrollState(),
		panelTab:    ui.NewSignal(0),
		showPanel:   ui.NewSignal(false),
		around:      ui.NewSignal[*oxibooru.Around](nil),
		notes:       newNoteEditor(),
		commentTab:  ui.NewSignal(0),
		editTab:     ui.NewSignal(0),
		comment:     ui.NewSignal(""),
		editing:     ui.NewSignal[int64](0),
		editText:    ui.NewSignal(""),
		commentBusy: ui.NewSignal(false),
	}
}

// media is a post's content, loaded to show.
type media struct {
	postID int64
	// state is what shows: "" while it loads, "image", "player", "web",
	// or "thumb" for content no decoder here reads, which its thumbnail
	// stands for.
	state    *ui.Signal[string]
	image    ui.ImageSource
	player   *ui.VideoPlayer
	progress *ui.Signal[float64]
	err      error
	closed   bool
	// web is the page showing what native UI can't; blank empties it.
	web       MediaPage
	blank     func()
	suspended bool
}

func (m *media) close() {
	if m == nil || m.closed {
		return
	}
	m.closed = true
	if m.player != nil {
		m.player.Close()
	}
	if m.web != nil && m.blank != nil {
		m.blank()
	}
}

// suspend pauses the video and empties the media page while the app is
// locked.
func (v *viewer) suspend() {
	m := v.media.Peek()
	if m == nil || m.closed {
		return
	}
	if m.player != nil {
		m.player.Pause()
	}
	if m.web != nil && m.blank != nil {
		m.blank()
		m.suspended = true
	}
}

// resume loads the media page again once the app is unlocked.
func (v *viewer) resume(a *App) {
	m := v.media.Peek()
	if m == nil || m.closed || !m.suspended {
		return
	}
	m.suspended = false
	if p := v.post(); p != nil && a.session() != nil {
		a.webMedia(m, p)
	}
}

func (v *viewer) changed(p *oxibooru.Post) { v.ed.changed(p) }

func (v *viewer) reload(a *App) { v.ed.reload(a) }

// post returns the post shown.
func (v *viewer) post() *oxibooru.Post { return v.ed.post.Peek() }

// notesSaved takes the notes of a post saved.
func (v *viewer) notesSaved(np *oxibooru.Post) {
	if cur := v.post(); cur != nil && cur.ID == np.ID {
		p := *cur
		p.Notes, p.NoteCount, p.Version = np.Notes, np.NoteCount, np.Version
		v.ed.post.Set(&p)
	}
}

// reloadMedia loads the post shown, and its content, again.
func (v *viewer) reloadMedia(a *App) {
	id := v.id.Peek()
	v.id.Set(0)
	v.show(a, id, v.query)
}

// show goes to a post, loading it and its content.
func (v *viewer) show(a *App, id int64, q string) {
	if v.id.Peek() == id && v.query == q {
		return
	}
	v.leave(a)
	v.id.Set(id)
	v.query = q
	v.zoom.Set(0)
	v.fit.Set(fitNone)
	v.comment.Set("")
	v.editing.Set(0)
	v.notes.open.Set(false)
	ed := v.ed
	ed.id.Set(id)
	ed.post.Set(nil)
	ed.err.Set(nil)
	ed.suggested.Set(nil)
	ed.gen++
	ed.loading.Set(true)
	gen := ed.gen
	async(a, func(ctx context.Context, c *oxibooru.Client) (*oxibooru.Post, error) {
		return c.Post(ctx, id)
	}, func(p *oxibooru.Post, err error) {
		if gen != ed.gen || v.id.Peek() != id {
			return
		}
		ed.loading.Set(false)
		if err != nil {
			ed.err.Set(err)
			return
		}
		ed.shown(p)
		v.load(a, p)
	})
	// Keep the library on the post, for going back to it.
	if f := a.feedOf(q); f != nil {
		if i := f.index(id); i >= 0 {
			f.choose(id)
			if f.reveal != nil {
				f.reveal(i)
			}
		}
	}
}

// leave saves the post shown, if changed, and stops its content.
func (v *viewer) leave(a *App) {
	v.ed.leave(a)
	v.media.Peek().close()
	v.media.Set(nil)
}

// load loads a post's content to show.
func (v *viewer) load(a *App, p *oxibooru.Post) {
	m := &media{postID: p.ID, state: ui.NewSignal(""), progress: ui.NewSignal(0.0)}
	v.media.Set(m)
	sess := a.session()
	post := *p
	cfg := a.cfg.Peek()
	switch {
	case p.Type == oxibooru.TypeVideo:
		player, err := video.OpenURL(sess.client.DataURL(p.ContentURL))
		if err != nil {
			m.err = err
			m.state.Set("thumb")
			return
		}
		player.SetLoop(p.HasFlag(oxibooru.FlagLoop) || !p.HasFlag(oxibooru.FlagSound)).SetMuted(cfg.MuteVideos)
		if !cfg.AutoplayVideos {
			player.Pause()
		}
		m.player = player
		m.state.Set("player")
		return
	case p.Type == oxibooru.TypeFlash || p.Type == oxibooru.TypeDocument,
		p.MimeType == "image/avif" || p.MimeType == "image/jxl":
		if a.webMedia(m, p) {
			m.state.Set("web")
		} else {
			m.state.Set("thumb")
		}
		return
	}
	go func() {
		path, err := a.opts.Cache.Fetch(sess.ctx, sess.client, &post, func(f float64) {
			a.post(func() { m.progress.Set(f) })
		})
		var data []byte
		if err == nil {
			data, err = os.ReadFile(path)
		}
		var img ui.ImageSource
		var player *ui.VideoPlayer
		if err == nil {
			player, img, err = decodeContent(&post, data)
		}
		a.post(func() {
			if m.closed {
				if player != nil {
					player.Close()
				}
				return
			}
			switch {
			case err != nil && a.webMedia(m, &post):
				m.state.Set("web")
			case err != nil:
				m.err = err
				m.state.Set("thumb")
			case player != nil:
				m.player = player
				player.SetLoop(true).SetMuted(true)
				m.state.Set("player")
			default:
				m.image = img
				m.state.Set("image")
			}
		})
	}()
}

// decodeContent decodes a picture, or an animation into a player.
func decodeContent(p *oxibooru.Post, data []byte) (*ui.VideoPlayer, ui.ImageSource, error) {
	if p.Type == oxibooru.TypeAnimation {
		var d ui.VideoDecoder
		var err error
		switch {
		case bytes.HasPrefix(data, []byte("GIF8")):
			d, err = ui.NewGIFDecoder(data)
		case bytes.HasPrefix(data, []byte("\x89PNG")):
			d, err = ui.NewAPNGDecoder(data)
		}
		if err == nil && d != nil {
			player, err := ui.NewVideoPlayer(d)
			if err == nil {
				return player, nil, nil
			}
		}
	}
	// Huge pictures show at most 8192 pixels on their longer side, a quarter
	// of a gigabyte of pixels, rather than all of theirs.
	if bm, err := ui.DecodeBitmapScaled(data, 8192); err == nil {
		return nil, bm, nil
	}
	img, err := ui.DecodeImage(data)
	if err != nil {
		return nil, nil, fmt.Errorf("can't show %s here", cmpOr(p.MimeType, "this file"))
	}
	return nil, img, nil
}

// neighbors returns the posts before and after the one shown, in the
// order of the query it was opened from, following them in a binding.
func (v *viewer) neighbors(a *App) (prev, next int64) {
	id := v.id.Get()
	if f := a.feedOf(v.query); f != nil {
		posts := f.posts.Get()
		if i := slices.IndexFunc(posts, func(p oxibooru.Post) bool { return p.ID == id }); i >= 0 {
			if i > 0 {
				prev = posts[i-1].ID
			}
			if i+1 < len(posts) {
				next = posts[i+1].ID
			}
			return prev, next
		}
	}
	if r := v.around.Get(); r != nil {
		if r.Prev != nil {
			prev = r.Prev.ID
		}
		if r.Next != nil {
			next = r.Next.ID
		}
	}
	return prev, next
}

// findNeighbors loads what neighbors needs: the next page of the feed at
// its end, or the posts around the one shown, opened from no feed.
func (v *viewer) findNeighbors(a *App, id int64) {
	if f := a.feedOf(v.query); f != nil {
		if i := f.index(id); i >= 0 {
			if i+1 >= len(f.posts.Peek()) {
				f.loadMore(a)
			}
			return
		}
	}
	if v.aroundOf == id {
		return
	}
	v.aroundOf = id
	v.around.Set(nil)
	q := v.query
	async(a, func(ctx context.Context, c *oxibooru.Client) (*oxibooru.Around, error) {
		return c.PostAround(ctx, id, q, "id")
	}, func(r *oxibooru.Around, err error) {
		if err == nil && v.id.Peek() == id {
			v.around.Set(r)
		}
	})
}

func (a *App) goPost(id int64, q string) {
	target := "/post/" + strconv.FormatInt(id, 10)
	if q != "" {
		target += "?q=" + urlQueryEscape(q)
	}
	a.router.Replace(target)
}

func (a *App) leaveViewer() {
	if a.router.CanGoBack() {
		a.router.Back()
	} else {
		a.router.Push(postsURL(a.viewer.query))
	}
}

func (a *App) viewerView() {
	v := a.viewer
	type shown struct {
		id int64
		q  string
	}
	ui.Watch(func() shown {
		id, _ := strconv.ParseInt(strings.TrimPrefix(a.router.Path(), "/post/"), 10, 64)
		return shown{id, a.router.Query("q")}
	}, func(sh, _ shown) {
		if sh.id != 0 {
			v.show(a, sh.id, sh.q)
			v.findNeighbors(a, sh.id)
		}
	})
	ui.OnCleanup(func() {
		v.leave(a)
		v.id.Set(0)
	})
	neighbors := ui.NewMemo(func() [2]int64 {
		prev, next := v.neighbors(a)
		return [2]int64{prev, next}
	})
	ui.Watch(neighbors.Get, func(n, _ [2]int64) {
		if n[1] == 0 {
			v.findNeighbors(a, v.id.Peek())
		}
	})
	a.viewerShortcuts(neighbors)
	stageBG := s.RGB(18, 18, 20)
	ui.Row().Focusable().AutoFocus().Label("Post").Style(fill, s.Align(s.Stretch)).Children(func() {
		ui.Themed(func() *ui.Theme { return ui.DarkTheme().WithAccent(a.ctx.Theme().Accent) }).
			Style(grow, s.MinWidth(0), s.Background(stageBG)).Children(func() {
			ui.Column().Style(fill).Children(func() {
				a.viewerBar()
				v.stage = ui.Box().Style(grow, s.MinHeight(0), s.Width(s.Fill)).Children(func() {
					a.stage()
					a.navArrow(func() int64 { return neighbors.Get()[0] }, true)
					a.navArrow(func() int64 { return neighbors.Get()[1] }, false)
				})
				ui.DynamicOn(func() *ui.VideoPlayer {
					m := v.media.Get()
					if m == nil || m.state.Get() != "player" {
						return nil
					}
					if p := v.ed.post.Get(); p == nil || p.Type != oxibooru.TypeVideo {
						return nil
					}
					return m.player
				}, func(player *ui.VideoPlayer) {
					if player != nil {
						videoControls(player)
					}
				})
			})
		})
		ui.Show(v.showPanel, func() {
			ui.Column().Style(s.Width(360), noShrink, s.BorderWidth(s.Pad(0, 0, 0, 1)), s.BorderColor(s.Palette.Border)).Children(func() {
				a.viewerPanel()
			})
		})
	})
}

// viewerShortcuts are the keys of the viewer.
func (a *App) viewerShortcuts(neighbors *ui.Memo[[2]int64]) {
	v := a.viewer
	key := func(mods ui.Modifiers, k ui.Key, fn func()) {
		ui.Shortcut(mods, k, func() {
			if a.keys() {
				fn()
			}
		})
	}
	prev := func() {
		if id := neighbors.Peek()[0]; id != 0 {
			a.goPost(id, v.query)
		}
	}
	next := func() {
		if id := neighbors.Peek()[1]; id != 0 {
			a.goPost(id, v.query)
		}
	}
	key(0, ui.KeyLeft, prev)
	key(0, ui.KeyA, prev)
	key(0, ui.KeyRight, next)
	key(0, ui.KeyD, next)
	key(0, ui.KeyF, v.cycleFit)
	key(0, ui.KeyE, func() {
		v.showPanel.Set(true)
		v.panelTab.Set(0)
	})
	key(0, ui.KeyT, func() {
		v.showPanel.Set(true)
		v.panelTab.Set(0)
		a.ctx.Post(func() {
			if in := v.ed.tagInput; in != nil {
				in.Focus()
			}
		})
	})
	key(0, ui.KeyEscape, a.leaveViewer)
	key(0, ui.KeyN, func() { a.setting(func(st *settings.Settings) { st.ShowNotes = !st.ShowNotes }) })
	key(0, ui.KeyI, func() { v.showPanel.Set(!v.showPanel.Peek()) })
	key(0, ui.KeyEqual, func() { v.zoomBy(1.25) })
	key(ui.Shift, ui.KeyEqual, func() { v.zoomBy(1.25) })
	key(0, ui.KeyMinus, func() { v.zoomBy(0.8) })
	key(0, ui.Key0, func() {
		v.fit.Set(fitNone)
		v.zoom.Set(0)
	})
	key(0, ui.KeyL, func() {
		if p := v.post(); p != nil {
			a.toggleFavorites([]*oxibooru.Post{p})
		}
	})
	key(0, ui.KeySpace, func() {
		if m := v.media.Peek(); m != nil && m.player != nil {
			togglePlay(m.player)
		}
	})
	key(0, ui.KeyDelete, func() {
		if p := v.post(); p != nil {
			a.deletePosts([]*oxibooru.Post{p})
		}
	})
	ui.Shortcut(ui.Cmd, ui.KeyS, func() { v.ed.save(a) })
}

func (v *viewer) zoomBy(f float32) {
	z := v.zoom.Peek()
	if z == 0 {
		z = 1
	}
	v.fit.Set(fitNone)
	v.zoom.Set(min(8, max(0.1, z*f)))
}

// Fit modes beyond fitting the window (zoom 0): the zoom follows the stage.
const (
	fitNone = iota
	fitWidth
	fitHeight
)

// cycleFit goes through fitting the window, its width, its height and the
// actual size, as the web client's F does.
func (v *viewer) cycleFit() {
	switch fit := v.fit.Peek(); {
	case v.zoom.Peek() == 0:
		v.fit.Set(fitWidth)
		v.zoom.Set(1)
	case fit == fitWidth:
		v.fit.Set(fitHeight)
	case fit == fitHeight:
		v.fit.Set(fitNone)
		v.zoom.Set(1)
	default:
		v.fit.Set(fitNone)
		v.zoom.Set(0)
	}
}

func togglePlay(p *ui.VideoPlayer) {
	if p.Playing() {
		p.Pause()
	} else {
		p.Play()
	}
}

func (a *App) viewerBar() {
	v := a.viewer
	sess := a.session()
	bar := ui.Current().TitleBar()
	post := func() *oxibooru.Post { return v.ed.post.Get() }
	hasImage := func() bool {
		m := v.media.Get()
		return m != nil && m.state.Get() == "image"
	}
	ui.Row().DragWindow().Style(s.Gap(6), s.Align(s.Center), noShrink, s.Dynamic(func() s.Attr {
		b := bar.Get()
		return s.Of(s.Height(max(44, b.Height)), s.Padding(0, b.Right+10, 0, b.Left+10))
	})).Children(func() {
		iconButton(iconChevronL, "Back to the library").Tooltip("Back (Esc)").OnClick(a.leaveViewer)
		ui.Text(func() string { return "Post " + strconv.FormatInt(v.id.Get(), 10) }).Style(bold, oneLine)
		ui.Text(func() string {
			if f := a.feedOf(v.query); f != nil {
				id := v.id.Get()
				if i := slices.IndexFunc(f.posts.Get(), func(p oxibooru.Post) bool { return p.ID == id }); i >= 0 {
					return fmt.Sprintf("%s of %s", formatCount(i+1), formatCount(f.total.Get()))
				}
			}
			return ""
		}).Style(small, muted, tnum)
		ui.Text(func() string {
			if p := post(); p != nil {
				return fmt.Sprintf("%d × %d", p.CanvasWidth, p.CanvasHeight)
			}
			return ""
		}).Style(small, muted)
		ui.Spacer()
		ui.Show(hasImage, func() {
			iconButton(iconZoomOut, "Zoom out").Tooltip("Zoom out (−)").OnClick(func() { v.zoomBy(0.8) })
			zoomLabel := func() string {
				if z := v.zoom.Get(); z > 0 {
					return fmt.Sprintf("%d%%", int(z*100+0.5))
				}
				return "Fit"
			}
			menuButton(func() *ui.SVG { return nil }, zoomLabel, "Zoom", func(m *ui.Menu) {
				zoom, fit := v.zoom.Peek(), v.fit.Peek()
				set := func(f int, z float32) func() {
					return func() {
						v.fit.Set(f)
						v.zoom.Set(z)
					}
				}
				m.Item("Fit to Window").Shortcut(0, ui.Key0).Radio(zoom == 0).OnClick(set(fitNone, 0))
				m.Item("Fit Width").Radio(fit == fitWidth).OnClick(set(fitWidth, 1))
				m.Item("Fit Height").Radio(fit == fitHeight).OnClick(set(fitHeight, 1))
				m.Item("Actual Size").Radio(zoom == 1 && fit == fitNone).OnClick(set(fitNone, 1))
				m.Separator()
				cfg := a.cfg.Peek()
				m.Item("Enlarge Small Pictures to Fit").Checked(cfg.UpscaleSmall).OnClick(func() {
					a.setting(func(st *settings.Settings) { st.UpscaleSmall = !st.UpscaleSmall })
				})
				m.Item("Checkerboard Behind Transparency").Checked(cfg.TransparencyGrid).OnClick(func() {
					a.setting(func(st *settings.Settings) { st.TransparencyGrid = !st.TransparencyGrid })
				})
			})
			iconButton(iconZoomIn, "Zoom in").Tooltip("Zoom in (+)").OnClick(func() { v.zoomBy(1.25) })
		})
		if sess.can("post_edit_note") {
			ui.Show(func() bool { return hasImage() && post() != nil }, func() {
				on(iconButton(iconEdit, "Edit notes"), func() bool { return v.notes.editing(v.id.Get()) }).OnClick(func() {
					if v.notes.open.Peek() {
						v.notes.open.Set(false)
					} else if p := v.post(); p != nil {
						v.notes.begin(p)
						v.zoom.Set(0)
						v.showPanel.Set(true)
					}
				})
			})
		}
		ui.Show(func() bool { p := post(); return p != nil && len(p.Notes) > 0 }, func() {
			on(toolButton(iconNote, func() string {
				if p := post(); p != nil {
					return strconv.Itoa(len(p.Notes))
				}
				return ""
			}, "Notes").Tooltip("Show notes (N)"), func() bool { return a.conf().ShowNotes }).OnClick(func() {
				a.setting(func(st *settings.Settings) { st.ShowNotes = !st.ShowNotes })
			})
		})
		ui.Show(func() bool { return post() != nil }, func() {
			if sess.me() != nil {
				iconButton(func() *ui.SVG {
					if p := post(); p != nil && p.OwnFavorite {
						return iconHeartFilled
					}
					return iconHeart
				}, "Favorite").Tooltip("Favorite (L)").Style(s.When(func() bool {
					p := post()
					return p != nil && p.OwnFavorite
				}, s.TextColor(s.Palette.Danger))).OnClick(func() {
					if p := v.post(); p != nil {
						a.toggleFavorites([]*oxibooru.Post{p})
					}
				})
			}
			iconButton(iconExternal, "Open in default app").OnClick(func() {
				if p := v.post(); p != nil {
					a.openExternally(p)
				}
			})
			iconButton(iconMore, "More").PopoverMenuButton(func(m *ui.Menu) {
				if p := v.post(); p != nil {
					a.postsMenu(m, a.feedOf(v.query), []*oxibooru.Post{p})
				}
			}, ui.PopoverMenuButtonOptions{Placement: ui.Placement{Side: ui.SideBottom, Align: s.End}})
		})
		on(iconButton(iconPanelRight, "Details").Tooltip("Details and comments (I)"), v.showPanel).OnClick(func() {
			v.showPanel.Set(!v.showPanel.Peek())
		})
	})
}

// navArrow is a large button at a side of the stage, going to the post
// before or after.
func (a *App) navArrow(id func() int64, left bool) {
	label, ic := "Next post", iconChevronR
	side := s.Right(0)
	if left {
		label, ic, side = "Previous post", iconChevronL, s.Left(0)
	}
	hovered := ui.NewSignal(false)
	ui.Show(func() bool { return id() != 0 }, func() {
		ui.ButtonBase().Label(label).Tooltip(label).Style(s.Position(s.Absolute), s.Top(0), s.Bottom(0), side, s.Width(64), centered).
			OnHover(hovered.Set).OnClick(func() { a.goPost(ui.Untrack(id), a.viewer.query) }).Children(func() {
			ui.Box().Style(s.Size(40), s.Radius(20), centered, s.Background(s.RGBA(0, 0, 0, 0.45)),
				s.Opacity(func() float32 {
					if hovered.Get() {
						return 1
					}
					return 0
				})).Children(func() {
				ui.Icon(ic).Style(s.FontSize(22), s.TextColor(s.RGB(255, 255, 255)))
			})
		})
	})
}

// stage shows the post's content.
func (a *App) stage() {
	v := a.viewer
	sess := a.session()
	type key struct {
		post  int64
		m     *media
		state string
	}
	ui.DynamicOn(func() key {
		p := v.ed.post.Get()
		if p == nil {
			return key{}
		}
		m := v.media.Get()
		k := key{post: p.ID, m: m}
		if m != nil {
			k.state = m.state.Get()
		}
		return k
	}, func(k key) {
		if k.post == 0 {
			ui.Column().Style(fill, centered).Children(func() {
				ui.Show(func() bool { return v.ed.err.Get() != nil }, func() {
					ui.Text(v.ed.err.Peek().Error()).Style(s.TextColor(s.Palette.Danger))
				}, func() { ui.Spinner() })
			})
			return
		}
		p := v.post()
		m := k.m
		switch k.state {
		case "web":
			ui.WebView(m.web).Style(fill)
			return
		case "player":
			frame := ui.Box().Style(fill)
			frame.Children(func() {
				ui.Video(m.player).Fit(ui.Contain).Label("Post " + strconv.FormatInt(p.ID, 10)).Style(fill)
				if p.Type == oxibooru.TypeVideo {
					ui.ButtonBase().Label("Play or pause").Style(s.Position(s.Absolute), s.Top(0), s.Left(64), s.Right(64), s.Bottom(0)).
						OnClick(func() { togglePlay(m.player) })
					ui.Show(func() bool { return m.player.Buffering() || !m.player.Ready() }, func() {
						ui.Box().PassThrough(true).Style(overlay, centered).Children(func() { ui.Spinner() })
					})
					ui.Show(func() bool { return m.player.Err() != nil }, func() {
						a.contentNote(p, "This video doesn't play here: "+ui.Untrack(m.player.Err).Error())
					})
				}
				ui.DynamicOn(func() [2]int {
					if pw, ph := m.player.Size(); pw > 0 {
						return [2]int{pw, ph}
					}
					return [2]int{p.CanvasWidth, p.CanvasHeight}
				}, func(size [2]int) {
					a.notesOverlay(frame, float32(size[0]), float32(size[1]), true)
				})
			})
			return
		case "image":
			a.imageStage(p, m)
			return
		}
		// The thumbnail, while the content loads or where it doesn't show.
		netimage.Image(sess.client.DataURL(p.ThumbnailURL), netimage.Options{MaxSide: 1200, Fit: ui.Contain, NoFade: true}).Style(fill)
		if k.state == "thumb" {
			msg := "Shown as its thumbnail."
			switch {
			case p.Type == oxibooru.TypeFlash:
				msg = "Flash plays in other apps."
			case p.Type == oxibooru.TypeDocument:
				msg = "Documents open in other apps."
			case m.err != nil:
				msg = m.err.Error()
			}
			a.contentNote(p, msg)
		} else if m != nil {
			ui.Show(func() bool { f := m.progress.Get(); return f > 0 && f < 1 }, func() {
				ui.Row().PassThrough(true).Style(s.Position(s.Absolute), s.Left(0), s.Right(0), s.Bottom(24), s.Justify(s.Center)).Children(func() {
					ui.ProgressBar(m.progress.Get).Style(s.Width(200))
				})
			})
		}
	})
}

// contentNote says why the content doesn't show, with a button opening it
// elsewhere.
func (a *App) contentNote(p *oxibooru.Post, msg string) {
	ui.Row().Style(s.Position(s.Absolute), s.Left(0), s.Right(0), s.Bottom(24), s.Justify(s.Center)).Children(func() {
		ui.Row().Style(s.Gap(10), s.Padding(8, 8, 8, 14), s.Radius(10), s.Align(s.Center), s.Background(s.RGBA(0, 0, 0, 0.7))).Children(func() {
			ui.Text(msg).Style(s.FontSize(13), s.MaxWidth(420))
			ui.Button("Open in Default App").OnClick(func() { a.openExternally(p) })
		})
	})
}

// imageStage shows a picture to fit the stage, or zoomed in a view that
// scrolls.
func (a *App) imageStage(p *oxibooru.Post, m *media) {
	v := a.viewer
	w, h := ui.ImageSize(m.image)
	stage := v.stage.Size()
	// Fitting the width or the height, the zoom follows the stage.
	ui.Watch(func() float32 {
		sz := stage.Get()
		switch v.fit.Get() {
		case fitWidth:
			if w > 0 && sz.Width > 0 {
				return max(0.05, (sz.Width-14)/w)
			}
		case fitHeight:
			if h > 0 && sz.Height > 0 {
				return max(0.05, (sz.Height-14)/h)
			}
		}
		return 0
	}, func(z, _ float32) {
		if z > 0 {
			v.zoom.Set(z)
		}
	})
	label := "Post " + strconv.FormatInt(p.ID, 10)
	ui.DynamicOn(func() bool { return v.zoom.Get() == 0 }, func(fitted bool) {
		if fitted {
			grow := a.conf().UpscaleSmall
			fit := ui.ScaleDown
			if grow {
				fit = ui.Contain
			}
			frame := ui.Box().Style(fill)
			frame.OnScroll(func(ev ui.ScrollEvent) bool {
				if ev.Mods&ui.Cmd != 0 {
					v.fit.Set(fitNone)
					v.zoom.Set(1)
					return true
				}
				return false
			}).OnPinch(func(ui.Pinch) {
				v.fit.Set(fitNone)
				v.zoom.Set(1)
			}).Children(func() {
				if a.conf().TransparencyGrid {
					checkerboard(w, h, grow)
				}
				ui.Image(func() ui.ImageSource { return m.image }).Fit(fit).Label(label).Style(fill).OnPointer(func(ev ui.PointerEvent) {
					if ev.Kind == ui.PointerPress && ev.Clicks == 2 {
						v.fit.Set(fitNone)
						v.zoom.Set(1)
					}
				})
				ui.Show(func() bool { return v.notes.editing(p.ID) }, func() {
					a.notesEditingOverlay(w, h, grow)
				}, func() {
					a.notesOverlay(frame, w, h, grow)
				})
			})
			return
		}
		a.zoomedImage(p, m, w, h)
	})
}

// zoomedImage shows a picture at the viewer's zoom, in a view that scrolls,
// dragged around by the pointer.
func (a *App) zoomedImage(p *oxibooru.Post, m *media, w, h float32) {
	v := a.viewer
	zoom := v.zoom.Get
	sc := ui.Box().TrackScroll(v.scroll).Style(fill, s.Overflow(s.ScrollBoth))
	sc.OnScroll(func(ev ui.ScrollEvent) bool {
		if ev.Mods&ui.Cmd == 0 {
			return false
		}
		if ev.DY < 0 {
			v.zoomBy(1.1)
		} else if ev.DY > 0 {
			v.zoomBy(1 / 1.1)
		}
		return true
	}).OnPinch(func(pn ui.Pinch) {
		v.fit.Set(fitNone)
		v.zoom.Set(min(8, max(0.1, v.zoom.Peek()*pn.Scale)))
	})
	if b, ok := m.image.(*ui.Bitmap); ok {
		ui.Effect(func() {
			if zoom() >= 2 {
				b.Pixelated()
			}
		})
	}
	var last ui.Point
	sc.Children(func() {
		// The picture at its zoom, with its notes over it.
		frame := ui.Box().Style(noShrink, s.Margin(s.AutoMargin), s.Width(func() float32 { return w * zoom() }), s.Height(func() float32 { return h * zoom() }))
		frame.Children(func() {
			if a.conf().TransparencyGrid {
				checkerboard(w, h, true)
			}
			ui.Image(func() ui.ImageSource { return m.image }).Fit(ui.FillBox).Label("Post "+strconv.FormatInt(p.ID, 10)).Style(fill, s.Cursor(s.CursorGrab)).
				OnPointer(func(ev ui.PointerEvent) {
					switch ev.Kind {
					case ui.PointerPress:
						if ev.Clicks == 2 {
							v.fit.Set(fitNone)
							v.zoom.Set(0)
							return
						}
						last = ev.Window
					case ui.PointerMove:
						dx, dy := ev.Window.X-last.X, ev.Window.Y-last.Y
						last = ev.Window
						v.scroll.ScrollTo(v.scroll.X()-dx, v.scroll.Y()-dy)
					}
				})
			ui.Show(func() bool { return v.notes.editing(p.ID) }, func() {
				a.notesEditingOverlay(w, h, true)
			}, func() {
				a.notesOverlay(frame, w, h, true)
			})
		})
	})
}

// fitRect returns where a picture shows in r: fitted, enlarged when grow,
// else no larger than its size.
func fitRect(r ui.Rect, w, h float32, grow bool) ui.Rect {
	if grow {
		return containRectAny(r, w, h)
	}
	return containRect(r, w, h)
}

// checkerboard draws squares behind a picture, so that its transparent
// parts show.
func checkerboard(w, h float32, grow bool) {
	ui.Box().PassThrough(true).Style(overlay).Draw(func(p *ui.Painter, r ui.Rect) {
		ar := fitRect(r, w, h, grow)
		p.Fill(ar, s.RGB(204, 204, 204), 0)
		const sq = 12
		for y := float32(0); y < ar.H; y += sq {
			for x := float32(0); x < ar.W; x += sq {
				if int(x/sq+y/sq)%2 == 0 {
					p.Fill(ui.Rect{X: ar.X + x, Y: ar.Y + y, W: min(sq, ar.W-x), H: min(sq, ar.H-y)}, s.RGB(255, 255, 255), 0)
				}
			}
		}
	})
}

// containRect returns where a picture of an aspect ratio shows when fitted
// into r, no larger than its own size (w × h).
func containRect(r ui.Rect, w, h float32) ui.Rect {
	if w <= 0 || h <= 0 {
		return r
	}
	k := min(r.W/w, r.H/h, 1)
	dw, dh := w*k, h*k
	return ui.Rect{X: r.X + (r.W-dw)/2, Y: r.Y + (r.H-dh)/2, W: dw, H: dh}
}

// containRectAny fits a picture into r at any scale, as a video shows.
func containRectAny(r ui.Rect, w, h float32) ui.Rect {
	if w <= 0 || h <= 0 {
		return r
	}
	k := min(r.W/w, r.H/h)
	dw, dh := w*k, h*k
	return ui.Rect{X: r.X + (r.W-dw)/2, Y: r.Y + (r.H-dh)/2, W: dw, H: dh}
}

// notesOverlay draws the post's notes over its picture in frame, the text
// of the one under the pointer beside it.
func (a *App) notesOverlay(frame ui.Element, w, h float32, grow bool) {
	v := a.viewer
	notes := func() []oxibooru.Note {
		if p := v.ed.post.Get(); p != nil && a.conf().ShowNotes {
			return p.Notes
		}
		return nil
	}
	pointer := ui.NewSignal(ui.Point{X: -1, Y: -1})
	frame.OnPointerMove(func(x, y float32) { pointer.Set(ui.Point{X: x, Y: y}) }).
		OnHover(func(in bool) {
			if !in {
				pointer.Set(ui.Point{X: -1, Y: -1})
			}
		})
	size := frame.Size()
	area := func() ui.Rect {
		sz := size.Get()
		return fitRect(ui.Rect{W: sz.Width, H: sz.Height}, w, h, grow)
	}
	hovered := ui.NewMemo(func() int {
		pt, ar := pointer.Get(), area()
		if pt.X < 0 || ar.W <= 0 || ar.H <= 0 {
			return -1
		}
		found := -1
		for i, n := range notes() {
			if pointInNote(n, (pt.X-ar.X)/ar.W, (pt.Y-ar.Y)/ar.H) {
				found = i
			}
		}
		return found
	})
	canvas := ui.Box().PassThrough(true).Style(overlay)
	canvas.Draw(func(pt *ui.Painter, r ui.Rect) {
		ar := fitRect(r, w, h, grow)
		hov := hovered.Peek()
		for i, n := range ui.Untrack(notes) {
			path := polygonPath(n.Polygon, ar)
			if path == nil {
				continue
			}
			fill := s.RGBA(255, 236, 140, 0.18)
			if i == hov {
				fill = s.RGBA(255, 236, 140, 0.35)
			}
			pt.FillPath(path, fill)
			pt.StrokePath(path, 1.5, s.RGBA(255, 214, 10, 0.9))
		}
	})
	ui.Effect(func() {
		notes()
		hovered.Get()
		canvas.Repaint()
	})
	ui.DynamicOn(hovered.Get, func(i int) {
		ns := ui.Untrack(notes)
		if i < 0 || i >= len(ns) {
			return
		}
		ui.Column().PassThrough(true).Style(
			s.Position(s.Absolute),
			s.Left(func() float32 { return max(0, min(pointer.Get().X+14, size.Get().Width-300)) }),
			s.Top(func() float32 { return pointer.Get().Y + 14 }),
			s.MaxWidth(300), s.Padding(8, 10), s.Radius(8),
			s.Background(s.RGBA(255, 250, 220, 0.97)), s.TextColor(s.RGB(30, 30, 30)),
			s.Shadow(s.BoxShadow{Y: 4, Blur: 16, Color: s.RGBA(0, 0, 0, 0.3)}),
		).Children(func() {
			a.richText("note", ns[i].Text)
		})
	})
}

// markdownEditor writes Markdown in a text area, or shows what it makes,
// as the web client's Write and Preview tabs.
func (a *App) markdownEditor(key string, text *ui.Signal[string], tab *ui.Signal[int], placeholder string, focus bool) {
	ui.Column().Style(s.Gap(6)).Children(func() {
		ui.Segmented(tab, "Write", "Preview").Label("Write or preview")
		ui.DynamicOn(tab.Get, func(t int) {
			if t == 1 {
				ui.Column().Style(s.MinHeight(48), s.Padding(8), s.Radius(radius), s.BorderWidth(1), s.BorderColor(s.Palette.Border)).Children(func() {
					txt := text.Peek()
					if strings.TrimSpace(txt) == "" {
						ui.Text("Nothing to preview").Style(muted)
					} else {
						a.richText("preview:"+key, txt)
					}
				})
				return
			}
			ta := ui.TextArea(text).Placeholder(placeholder).Lines(2, 10)
			ta.Label("Comment")
			if focus {
				ta.AutoFocus()
			}
		})
	})
}

// videoControls plays, pauses, seeks and mutes a video.
func videoControls(p *ui.VideoPlayer) {
	ui.Row().Style(s.Height(44), s.Padding(0, 12), s.Gap(8), s.Align(s.Center), noShrink).Children(func() {
		iconButton(func() *ui.SVG {
			if p.Playing() {
				return iconPause
			}
			return iconPlay
		}, "Play or pause").Tooltip("Play or pause (Space)").OnClick(func() { togglePlay(p) })
		ui.Text(func() string { return formatDuration(p.Position()) }).Style(small, tnum)
		ui.DynamicOn(func() float64 { return max(p.Duration().Seconds(), 0.001) }, func(dur float64) {
			at := ui.NewSignal(ui.Untrack(p.Position).Seconds())
			ui.Watch(func() float64 { return p.Position().Seconds() }, func(pos, _ float64) { at.Set(pos) })
			ui.Watch(at.Get, func(sec, _ float64) {
				if math.Abs(sec-ui.Untrack(p.Position).Seconds()) > 0.25 {
					p.Seek(time.Duration(sec * float64(time.Second)))
				}
			})
			ui.Slider(at, 0, dur).Label("Position").Style(grow)
		})
		ui.Text(func() string { return formatDuration(p.Duration()) }).Style(small, tnum)
		loop := ui.NewSignal(p.Loop())
		on(iconButton(iconRepeat, "Loop"), loop).OnClick(func() {
			p.SetLoop(!p.Loop())
			loop.Set(p.Loop())
		})
		muted := ui.NewSignal(p.Muted())
		vol := ui.NewSignal(p.Volume())
		iconButton(func() *ui.SVG {
			if muted.Get() {
				return iconMute
			}
			return iconVolume
		}, "Mute").OnClick(func() {
			p.SetMuted(!p.Muted())
			muted.Set(p.Muted())
		})
		ui.Watch(vol.Get, func(x, prev float64) {
			if x != p.Volume() {
				p.SetVolume(x)
				p.SetMuted(false)
				muted.Set(false)
			}
		})
		ui.Slider(vol, 0, 1).Label("Volume").Style(s.Width(80))
	})
}

func formatDuration(d time.Duration) string {
	sec := int(d.Seconds())
	if sec >= 3600 {
		return fmt.Sprintf("%d:%02d:%02d", sec/3600, sec/60%60, sec%60)
	}
	return fmt.Sprintf("%d:%02d", sec/60, sec%60)
}

// viewerPanel shows the post's details, editable, and its comments.
func (a *App) viewerPanel() {
	v := a.viewer
	type mode struct {
		post    int64
		notes   bool
		tab     int
		comment int
	}
	ui.DynamicOn(func() mode {
		p := v.ed.post.Get()
		if p == nil {
			return mode{}
		}
		return mode{p.ID, v.notes.editing(p.ID), v.panelTab.Get(), len(p.Comments)}
	}, func(md mode) {
		if md.post == 0 {
			return
		}
		p := v.post()
		if md.notes {
			ui.Row().Style(s.Padding(12, 14, 4)).Children(func() { ui.Text("Notes").Style(s.FontSize(16), bold) })
			a.notesPanel(p)
			return
		}
		ui.Row().Style(s.Padding(8, 12)).Children(func() {
			ui.Tabs(v.panelTab, "Details", fmt.Sprintf("Comments (%d)", md.comment)).FillEqually()
		})
		if md.tab == 1 {
			a.commentsPanel()
			return
		}
		ui.ScrollView().Style(grow, s.Width(s.Fill)).Children(func() {
			ui.Column().Style(s.Padding(4, 14, 14), s.Gap(14)).Children(func() {
				ui.Dynamic(func() {
					cur := v.ed.post.Get()
					if cur != nil && cur.Description != "" && v.ed.draft.description.Get() == cur.Description {
						a.richText("desc"+strconv.FormatInt(cur.ID, 10), cur.Description)
					}
				})
				_ = p
				a.postEditor(v.ed, a.feedOf(v.query), false)
			})
		})
		a.draftBar(v.ed)
	})
}

// setComments changes the comments of the post shown.
func (v *viewer) setComments(id int64, fn func([]oxibooru.Comment) []oxibooru.Comment) {
	cur := v.post()
	if cur == nil || cur.ID != id {
		return
	}
	p := *cur
	p.Comments = fn(slices.Clone(p.Comments))
	p.CommentCount = len(p.Comments)
	v.ed.post.Set(&p)
}

// commentsPanel lists a post's comments, and writes new ones.
func (a *App) commentsPanel() {
	v := a.viewer
	sess := a.session()
	id := v.id.Peek()
	comments := func() []oxibooru.Comment {
		if p := v.ed.post.Get(); p != nil {
			return p.Comments
		}
		return nil
	}
	ui.ScrollView().Style(grow, s.Width(s.Fill)).Children(func() {
		ui.Column().Style(s.Padding(4, 14, 14), s.Gap(12)).Children(func() {
			ui.Show(func() bool { return len(comments()) == 0 }, func() { ui.Text("No comments yet").Style(muted) })
			ui.For(comments, func(cm oxibooru.Comment) int64 { return cm.ID }, func(cm oxibooru.Comment) {
				a.commentView(cm, func(updated *oxibooru.Comment) {
					v.setComments(id, func(cms []oxibooru.Comment) []oxibooru.Comment {
						if updated == nil {
							return slices.DeleteFunc(cms, func(x oxibooru.Comment) bool { return x.ID == cm.ID })
						}
						for i := range cms {
							if cms[i].ID == cm.ID {
								cms[i] = *updated
							}
						}
						return cms
					})
				})
			})
		})
	})
	if sess.me() != nil && sess.can("comment_create") {
		ui.Column().Style(s.Padding(10, 14), s.Gap(8), topBorder).Children(func() {
			a.markdownEditor("new", v.comment, v.commentTab, "Write a comment (Markdown)", false)
			ok := func() bool { return strings.TrimSpace(v.comment.Get()) != "" && !v.commentBusy.Get() }
			send := func() {
				if !ui.Untrack(ok) {
					return
				}
				text := v.comment.Peek()
				v.commentBusy.Set(true)
				async(a, func(ctx context.Context, cl *oxibooru.Client) (*oxibooru.Comment, error) {
					return cl.CreateComment(ctx, id, text)
				}, func(cm *oxibooru.Comment, err error) {
					v.commentBusy.Set(false)
					if err != nil {
						a.fail(err)
						return
					}
					v.comment.Set("")
					v.setComments(id, func(cms []oxibooru.Comment) []oxibooru.Comment { return append(cms, *cm) })
				})
			}
			ui.Row().Style(s.Justify(s.End)).Children(func() {
				ui.PrimaryButton("Comment").Disabled(func() bool { return !ok() }).KeyShortcuts(ui.Cmd, ui.KeyEnter).OnClick(send)
			})
		})
	}
}

// commentView shows a comment, with its score and, for its author, Edit and
// Delete. done takes its new state, nil once deleted.
func (a *App) commentView(cm oxibooru.Comment, done func(*oxibooru.Comment)) {
	sess := a.session()
	v := a.viewer
	author := "Anonymous"
	var avatarURL string
	if cm.User != nil {
		author, avatarURL = cm.User.Name, cm.User.AvatarURL
	}
	mine := cm.User != nil && sess.isMe(cm.User.Name)
	ui.Column().Style(s.Gap(6)).Children(func() {
		ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
			var pic ui.Reader[ui.ImageSource]
			if avatarURL != "" {
				pic = netimage.Load(sess.client.DataURL(avatarURL), netimage.Options{MaxSide: 64})
			}
			avatar(func() string { return author }, pic, 22)
			ui.Text(author).Style(bold, s.FontSize(13))
			ui.Text(formatTime(cm.CreationTime)).Style(small, muted)
			ui.Spacer()
			if sess.me() != nil && sess.can("comment_score") {
				rate := func(score int) {
					id := cm.ID
					async(a, func(ctx context.Context, cl *oxibooru.Client) (*oxibooru.Comment, error) {
						return cl.RateComment(ctx, id, score)
					}, func(n *oxibooru.Comment, err error) {
						if err != nil {
							a.fail(err)
							return
						}
						done(n)
					})
				}
				up := ui.Button("").Label("Like").OnClick(func() { rate(map[bool]int{true: 0, false: 1}[cm.OwnScore > 0]) })
				up.Children(func() { ui.Icon(iconThumbUp).Style(s.FontSize(12)) })
				if cm.OwnScore > 0 {
					up.Style(s.TextColor(s.Palette.Accent))
				}
				ui.Text(strconv.Itoa(cm.Score)).Style(small, tnum)
				down := ui.Button("").Label("Dislike").OnClick(func() { rate(map[bool]int{true: 0, false: -1}[cm.OwnScore < 0]) })
				down.Children(func() { ui.Icon(iconThumbDown).Style(s.FontSize(12)) })
				if cm.OwnScore < 0 {
					down.Style(s.TextColor(s.Palette.Danger))
				}
			}
			canEdit := mine && sess.can("comment_edit_own") || sess.can("comment_edit_any")
			canDelete := mine && sess.can("comment_delete_own") || sess.can("comment_delete_any")
			if canEdit || canDelete {
				iconButton(iconMore, "Comment actions").PopoverMenuButton(func(m *ui.Menu) {
					if canEdit {
						m.Item("Edit").OnClick(func() {
							v.editText.Set(cm.Text)
							v.editTab.Set(0)
							v.editing.Set(cm.ID)
						})
					}
					if canDelete {
						m.Item("Delete…").Danger().OnClick(func() {
							snapshot := cm
							a.confirm("Delete this comment?", "This can't be undone.", "Delete", func() {
								a.do(func(ctx context.Context, cl *oxibooru.Client) error {
									return cl.DeleteComment(ctx, &snapshot)
								}, func() { done(nil) })
							})
						})
					}
				}, ui.PopoverMenuButtonOptions{Placement: ui.Placement{Side: ui.SideBottom, Align: s.End}})
			}
		})
		ui.Show(func() bool { return v.editing.Get() == cm.ID }, func() {
			a.markdownEditor("edit", v.editText, v.editTab, "Markdown", true)
			ui.Row().Style(s.Gap(8), s.Justify(s.End)).Children(func() {
				ui.Button("Cancel").OnClick(func() { v.editing.Set(0) })
				ui.PrimaryButton("Save").OnClick(func() {
					snapshot, text := cm, v.editText.Peek()
					async(a, func(ctx context.Context, cl *oxibooru.Client) (*oxibooru.Comment, error) {
						return cl.UpdateComment(ctx, &snapshot, text)
					}, func(n *oxibooru.Comment, err error) {
						if err != nil {
							a.fail(err)
							return
						}
						v.editing.Set(0)
						done(n)
					})
				})
			})
		}, func() {
			a.richText("comment"+strconv.FormatInt(cm.ID, 10), cm.Text)
		})
	})
}
