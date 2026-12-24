// Package gui is Maibooru's interface, drawn in native UI: a library of the
// posts of an Oxibooru server, with the tags, pools and the rest of what the
// server keeps around them.
package gui

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/netproxy"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/netimage"
	"github.com/mudkipme/maibooru/internal/cache"
	"github.com/mudkipme/maibooru/internal/oxibooru"
	"github.com/mudkipme/maibooru/internal/settings"
	"github.com/mudkipme/maibooru/internal/touchid"

	// Oxibooru keeps WebP and BMP pictures, which native UI decodes through
	// the image package's formats.
	_ "golang.org/x/image/bmp"
	_ "golang.org/x/image/webp"
)

// Secrets keeps the users' tokens, as the system's credential store does.
type Secrets interface {
	Get(key string) ([]byte, error)
	Set(key string, value []byte, opts ...mygo.SecretOptions) error
	Delete(key string) error
}

// Desktop is what the app asks of the desktop: dialogs and other apps.
type Desktop interface {
	// OpenFiles asks the user for files to upload.
	OpenFiles() ([]string, error)
	// ChooseFolder asks the user for a folder to save into.
	ChooseFolder() (string, error)
	// SaveFile asks the user where to save a file named name.
	SaveFile(name string) (string, error)
	// OpenPath opens a file in the app the system has for it.
	OpenPath(path string) error
	// ShowInFolder shows a file in the file manager.
	ShowInFolder(path string)
	// Notify tells the user something happened while they were in another
	// app; a click on it runs onClick on the main thread.
	Notify(title, body string, onClick func())
}

// Options are what the app is made of.
type Options struct {
	Store     *settings.Store
	Settings  *settings.Settings
	Secrets   Secrets
	Cache     *cache.Cache
	Desktop   Desktop
	ShareLink func(string) error
	// Post runs a function on the main thread, as the window's Update.
	Post func(func())
	// HTTP sends the app's requests, through the system's proxy when nil.
	HTTP *http.Client
	// Version is the app's version, as shown in the settings.
	Version string
	// MediaPage makes the web page showing the content native UI can't,
	// nil where the system has no web view.
	MediaPage func() (MediaPage, error)
	// TouchID unlocks the app with the owner's fingerprint, nil where the
	// system has none.
	TouchID touchid.Authenticator
}

// App is the state of the window.
type App struct {
	opts   Options
	cfg    *ui.Store[settings.Settings]
	router *ui.Router

	sess    *ui.Signal[*session]
	connect connectPage

	ctx        *ui.Context
	pending    []ui.Toast
	mediaPage  MediaPage
	autoResume *settings.Profile
	spoilers   *ui.Set[string]
	feeds      []*feed
	insp       *inspector
	viewer     *viewer
	up         *uploads
	tags       *tagsPage
	cats       *categoriesPage
	pools      *poolsPage
	users      *usersPage
	account    *accountPage
	history    *historyPage
	comms      *commentsPage
	prefs      settingsPage
	help       helpPage
	home       *homePage
	lock       lockState
	pinSetup   pinSetup

	searchText    *ui.Signal[string]
	searchInput   *ui.TextInputElement
	searchTags    *completer
	savedOpen     *ui.Signal[bool]
	waiting       []string // files and links opened before the session was ready
	draggingOut   *ui.Signal[bool]
	saveCancel    func()
	knownTags     map[string]string
	confirmDelete confirmation
	saveSearch    *searchEditor
	pal           *palette
	shortcutsOpen *ui.Signal[bool]
	searchHelp    *ui.Signal[bool]
	poolPicker    *poolPicker
	merge         *mergeDialog
	similar       *similarDialog

	touchIDAvailable bool
}

// New returns the app, connecting to the server last used.
func New(o Options) *App {
	if o.HTTP == nil {
		o.HTTP = &http.Client{Transport: netproxy.Transport()}
	}
	if o.Post == nil {
		o.Post = func(fn func()) { fn() }
	}
	if o.Settings == nil {
		o.Settings = &settings.Settings{}
	}
	o.Settings.Defaults()
	a := &App{
		opts:          o,
		cfg:           ui.NewStore(*o.Settings),
		router:        newRouter("/"),
		sess:          ui.NewSignal[*session](nil),
		connect:       newConnectPage(),
		spoilers:      ui.NewSet[string](),
		knownTags:     map[string]string{},
		searchText:    ui.NewSignal(""),
		savedOpen:     ui.NewSignal(true),
		draggingOut:   ui.NewSignal(false),
		shortcutsOpen: ui.NewSignal(false),
		searchHelp:    ui.NewSignal(false),
		confirmDelete: newConfirmation(),
		lock:          newLockState(),
		pinSetup:      newPinSetup(),
		prefs:         newSettingsPage(),
		help:          newHelpPage(),
	}
	a.searchTags = newCompleter()
	a.saveSearch = newSearchEditor()
	a.pal = newPalette()
	a.poolPicker = newPoolPicker()
	a.merge = newMergeDialog()
	a.similar = newSimilarDialog()
	a.resetPages()
	a.up = newUploads(a, "")
	netimage.SetClient(o.HTTP)
	if p, ok := o.Settings.Profile(o.Settings.Active); ok {
		cp := *p
		a.autoResume = &cp
	}
	a.touchIDAvailable = o.TouchID != nil && o.TouchID.Available()
	if o.Settings.PINHash != "" {
		a.lock.reset(true, o.Settings.TouchID && a.touchIDAvailable)
	}
	return a
}

func newRouter(path string) *ui.Router {
	r := ui.NewRouter(path)
	r.Transition = ui.PageNone
	return r
}

// resetPages empties the pages of the server's data, for another session.
func (a *App) resetPages() {
	a.feeds = nil
	a.insp = newInspector()
	a.viewer = newViewer()
	a.tags = newTagsPage()
	a.cats = newCategoriesPage()
	a.pools = newPoolsPage()
	a.users = newUsersPage()
	a.account = nil
	a.history = newHistoryPage()
	a.comms = newCommentsPage()
	a.home = newHomePage()
}

// conf returns the settings, followed by the binding that reads them.
func (a *App) conf() settings.Settings { return a.cfg.Get() }

// setting changes the settings, and saves them.
func (a *App) setting(fn func(s *settings.Settings)) {
	a.cfg.Update(fn)
	a.save()
}

// save writes the settings.
func (a *App) save() {
	if a.opts.Store == nil {
		return
	}
	v := a.cfg.Peek()
	if err := a.opts.Store.Save(&v); err != nil {
		slog.Error("saving the settings", "err", err)
	}
}

// saveLater saves the settings once they stop changing for a moment, as a
// slider drags.
func (a *App) saveLater() {
	if a.saveCancel != nil {
		a.saveCancel()
	}
	if a.ctx == nil {
		a.save()
		return
	}
	a.saveCancel = a.ctx.After(time.Second, func() {
		a.saveCancel = nil
		a.save()
	})
}

// session returns the session, nil for none.
func (a *App) session() *session { return a.sess.Peek() }

// ready reports whether a session is ready and the app unlocked.
func (a *App) ready() bool {
	sess := a.session()
	return sess != nil && sess.ready.Peek() && !a.lock.locked.Peek()
}

// post runs fn on the main thread.
func (a *App) post(fn func()) { a.opts.Post(fn) }

// toast shows a message at the bottom of the window.
func (a *App) toast(msg string) { a.addToast(ui.Toast{Title: msg}) }

func (a *App) addToast(t ui.Toast) {
	if a.ctx == nil {
		a.pending = append(a.pending, t)
		return
	}
	a.ctx.AddToast(t)
}

// copyText puts text on the clipboard.
func (a *App) copyText(text string) {
	if a.ctx != nil {
		a.ctx.WriteClipboard(text)
	}
	a.toast("Copied")
}

// fail shows what went wrong.
func (a *App) fail(err error) {
	if err == nil || errors.Is(err, context.Canceled) {
		return
	}
	msg := err.Error()
	if errors.Is(err, oxibooru.ErrConflict) {
		msg = "Someone else changed this meanwhile. Reload and try again."
	}
	slog.Warn("request failed", "err", err)
	a.addToast(ui.Toast{Title: msg, Type: "error", Timeout: 8 * time.Second})
}

// async runs work on a goroutine with the session's client, then done on the
// main thread, unless the session ended meanwhile.
func async[T any](a *App, work func(ctx context.Context, c *oxibooru.Client) (T, error), done func(T, error)) {
	sess := a.session()
	if sess == nil {
		return
	}
	go func() {
		v, err := work(sess.ctx, sess.client)
		a.post(func() {
			if a.session() != sess {
				return
			}
			done(v, err)
		})
	}()
}

// do runs work for its error alone, showing it if any, then done when it
// succeeded.
func (a *App) do(work func(ctx context.Context, c *oxibooru.Client) error, done func()) {
	async(a, func(ctx context.Context, c *oxibooru.Client) (struct{}, error) {
		return struct{}{}, work(ctx, c)
	}, func(_ struct{}, err error) {
		if err != nil {
			a.fail(err)
			return
		}
		if done != nil {
			done()
		}
	})
}

// View makes the window.
func (a *App) View() {
	c := ui.Current()
	a.ctx = c
	c.SetMenuPresentation(ui.PopoverMenus)
	ui.Watch(func() settings.Theme { return a.conf().Theme }, func(th, _ settings.Theme) {
		switch th {
		case settings.ThemeLight:
			c.SetTheme(ui.LightTheme().WithPreferences(c.Preferences()))
		case settings.ThemeDark:
			c.SetTheme(ui.DarkTheme().WithPreferences(c.Preferences()))
		default:
			c.SetTheme(nil)
		}
	})
	c.Post(func() {
		for _, t := range a.pending {
			c.AddToast(t)
		}
		a.pending = nil
		a.resumeLast()
	})
	ui.Show(a.lock.locked, a.lockView, func() {
		ui.DynamicOn(func() *session {
			if sess := a.sess.Get(); sess != nil && sess.ready.Get() {
				return sess
			}
			return nil
		}, func(sess *session) {
			if sess == nil {
				a.connectView()
				return
			}
			a.mainView(sess)
		})
	})
}

// resumeLast connects to the server used last, once.
func (a *App) resumeLast() {
	if p := a.autoResume; p != nil {
		a.autoResume = nil
		a.resume(*p)
	}
}

// confirmation is an alert asking before something that can't be undone.
type confirmation struct {
	open    *ui.Signal[bool]
	title   *ui.Signal[string]
	message *ui.Signal[string]
	button  *ui.Signal[string]
	run     func()
}

func newConfirmation() confirmation {
	return confirmation{open: ui.NewSignal(false), title: ui.NewSignal(""), message: ui.NewSignal(""), button: ui.NewSignal("")}
}

func (a *App) confirm(title, message, button string, run func()) {
	d := &a.confirmDelete
	d.title.Set(title)
	d.message.Set(message)
	d.button.Set(button)
	d.run = run
	d.open.Set(true)
}

func (a *App) confirmView() {
	d := &a.confirmDelete
	ui.DynamicOn(d.button.Get, func(button string) {
		ui.AlertDialog(d.open, d.title, d.message,
			ui.AlertButton{Label: "Cancel"},
			ui.AlertButton{Label: button, OnClick: func() {
				if run := d.run; run != nil {
					d.run = nil
					run()
				}
			}})
	})
}

// radius rounds the corners of the app's own controls, as the theme's.
const radius = 6

var (
	muted     = s.TextColor(s.Palette.TextMuted)
	small     = s.FontSize(12)
	bold      = s.FontWeight(s.Bold)
	fill      = s.Of(s.Width(s.Fill), s.Height(s.Fill))
	centered  = s.Of(s.Align(s.Center), s.Justify(s.Center))
	tnum      = s.FontFeatures("tnum")
	overlay   = s.Of(s.Position(s.Absolute), s.Insets(0))
	noShrink  = s.NoShrink(true)
	oneLine   = s.SingleLine(true)
	grow      = s.Grow(1)
	topBorder = s.Of(s.BorderWidth(s.Pad(1, 0, 0, 0)), s.BorderColor(s.Palette.Border))
)

func itoa(i int) string { return strconv.Itoa(i) }

// pluralize returns "1 post" or "3 posts".
func pluralize(n int, one, many string) string {
	if n == 1 {
		return fmt.Sprintf("%d %s", n, one)
	}
	return fmt.Sprintf("%s %s", formatCount(n), many)
}

// formatCount writes a count with thousands separated.
func formatCount(n int) string {
	s := fmt.Sprint(n)
	if n < 0 {
		return "-" + formatCount(-n)
	}
	var b strings.Builder
	for i, r := range s {
		if i > 0 && (len(s)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteRune(r)
	}
	return b.String()
}

// formatBytes writes a size in bytes in the largest unit under 1024.
func formatBytes(n int64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := int64(unit), 0
	for m := n / unit; m >= unit; m /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %cB", float64(n)/float64(div), "KMGTPE"[exp])
}

// formatTime writes a time as how long ago it was, for recent times, or
// its date.
func formatTime(t time.Time) string {
	if t.IsZero() {
		return "—"
	}
	d := time.Since(t)
	switch {
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		return pluralize(int(d.Minutes()), "minute", "minutes") + " ago"
	case d < 24*time.Hour:
		return pluralize(int(d.Hours()), "hour", "hours") + " ago"
	case d < 7*24*time.Hour:
		return pluralize(int(d.Hours()/24), "day", "days") + " ago"
	case t.Year() == time.Now().Year():
		return t.Local().Format("Jan 2")
	}
	return t.Local().Format("Jan 2, 2006")
}

// uniq returns the strings without repeats, in their order, trimmed and
// without empty ones.
func uniq(ss []string) []string {
	out := make([]string, 0, len(ss))
	for _, s := range ss {
		s = strings.TrimSpace(s)
		if s != "" && !slices.Contains(out, s) {
			out = append(out, s)
		}
	}
	return out
}
