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

// overview is what the home page shows of the server.
type overview struct {
	info   *oxibooru.Info
	recent []oxibooru.Post
	tags   []oxibooru.Tag
}

// homePage is the overview of the server and the library.
type homePage struct {
	loaded bool
	ov     *ui.Signal[*overview]
	err    *ui.Signal[error]
}

func newHomePage() *homePage {
	return &homePage{ov: ui.NewSignal[*overview](nil), err: ui.NewSignal[error](nil)}
}

// stale has the overview load again when it next shows.
func (h *homePage) stale() { h.loaded = false }

func (h *homePage) reload(a *App) {
	h.loaded = true
	sess := a.session()
	async(a, func(ctx context.Context, cl *oxibooru.Client) (*overview, error) {
		o := &overview{}
		var err error
		if o.info, err = cl.Info(ctx); err != nil {
			return nil, err
		}
		page, err := cl.Posts(ctx, oxibooru.Search{Limit: 24, Fields: []string{"id", "thumbnailUrl", "type", "safety"}})
		if err != nil {
			return nil, err
		}
		o.recent = page.Results
		if sess.can("tag_list") {
			tags, err := cl.Tags(ctx, oxibooru.Search{Query: "usages:1.. sort:usages", Limit: 40, Fields: []string{"names", "category", "usages"}})
			if err == nil {
				o.tags = tags.Results
			}
		}
		return o, nil
	}, func(o *overview, err error) {
		h.err.Set(err)
		if err == nil {
			h.ov.Set(o)
			sess.info.PostCount, sess.info.DiskUsage = o.info.PostCount, o.info.DiskUsage
		}
	})
}

func (a *App) homeView(r *ui.Route) {
	h := a.home
	sess := a.session()
	ui.Watch(r.Active, func(active, _ bool) {
		if active && !h.loaded {
			h.reload(a)
		}
	})
	tile := func(label string, value func() string, to string) {
		b := ui.ButtonBase().Label(label).Style(s.Gap(2), s.Padding(14, 18), s.MinWidth(150), s.Radius(radius+4),
			s.Background(s.Palette.Surface), s.BorderWidth(1), s.BorderColor(s.Palette.Border),
			s.When(to != "", s.Hover(s.Background(s.Palette.SurfaceHover))))
		b.Children(func() {
			ui.Text(value).Style(s.FontSize(22), bold, tnum)
			ui.Text(label).Style(small, muted)
		})
		if to != "" {
			b.OnClick(func() { a.router.Push(to) })
		}
	}
	info := func() *oxibooru.Info {
		if o := h.ov.Get(); o != nil {
			return o.info
		}
		return sess.info
	}
	ui.ScrollView().Style(fill).Children(func() {
		ui.Column().Style(s.Padding(24, 28), s.Gap(24)).Children(func() {
			ui.Column().Style(s.Gap(4)).Children(func() {
				ui.Text(func() string {
					if u := sess.user.Get(); u != nil {
						return "Welcome back, " + u.Name
					}
					return "Welcome"
				}).Style(s.FontSize(24), bold)
				ui.Text(cmpOr(sess.profile.Name, "Oxibooru") + " · " + sess.profile.URL).Style(muted)
			})
			ui.Show(func() bool { return h.err.Get() != nil }, func() {
				ui.Text(func() string {
					if err := h.err.Get(); err != nil {
						return err.Error()
					}
					return ""
				}).Style(s.TextColor(s.Palette.Danger))
			})
			ui.Row().Style(s.Gap(12), s.Wrap(true)).Children(func() {
				tile("Posts", func() string { return formatCount(info().PostCount) }, "/posts")
				tile("Disk Used", func() string { return formatBytes(info().DiskUsage) }, "")
				ui.DynamicOn(sess.user.Get, func(u *oxibooru.User) {
					if u != nil {
						tile("Your Uploads", func() string { return formatCount(u.UploadedPostCount) }, postsURL("uploader:"+oxibooru.Escape(u.Name)))
						tile("Your Favorites", func() string { return formatCount(u.FavoritePostCount) }, postsURL("special:fav"))
					}
				})
				ui.Show(func() bool { return a.up.pendingCount() > 0 }, func() {
					tile("Waiting to Upload", func() string { return formatCount(a.up.pendingCount()) }, "/uploads")
				})
			})
			ui.DynamicOn(h.ov.Get, func(o *overview) {
				if o == nil {
					return
				}
				if len(o.recent) > 0 {
					section("Latest Posts", func() {
						ui.Row().Style(s.Gap(8), s.Wrap(true)).Children(func() {
							for _, p := range o.recent {
								ui.ButtonBase().Label("Post "+strconv.FormatInt(p.ID, 10)).
									Style(s.Size(112, 112), s.Radius(radius), s.Overflow(s.Clip), s.Background(s.Palette.Surface)).
									OnClick(func() { a.openPost(nil, p.ID) }).
									Children(func() {
										netimage.Image(sess.client.DataURL(p.ThumbnailURL), netimage.Options{MaxSide: 240}).Style(fill)
									})
							}
						})
						ui.Link("All posts →", "/posts")
					})
				}
				if fp := o.info.FeaturedPost; fp != nil {
					section("Featured", func() {
						ui.Row().Style(s.Gap(16), s.Align(s.Center)).Children(func() {
							ui.ButtonBase().Label("Featured post").
								Style(s.Size(200, 200), s.Radius(radius+2), s.Overflow(s.Clip), s.Background(s.Palette.Surface)).
								OnClick(func() { a.openPost(nil, fp.ID) }).
								Children(func() {
									netimage.Image(sess.client.DataURL(fp.ThumbnailURL), netimage.Options{MaxSide: 400}).Style(fill)
								})
							ui.Column().Style(s.Gap(4)).Children(func() {
								ui.Text("Post " + strconv.FormatInt(fp.ID, 10)).Style(bold)
								by := ""
								if o.info.FeaturingUser != "" {
									by = " by " + o.info.FeaturingUser
								}
								ui.Text("Featured " + formatTime(o.info.FeaturingTime) + by).Style(muted)
							})
						})
					})
				}
				if len(o.tags) > 0 {
					section("Popular Tags", func() {
						ui.Row().Style(s.Gap(6), s.Wrap(true)).Children(func() {
							for _, tag := range o.tags {
								ui.Link(a.tagLabel(tag.Name())+" "+formatCount(tag.Usages), postsURL(tagQuery(tag.Name()))).
									Style(s.TextColor(func() s.Color { return sess.tagColor(tag.Category) }), s.FontSize(13))
							}
						})
					})
				}
			})
			saved := a.cfg.SelectFunc(func(st *settings.Settings) []settings.SavedSearch { return st.Saved[sess.profile.ID] }, slices.Equal)
			ui.Show(func() bool { return len(saved.Get()) > 0 }, func() {
				section("Saved Searches", func() {
					ui.Row().Style(s.Gap(8), s.Wrap(true)).Children(func() {
						ui.For(saved, func(ss settings.SavedSearch) string { return ss.Name + "\x00" + ss.Query }, func(ss settings.SavedSearch) {
							ui.Button(ss.Name).Tooltip(ss.Query).OnClick(func() { a.router.Push(postsURL(ss.Query)) })
						})
					})
				})
			})
		})
	})
}

type commentsPage struct {
	search *ui.Signal[string]
	pg     *pager[oxibooru.Comment]
}

func newCommentsPage() *commentsPage {
	cp := &commentsPage{
		search: ui.NewSignal(""),
		pg: newPager(func(ctx context.Context, cl *oxibooru.Client, s oxibooru.Search) (*oxibooru.Page[oxibooru.Comment], error) {
			return cl.Comments(ctx, s)
		}),
	}
	cp.pg.limit = 30
	return cp
}

func (cp *commentsPage) reload(a *App) { cp.pg.reload(a) }

func (cp *commentsPage) query() string {
	q := strings.TrimSpace(cp.search.Get())
	if q != "" && !strings.ContainsAny(q, "*:") {
		q = "*" + oxibooru.Escape(q) + "*"
	}
	return strings.TrimSpace(q + " sort:creation-date")
}

func (a *App) commentsView() {
	cp := a.comms
	ui.Watch(cp.query, func(q, _ string) { cp.pg.search(a, q) })
	cp.pg.follow(a)
	ui.Column().Style(fill).Children(func() {
		ui.Row().Style(s.Padding(8, 12), s.Gap(8), s.Align(s.Center), s.BorderWidth(s.Pad(0, 0, 1, 0)), s.BorderColor(s.Palette.Border)).Children(func() {
			ui.TextInput(cp.search).Search().Placeholder("Find comments").Label("Find comments").Style(s.Width(240))
			syntaxHelp(commentSyntax, cp.search)
			ui.Spacer()
			ui.Text(func() string { return pluralize(cp.pg.total.Get(), "comment", "comments") }).Style(muted, oneLine)
		})
		ui.Show(func() bool { return cp.pg.err.Get() != nil && len(cp.pg.items.Get()) == 0 }, func() {
			ui.Text(func() string {
				if err := cp.pg.err.Get(); err != nil {
					return err.Error()
				}
				return ""
			}).Style(s.TextColor(s.Palette.Danger), s.Padding(16))
		}, func() {
			key := func(cm oxibooru.Comment) string { return fmt.Sprint(cm.ID, "@", cm.Version) }
			ui.List(cp.pg.items, key, func(cm oxibooru.Comment, _ ui.ListRow) {
				ui.Row().Style(s.Padding(12, 16), s.Gap(14), s.BorderWidth(s.Pad(0, 0, 1, 0)), s.BorderColor(s.Palette.Border)).Children(func() {
					ui.ButtonBase().Label("Post "+strconv.FormatInt(cm.PostID, 10)).
						Style(s.Size(72, 72), s.Radius(radius), s.Overflow(s.Clip), s.Background(s.Palette.Surface), centered).
						OnClick(func() { a.openPost(nil, cm.PostID) }).
						Children(func() {
							ui.Text("#" + strconv.FormatInt(cm.PostID, 10)).Style(small)
						})
					ui.Column().Style(grow, s.MinWidth(0)).Children(func() {
						a.commentView(cm, func(n *oxibooru.Comment) {
							if n == nil {
								cp.pg.reload(a)
								return
							}
							cp.pg.update(func(items []oxibooru.Comment) []oxibooru.Comment {
								for i := range items {
									if items[i].ID == n.ID {
										items[i] = *n
									}
								}
								return items
							})
						})
					})
				})
			}).Label("Comments").Style(grow).TrackScroll(cp.pg.scroll)
		})
	})
}
