package gui

import (
	"cmp"
	"context"
	"errors"
	"net/http"
	"os"
	"slices"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/mudkipme/maibooru/internal/oxibooru"
	"github.com/mudkipme/maibooru/internal/settings"
)

// session is the connection to a server, as a user or anonymously.
type session struct {
	ctx      context.Context
	cancel   context.CancelFunc
	profile  settings.Profile
	client   *oxibooru.Client
	info     *oxibooru.Info
	name     *ui.Signal[string]
	user     *ui.Signal[*oxibooru.User]
	tagCats  *ui.Signal[[]oxibooru.TagCategory]
	poolCats *ui.Signal[[]oxibooru.PoolCategory]
	ready    *ui.Signal[bool]
	counts   *ui.Store[map[string]postCount]
}

func newSession(ctx context.Context, cancel context.CancelFunc, p settings.Profile, client *oxibooru.Client) *session {
	return &session{
		ctx: ctx, cancel: cancel, profile: p, client: client,
		name:     ui.NewSignal(p.Name),
		user:     ui.NewSignal[*oxibooru.User](nil),
		tagCats:  ui.NewSignalFunc[[]oxibooru.TagCategory](nil, nil),
		poolCats: ui.NewSignalFunc[[]oxibooru.PoolCategory](nil, nil),
		ready:    ui.NewSignal(false),
		counts:   ui.NewStore(map[string]postCount{}),
	}
}

// me returns the user signed in, nil for a guest.
func (sess *session) me() *oxibooru.User { return sess.user.Peek() }

// rank returns the rank of the user, anonymous for none.
func (sess *session) rank() oxibooru.Rank {
	if u := sess.me(); u != nil {
		return u.Rank
	}
	return oxibooru.Anonymous
}

// can reports whether the user has a privilege.
func (sess *session) can(privilege string) bool {
	if sess.info == nil {
		return false
	}
	return sess.info.Config.Can(sess.rank(), privilege)
}

// isMe reports whether name is the user signed in.
func (sess *session) isMe(name string) bool {
	u := sess.me()
	return u != nil && strings.EqualFold(u.Name, name)
}

// safetyEnabled reports whether the server rates posts' safety.
func (sess *session) safetyEnabled() bool { return sess.info != nil && sess.info.Config.EnableSafety }

// tagColor returns the color of a tag category, following the categories.
func (sess *session) tagColor(category string) s.Color {
	for _, cat := range sess.tagCats.Get() {
		if cat.Name == category {
			return categoryColor(cat.Color)
		}
	}
	return s.Palette.Text
}

// tagCategoryNames returns the names of the tag categories, in order.
func (sess *session) tagCategoryNames() []string {
	cats := sess.tagCats.Get()
	names := make([]string, 0, len(cats))
	for _, c := range cats {
		names = append(names, c.Name)
	}
	return names
}

// defaultTagCategory returns the category new tags get.
func (sess *session) defaultTagCategory() string {
	cats := sess.tagCats.Peek()
	for _, c := range cats {
		if c.Default {
			return c.Name
		}
	}
	if len(cats) > 0 {
		return cats[0].Name
	}
	return ""
}

// defaultPoolCategory returns the category new pools get.
func (sess *session) defaultPoolCategory() string {
	cats := sess.poolCats.Peek()
	for _, c := range cats {
		if c.Default {
			return c.Name
		}
	}
	if len(cats) > 0 {
		return cats[0].Name
	}
	return ""
}

// categoryColor turns a category's color, as CSS writes it, into a color
// that reads on the theme's background.
func categoryColor(css string) s.Color {
	css = strings.TrimSpace(css)
	if css == "" || css == "default" {
		return s.Palette.Text
	}
	if !strings.HasPrefix(css, "#") {
		if hex, ok := cssColors[strings.ToLower(css)]; ok {
			css = hex
		} else {
			return s.Palette.Text
		}
	}
	c, err := s.ParseHex(css)
	if err != nil || (c.A == 0 && css != "#00000000") {
		return s.Palette.Text
	}
	return c
}

var cssColors = map[string]string{
	"black": "#000000", "white": "#ffffff", "red": "#ff0000", "green": "#008000", "blue": "#0000ff",
	"yellow": "#ffff00", "orange": "#ffa500", "purple": "#800080", "pink": "#ffc0cb", "gray": "#808080",
	"grey": "#808080", "brown": "#a52a2a", "cyan": "#00ffff", "magenta": "#ff00ff", "lime": "#00ff00",
	"navy": "#000080", "teal": "#008080", "maroon": "#800000", "olive": "#808000", "silver": "#c0c0c0",
	"violet": "#ee82ee", "indigo": "#4b0082", "gold": "#ffd700", "crimson": "#dc143c", "coral": "#ff7f50",
}

var errNoServer = errors.New("no server chosen")

func tokenKey(profileID string) string { return "token/" + profileID }

// resume connects to a saved server, with the user's token.
func (a *App) resume(p settings.Profile) {
	creds := oxibooru.Credentials{}
	if p.User != "" {
		tok, err := a.opts.Secrets.Get(tokenKey(p.ID))
		if err != nil || len(tok) == 0 {
			// Signed out, or the token is gone: sign in again.
			a.connect.signInTo(p)
			return
		}
		creds = oxibooru.Credentials{User: p.User, Token: string(tok)}
	}
	a.start(p, creds)
}

// start opens a session on a profile with credentials, loading what every
// page needs.
func (a *App) start(p settings.Profile, creds oxibooru.Credentials) {
	if old := a.session(); old != nil {
		old.cancel()
	}
	cp := &a.connect
	client, err := oxibooru.New(p.API, p.Site, oxibooru.WithHTTPClient(a.opts.HTTP), oxibooru.WithCredentials(creds))
	if err != nil {
		cp.err.Set(err.Error())
		a.sess.Set(nil)
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	if a.up.profile != p.ID {
		// The queue was for another server.
		a.up = newUploads(a, p.ID)
	}
	sess := newSession(ctx, cancel, p, client)
	a.resetPages()
	a.router = newRouter("/posts")
	a.sess.Set(sess)
	cp.busy.Set(true)
	cp.err.Set("")

	type loaded struct {
		info     *oxibooru.Info
		user     *oxibooru.User
		tagCats  []oxibooru.TagCategory
		poolCats []oxibooru.PoolCategory
	}
	async(a, func(ctx context.Context, c *oxibooru.Client) (loaded, error) {
		var l loaded
		var err error
		if l.info, err = c.Info(ctx); err != nil {
			return l, err
		}
		if creds.User != "" {
			if l.user, err = c.User(ctx, creds.User, true); err != nil {
				return l, err
			}
		}
		if l.tagCats, err = c.TagCategories(ctx); err != nil {
			return l, err
		}
		if l.poolCats, err = c.PoolCategories(ctx); err != nil && oxibooru.StatusOf(err) != http.StatusForbidden {
			return l, err
		}
		return l, nil
	}, func(l loaded, err error) {
		cp.busy.Set(false)
		if err != nil {
			a.sess.Set(nil)
			cp.err.Set(err.Error())
			cp.url.Set(p.URL)
			cp.profile = p.ID
			cp.endpoint.Set(&oxibooru.Endpoint{API: p.API, Site: p.Site})
			cp.serverName.Set(p.Name)
			switch oxibooru.StatusOf(err) {
			case http.StatusUnauthorized, http.StatusForbidden:
				cp.step.Set(stepSignIn)
				cp.user.Set(p.User)
				cp.err.Set("Your sign-in has expired. Sign in again.")
				_ = a.opts.Secrets.Delete(tokenKey(p.ID))
			default:
				cp.step.Set(stepServers)
				cp.retry.Set(&p)
			}
			return
		}
		sess.info = l.info
		sess.user.Set(l.user)
		a.setTagCategories(l.tagCats)
		sess.poolCats.Set(l.poolCats)
		if l.info.Config.Name != "" && l.info.Config.Name != p.Name {
			sess.profile.Name = l.info.Config.Name
			sess.name.Set(sess.profile.Name)
			a.cfg.Update(func(st *settings.Settings) { st.PutProfile(sess.profile) })
		}
		a.cfg.Update(func(st *settings.Settings) { st.Active = p.ID })
		a.save()
		cp.reset()
		sess.ready.Set(true)
		a.flushWaiting()
	})
}

// flushWaiting opens the files and links that waited for the server or
// the PIN.
func (a *App) flushWaiting() {
	if !a.ready() {
		return
	}
	waiting := a.waiting
	a.waiting = nil
	for _, w := range waiting {
		if strings.Contains(w, "://") {
			a.OpenURL(w)
		} else {
			a.Upload(w)
		}
	}
}

// setTagCategories keeps the tag categories in their order.
func (a *App) setTagCategories(cats []oxibooru.TagCategory) {
	slices.SortStableFunc(cats, func(x, y oxibooru.TagCategory) int {
		return cmp.Or(cmp.Compare(x.Order, y.Order), strings.Compare(x.Name, y.Name))
	})
	a.session().tagCats.Set(cats)
}

// refreshCategories loads the categories again, after they changed.
func (a *App) refreshCategories() {
	type both struct {
		tags  []oxibooru.TagCategory
		pools []oxibooru.PoolCategory
	}
	async(a, func(ctx context.Context, c *oxibooru.Client) (both, error) {
		t, err := c.TagCategories(ctx)
		if err != nil {
			return both{}, err
		}
		p, err := c.PoolCategories(ctx)
		return both{t, p}, err
	}, func(b both, err error) {
		if err != nil {
			a.fail(err)
			return
		}
		a.setTagCategories(b.tags)
		a.session().poolCats.Set(b.pools)
	})
}

// signOut deletes the session's token and goes back to the servers.
func (a *App) signOut() {
	sess := a.session()
	if sess == nil {
		return
	}
	if creds := sess.client.Credentials(); creds.Token != "" {
		go sess.client.DeleteUserToken(context.WithoutCancel(sess.ctx), creds.User, creds.Token)
	}
	_ = a.opts.Secrets.Delete(tokenKey(sess.profile.ID))
	sess.cancel()
	p := sess.profile
	a.sess.Set(nil)
	a.setting(func(st *settings.Settings) { st.Active = "" })
	a.connect.signInTo(p)
}

// switchServer leaves the session for the list of servers.
func (a *App) switchServer() {
	if sess := a.session(); sess != nil {
		sess.cancel()
	}
	a.sess.Set(nil)
	a.setting(func(st *settings.Settings) { st.Active = "" })
	a.connect.reset()
}

// Connecting.

type connectStep int

const (
	stepServers connectStep = iota
	stepSignIn
)

type authMode int

const (
	modeSignIn authMode = iota
	modeRegister
	modeReset
)

type connectPage struct {
	step       *ui.Signal[connectStep]
	url        *ui.Signal[string]
	profile    string // the ID of the profile signing in again, if any
	endpoint   *ui.Signal[*oxibooru.Endpoint]
	serverName *ui.Signal[string]
	retry      *ui.Signal[*settings.Profile]

	mode       *ui.Signal[int]
	user       *ui.Signal[string]
	password   *ui.Signal[string]
	password2  *ui.Signal[string]
	email      *ui.Signal[string]
	resetToken *ui.Signal[string]
	resetSent  *ui.Signal[bool]
	newPass    *ui.Signal[string]

	busy *ui.Signal[bool]
	err  *ui.Signal[string]
}

func newConnectPage() connectPage {
	return connectPage{
		step: ui.NewSignal(stepServers), url: ui.NewSignal(""), endpoint: ui.NewSignal[*oxibooru.Endpoint](nil),
		serverName: ui.NewSignal(""), retry: ui.NewSignal[*settings.Profile](nil),
		mode: ui.NewSignal(0), user: ui.NewSignal(""), password: ui.NewSignal(""), password2: ui.NewSignal(""),
		email: ui.NewSignal(""), resetToken: ui.NewSignal(""), resetSent: ui.NewSignal(false), newPass: ui.NewSignal(""),
		busy: ui.NewSignal(false), err: ui.NewSignal(""),
	}
}

// reset goes back to the list of servers.
func (cp *connectPage) reset() {
	cp.step.Set(stepServers)
	cp.url.Set("")
	cp.profile = ""
	cp.endpoint.Set(nil)
	cp.serverName.Set("")
	cp.retry.Set(nil)
	cp.mode.Set(0)
	cp.user.Set("")
	cp.password.Set("")
	cp.password2.Set("")
	cp.email.Set("")
	cp.resetToken.Set("")
	cp.resetSent.Set(false)
	cp.newPass.Set("")
	cp.busy.Set(false)
	cp.err.Set("")
}

// signInTo asks to sign in to a saved server again.
func (cp *connectPage) signInTo(p settings.Profile) {
	cp.reset()
	cp.step.Set(stepSignIn)
	cp.url.Set(p.URL)
	cp.profile = p.ID
	cp.user.Set(p.User)
	cp.endpoint.Set(&oxibooru.Endpoint{API: p.API, Site: p.Site})
	cp.serverName.Set(p.Name)
}

func (a *App) connectView() {
	cp := &a.connect
	bar := ui.Current().TitleBar()
	ui.Show(func() bool { return a.sess.Get() != nil }, func() {
		ui.Column().Style(fill, centered, s.Gap(12)).Children(func() {
			ui.Spinner()
			ui.Text(func() string {
				sess := a.sess.Get()
				if sess == nil {
					return ""
				}
				return "Connecting to " + cmp.Or(sess.profile.Name, sess.profile.URL) + "…"
			}).Style(muted)
			ui.Button("Cancel").OnClick(a.switchServer)
		})
	}, func() {
		ui.Column().Style(fill).Children(func() {
			ui.Box().DragWindow().Style(s.Height(func() float32 { return max(bar.Get().Height, 0) }))
			ui.ScrollView().Style(grow).Children(func() {
				ui.Column().Style(s.Width(420), s.Margin(48, s.AutoMargin, 32), s.Gap(20)).Children(func() {
					ui.Column().Style(s.Gap(4), s.Align(s.Center)).Children(func() {
						ui.Icon(iconLibrary).Style(s.FontSize(40), s.TextColor(s.Palette.Accent))
						ui.Text("Maibooru").Style(s.FontSize(26), bold)
						ui.Text("Your media library on Oxibooru").Style(muted)
					})
					ui.DynamicOn(cp.step.Get, func(step connectStep) {
						switch step {
						case stepServers:
							a.serversStep()
						case stepSignIn:
							a.signInStep()
						}
					})
					ui.Show(func() bool { return cp.err.Get() != "" }, func() {
						ui.Row().Style(s.Gap(8), s.Padding(10, 12), s.Radius(radius), s.Background(s.Palette.Danger.Alpha(0.12))).Children(func() {
							ui.Icon(iconAlert).Style(s.TextColor(s.Palette.Danger))
							ui.Text(cp.err).Selectable().Style(s.Wrap(true), grow)
						})
					})
				})
			})
		})
	})
	a.confirmView()
}

func (a *App) serversStep() {
	cp := &a.connect
	profiles := ui.NewMemoFunc(func() []settings.Profile { return a.conf().Profiles }, slices.Equal)
	ui.Show(func() bool { return len(profiles.Get()) > 0 }, func() {
		card().Style(s.Gap(0), s.Padding(4)).Children(func() {
			ui.For(profiles, func(p settings.Profile) string { return p.ID }, func(p settings.Profile) {
				name := cmp.Or(p.Name, p.URL)
				ui.ButtonBase().Label("Connect to "+name).Style(
					s.Direction(s.Horizontal), s.Gap(12), s.Padding(10, 12), s.Radius(radius-2), s.Align(s.Center),
					s.Hover(s.Background(s.Palette.SurfaceHover)),
				).OnClick(func() {
					if !cp.busy.Peek() {
						a.resume(p)
					}
				}).Children(func() {
					ui.Icon(iconServer).Style(s.FontSize(20), muted)
					ui.Column().Style(grow, s.MinWidth(0)).Children(func() {
						ui.Text(name).Style(bold, oneLine)
						who := cmp.Or(p.User, "Guest")
						ui.Text(who+" · "+p.URL).Style(small, muted, oneLine)
					})
					ui.Button("").Label("Forget " + name).Tooltip("Forget this server").OnClick(func() {
						id := p.ID
						a.confirm("Forget this server?", "Maibooru forgets "+name+" and its saved searches. The server keeps everything.", "Forget", func() {
							_ = a.opts.Secrets.Delete(tokenKey(id))
							a.setting(func(st *settings.Settings) { st.RemoveProfile(id) })
						})
					}).Children(func() { ui.Icon(iconClose) })
				})
			})
		})
	})
	ui.Show(func() bool { return cp.retry.Get() != nil }, func() {
		ui.Button("Try again").OnClick(func() {
			if p := cp.retry.Peek(); p != nil {
				cp.retry.Set(nil)
				a.resume(*p)
			}
		})
	})
	card().Children(func() {
		ui.Text("Add a server").Style(bold)
		ok := func() bool { return !cp.busy.Get() && strings.TrimSpace(cp.url.Get()) != "" }
		next := func() {
			if ok() {
				a.discover()
			}
		}
		ui.TextInput(cp.url).Placeholder("https://booru.example.com").OnSubmit(next).Label("Server address").AutoFocus()
		ui.PrimaryButton("Continue").Disabled(func() bool { return !ok() }).OnClick(next)
		ui.Show(cp.busy, func() {
			ui.Row().Style(s.Gap(8)).Children(func() {
				ui.Spinner()
				ui.Text("Looking for the server…").Style(muted)
			})
		})
	})
}

func (a *App) discover() {
	cp := &a.connect
	cp.busy.Set(true)
	cp.err.Set("")
	raw := strings.TrimSpace(cp.url.Peek())
	httpClient := a.opts.HTTP
	go func() {
		ep, err := oxibooru.Discover(context.Background(), raw, oxibooru.WithHTTPClient(httpClient))
		a.post(func() {
			cp.busy.Set(false)
			if err != nil {
				cp.err.Set(err.Error())
				return
			}
			cp.endpoint.Set(ep)
			cp.serverName.Set(ep.Info.Config.Name)
			cp.profile = ""
			cp.mode.Set(int(modeSignIn))
			cp.step.Set(stepSignIn)
		})
	}()
}

func (a *App) signInStep() {
	cp := &a.connect
	ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
		iconButton(iconChevronL, "Back").Tooltip("Other servers").OnClick(func() {
			url := cp.url.Peek()
			cp.reset()
			cp.url.Set(url)
		})
		ui.Column().Style(grow, s.MinWidth(0)).Children(func() {
			ui.Text(func() string { return cmp.Or(cp.serverName.Get(), "Oxibooru") }).Style(bold, oneLine)
			ui.Text(func() string {
				if ep := cp.endpoint.Get(); ep != nil {
					return ep.Site
				}
				return ""
			}).Style(small, muted, oneLine)
		})
	})
	card().Children(func() {
		ui.Segmented(cp.mode, "Sign in", "Create account", "Reset password").FillEqually()
		ui.DynamicOn(cp.mode.Get, func(mode int) {
			switch authMode(mode) {
			case modeSignIn:
				ok := func() bool { return cp.user.Get() != "" && cp.password.Get() != "" && !cp.busy.Get() }
				submit := func() {
					if ok() {
						a.signIn(false)
					}
				}
				ui.TextInput(cp.user).Placeholder("User name").Autofill(ui.AutofillUsername).Label("User name").AutoFocus()
				ui.TextInput(cp.password).Placeholder("Password").Password(true).Autofill(ui.AutofillPassword).OnSubmit(submit).Label("Password")
				ui.PrimaryButton("Sign in").Disabled(func() bool { return !ok() }).OnClick(submit)
			case modeRegister:
				ok := func() bool {
					return cp.user.Get() != "" && cp.password.Get() != "" && cp.password.Get() == cp.password2.Get() && !cp.busy.Get()
				}
				ui.TextInput(cp.user).Placeholder("User name").Label("User name").AutoFocus()
				ui.TextInput(cp.email).Placeholder("Email (optional)").Label("Email")
				ui.TextInput(cp.password).Placeholder("Password").Password(true).Autofill(ui.AutofillNewPassword).Label("Password")
				ui.TextInput(cp.password2).Placeholder("Password again").Password(true).Label("Password again")
				ui.Show(func() bool { return cp.password2.Get() != "" && cp.password.Get() != cp.password2.Get() }, func() {
					ui.Text("The passwords differ.").Style(small, s.TextColor(s.Palette.Danger))
				})
				ui.Row().Style(s.Gap(4), s.Wrap(true)).Children(func() {
					ui.Text("Creating an account, you agree to the server's").Style(small, muted)
					site := ""
					if ep := cp.endpoint.Peek(); ep != nil {
						site = ep.Site
					}
					ui.Link("Terms of Service", strings.TrimSuffix(site, "/")+"/help/tos").Style(small)
				})
				ui.PrimaryButton("Create account").Disabled(func() bool { return !ok() }).OnClick(func() {
					if ok() {
						a.signIn(true)
					}
				})
			case modeReset:
				a.resetView()
			}
		})
		ui.Show(cp.busy, func() { ui.Spinner() })
	})
	ui.Button("Continue as guest").Disabled(cp.busy).OnClick(func() {
		ep := cp.endpoint.Peek()
		if ep == nil {
			return
		}
		p := settings.Profile{ID: cp.profile, Name: cp.serverName.Peek(), URL: cmp.Or(cp.url.Peek(), ep.Site), API: ep.API, Site: ep.Site}
		a.cfg.Update(func(st *settings.Settings) { p.ID = st.PutProfile(p) })
		a.save()
		a.start(p, oxibooru.Credentials{})
	})
}

func (a *App) resetView() {
	cp := &a.connect
	ui.Show(func() bool { return cp.newPass.Get() != "" }, func() {
		ui.Text("Your new password:").Style(muted)
		ui.Text(cp.newPass).Selectable().Style(bold, s.FontSize(18))
		ui.Text("Sign in with it, then change it in your account.").Style(small, muted, s.Wrap(true))
		ui.Button("Copy").OnClick(func() { a.copyText(cp.newPass.Peek()) })
	}, func() {
		ui.TextInput(cp.user).Placeholder("User name or email").Label("User name or email").AutoFocus()
		ui.Show(cp.resetSent, func() {
			ui.Text("Paste the token from the link the server mailed you.").Style(small, muted, s.Wrap(true))
			ui.TextInput(cp.resetToken).Placeholder("Token").Label("Token")
			ui.PrimaryButton("Reset password").Disabled(func() bool { return cp.resetToken.Get() == "" || cp.busy.Get() }).OnClick(a.confirmReset)
		}, func() {
			ui.Text("The server mails you a link with a token.").Style(small, muted)
			ui.PrimaryButton("Send the link").Disabled(func() bool { return cp.user.Get() == "" || cp.busy.Get() }).OnClick(a.requestReset)
		})
	})
}

func (a *App) anonymousClient() (*oxibooru.Client, error) {
	ep := a.connect.endpoint.Peek()
	if ep == nil {
		return nil, errNoServer
	}
	return oxibooru.New(ep.API, ep.Site, oxibooru.WithHTTPClient(a.opts.HTTP))
}

func (a *App) requestReset() {
	cp := &a.connect
	client, err := a.anonymousClient()
	if err != nil {
		cp.err.Set(err.Error())
		return
	}
	cp.busy.Set(true)
	cp.err.Set("")
	who := strings.TrimSpace(cp.user.Peek())
	go func() {
		err := client.RequestPasswordReset(context.Background(), who)
		a.post(func() {
			cp.busy.Set(false)
			if err != nil {
				cp.err.Set(err.Error())
				return
			}
			cp.resetSent.Set(true)
		})
	}()
}

func (a *App) confirmReset() {
	cp := &a.connect
	client, err := a.anonymousClient()
	if err != nil {
		cp.err.Set(err.Error())
		return
	}
	cp.busy.Set(true)
	cp.err.Set("")
	who, tok := strings.TrimSpace(cp.user.Peek()), strings.TrimSpace(cp.resetToken.Peek())
	if i := strings.LastIndex(tok, ":"); i >= 0 {
		// The link reads password-reset/<name>:<token>.
		tok = tok[i+1:]
	}
	go func() {
		pass, err := client.ConfirmPasswordReset(context.Background(), who, tok)
		a.post(func() {
			cp.busy.Set(false)
			if err != nil {
				cp.err.Set(err.Error())
				return
			}
			cp.newPass.Set(pass)
		})
	}()
}

// signIn signs in with the password typed, creating the account first when
// register, then keeps a token in its place.
func (a *App) signIn(register bool) {
	cp := &a.connect
	client, err := a.anonymousClient()
	if err != nil {
		cp.err.Set(err.Error())
		return
	}
	cp.busy.Set(true)
	cp.err.Set("")
	user, pass, email := strings.TrimSpace(cp.user.Peek()), cp.password.Peek(), strings.TrimSpace(cp.email.Peek())
	go func() {
		ctx := context.Background()
		var err error
		if register {
			f := oxibooru.UserFields{Name: &user, Password: &pass}
			if email != "" {
				f.Email = &email
			}
			_, err = client.CreateUser(ctx, f)
		}
		var tok *oxibooru.UserToken
		if err == nil {
			client.SetCredentials(oxibooru.Credentials{User: user, Password: pass})
			var me *oxibooru.User
			if me, err = client.User(ctx, user, true); err == nil {
				user = me.Name
				tok, err = client.CreateUserToken(ctx, user, oxibooru.TokenFields{Enabled: new(true), Note: new(tokenNote())})
			}
		}
		a.post(func() {
			cp.busy.Set(false)
			if err != nil {
				if oxibooru.StatusOf(err) == http.StatusUnauthorized {
					cp.err.Set("The user name or the password is wrong.")
				} else {
					cp.err.Set(err.Error())
				}
				return
			}
			ep := cp.endpoint.Peek()
			p := settings.Profile{ID: cp.profile, Name: cp.serverName.Peek(), URL: cmp.Or(cp.url.Peek(), ep.Site), API: ep.API, Site: ep.Site, User: user}
			a.cfg.Update(func(st *settings.Settings) { p.ID = st.PutProfile(p) })
			a.save()
			if err := a.opts.Secrets.Set(tokenKey(p.ID), []byte(tok.Token)); err != nil {
				a.toast("The system keeps no secrets here: you will sign in again next time.")
			}
			cp.password.Set("")
			cp.password2.Set("")
			a.start(p, oxibooru.Credentials{User: user, Token: tok.Token})
		})
	}()
}

// tokenNote names the tokens Maibooru makes, as the server lists them.
func tokenNote() string {
	host, _ := os.Hostname()
	if host == "" {
		return "Maibooru"
	}
	return "Maibooru on " + host
}

// card is a panel of the surface color.
func card() ui.Element {
	return ui.Column().Style(s.Gap(12), s.Padding(16), s.Radius(radius+4), s.Background(s.Palette.Surface),
		s.BorderWidth(1), s.BorderColor(s.Palette.Border))
}
