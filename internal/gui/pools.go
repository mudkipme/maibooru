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

type poolsPage struct {
	search *ui.Signal[string]
	cat    *ui.Signal[string]
	pg     *pager[oxibooru.Pool]
	cursor *ui.Signal[int64]

	newOpen *ui.Signal[bool]
	newName *ui.Signal[string]
	newCat  *ui.Signal[string]
	newDesc *ui.Signal[string]
	busy    *ui.Signal[bool]

	// details are the pages of pools the router keeps.
	details map[int64]*poolDetail
}

func newPoolsPage() *poolsPage {
	return &poolsPage{
		search: ui.NewSignal(""),
		cat:    ui.NewSignal("All Categories"),
		pg: newPager(func(ctx context.Context, cl *oxibooru.Client, q oxibooru.Search) (*oxibooru.Page[oxibooru.Pool], error) {
			return cl.Pools(ctx, q)
		}),
		cursor:  ui.NewSignal[int64](0),
		newOpen: ui.NewSignal(false),
		newName: ui.NewSignal(""),
		newCat:  ui.NewSignal(""),
		newDesc: ui.NewSignal(""),
		busy:    ui.NewSignal(false),
		details: map[int64]*poolDetail{},
	}
}

// poolDetail is the page of a pool: its posts, in their order, and its
// details.
type poolDetail struct {
	id   int64
	pool *ui.Signal[*oxibooru.Pool]
	err  *ui.Signal[error]
	gen  int

	cursor *ui.Signal[int64]
	chosen *ui.Set[int64]

	editing     *ui.Signal[bool]
	names       *ui.Signal[[]string]
	category    *ui.Signal[string]
	description *ui.Signal[string]
	mergeTC     *completer
	busy        *ui.Signal[bool]
}

func newPoolDetail(id int64) *poolDetail {
	mergeTC := newCompleter()
	mergeTC.pools = true
	return &poolDetail{
		id:          id,
		pool:        ui.NewSignal[*oxibooru.Pool](nil),
		err:         ui.NewSignal[error](nil),
		cursor:      ui.NewSignal[int64](0),
		chosen:      ui.NewSet[int64](),
		editing:     ui.NewSignal(false),
		names:       ui.NewSignalFunc[[]string](nil, slices.Equal),
		category:    ui.NewSignal(""),
		description: ui.NewSignal(""),
		mergeTC:     mergeTC,
		busy:        ui.NewSignal(false),
	}
}

func (pp *poolsPage) query() string {
	q := strings.TrimSpace(pp.search.Get())
	if q != "" && !strings.ContainsAny(q, "*:") {
		q = "*" + oxibooru.Escape(q) + "*"
	}
	if cat := pp.cat.Get(); cat != "All Categories" {
		q = strings.TrimSpace(q + " category:" + oxibooru.Escape(cat))
	}
	return strings.TrimSpace(q + " sort:last-edit-date")
}

func (pp *poolsPage) reload(a *App) {
	pp.pg.reload(a)
	for _, pd := range pp.details {
		pd.load(a)
	}
}

// find returns a pool loaded, by its ID.
func (pp *poolsPage) find(id int64) *oxibooru.Pool {
	if pd := pp.details[id]; pd != nil && pd.pool.Peek() != nil {
		return pd.pool.Peek()
	}
	for _, p := range pp.pg.items.Peek() {
		if p.ID == id {
			return &p
		}
	}
	return nil
}

// changed shows a pool's new state.
func (pp *poolsPage) changed(pool *oxibooru.Pool) {
	if slices.ContainsFunc(pp.pg.items.Peek(), func(p oxibooru.Pool) bool { return p.ID == pool.ID }) {
		pp.pg.update(func(items []oxibooru.Pool) []oxibooru.Pool {
			for i := range items {
				if items[i].ID == pool.ID {
					items[i] = *pool
				}
			}
			return items
		})
	}
	if pd := pp.details[pool.ID]; pd != nil {
		pd.pool.Set(pool)
	}
}

// poolCategoryNames returns the names of the pool categories.
func (sess *session) poolCategoryNames() []string {
	var cats []string
	for _, pc := range sess.poolCats.Get() {
		cats = append(cats, pc.Name)
	}
	return cats
}

func (a *App) poolsView() {
	pp := a.pools
	sess := a.session()
	ui.Watch(pp.query, func(q, _ string) { pp.pg.search(a, q) })
	pp.pg.follow(a)
	ui.Column().Style(fill).Children(func() {
		ui.Row().Style(s.Padding(8, 12), s.Gap(8), s.Align(s.Center), s.BorderWidth(s.Pad(0, 0, 1, 0)), s.BorderColor(s.Palette.Border)).Children(func() {
			ui.TextInput(pp.search).Placeholder("Find pools").Search().Label("Find pools").Style(s.Width(240))
			syntaxHelp(poolSyntax, pp.search)
			ui.Select(pp.cat, func() []string { return append([]string{"All Categories"}, sess.poolCategoryNames()...) }).Label("Category")
			ui.Spacer()
			ui.Text(func() string { return pluralize(pp.pg.total.Get(), "pool", "pools") }).Style(muted, oneLine)
			if sess.can("pool_create") {
				toolButton(iconPlus, "New Pool", "New Pool").OnClick(func() {
					pp.newCat.Set(sess.defaultPoolCategory())
					pp.newOpen.Set(true)
				})
			}
		})
		state := func() string {
			switch {
			case pp.pg.err.Get() != nil && len(pp.pg.items.Get()) == 0:
				return "err"
			case !pp.pg.loading.Get() && pp.pg.started && len(pp.pg.items.Get()) == 0:
				return "empty"
			}
			return ""
		}
		ui.DynamicOn(state, func(st string) {
			switch st {
			case "err":
				ui.Text(pp.pg.err.Peek().Error()).Style(s.TextColor(s.Palette.Danger), s.Padding(16))
			case "empty":
				ui.Column().Style(grow, s.Width(s.Fill), centered, s.Gap(8)).Children(func() {
					ui.Icon(iconLayers).Style(s.FontSize(40), muted)
					ui.Text("No pools").Style(s.FontSize(16), bold)
					ui.Text("Pools keep posts in an order, as the pages of a comic.").Style(muted)
				})
			default:
				open := func(p oxibooru.Pool) { a.router.Push("/pool/" + strconv.FormatInt(p.ID, 10)) }
				ui.GridView(pp.pg.items, func(p oxibooru.Pool) int64 { return p.ID }, func(p oxibooru.Pool, _ ui.ListRow) {
					a.poolCard(p)
				}).CellSize(200, 230).Select(pp.cursor).ItemLabel(oxibooru.Pool.Name).OnActivate(open).
					Label("Pools").Style(grow, s.Width(s.Fill)).TrackScroll(pp.pg.scroll)
			}
		})
	})
	a.newPoolView()
}

func (a *App) poolCard(p oxibooru.Pool) {
	sess := a.session()
	ui.Column().Style(fill, s.Gap(6), s.Padding(4)).Children(func() {
		ui.Box().Style(grow, s.Width(s.Fill), s.Radius(radius), s.Overflow(s.Clip), s.Background(s.Palette.Surface)).Children(func() {
			if len(p.Posts) > 0 {
				netimage.Image(sess.client.DataURL(p.Posts[0].ThumbnailURL), netimage.Options{MaxSide: 400}).Style(fill)
			} else {
				ui.Icon(iconLayers).Style(s.FontSize(32), muted, s.Margin(s.AutoMargin))
			}
		})
		ui.Text(p.Name()).Style(bold, oneLine, s.TextColor(func() s.Color { return a.poolColor(p.Category) }))
		ui.Text(pluralize(p.PostCount, "post", "posts")+" · "+p.Category).Style(small, muted, oneLine)
	})
}

func (a *App) newPoolView() {
	pp := a.pools
	ui.Dialog(pp.newOpen, func(ui.Element) {
		sess := a.session()
		ui.Text("New Pool").Style(s.FontSize(16), bold)
		ui.TextInput(pp.newName).Placeholder("Name").AutoFocus().Label("Name").Style(s.Width(360))
		if cats := sess.poolCategoryNames(); len(cats) > 0 {
			ui.Select(pp.newCat, cats).Label("Category").Style(s.Width(360))
		}
		ui.TextArea(pp.newDesc).Placeholder("Description (Markdown)").Lines(3, 8).Label("Description").Style(s.Width(360))
		ui.Row().Style(s.Gap(8), s.Justify(s.End)).Children(func() {
			ui.Button("Cancel").OnClick(func() { pp.newOpen.Set(false) })
			ok := func() bool { return strings.TrimSpace(pp.newName.Get()) != "" && !pp.busy.Get() }
			ui.PrimaryButton("Create").Disabled(func() bool { return !ok() }).OnClick(func() {
				name := strings.ReplaceAll(strings.TrimSpace(pp.newName.Peek()), " ", "_")
				cat := pp.newCat.Peek()
				f := oxibooru.PoolFields{Names: &[]string{name}, Category: &cat}
				if d := strings.TrimSpace(pp.newDesc.Peek()); d != "" {
					f.Description = &d
				}
				pp.busy.Set(true)
				async(a, func(ctx context.Context, cl *oxibooru.Client) (*oxibooru.Pool, error) {
					return cl.CreatePool(ctx, f)
				}, func(p *oxibooru.Pool, err error) {
					pp.busy.Set(false)
					if err != nil {
						a.fail(err)
						return
					}
					pp.newOpen.Set(false)
					pp.newName.Set("")
					pp.newDesc.Set("")
					pp.pg.reload(a)
					a.router.Push("/pool/" + strconv.FormatInt(p.ID, 10))
				})
			})
		})
	})
}

func (pd *poolDetail) load(a *App) {
	pd.gen++
	gen, id := pd.gen, pd.id
	async(a, func(ctx context.Context, cl *oxibooru.Client) (*oxibooru.Pool, error) {
		return cl.Pool(ctx, id)
	}, func(p *oxibooru.Pool, err error) {
		if gen != pd.gen {
			return
		}
		pd.err.Set(err)
		if err == nil {
			pd.pool.Set(p)
		}
	})
}

func (pd *poolDetail) startEditing() {
	p := pd.pool.Peek()
	pd.names.Set(slices.Clone(p.Names))
	pd.category.Set(p.Category)
	pd.description.Set(p.Description)
	pd.editing.Set(true)
}

func (a *App) poolView(id int64) {
	pp := a.pools
	pd := newPoolDetail(id)
	pp.details[id] = pd
	ui.OnCleanup(func() {
		if pp.details[id] == pd {
			delete(pp.details, id)
		}
	})
	pd.load(a)
	ui.Show(func() bool { return pd.pool.Get() == nil }, func() {
		ui.Column().Style(fill, centered).Children(func() {
			ui.Show(func() bool { return pd.err.Get() != nil }, func() {
				ui.Text(pd.err.Peek().Error()).Style(s.TextColor(s.Palette.Danger))
			}, func() { ui.Spinner() })
		})
	}, func() { a.poolDetailView(pd) })
}

func (a *App) poolDetailView(pd *poolDetail) {
	sess := a.session()
	pool := func() oxibooru.Pool {
		if p := pd.pool.Get(); p != nil {
			return *p
		}
		return oxibooru.Pool{}
	}
	canEditPosts := sess.can("pool_edit_post")
	ui.Row().Style(fill, s.Align(s.Stretch)).Children(func() {
		ui.Column().Style(grow, s.MinWidth(0)).Children(func() {
			ui.Column().Style(s.Padding(14, 16), s.Gap(6), s.BorderWidth(s.Pad(0, 0, 1, 0)), s.BorderColor(s.Palette.Border)).Children(func() {
				ui.Row().Style(s.Gap(10), s.Align(s.Center)).Children(func() {
					ui.Icon(iconLayers).Style(s.FontSize(22), s.TextColor(func() s.Color { return a.poolColor(pool().Category) }))
					ui.Text(func() string { return pool().Name() }).Style(s.FontSize(20), bold, oneLine)
					ui.Text(func() string {
						if p := pool(); len(p.Names) > 1 {
							return "also " + strings.Join(p.Names[1:], ", ")
						}
						return ""
					}).Style(muted, oneLine)
					ui.Spacer()
					ui.Link("Show in Library", "").OnClick(func() { a.router.Push(postsURL(poolQuery(pd.id))) })
					if sess.can("pool_edit_name") || sess.can("pool_edit_description") || sess.can("pool_edit_category") {
						ui.Button("Edit").Hidden(pd.editing.Get).OnClick(pd.startEditing)
					}
				})
				ui.Text(func() string {
					p := pool()
					return pluralize(p.PostCount, "post", "posts") + " · " + p.Category + " · edited " + formatTime(p.LastEditTime)
				}).Style(small, muted)
				ui.DynamicOn(func() string { return pool().Description }, func(desc string) {
					if desc != "" {
						a.richText("pool"+strconv.FormatInt(pd.id, 10), desc)
					}
				})
				if canEditPosts {
					ui.Text("Drag posts to put them in another order; drop files here to add them.").Style(small, muted)
				}
			})
			a.poolPostsGrid(pd, canEditPosts)
		})
		ui.Show(pd.editing, func() {
			ui.ScrollView().Style(s.Width(360), noShrink, s.BorderWidth(s.Pad(0, 0, 0, 1)), s.BorderColor(s.Palette.Border)).Children(func() {
				ui.Column().Style(s.Padding(14), s.Gap(14)).Children(func() { a.poolEditor(pd) })
			})
		})
	})
}

func (a *App) poolPostsGrid(pd *poolDetail, editable bool) {
	sess := a.session()
	posts := func() []oxibooru.MicroPost {
		if p := pd.pool.Get(); p != nil {
			return p.Posts
		}
		return nil
	}
	q := poolQuery(pd.id)
	ui.Show(func() bool { return len(posts()) == 0 }, func() {
		ui.Column().Style(grow, s.Width(s.Fill), centered, s.Gap(8)).Children(func() {
			ui.Text("This pool is empty").Style(s.FontSize(16), bold)
			ui.Text("Add posts from the library's menu, or drop files here.").Style(muted)
		})
	}, func() {
		ui.DynamicOn(func() float64 { return a.conf().ThumbnailSize }, func(size float64) {
			g := ui.GridView(posts, func(mp oxibooru.MicroPost) int64 { return mp.ID }, func(mp oxibooru.MicroPost, r ui.ListRow) {
				cell := ui.Box().Style(fill, s.Radius(radius-1), s.Overflow(s.Clip))
				cell.ContextMenu(func(m *ui.Menu) {
					m.Item("Open").OnClick(func() { a.goPostFrom(mp.ID, q) })
					if editable {
						ids := pd.chosenOr(mp.ID)
						m.Separator()
						m.Item("Move to Start").OnClick(func() { a.movePoolPosts(pd, ids, true) })
						m.Item("Move to End").OnClick(func() { a.movePoolPosts(pd, ids, false) })
						m.Item("Remove from Pool").Danger().OnClick(func() { a.removeFromPool(pd, ids) })
					}
				})
				cell.Children(func() {
					netimage.Image(sess.client.DataURL(mp.ThumbnailURL), netimage.Options{MaxSide: int(size * 2)}).Style(fill)
					ui.Text(func() string { return strconv.Itoa(r.Index() + 1) }).PassThrough(true).Style(s.FontSize(11), s.Padding(1, 6), s.Radius(6),
						s.Background(s.RGBA(0, 0, 0, 0.6)), s.TextColor(s.RGB(255, 255, 255)), s.Position(s.Absolute), s.Left(6), s.Top(6))
				})
			}).CellSize(float32(size), float32(size)).Select(pd.cursor).SelectMany(pd.chosen).
				ItemLabel(func(mp oxibooru.MicroPost) string { return "Post " + strconv.FormatInt(mp.ID, 10) }).
				OnActivate(func(mp oxibooru.MicroPost) { a.goPostFrom(mp.ID, q) })
			if editable {
				g.Reorder(func(items []int, to int) {
					ids := pd.pool.Peek().PostIDs()
					a.setPoolPosts(pd, moveItems(ids, items, to))
				})
				remove := func() {
					if id := pd.cursor.Peek(); id != 0 {
						a.removeFromPool(pd, pd.chosenOr(id))
					}
				}
				g.OnShortcut(0, ui.KeyDelete, remove).OnShortcut(0, ui.KeyBackspace, remove)
			}
			g.Label("Posts of the pool").Style(grow, s.Width(s.Fill))
		})
	})
}

// moveItems moves the items at indexes items of ids before the one at to,
// len(ids) for the end.
func moveItems(ids []int64, items []int, to int) []int64 {
	moved := make([]int64, len(items))
	for i, it := range items {
		moved[i] = ids[it]
	}
	rest := slices.DeleteFunc(slices.Clone(ids), func(id int64) bool { return slices.Contains(moved, id) })
	at := to
	for _, it := range items {
		if it < to {
			at--
		}
	}
	at = max(0, min(at, len(rest)))
	return slices.Insert(rest, at, moved...)
}

func (a *App) goPostFrom(id int64, q string) {
	target := "/post/" + strconv.FormatInt(id, 10) + "?q=" + urlQueryEscape(q)
	a.router.Push(target)
}

// chosenOr returns the posts chosen when id is one of them, else id.
func (pd *poolDetail) chosenOr(id int64) []int64 {
	if pd.chosen.PeekHas(id) {
		var ids []int64
		for _, p := range pd.pool.Peek().Posts {
			if pd.chosen.PeekHas(p.ID) {
				ids = append(ids, p.ID)
			}
		}
		return ids
	}
	return []int64{id}
}

func (a *App) movePoolPosts(pd *poolDetail, ids []int64, start bool) {
	rest := slices.DeleteFunc(pd.pool.Peek().PostIDs(), func(id int64) bool { return slices.Contains(ids, id) })
	if start {
		a.setPoolPosts(pd, append(slices.Clone(ids), rest...))
	} else {
		a.setPoolPosts(pd, append(rest, ids...))
	}
}

func (a *App) removeFromPool(pd *poolDetail, ids []int64) {
	order := slices.DeleteFunc(pd.pool.Peek().PostIDs(), func(id int64) bool { return slices.Contains(ids, id) })
	for _, id := range ids {
		pd.chosen.Delete(id)
	}
	a.setPoolPosts(pd, order)
}

// setPoolPosts changes the pool's posts, showing the new order at once.
func (a *App) setPoolPosts(pd *poolDetail, order []int64) {
	p := pd.pool.Peek()
	byID := map[int64]oxibooru.MicroPost{}
	for _, mp := range p.Posts {
		byID[mp.ID] = mp
	}
	optimistic := *p
	optimistic.Posts = nil
	for _, id := range order {
		optimistic.Posts = append(optimistic.Posts, byID[id])
	}
	optimistic.PostCount = len(order)
	pd.pool.Set(&optimistic)
	version, id := p.Version, p.ID
	async(a, func(ctx context.Context, cl *oxibooru.Client) (*oxibooru.Pool, error) {
		return cl.UpdatePool(ctx, id, oxibooru.PoolFields{Version: version, Posts: &order})
	}, func(np *oxibooru.Pool, err error) {
		if err != nil {
			a.fail(err)
			pd.load(a)
			return
		}
		a.pools.changed(np)
		for _, f := range a.feeds {
			if f.query == poolQuery(id) {
				f.reload(a)
			}
		}
	})
}

func (a *App) poolEditor(pd *poolDetail) {
	sess := a.session()
	ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
		ui.Text("Edit Pool").Style(s.FontSize(16), bold, grow)
		iconButton(iconClose, "Close").OnClick(func() { pd.editing.Set(false) })
	})
	section("Names", func() {
		ui.TokenField(pd.names, []string{}).Label("Names").Placeholder("Add a name…").Disabled(!sess.can("pool_edit_name"))
	})
	section("Category", func() {
		ui.Select(pd.category, sess.poolCategoryNames).Label("Category").Disabled(!sess.can("pool_edit_category"))
	})
	section("Description", func() {
		ui.TextArea(pd.description).Placeholder("Markdown").Lines(3, 12).ReadOnly(!sess.can("pool_edit_description")).Label("Description")
	})
	ui.Row().Style(s.Justify(s.End)).Children(func() {
		ui.PrimaryButton("Save").Disabled(func() bool { return pd.busy.Get() || len(uniq(pd.names.Get())) == 0 }).OnClick(func() {
			p := pd.pool.Peek()
			f := oxibooru.PoolFields{Version: p.Version}
			if names := uniq(pd.names.Peek()); !slices.Equal(names, p.Names) {
				f.Names = &names
			}
			if cat := pd.category.Peek(); cat != p.Category {
				f.Category = &cat
			}
			if d := pd.description.Peek(); d != p.Description {
				f.Description = &d
			}
			pd.busy.Set(true)
			id := p.ID
			async(a, func(ctx context.Context, cl *oxibooru.Client) (*oxibooru.Pool, error) {
				return cl.UpdatePool(ctx, id, f)
			}, func(np *oxibooru.Pool, err error) {
				pd.busy.Set(false)
				if err != nil {
					a.fail(err)
					return
				}
				pd.editing.Set(false)
				a.pools.changed(np)
				a.toast("Saved " + np.Name())
			})
		})
	})
	if sess.can("pool_merge") {
		section("Merge Into", func() {
			ui.Text("Moves this pool's posts to another pool, then deletes it.").Style(small, muted)
			ui.Row().Style(s.Gap(8)).Children(func() {
				pd.mergeTC.follow(a)
				ui.Autocomplete(pd.mergeTC.query, pd.mergeTC.names).Placeholder("Pool").Label("Pool to merge into").Style(grow)
				ui.Button("Merge…").Disabled(func() bool { return strings.TrimSpace(pd.mergeTC.query.Get()) == "" || pd.busy.Get() }).OnClick(func() {
					src, target := *pd.pool.Peek(), strings.TrimSpace(pd.mergeTC.query.Peek())
					a.confirm("Merge "+src.Name()+" into "+target+"?", "This can't be undone.", "Merge", func() {
						pd.busy.Set(true)
						async(a, func(ctx context.Context, cl *oxibooru.Client) (*oxibooru.Pool, error) {
							page, err := cl.Pools(ctx, oxibooru.Search{Query: "name:" + oxibooru.Escape(target), Limit: 1})
							if err != nil {
								return nil, err
							}
							if len(page.Results) == 0 {
								return nil, errNotFound("pool " + target)
							}
							return cl.MergePools(ctx, &src, &page.Results[0])
						}, func(np *oxibooru.Pool, err error) {
							pd.busy.Set(false)
							if err != nil {
								a.fail(err)
								return
							}
							a.pools.pg.reload(a)
							a.router.Replace("/pool/" + strconv.FormatInt(np.ID, 10))
						})
					})
				})
			})
		})
	}
	if sess.can("pool_delete") {
		section("Delete", func() {
			ui.Button("Delete Pool…").Disabled(pd.busy.Get).Style(s.AlignSelf(s.Start), s.TextColor(s.Palette.Danger)).OnClick(func() {
				src := *pd.pool.Peek()
				a.confirm("Delete the pool "+src.Name()+"?", "Its posts stay. This can't be undone.", "Delete", func() {
					a.do(func(ctx context.Context, cl *oxibooru.Client) error {
						return cl.DeletePool(ctx, src.ID, src.Version)
					}, func() {
						a.pools.pg.reload(a)
						a.router.Replace("/pools")
					})
				})
			})
		})
	}
}
