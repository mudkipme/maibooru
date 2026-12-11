package gui

import (
	"context"
	"net/url"
	"os"
	"slices"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/netimage"
	"github.com/mudkipme/maibooru/internal/oxibooru"
	"github.com/mudkipme/maibooru/internal/settings"
)

type usersPage struct {
	search *ui.Signal[string]
	pg     *pager[oxibooru.User]
	row    *ui.Signal[string]
}

func newUsersPage() *usersPage {
	return &usersPage{
		search: ui.NewSignal(""),
		pg: newPager(func(ctx context.Context, cl *oxibooru.Client, s oxibooru.Search) (*oxibooru.Page[oxibooru.User], error) {
			return cl.Users(ctx, s)
		}),
		row: ui.NewSignal(""),
	}
}

func (up *usersPage) reload(a *App) { up.pg.reload(a) }

func (up *usersPage) query() string {
	q := strings.TrimSpace(up.search.Get())
	if q != "" && !strings.ContainsAny(q, "*:") {
		q = "*" + oxibooru.Escape(q) + "*"
	}
	return strings.TrimSpace(q + " sort:name")
}

func (a *App) usersView() {
	up := a.users
	sess := a.session()
	ui.Watch(up.query, func(q, _ string) { up.pg.search(a, q) })
	up.pg.follow(a)
	ui.Column().Style(fill).Children(func() {
		ui.Row().Style(s.Padding(8, 12), s.Gap(8), s.Align(s.Center), s.BorderWidth(s.Pad(0, 0, 1, 0)), s.BorderColor(s.Palette.Border)).Children(func() {
			ui.TextInput(up.search).Placeholder("Find users").Search().Label("Find users").Style(s.Width(240))
			syntaxHelp(userSyntax, up.search)
			ui.Spacer()
			ui.Text(func() string { return pluralize(up.pg.total.Get(), "user", "users") }).Style(muted, oneLine)
		})
		ui.Show(func() bool { return up.pg.err.Get() != nil && len(up.pg.items.Get()) == 0 }, func() {
			ui.Text(func() string {
				if err := up.pg.err.Get(); err != nil {
					return err.Error()
				}
				return ""
			}).Style(s.TextColor(s.Palette.Danger), s.Padding(16))
		}, func() {
			cols := []ui.TableColumn{
				{Title: "Name", MinWidth: 160},
				{Title: "Rank", Width: 120},
				{Title: "Uploads", Width: 90, Align: s.End},
				{Title: "Comments", Width: 90, Align: s.End},
				{Title: "Joined", Width: 120},
				{Title: "Last Seen", Width: 120},
			}
			userName := func(u oxibooru.User) string { return u.Name }
			ui.Table(up.pg.items, userName, cols, func(u oxibooru.User, col int) {
				switch col {
				case 0:
					ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
						avatar(func() string { return u.Name }, netimage.Load(sess.client.DataURL(u.AvatarURL), netimage.Options{MaxSide: 64}), 22)
						ui.Text(u.Name).Style(oneLine)
					})
				case 1:
					ui.Text(string(u.Rank)).Style(muted)
				case 2:
					ui.Text(formatCount(u.UploadedPostCount)).Style(tnum)
				case 3:
					ui.Text(formatCount(u.CommentCount)).Style(tnum)
				case 4:
					ui.Text(formatTime(u.CreationTime)).Style(muted)
				case 5:
					ui.Text(formatTime(u.LastLoginTime)).Style(muted)
				}
			}).Select(up.row).RowLabel(userName).OnActivate(func(u oxibooru.User) {
				a.router.Push("/user/" + url.PathEscape(u.Name))
			}).Label("Users").Style(grow, s.Width(s.Fill)).TrackScroll(up.pg.scroll)
		})
	})
}

// accountPage is the page of a user: theirs, or the account of the user
// signed in, which they edit.
type accountPage struct {
	name string
	user *ui.Signal[*oxibooru.User]
	err  *ui.Signal[error]
	gen  int

	newName  *ui.Signal[string]
	email    *ui.Signal[string]
	password *ui.Signal[string]
	rank     *ui.Signal[string]
	busy     *ui.Signal[bool]

	tokens       *ui.Signal[[]oxibooru.UserToken]
	tokensErr    *ui.Signal[error]
	tokenNote    *ui.Signal[string]
	tokenExpires *ui.Signal[string]
	newToken     *ui.Signal[string]
}

func newAccountPage(name string) *accountPage {
	return &accountPage{
		name:         name,
		user:         ui.NewSignal[*oxibooru.User](nil),
		err:          ui.NewSignal[error](nil),
		newName:      ui.NewSignal(""),
		email:        ui.NewSignal(""),
		password:     ui.NewSignal(""),
		rank:         ui.NewSignal(""),
		busy:         ui.NewSignal(false),
		tokens:       ui.NewSignalFunc[[]oxibooru.UserToken](nil, nil),
		tokensErr:    ui.NewSignal[error](nil),
		tokenNote:    ui.NewSignal(""),
		tokenExpires: ui.NewSignal(tokenLifetimes[0].label),
		newToken:     ui.NewSignal(""),
	}
}

func (ap *accountPage) load(a *App) {
	ap.gen++
	gen, name := ap.gen, ap.name
	async(a, func(ctx context.Context, cl *oxibooru.Client) (*oxibooru.User, error) {
		return cl.User(ctx, name, false)
	}, func(u *oxibooru.User, err error) {
		if gen != ap.gen {
			return
		}
		ap.err.Set(err)
		if err == nil {
			ap.setUser(u)
		}
	})
	sess := a.session()
	if sess.isMe(name) && sess.can("user_token_list_self") || sess.can("user_token_list_any") {
		ap.loadTokens(a)
	}
}

func (ap *accountPage) setUser(u *oxibooru.User) {
	ap.user.Set(u)
	ap.newName.Set(u.Name)
	ap.rank.Set(string(u.Rank))
	ap.password.Set("")
	email := ""
	if u.Email.Value != nil {
		email = *u.Email.Value
	}
	ap.email.Set(email)
}

func (ap *accountPage) loadTokens(a *App) {
	name := ap.name
	async(a, func(ctx context.Context, cl *oxibooru.Client) ([]oxibooru.UserToken, error) {
		return cl.UserTokens(ctx, name)
	}, func(tokens []oxibooru.UserToken, err error) {
		if name != ap.name {
			return
		}
		ap.tokens.Set(tokens)
		ap.tokensErr.Set(err)
	})
}

// userChanged shows a user as the server returned them, on their page and
// as the user signed in.
func (a *App) userChanged(ap *accountPage, u *oxibooru.User) {
	ap.setUser(u)
	if sess := a.session(); sess.isMe(u.Name) {
		sess.user.Set(u)
	}
}

func (a *App) userView(name string) {
	ap := newAccountPage(name)
	a.account = ap
	ap.load(a)
	ui.DynamicOn(ap.user.Get, func(u *oxibooru.User) {
		if u == nil {
			ui.Column().Style(fill, centered).Children(func() {
				ui.Show(func() bool { return ap.err.Get() != nil }, func() {
					ui.Text(func() string {
						if err := ap.err.Get(); err != nil {
							return err.Error()
						}
						return ""
					}).Style(s.TextColor(s.Palette.Danger))
				}, func() { ui.Spinner() })
			})
			return
		}
		a.userPage(ap, u)
	})
}

func (a *App) userPage(ap *accountPage, u *oxibooru.User) {
	sess := a.session()
	me := sess.isMe(u.Name)
	self := func(priv string) bool {
		if me {
			return sess.can("user_edit_self_" + priv)
		}
		return sess.can("user_edit_any_" + priv)
	}
	ui.ScrollView().Style(fill).Children(func() {
		ui.Column().Style(s.Padding(24), s.Gap(22), s.MaxWidth(720)).Children(func() {
			ui.Row().Style(s.Gap(16), s.Align(s.Center)).Children(func() {
				avatar(func() string { return u.Name }, netimage.Load(sess.client.DataURL(u.AvatarURL), netimage.Options{MaxSide: 256}), 72)
				ui.Column().Style(s.Gap(4), grow).Children(func() {
					ui.Text(u.Name).Style(s.FontSize(22), bold)
					ui.Text(string(u.Rank) + " · joined " + formatTime(u.CreationTime) + " · last seen " + formatTime(u.LastLoginTime)).Style(muted)
				})
				if self("avatar") {
					ui.Column().Style(s.Gap(6), s.Align(s.End)).Children(func() {
						ui.Button("Change Picture…").OnClick(func() { a.changeAvatar(ap, u) })
						if u.AvatarStyle != "gravatar" {
							ui.Link("Use Gravatar", "").OnClick(func() { a.useGravatar(ap, u) }).Style(s.FontSize(12))
						}
					})
				}
			})
			ui.Row().Style(s.Gap(10), s.Wrap(true)).Children(func() {
				stat := func(label string, n int, q string) {
					b := ui.ButtonBase().Label(label).Style(s.Padding(10, 16), s.Radius(radius+2), s.Background(s.Palette.Surface),
						s.Hover(s.Background(s.Palette.SurfaceHover)), s.BorderWidth(1), s.BorderColor(s.Palette.Border), s.Gap(2))
					b.Children(func() {
						ui.Text(formatCount(n)).Style(s.FontSize(20), bold, tnum)
						ui.Text(label).Style(small, muted)
					})
					if q != "" {
						b.OnClick(func() { a.router.Push(postsURL(q)) })
					}
				}
				stat("Uploads", u.UploadedPostCount, "uploader:"+oxibooru.Escape(u.Name))
				stat("Favorites", u.FavoritePostCount, "fav:"+oxibooru.Escape(u.Name))
				stat("Comments", u.CommentCount, "comment:"+oxibooru.Escape(u.Name))
				mine := func(q string) string {
					if me {
						return q
					}
					return ""
				}
				if !u.LikedPostCount.Hidden {
					stat("Liked", u.LikedPostCount.Value, mine("special:liked"))
				}
				if !u.DislikedPostCount.Hidden {
					stat("Disliked", u.DislikedPostCount.Value, mine("special:disliked"))
				}
			})
			if self("name") || self("email") || self("pass") || self("rank") {
				a.userEditor(ap, u, self)
			}
			if me && sess.can("user_token_list_self") || sess.can("user_token_list_any") {
				a.tokensView(ap, u)
			}
			if me && sess.can("user_delete_self") || !me && sess.can("user_delete_any") {
				section("Delete Account", func() {
					ui.Button("Delete Account…").Style(s.TextColor(s.Palette.Danger)).OnClick(func() {
						target := *u
						a.confirm("Delete the account "+target.Name+"?", "Their posts stay. This can't be undone.", "Delete", func() {
							a.do(func(ctx context.Context, cl *oxibooru.Client) error {
								return cl.DeleteUser(ctx, target.Name, target.Version)
							}, func() {
								if me {
									a.switchServer()
									return
								}
								a.users.pg.reload(a)
								a.router.Replace("/users")
							})
						})
					})
				})
			}
		})
	})
}

func (a *App) userEditor(ap *accountPage, u *oxibooru.User, can func(string) bool) {
	sess := a.session()
	section("Account", func() {
		card().Children(func() {
			ui.Form(func() {
				if can("name") {
					ui.Field("Name", func() { ui.TextInput(ap.newName).Style(s.Width(300)) })
				}
				if can("email") && !u.Email.Hidden {
					ui.Field("Email", func() { ui.TextInput(ap.email).Style(s.Width(300)) })
				}
				if can("pass") {
					ui.Field("New password", func() {
						ui.TextInput(ap.password).Password(true).Placeholder("Unchanged").Autofill(ui.AutofillNewPassword).Style(s.Width(300))
					})
				}
				if can("rank") {
					var ranks []string
					for _, r := range oxibooru.Ranks[1:] {
						if r != oxibooru.Nobody && r.Level() <= sess.rank().Level() {
							ranks = append(ranks, string(r))
						}
					}
					ui.Field("Rank", func() { ui.Select(ap.rank, ranks).Style(s.Width(300)) })
				}
			})
			ui.Row().Style(s.Justify(s.End)).Children(func() {
				ui.PrimaryButton("Save").Disabled(ap.busy.Get).OnClick(func() { a.saveUser(ap, u) })
			})
		})
	})
}

func (a *App) saveUser(ap *accountPage, u *oxibooru.User) {
	f := oxibooru.UserFields{Version: u.Version}
	if n := strings.TrimSpace(ap.newName.Peek()); n != "" && n != u.Name {
		f.Name = &n
	}
	old := ""
	if u.Email.Value != nil {
		old = *u.Email.Value
	}
	if e := strings.TrimSpace(ap.email.Peek()); e != old && !u.Email.Hidden {
		f.Email = &e
	}
	if p := ap.password.Peek(); p != "" {
		f.Password = &p
	}
	if r := oxibooru.Rank(ap.rank.Peek()); r != u.Rank && r != "" {
		f.Rank = &r
	}
	ap.busy.Set(true)
	sess := a.session()
	name, me := u.Name, sess.isMe(u.Name)
	async(a, func(ctx context.Context, cl *oxibooru.Client) (*oxibooru.User, error) {
		return cl.UpdateUser(ctx, name, f)
	}, func(nu *oxibooru.User, err error) {
		ap.busy.Set(false)
		if err != nil {
			a.fail(err)
			return
		}
		a.userChanged(ap, nu)
		a.toast("Saved")
		if me && nu.Name != name {
			// The token belongs to the new name now.
			creds := sess.client.Credentials()
			creds.User = nu.Name
			sess.client.SetCredentials(creds)
			sess.profile.User = nu.Name
			a.setting(func(st *settings.Settings) { st.PutProfile(sess.profile) })
		}
		if nu.Name != name {
			ap.name = nu.Name
			a.router.Replace("/user/" + url.PathEscape(nu.Name))
		}
	})
}

// useGravatar shows the picture Gravatar has for the user's email.
func (a *App) useGravatar(ap *accountPage, u *oxibooru.User) {
	name, version, style := u.Name, u.Version, "gravatar"
	async(a, func(ctx context.Context, cl *oxibooru.Client) (*oxibooru.User, error) {
		return cl.UpdateUser(ctx, name, oxibooru.UserFields{Version: version, AvatarStyle: &style})
	}, func(nu *oxibooru.User, err error) {
		if err != nil {
			a.fail(err)
			return
		}
		a.userChanged(ap, nu)
	})
}

// changeAvatar uploads a picture as the user's avatar.
func (a *App) changeAvatar(ap *accountPage, u *oxibooru.User) {
	desk := a.opts.Desktop
	if desk == nil {
		return
	}
	name, version := u.Name, u.Version
	go func() {
		files, err := desk.OpenFiles()
		if err != nil || len(files) == 0 {
			a.post(func() { a.fail(err) })
			return
		}
		path := files[0]
		a.post(func() {
			async(a, func(ctx context.Context, cl *oxibooru.Client) (*oxibooru.User, error) {
				f, err := os.Open(path)
				if err != nil {
					return nil, err
				}
				defer f.Close()
				info, err := f.Stat()
				if err != nil {
					return nil, err
				}
				token, err := cl.Upload(ctx, path, f, info.Size(), nil)
				if err != nil {
					return nil, err
				}
				style := "manual"
				return cl.UpdateUser(ctx, name, oxibooru.UserFields{Version: version, AvatarStyle: &style, AvatarToken: token})
			}, func(nu *oxibooru.User, err error) {
				if err != nil {
					a.fail(err)
					return
				}
				netimage.Forget(a.session().client.DataURL(nu.AvatarURL))
				a.userChanged(ap, nu)
			})
		})
	}()
}

var tokenLifetimes = []struct {
	label string
	d     time.Duration
}{{"Never expires", 0}, {"1 week", 7 * 24 * time.Hour}, {"1 month", 30 * 24 * time.Hour}, {"1 year", 365 * 24 * time.Hour}}

func (a *App) tokensView(ap *accountPage, u *oxibooru.User) {
	sess := a.session()
	me := sess.isMe(u.Name)
	current := sess.client.Credentials().Token
	edit := me && sess.can("user_token_edit_self") || sess.can("user_token_edit_any")
	del := me && sess.can("user_token_delete_self") || sess.can("user_token_delete_any")
	updated := func(_ *oxibooru.UserToken, err error) {
		if err != nil {
			a.fail(err)
		}
		ap.loadTokens(a)
	}
	section("Tokens", func() {
		ui.Text("Tokens sign apps in for " + u.Name + " without the password.").Style(muted)
		ui.Show(func() bool { return ap.tokensErr.Get() != nil }, func() {
			ui.Text(func() string {
				if err := ap.tokensErr.Get(); err != nil {
					return err.Error()
				}
				return ""
			}).Style(s.TextColor(s.Palette.Danger))
		})
		card().Style(s.Gap(0), s.Padding(0)).Children(func() {
			ui.Show(func() bool { return len(ap.tokens.Get()) == 0 }, func() {
				ui.Text("No tokens").Style(muted, s.Padding(12))
			})
			ui.For(ap.tokens, func(t oxibooru.UserToken) string { return t.Token + "@" + t.LastEditTime.String() }, func(tok oxibooru.UserToken) {
				ui.Row().Style(s.Padding(10, 14), s.Gap(10), s.Align(s.Center), s.BorderWidth(s.Pad(0, 0, 1, 0)), s.BorderColor(s.Palette.Border)).Children(func() {
					ui.Icon(iconKey).Style(muted)
					ui.Column().Style(grow, s.MinWidth(0)).Children(func() {
						note := ui.NewSignal(tok.Note)
						ui.Watch(note.Get, func(n, _ string) {
							if n == tok.Note {
								return
							}
							name, token, version := u.Name, tok.Token, tok.Version
							async(a, func(ctx context.Context, cl *oxibooru.Client) (*oxibooru.UserToken, error) {
								return cl.UpdateUserToken(ctx, name, token, oxibooru.TokenFields{Version: version, Note: &n})
							}, updated)
						})
						ui.EditableText(note).Label("Note of the token").Disabled(!edit)
						if tok.Token == current {
							ui.Text("This app").Style(s.FontSize(11), s.TextColor(s.Palette.Accent))
						}
						meta := "made " + formatTime(tok.CreationTime) + " · used " + formatTime(tok.LastUsageTime)
						if tok.ExpirationTime != nil {
							meta += " · expires " + tok.ExpirationTime.Local().Format("Jan 2, 2006")
						}
						ui.Text(meta).Style(small, muted, oneLine)
					})
					on := ui.NewSignal(tok.Enabled)
					ui.Watch(on.Get, func(v, _ bool) {
						if v == tok.Enabled {
							return
						}
						name, token, version := u.Name, tok.Token, tok.Version
						async(a, func(ctx context.Context, cl *oxibooru.Client) (*oxibooru.UserToken, error) {
							return cl.UpdateUserToken(ctx, name, token, oxibooru.TokenFields{Version: version, Enabled: &v})
						}, updated)
					})
					ui.Switch(on, "").Label("Enabled").Disabled(!edit || tok.Token == current)
					if del && tok.Token == current {
						iconButton(iconLogout, "Delete token and sign out").OnClick(func() {
							a.confirm("Delete this app's token?", "Maibooru signs out.", "Delete and Sign Out", a.signOut)
						})
					} else if del {
						iconButton(iconTrash, "Delete token").Tooltip("Delete").OnClick(func() {
							name, token := u.Name, tok.Token
							a.confirm("Delete this token?", "Apps signed in with it are signed out.", "Delete", func() {
								a.do(func(ctx context.Context, cl *oxibooru.Client) error {
									return cl.DeleteUserToken(ctx, name, token)
								}, func() { ap.loadTokens(a) })
							})
						})
					}
				})
			})
		})
		if me && sess.can("user_token_create_self") || sess.can("user_token_create_any") {
			labels := make([]string, len(tokenLifetimes))
			for i, l := range tokenLifetimes {
				labels[i] = l.label
			}
			ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
				ui.TextInput(ap.tokenNote).Placeholder("What it's for").Label("Note of the new token").Style(s.Width(220))
				ui.Select(ap.tokenExpires, labels).Label("Lifetime")
				ui.Button("Make Token").OnClick(func() {
					name, note := u.Name, strings.TrimSpace(ap.tokenNote.Peek())
					f := oxibooru.TokenFields{Enabled: new(true)}
					if note != "" {
						f.Note = &note
					}
					if i := slices.Index(labels, ap.tokenExpires.Peek()); i > 0 {
						exp := time.Now().Add(tokenLifetimes[i].d).UTC()
						f.ExpirationTime = &exp
					}
					async(a, func(ctx context.Context, cl *oxibooru.Client) (*oxibooru.UserToken, error) {
						return cl.CreateUserToken(ctx, name, f)
					}, func(tok *oxibooru.UserToken, err error) {
						if err != nil {
							a.fail(err)
							return
						}
						ap.newToken.Set(tok.Token)
						ap.tokenNote.Set("")
						ap.loadTokens(a)
					})
				})
			})
			ui.Show(func() bool { return ap.newToken.Get() != "" }, func() {
				ui.Row().Style(s.Gap(8), s.Padding(10, 12), s.Radius(radius), s.Background(s.Palette.Success.Alpha(0.12)), s.Align(s.Center)).Children(func() {
					ui.Text(ap.newToken.Get).Selectable().Style(grow, tnum)
					ui.Button("Copy").OnClick(func() { a.copyText(ap.newToken.Peek()) })
				})
			})
		}
	})
}
