package gui

import (
	"cmp"
	"math"
	"net/url"
	"strconv"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/netimage"
	"github.com/mudkipme/maibooru/internal/oxibooru"
	"github.com/mudkipme/maibooru/internal/settings"
)

// postsURL returns the location of the library showing what a query finds.
func postsURL(q string) string {
	q = strings.TrimSpace(q)
	if q == "" {
		return "/posts"
	}
	return "/posts?q=" + url.QueryEscape(q)
}

// tagQuery returns the query finding the posts of a tag.
func tagQuery(name string) string { return oxibooru.Escape(name) }

// poolQuery returns the query finding the posts of a pool, in its order.
func poolQuery(id int64) string { return "pool:" + strconv.FormatInt(id, 10) }

var dropFormats = transfer.DropOptions{Formats: []transfer.Format{transfer.FileList, transfer.URIList, transfer.PNG, transfer.Text}}

// inViewer reports whether the viewer shows, taking the whole window.
func (a *App) inViewer() bool { return strings.HasPrefix(a.router.Path(), "/post/") }

func (a *App) mainView(sess *session) {
	a.globalShortcuts()
	sideW := settingSignal(a, func(st *settings.Settings) *float32 { return &st.SidebarWidth }, true)
	dragging := ui.NewSignal(false)
	filesOver := ui.NewSignal(false)
	dropping := func() bool { return !a.draggingOut.Get() && (dragging.Get() || filesOver.Get()) }
	ui.Box().Style(fill).Children(func() {
		ui.Split(sideW, func() {
			ui.Column().Style(fill, s.Background(s.Palette.Surface)).Children(func() { a.sidebar(sess) })
		}, func() {
			ui.Column().Style(fill, s.MinWidth(0)).OnDataDragOver(func(offer transfer.Offer, over bool) {
				dragging.Set(over && a.acceptsDrop(offer))
			}).OnDataDrop(dropFormats, func(d transfer.Drop) {
				dragging.Set(false)
				if !a.draggingOut.Peek() {
					a.received(d.Data)
				}
			}).OnFileDragOver(filesOver.Set).OnFileDrop(func(files []string) {
				filesOver.Set(false)
				if !a.draggingOut.Peek() {
					a.up.addFiles(files)
					a.goUploads()
				}
			}).Children(func() {
				a.toolbar(sess)
				ui.Box().Style(grow, s.MinHeight(0)).Children(func() {
					a.router.View(a.page).Style(fill)
					ui.Show(dropping, func() {
						ui.Column().PassThrough(true).Style(
							s.Position(s.Absolute), s.Insets(8), centered, s.Gap(8), s.Radius(12),
							s.BorderWidth(2), s.BorderColor(s.Palette.Accent), s.BorderStyle(s.Dashed),
							s.Background(s.Palette.Background.Alpha(0.85)),
						).Children(func() {
							ui.Icon(iconUpload).Style(s.FontSize(40), s.TextColor(s.Palette.Accent))
							ui.Text("Drop to upload").Style(s.FontSize(18), bold)
							ui.Text(func() string {
								if tags := a.contextTags(); len(tags) > 0 {
									return "Tagged " + strings.Join(tags, ", ")
								}
								return ""
							}).Style(muted)
						})
					})
				})
			})
		}).Limits(ui.SplitLimits{FirstMin: 170, FirstMax: 360}).Gap(0).Style(fill).Hidden(a.inViewer)
		ui.Show(a.inViewer, a.viewerView)
	})
	a.dialogs()
}

// dialogs makes the dialogs any page may open.
func (a *App) dialogs() {
	a.confirmView()
	a.searchEditorView()
	a.paletteView()
	a.shortcutsView()
	a.poolPickerView()
	a.mergeView()
	a.similarView()
}

// acceptsDrop reports whether a drag offers something to upload.
func (a *App) acceptsDrop(o transfer.Offer) bool {
	_, ok := o.Preferred(dropFormats.Formats...)
	return ok
}

// contextTags returns the tags uploads take from the page shown: those of
// the search, or none.
func (a *App) contextTags() []string {
	if a.router.Path() != "/posts" {
		return nil
	}
	var tags []string
	for _, tok := range oxibooru.Tokens(a.router.Query("q")) {
		t := oxibooru.ParseToken(tok)
		if t.Negated || (t.Key != "" && t.Key != "tag") || strings.ContainsAny(t.Value, "*,\"") {
			continue
		}
		tags = append(tags, oxibooru.Unescape(t.Value))
	}
	return tags
}

// contextPool returns the pool uploads go into from the page shown, 0 for
// none.
func (a *App) contextPool() int64 {
	if after, ok := strings.CutPrefix(a.router.Path(), "/pool/"); ok {
		id, _ := strconv.ParseInt(after, 10, 64)
		return id
	}
	if a.router.Path() == "/posts" {
		if v := oxibooru.TokenValue(a.router.Query("q"), "pool"); v != "" {
			id, _ := strconv.ParseInt(v, 10, 64)
			return id
		}
	}
	return 0
}

// received takes what was dropped or pasted: files, links and pictures, to
// upload.
func (a *App) received(d transfer.Data) {
	if files, err := d.Files(); err == nil && len(files) > 0 {
		a.up.addFiles(files)
		a.goUploads()
		return
	}
	if urls, err := d.URLs(); err == nil && len(urls) > 0 {
		var web []string
		for _, u := range urls {
			if strings.HasPrefix(u, "http://") || strings.HasPrefix(u, "https://") {
				web = append(web, u)
			}
		}
		if len(web) > 0 {
			a.up.addURLs(web)
			a.goUploads()
			return
		}
	}
	if png, err := d.Read(transfer.PNG); err == nil && len(png) > 0 {
		a.up.addImage(png)
		a.goUploads()
		return
	}
	if text, err := d.Read(transfer.Text); err == nil {
		var web []string
		for f := range strings.FieldsSeq(string(text)) {
			if strings.HasPrefix(f, "http://") || strings.HasPrefix(f, "https://") {
				web = append(web, f)
			}
		}
		if len(web) > 0 {
			a.up.addURLs(web)
			a.goUploads()
		}
	}
}

func (a *App) goUploads() {
	if a.router.Path() != "/uploads" {
		a.up.defaults(a.contextTags(), a.contextPool())
		a.router.Push("/uploads")
	}
}

func (a *App) globalShortcuts() {
	search := func() {
		if in := a.searchInput; in != nil {
			in.Focus()
			in.SetTextSelection(0, math.MaxInt)
		}
	}
	keys := func(fn func()) func() {
		return func() {
			if a.keys() {
				fn()
			}
		}
	}
	ui.Shortcut(ui.Cmd, ui.KeyF, search)
	ui.Shortcut(0, ui.KeySlash, keys(search))
	ui.Shortcut(0, ui.KeyQ, keys(search))
	ui.Shortcut(ui.Cmd, ui.KeyJ, a.openPalette)
	ui.Shortcut(ui.Cmd, ui.KeyU, a.chooseUploads)
	ui.Shortcut(ui.Cmd, ui.KeyComma, func() { a.router.Push("/settings") })
	ui.Shortcut(ui.Cmd, ui.KeyR, a.refresh)
	ui.Shortcut(0, ui.KeyF5, a.refresh)
	ui.Shortcut(ui.Shift, ui.KeySlash, keys(func() { a.shortcutsOpen.Set(true) }))
	ui.Shortcut(ui.Cmd, ui.KeyV, func() {
		if !a.ctx.FocusTakesText() {
			a.paste()
		}
	})
}

// keys reports whether single keys act as shortcuts now: the settings let
// them, and the focus takes no text.
func (a *App) keys() bool {
	return !a.cfg.Peek().NoKeyShortcuts && !a.ctx.FocusTakesText()
}

// paste uploads what the clipboard holds: files, a picture or links.
func (a *App) paste() {
	a.received(a.ctx.Clipboard().Data(transfer.FileList, transfer.PNG, transfer.URIList, transfer.Text))
}

// chooseUploads asks for files to upload.
func (a *App) chooseUploads() {
	desk := a.opts.Desktop
	if desk == nil {
		return
	}
	go func() {
		files, err := desk.OpenFiles()
		a.post(func() {
			if err != nil {
				a.fail(err)
				return
			}
			if len(files) > 0 {
				a.up.addFiles(files)
				a.goUploads()
			}
		})
	}()
}

// refresh loads the page shown again.
func (a *App) refresh() {
	switch p := a.router.Path(); {
	case p == "/posts":
		if f := a.feedOf(a.router.Query("q")); f != nil {
			f.reload(a)
		}
		a.insp.reload(a)
	case strings.HasPrefix(p, "/post/"):
		a.viewer.reload(a)
	case p == "/tags":
		a.tags.reload(a)
	case p == "/pools":
		a.pools.reload(a)
	case p == "/":
		a.home.reload(a)
	case p == "/history":
		a.history.reload(a)
	case p == "/comments":
		a.comms.reload(a)
	case p == "/users":
		a.users.reload(a)
	case strings.HasPrefix(p, "/user/") && a.account != nil:
		a.account.load(a)
	}
	a.refreshCategories()
}

// page makes the page of a route.
func (a *App) page(r *ui.Route) {
	switch {
	case r.Match("/"):
		r.Title("Overview")
		a.homeView(r)
	case r.Match("/posts"):
		r.Title("Posts")
		a.libraryView(r)
	case r.Match("/post/{id}"):
		// The viewer shows over the window, leaving the library as it was.
		r.Title("Post " + r.Param("id"))
	case r.Match("/uploads"):
		r.Title("Uploads")
		a.uploadsView()
	case r.Match("/tags"):
		r.Title("Tags")
		a.tagsView()
	case r.Match("/pools"):
		r.Title("Pools")
		a.poolsView()
	case r.Match("/pool/{id}"):
		id, _ := strconv.ParseInt(r.Param("id"), 10, 64)
		r.Title("Pool")
		a.poolView(id)
	case r.Match("/categories"):
		r.Title("Categories")
		a.categoriesView()
	case r.Match("/comments"):
		r.Title("Comments")
		a.commentsView()
	case r.Match("/history"):
		r.Title("History")
		a.historyView()
	case r.Match("/users"):
		r.Title("Users")
		a.usersView()
	case r.Match("/user/{name}"):
		r.Title(r.Param("name"))
		a.userView(r.Param("name"))
	case r.Match("/settings"):
		r.Title("Settings")
		a.settingsView()
	case r.Match("/help"):
		r.Title("Help")
		a.helpView()
	default:
		ui.Column().Style(fill, centered).Children(func() {
			ui.Text("Nothing here").Style(muted)
		})
	}
}

func (a *App) toolbar(sess *session) {
	bar := ui.Current().TitleBar()
	ui.Row().DragWindow().Style(
		noShrink, s.Gap(6), s.Align(s.Center), s.BorderWidth(s.Pad(0, 0, 1, 0)), s.BorderColor(s.Palette.Border),
		s.Dynamic(func() s.Attr {
			b := bar.Get()
			return s.Of(s.Height(max(48, b.Height)), s.Padding(0, max(12, b.Right+8), 0, 12))
		}),
	).Children(func() {
		ui.BackButton(a.router)
		ui.ForwardButton(a.router)
		a.searchField()
		ui.Spacer()
		ui.PrimaryButton("").Label("Upload").Tooltip("Upload files (Ctrl+U)").Disabled(!sess.can("post_create")).OnClick(func() {
			if len(a.up.items.Peek()) > 0 && a.router.Path() != "/uploads" {
				a.goUploads()
			} else {
				a.chooseUploads()
			}
		}).Children(func() {
			ui.Icon(iconUpload)
			ui.Text("Upload").Style(oneLine)
		})
	})
}

func (a *App) searchField() {
	type shown struct {
		posts bool
		q     string
	}
	// The field shows the search of the library, and empties elsewhere.
	ui.Watch(func() shown {
		if a.router.Path() == "/posts" {
			return shown{true, a.router.Query("q")}
		}
		return shown{}
	}, func(v, prev shown) {
		if v != prev {
			a.searchText.Set(v.q)
		}
	})
	tc := a.searchTags
	tc.follow(a)
	ui.Watch(a.searchText.Get, func(text, _ string) {
		_, term, ok := lastToken(text)
		if !ok {
			term = ""
		}
		tc.query.Set(term)
	})
	suggestions := ui.NewMemoFunc(func() []string {
		text := a.searchText.Get()
		if text == "" {
			var recent []string
			for _, name := range a.recentTags() {
				recent = append(recent, tagQuery(name))
			}
			return recent
		}
		prefix, term, ok := lastToken(text)
		if !ok {
			return nil
		}
		var out []string
		for _, n := range tc.names() {
			if n != term {
				out = append(out, prefix+oxibooru.Escape(n))
			}
		}
		return out
	}, nil)
	a.searchInput = ui.Autocomplete(a.searchText, suggestions, ui.AutocompleteOptions{OpenOnClick: true}).
		Placeholder("Search tags, or id:12 type:video sort:score…").OnSubmit(func() {
		q := strings.TrimSpace(a.searchText.Peek())
		if a.router.Path() != "/posts" || q != a.router.Query("q") {
			a.router.Push(postsURL(q))
		}
	})
	a.searchInput.Label("Search").Style(s.Width(420), s.MinWidth(160), s.Shrink(1))
	help := iconButton(iconInfo, "Search syntax").OnClick(func() { a.searchHelp.Set(!a.searchHelp.Peek()) })
	ui.Popover(help, a.searchHelp, func(ui.Element) { a.searchHelpView() })
}

var searchExamples = []struct{ token, about string }{
	{"cat dog", "posts tagged both cat and dog"},
	{"-dog", "not tagged dog"},
	{"cat*", "a tag starting with cat"},
	{"type:video", "image, animation, video, flash or document"},
	{"safety:safe,sketchy", "of these safeties"},
	{"pool:12", "in pool 12, in its order"},
	{"uploader:ada", "uploaded by ada"},
	{"fav:ada", "in ada's favorites"},
	{"special:fav", "in your favorites"},
	{"tag-count:0", "without tags"},
	{"score:5..", "scored 5 or more"},
	{"date:2024-06", "posted in June 2024"},
	{"width:1920.. ar:1.7..1.8", "wide pictures of about 16:9"},
	{"file-size:..1MB", "files of 1 MB at most"},
	{"sort:random", "sort: random, score, fav-count, file-size, edit-date…"},
	{`re\:zero`, "a backslash escapes : * , and a leading -"},
}

func (a *App) searchHelpView() {
	ui.Column().Style(s.Gap(8), s.Width(440)).Children(func() {
		ui.Text("Search").Style(bold)
		grid2(14, 6).Children(func() {
			for _, ex := range searchExamples {
				ui.Link(ex.token, "").Style(s.FontSize(13)).OnClick(func() {
					a.searchText.Set(strings.TrimSpace(a.searchText.Peek() + " " + ex.token))
					a.searchHelp.Set(false)
					if a.searchInput != nil {
						a.searchInput.Focus()
					}
				})
				ui.Text(ex.about).Style(small, muted)
			}
		})
		ui.Text("Tokens join with spaces. A minus before any token excludes it; ranges take a..b, lists a,b,c.").
			Style(small, muted, s.Wrap(true))
	})
}

// sidebarLocation returns the item of the sidebar the page shown is under.
func (a *App) sidebarLocation() string {
	loc := a.router.Location()
	switch {
	case strings.HasPrefix(loc, "/pool/"):
		return "/pools"
	case strings.HasPrefix(loc, "/user/"):
		return "/users"
	}
	return loc
}

// sidebar lists the places of the library and the server.
func (a *App) sidebar(sess *session) {
	bar := ui.Current().TitleBar()
	ui.Column().DragWindow().Style(noShrink, s.Height(func() float32 { return max(bar.Get().Bottom, 0) }))
	ui.Row().DragWindow().Style(s.Padding(10, 14, 6), s.Gap(8), s.Align(s.Center)).Children(func() {
		ui.Icon(iconLibrary).Style(s.TextColor(s.Palette.Accent))
		ui.Text(func() string { return cmp.Or(sess.name.Get(), "Oxibooru") }).Style(bold, oneLine, grow)
	})
	chosen := ui.NewSignal(a.sidebarLocation())
	ui.Watch(a.sidebarLocation, func(loc, _ string) { chosen.Set(loc) })
	me := ""
	if u := sess.me(); u != nil {
		me = u.Name
	}
	var side ui.Element
	side = ui.Sidebar(chosen, func() {
		ui.SidebarSection("Library", nil, func() {
			ui.SidebarItem("/", iconHome, "Overview")
			ui.SidebarItem("/posts", iconLibrary, "All Posts")
			if me != "" {
				ui.SidebarItem(postsURL("special:fav"), iconHeart, "Favorites")
				ui.SidebarItem(postsURL("special:liked"), iconThumbUp, "Liked")
				ui.SidebarItem(postsURL("uploader:"+oxibooru.Escape(me)), iconUser, "My Uploads")
			}
			ui.SidebarItem(postsURL("sort:random"), iconShuffle, "Random")
			ui.SidebarItem("/uploads", iconUpload, "Uploads").Children(func() {
				ui.Show(func() bool { return a.up.pendingCount() > 0 }, func() {
					ui.Badge(func() string { return strconv.Itoa(a.up.pendingCount()) })
				})
			})
		})
		a.savedSearches(chosen, func() bool { return side.FocusWithin() })
		ui.SidebarSection("Organize", nil, func() {
			ui.SidebarItem("/tags", iconTag, "Tags")
			ui.SidebarItem("/pools", iconLayers, "Pools")
			if sess.can("tag_category_list") {
				ui.SidebarItem("/categories", iconPalette, "Categories")
			}
		})
		ui.SidebarSection("Server", nil, func() {
			ui.SidebarItem("/comments", iconComment, "Comments")
			if sess.can("snapshot_list") || sess.rank().Level() >= oxibooru.Power.Level() {
				ui.SidebarItem("/history", iconHistory, "History")
			}
			if sess.can("user_list") {
				ui.SidebarItem("/users", iconUsers, "Users")
			}
			ui.SidebarItem("/help", iconInfo, "Help")
		})
	}).Label("Places").Style(grow).OnChange(func() { a.router.Push(chosen.Peek()) })
	a.accountButton(sess)
}

func (a *App) accountButton(sess *session) {
	name := func() string {
		if u := sess.user.Get(); u != nil {
			return u.Name
		}
		return "Guest"
	}
	ui.ButtonBase().Label("Account menu").Style(
		s.Direction(s.Horizontal), s.Padding(8, 10), s.Gap(8), s.Align(s.Center), topBorder,
		s.Hover(s.Background(s.Palette.SurfaceHover)),
	).Children(func() {
		ui.DynamicOn(func() string {
			if u := sess.user.Get(); u != nil {
				return u.AvatarURL
			}
			return ""
		}, func(avatarURL string) {
			var pic ui.Reader[ui.ImageSource]
			if avatarURL != "" {
				pic = netimage.Load(sess.client.DataURL(avatarURL), netimage.Options{MaxSide: 96})
			}
			avatar(name, pic, 28)
		})
		ui.Column().Style(grow, s.MinWidth(0)).Children(func() {
			ui.Text(name).Style(bold, oneLine)
			ui.Text(func() string {
				if u := sess.user.Get(); u != nil {
					return string(u.Rank)
				}
				return sess.profile.URL
			}).Style(s.FontSize(11), muted, oneLine)
		})
		ui.Icon(iconChevronD).Style(muted)
	}).PopoverMenuButton(func(m *ui.Menu) {
		me := sess.me()
		if me != nil {
			m.Item("Account").OnClick(func() { a.router.Push("/user/" + url.PathEscape(me.Name)) })
		}
		m.Item("Settings").Shortcut(ui.Cmd, ui.KeyComma).OnClick(func() { a.router.Push("/settings") })
		m.Item("Help").OnClick(func() { a.router.Push("/help") })
		m.Item("Keyboard Shortcuts").Shortcut(ui.Shift, ui.KeySlash).OnClick(func() { a.shortcutsOpen.Set(true) })
		m.Separator()
		m.Item("Switch Server…").OnClick(a.switchServer)
		if me != nil {
			m.Item("Sign Out").OnClick(a.signOut)
		} else {
			m.Item("Sign In…").OnClick(func() {
				p := sess.profile
				a.switchServer()
				a.connect.signInTo(p)
				a.connect.user.Set("")
			})
		}
	}, ui.PopoverMenuButtonOptions{Placement: ui.Placement{Side: ui.SideTop}})
}

// avatar shows a user's picture, or their initials while it loads.
func avatar(name func() string, pic ui.Reader[ui.ImageSource], size float32) {
	round := s.Of(s.Size(size, s.Length(size)), s.Radius(size/2), noShrink)
	initials := func() {
		ui.Box().Style(round, centered, s.Background(s.Palette.Accent.Alpha(0.2))).Children(func() {
			ui.Text(func() string {
				if n := name(); n != "" {
					return strings.ToUpper(string([]rune(n)[:1]))
				}
				return "?"
			}).Style(s.FontSize(size*0.45), bold, s.TextColor(s.Palette.Accent))
		})
	}
	if pic == nil {
		initials()
		return
	}
	ui.Show(func() bool { return pic.Get() != nil }, func() {
		ui.Image(pic.Get).Fit(ui.Cover).Style(round)
	}, initials)
}

// shortcutsView lists the keyboard's shortcuts.
func (a *App) shortcutsView() {
	ui.Dialog(a.shortcutsOpen, func(ui.Element) {
		ui.Text("Keyboard Shortcuts").Style(s.FontSize(16), bold)
		grid2(24, 8).Style(s.Width(380)).Children(func() {
			for _, r := range shortcutRows {
				ui.Text(r[0]).Style(tnum, muted)
				ui.Text(r[1])
			}
		})
		ui.Row().Style(s.Justify(s.End)).Children(func() {
			ui.Button("Close").OnClick(func() { a.shortcutsOpen.Set(false) })
		})
	})
}

// shortcutRows are the keys of the app, and what they do.
var shortcutRows = [][2]string{
	{"Ctrl+F, / or Q", "Search"},
	{"Ctrl+J", "Go to a pool, saved search or tag"},
	{"P", "Choose the first post"},
	{"Ctrl+U", "Upload files"},
	{"Ctrl+V", "Upload what the clipboard holds"},
	{"Ctrl+R or F5", "Reload"},
	{"Enter or double-click", "Open the post"},
	{"Ctrl+A", "Choose every post shown"},
	{"Delete", "Delete the posts chosen"},
	{"L", "Add to or take out of favorites"},
	{"I", "Show or hide the inspector, or the viewer's details"},
	{"← → or A D", "Previous and next post"},
	{"F", "Fit the window, its width, its height, or the actual size"},
	{"+ − 0", "Zoom in, out, to fit"},
	{"E, T", "Edit the post, its tags"},
	{"Space", "Play or pause"},
	{"N", "Show or hide notes"},
	{"Escape", "Back to the library"},
	{"Ctrl+,", "Settings"},
}
