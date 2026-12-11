package gui

import (
	"context"
	"slices"
	"strconv"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/netimage"
	"github.com/mudkipme/maibooru/internal/oxibooru"
)

// poolPicker adds posts to a pool the user finds or makes.
type poolPicker struct {
	open    *ui.Signal[bool]
	posts   []int64
	find    *completer
	newName *ui.Signal[string]
	busy    *ui.Signal[bool]
}

func newPoolPicker() *poolPicker {
	find := newCompleter()
	find.pools = true
	return &poolPicker{open: ui.NewSignal(false), find: find, newName: ui.NewSignal(""), busy: ui.NewSignal(false)}
}

// pickPool asks for a pool to add posts to.
func (a *App) pickPool(posts []int64) {
	pp := a.poolPicker
	pp.posts = posts
	pp.find.query.Set("")
	pp.newName.Set("")
	pp.open.Set(true)
}

func (a *App) poolPickerView() {
	pp := a.poolPicker
	ui.Dialog(pp.open, func(ui.Element) {
		sess := a.session()
		pp.find.follow(a)
		ui.Text("Add "+pluralize(len(pp.posts), "Post", "Posts")+" to a Pool").Style(s.FontSize(16), bold)
		ui.TextInput(pp.find.query).Placeholder("Find a pool").Search().AutoFocus().Label("Find a pool").Style(s.Width(380))
		ui.ScrollView().Style(s.MaxHeight(260)).Children(func() {
			ui.Column().Style(s.Gap(2)).Children(func() {
				ui.For(pp.find.found, func(p oxibooru.MicroTag) string { return p.Name() }, func(p oxibooru.MicroTag) {
					ui.ButtonBase().Disabled(pp.busy.Get).Style(s.Direction(s.Horizontal), s.Padding(8, 10), s.Gap(8), s.Radius(radius),
						s.Align(s.Center), s.Hover(s.Background(s.Palette.SurfaceHover))).OnClick(func() {
						a.addToPool(p.Name(), pp.posts)
					}).Children(func() {
						ui.Icon(iconLayers).Style(s.TextColor(a.poolColor(p.Category)))
						ui.Text(p.Name()).Style(grow, oneLine)
						ui.Text(pluralize(p.Usages, "post", "posts")).Style(small, muted)
					})
				})
				ui.Show(func() bool { return strings.TrimSpace(pp.find.query.Get()) != "" && len(pp.find.found.Get()) == 0 }, func() {
					ui.Text("No pool has this name").Style(small, muted, s.Padding(8))
				})
			})
		})
		if sess.can("pool_create") {
			ok := func() bool { return strings.TrimSpace(pp.newName.Get()) != "" && !pp.busy.Get() }
			create := func() {
				if ui.Untrack(ok) {
					a.createPoolWith(strings.ReplaceAll(strings.TrimSpace(pp.newName.Peek()), " ", "_"), pp.posts)
				}
			}
			ui.Row().Style(s.Gap(8), topBorder, s.Padding(12, 0, 0)).Children(func() {
				ui.TextInput(pp.newName).Placeholder("New pool name").OnSubmit(create).Label("New pool name").Style(grow)
				ui.Button("Create").Disabled(func() bool { return !ok() }).OnClick(create)
			})
		}
		ui.Row().Style(s.Justify(s.End)).Children(func() {
			ui.Button("Cancel").OnClick(func() { pp.open.Set(false) })
		})
	})
}

// poolColor returns the color of a pool category.
func (a *App) poolColor(category string) s.Color {
	for _, pc := range a.session().poolCats.Get() {
		if pc.Name == category {
			return categoryColor(pc.Color)
		}
	}
	return s.Palette.TextMuted
}

// addToPool adds posts to the end of the pool of a name or an ID.
func (a *App) addToPool(name string, posts []int64) {
	pp := a.poolPicker
	pp.busy.Set(true)
	async(a, func(ctx context.Context, c *oxibooru.Client) (*oxibooru.Pool, error) {
		page, err := c.Pools(ctx, oxibooru.Search{Query: "name:" + oxibooru.Escape(name), Limit: 1})
		if err != nil {
			return nil, err
		}
		if len(page.Results) == 0 {
			return nil, errNotFound("pool " + name)
		}
		pool := page.Results[0]
		ids := pool.PostIDs()
		for _, id := range posts {
			if !slices.Contains(ids, id) {
				ids = append(ids, id)
			}
		}
		return c.UpdatePool(ctx, pool.ID, oxibooru.PoolFields{Version: pool.Version, Posts: &ids})
	}, func(pool *oxibooru.Pool, err error) {
		pp.busy.Set(false)
		if err != nil {
			a.fail(err)
			return
		}
		pp.open.Set(false)
		a.toast("Added to " + pool.Name())
		a.poolChanged(pool)
	})
}

func (a *App) createPoolWith(name string, posts []int64) {
	pp := a.poolPicker
	pp.busy.Set(true)
	cat := a.session().defaultPoolCategory()
	async(a, func(ctx context.Context, c *oxibooru.Client) (*oxibooru.Pool, error) {
		return c.CreatePool(ctx, oxibooru.PoolFields{Names: &[]string{name}, Category: &cat, Posts: &posts})
	}, func(pool *oxibooru.Pool, err error) {
		pp.busy.Set(false)
		if err != nil {
			a.fail(err)
			return
		}
		pp.open.Set(false)
		a.toast("Made the pool " + pool.Name())
		a.poolChanged(pool)
	})
}

// poolChanged shows a pool's new state where it shows, and its posts'
// pools.
func (a *App) poolChanged(pool *oxibooru.Pool) {
	a.pools.changed(pool)
	a.insp.reload(a)
	if a.viewer.post() != nil {
		a.viewer.reload(a)
	}
}

type notFound string

func (e notFound) Error() string { return "no " + string(e) }

func errNotFound(what string) error { return notFound(what) }

// similarDialog shows the posts that look like a post.
type similarDialog struct {
	open  *ui.Signal[bool]
	post  oxibooru.Post
	found *ui.Signal[[]oxibooru.SimilarPost]
	busy  *ui.Signal[bool]
	err   *ui.Signal[error]
}

func newSimilarDialog() *similarDialog {
	return &similarDialog{
		open:  ui.NewSignal(false),
		found: ui.NewSignalFunc[[]oxibooru.SimilarPost](nil, nil),
		busy:  ui.NewSignal(false),
		err:   ui.NewSignal[error](nil),
	}
}

func (a *App) similarView() {
	sd := a.similar
	ui.Dialog(sd.open, func(ui.Element) {
		sess := a.session()
		ui.Text("Posts Like Post "+strconv.FormatInt(sd.post.ID, 10)).Style(s.FontSize(16), bold)
		state := func() string {
			switch {
			case sd.busy.Get():
				return "busy"
			case sd.err.Get() != nil:
				return "err"
			case len(sd.found.Get()) == 0:
				return "none"
			}
			return "found"
		}
		ui.DynamicOn(state, func(st string) {
			switch st {
			case "busy":
				ui.Row().Style(s.Gap(8)).Children(func() {
					ui.Spinner()
					ui.Text("Looking…").Style(muted)
				})
			case "err":
				ui.Text(sd.err.Peek().Error()).Style(s.TextColor(s.Palette.Danger), s.MaxWidth(480))
			case "none":
				ui.Text("No post looks like it.").Style(muted)
			default:
				ui.ScrollView().Style(s.MaxHeight(420), s.Width(560)).Children(func() {
					ui.Row().Style(s.Wrap(true), s.Gap(10)).Children(func() {
						for _, sp := range sd.found.Peek() {
							p := sp.Post
							ui.Column().Style(s.Gap(4), s.Width(130)).Children(func() {
								ui.ButtonBase().Label("Post "+strconv.FormatInt(p.ID, 10)).Style(s.Size(130), s.Radius(radius),
									s.Overflow(s.Clip), s.Background(s.Palette.Surface)).OnClick(func() {
									sd.open.Set(false)
									a.openPost(nil, p.ID)
								}).Children(func() {
									netimage.Image(sess.client.DataURL(p.ThumbnailURL), netimage.Options{MaxSide: 280}).Style(fill)
								})
								ui.Text("#"+strconv.FormatInt(p.ID, 10)+" · "+strconv.Itoa(int((1-sp.Distance)*100))+"% alike").Style(small, muted)
								if sess.can("post_merge") {
									ui.Link("Merge…", "").Style(small).OnClick(func() {
										sd.open.Set(false)
										a.askMerge(p, sd.post)
									})
								}
							})
						}
					})
				})
			}
		})
		ui.Row().Style(s.Justify(s.End)).Children(func() {
			ui.Button("Close").OnClick(func() { sd.open.Set(false) })
		})
	})
}

// mergeDialog merges a post into another.
type mergeDialog struct {
	open           *ui.Signal[bool]
	remove, into   *ui.Signal[oxibooru.Post]
	replaceContent *ui.Signal[bool]
	busy           *ui.Signal[bool]
}

func newMergeDialog() *mergeDialog {
	return &mergeDialog{
		open:           ui.NewSignal(false),
		remove:         ui.NewSignalFunc(oxibooru.Post{}, nil),
		into:           ui.NewSignalFunc(oxibooru.Post{}, nil),
		replaceContent: ui.NewSignal(false),
		busy:           ui.NewSignal(false),
	}
}

// askMerge asks to merge post remove into post into.
func (a *App) askMerge(remove, into oxibooru.Post) {
	md := a.merge
	md.remove.Set(remove)
	md.into.Set(into)
	md.replaceContent.Set(false)
	md.open.Set(true)
}

func (a *App) mergeView() {
	md := a.merge
	ui.Dialog(md.open, func(ui.Element) {
		sess := a.session()
		ui.Text("Merge Posts").Style(s.FontSize(16), bold)
		ui.Text("The post on the left goes; its tags, relations, scores, favorites and comments go to the one on the right.").
			Style(muted, s.MaxWidth(440))
		ui.Row().Style(s.Gap(16), s.Align(s.Center)).Children(func() {
			side := func(p *ui.Signal[oxibooru.Post], label string) {
				ui.Column().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
					ui.DynamicOn(func() string { return p.Get().ThumbnailURL }, func(u string) {
						netimage.Image(sess.client.DataURL(u), netimage.Options{MaxSide: 400, Fit: ui.Contain}).Style(s.Size(180), s.Radius(radius))
					})
					ui.Text(func() string { return label + " #" + strconv.FormatInt(p.Get().ID, 10) }).Style(small, muted)
				})
			}
			side(md.remove, "Goes")
			ui.Icon(iconChevronR).Style(s.FontSize(24), muted)
			side(md.into, "Stays")
		})
		ui.Checkbox(md.replaceContent, "Keep the content of the post that goes")
		ui.Row().Style(s.Gap(8)).Children(func() {
			ui.Button("Swap").OnClick(func() {
				r, i := md.remove.Peek(), md.into.Peek()
				md.remove.Set(i)
				md.into.Set(r)
			})
			ui.Spacer()
			ui.Button("Cancel").OnClick(func() { md.open.Set(false) })
			ui.PrimaryButton("Merge").Disabled(md.busy.Get).OnClick(func() {
				a.mergePosts(md.remove.Peek().ID, md.into.Peek().ID, md.replaceContent.Peek())
			})
		})
	})
}

func (a *App) mergePosts(remove, into int64, replace bool) {
	md := a.merge
	md.busy.Set(true)
	async(a, func(ctx context.Context, c *oxibooru.Client) (*oxibooru.Post, error) {
		r, err := c.Post(ctx, remove, "id", "version")
		if err != nil {
			return nil, err
		}
		t, err := c.Post(ctx, into, "id", "version")
		if err != nil {
			return nil, err
		}
		return c.MergePosts(ctx, r, t, replace)
	}, func(p *oxibooru.Post, err error) {
		md.busy.Set(false)
		if err != nil {
			a.fail(err)
			return
		}
		md.open.Set(false)
		a.postsDeleted(remove)
		a.postChanged(p)
		a.toast("Merged into post " + strconv.FormatInt(p.ID, 10))
	})
}
