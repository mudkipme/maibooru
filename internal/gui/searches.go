package gui

import (
	"cmp"
	"context"
	"slices"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/mudkipme/maibooru/internal/oxibooru"
	"github.com/mudkipme/maibooru/internal/settings"
)

var searchIcons = []struct {
	name string
	svg  *ui.SVG
}{
	{"Bookmark", iconBookmark}, {"Folder", iconFolder}, {"Star", iconStar}, {"Heart", iconHeart},
	{"Tag", iconTag}, {"Image", iconImage}, {"Video", iconVideo}, {"File", iconFile},
	{"Layers", iconLayers}, {"Eye", iconEye}, {"Comment", iconComment}, {"Note", iconNote},
	{"User", iconUser}, {"Sound", iconSound}, {"Shield", iconShield}, {"History", iconHistory},
}

var searchColors = []struct{ name, hex string }{
	{"Red", "#e5484d"}, {"Orange", "#f76b15"}, {"Yellow", "#e2a336"}, {"Green", "#30a46c"}, {"Teal", "#12a594"},
	{"Blue", "#3e63dd"}, {"Purple", "#8e4ec6"}, {"Pink", "#d6409f"}, {"Gray", "#8b8d98"},
}

func searchIcon(name string) *ui.SVG {
	for _, ic := range searchIcons {
		if strings.EqualFold(ic.name, name) {
			return ic.svg
		}
	}
	return iconBookmark
}

// searchColor returns a saved search's color, false for the accent.
func searchColor(name string) (s.Color, bool) {
	for _, sc := range searchColors {
		if strings.EqualFold(sc.name, name) {
			return s.Hex(sc.hex), true
		}
	}
	return s.Color{}, false
}

// postCount is how many posts a query found when last asked.
type postCount struct {
	n      int
	at     time.Time
	asking bool
}

const countsKeep = 5 * time.Minute

// postCount returns how many posts a query finds, as last asked.
func (a *App) postCount(q string) (int, bool) {
	pc, ok := a.session().counts.Get()[q]
	return pc.n, ok && pc.n >= 0
}

// askCount asks the server how many posts a query finds, unless it was
// asked a moment ago.
func (a *App) askCount(q string) {
	sess := a.session()
	if pc, ok := sess.counts.Peek()[q]; ok && (pc.asking || time.Since(pc.at) < countsKeep) {
		return
	}
	sess.counts.Update(func(m *map[string]postCount) {
		pc, ok := (*m)[q]
		if !ok {
			pc.n = -1
		}
		pc.asking = true
		(*m)[q] = pc
	})
	async(a, func(ctx context.Context, cl *oxibooru.Client) (int, error) {
		page, err := cl.Posts(ctx, oxibooru.Search{Query: q, Limit: 1, Fields: []string{"id"}})
		if err != nil {
			return 0, err
		}
		return page.Total, nil
	}, func(n int, err error) {
		sess.counts.Update(func(m *map[string]postCount) {
			pc := (*m)[q]
			pc.asking, pc.at = false, time.Now()
			if err == nil {
				pc.n = n
			}
			(*m)[q] = pc
		})
	})
}

// noteCount keeps how many posts a query found.
func (a *App) noteCount(q string, n int) {
	a.session().counts.Update(func(m *map[string]postCount) {
		pc := (*m)[q]
		pc.n = n
		if !pc.asking {
			pc.at = time.Now()
		}
		(*m)[q] = pc
	})
}

// savedList returns the saved searches of the server.
func (a *App) savedList() []settings.SavedSearch {
	return a.cfg.Get().Saved[a.session().profile.ID]
}

// savedSearches lists the saved searches in the sidebar, in their icons and
// colors, with how many posts each finds.
func (a *App) savedSearches(chosen *ui.Signal[string], focused func() bool) {
	saved := ui.NewMemoFunc(a.savedList, slices.Equal)
	active := ui.Current().WindowActive()
	ui.SidebarSectionWith("Saved Searches", a.savedOpen, ui.SidebarSectionOptions{
		Action: &ui.SidebarAction{Icon: iconPlus, Label: "New Saved Search…", OnClick: func() {
			a.editSearch(-1, settings.SavedSearch{})
		}},
	}, func() {
		ui.For(saved, func(ss settings.SavedSearch) settings.SavedSearch { return ss }, func(ss settings.SavedSearch) {
			id := postsURL(ss.Query)
			ui.Watch(active.Get, func(on, _ bool) {
				if on {
					a.askCount(ss.Query)
				}
			})
			highlighted := func() bool { return chosen.Get() == id && focused() }
			item := func() {
				ui.SidebarItem(id, searchIcon(ss.Icon), ss.Name).Tooltip(ss.Query).Children(func() {
					ui.Show(func() bool { _, ok := a.postCount(ss.Query); return ok }, func() {
						ui.Text(func() string { n, _ := a.postCount(ss.Query); return formatCount(n) }).
							Style(s.FontSize(11), tnum, oneLine, s.When(func() bool { return !highlighted() }, muted))
					})
				}).ContextMenu(func(m *ui.Menu) {
					m.Item("Edit…").OnClick(func() {
						if i := slices.Index(a.savedList(), ss); i >= 0 {
							a.editSearch(i, ss)
						}
					})
					m.Item("Remove").Danger().OnClick(func() {
						if i := slices.Index(a.savedList(), ss); i >= 0 {
							a.removeSavedSearch(i)
						}
					})
				})
			}
			col, ok := searchColor(ss.Color)
			if !ok {
				item()
				return
			}
			ctx := ui.Current()
			ui.Themed(func() *ui.Theme {
				if highlighted() {
					return nil
				}
				tinted := *ctx.Theme()
				tinted.Accent, tinted.InactiveAccent = col, col
				return &tinted
			}).Style(s.Background(s.Transparent)).Children(item)
		})
	})
}

// searchEditor edits a saved search: its name, looks, and the rules making
// its query.
type searchEditor struct {
	open  *ui.Signal[bool]
	gen   *ui.Signal[int]
	index int // the search edited, -1 for a new one
	name  *ui.Signal[string]
	icon  *ui.Signal[string]
	color *ui.Signal[string]
	rules *ui.Signal[[]*ruleEditor]
	sort  *ui.Signal[string]
	looks *ui.Signal[bool]
}

func newSearchEditor() *searchEditor {
	return &searchEditor{
		open: ui.NewSignal(false), gen: ui.NewSignal(0), index: -1,
		name: ui.NewSignal(""), icon: ui.NewSignal(""), color: ui.NewSignal(""),
		rules: ui.NewSignalFunc[[]*ruleEditor](nil, slices.Equal), sort: ui.NewSignal(""), looks: ui.NewSignal(false),
	}
}

func (a *App) editSearch(index int, ss settings.SavedSearch) {
	d := a.saveSearch
	rules, sort := parseRules(ss.Query, a.filterEnv())
	if len(rules) == 0 {
		rules = []*rule{newRule(ruleFields[0])}
	}
	eds := make([]*ruleEditor, len(rules))
	for i, r := range rules {
		eds[i] = editRule(r)
	}
	d.index = index
	d.name.Set(ss.Name)
	d.icon.Set(ss.Icon)
	d.color.Set(ss.Color)
	d.rules.Set(eds)
	d.sort.Set(sort)
	d.looks.Set(false)
	d.gen.Update(func(n int) int { return n + 1 })
	d.open.Set(true)
}

// query returns the query of the rules edited.
func (d *searchEditor) query(env filterEnv) string {
	var rules []*rule
	for _, re := range d.rules.Get() {
		rules = append(rules, re.rule())
	}
	return buildQuery(rules, d.sort.Get(), env)
}

func (a *App) searchEditorView() {
	d := a.saveSearch
	ui.Dialog(d.open, func(ui.Element) {
		ui.DynamicOn(d.gen.Get, func(int) { a.searchEditorContent(d) })
	})
}

func (a *App) searchEditorContent(d *searchEditor) {
	env := a.filterEnv()
	q := ui.NewMemo(func() string { return d.query(env) })
	settled := ui.NewSignal("")
	cancel := func() {}
	ui.Watch(q.Get, func(q, _ string) {
		cancel()
		cancel = ui.Current().After(typingPause*2, func() {
			settled.Set(q)
			a.askCount(q)
		})
	})
	ui.OnCleanup(func() { cancel() })
	title := "New Saved Search"
	if d.index >= 0 {
		title = "Edit Saved Search"
	}
	ok := func() bool { return strings.TrimSpace(d.name.Get()) != "" && q.Get() != "" }
	save := func() {
		if !ui.Untrack(ok) {
			return
		}
		a.keepSearch(d.index, settings.SavedSearch{Name: strings.TrimSpace(d.name.Peek()), Query: q.Peek(), Icon: d.icon.Peek(), Color: d.color.Peek()})
		d.open.Set(false)
	}
	ui.Column().Style(s.Gap(12), s.Width(620)).Children(func() {
		ui.Text(title).Style(s.FontSize(16), bold)
		ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
			a.looksButton(d)
			ui.TextInput(d.name).Placeholder("Name").OnSubmit(save).Label("Name").AutoFocus().Style(grow)
		})
		ui.Text("Posts match all of these rules.").Style(small, muted)
		ui.Column().Style(s.Gap(6)).Children(func() {
			ui.For(d.rules, func(re *ruleEditor) *ruleEditor { return re }, func(re *ruleEditor) {
				a.ruleRow(d, re, env)
			})
		})
		ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
			toolButton(iconPlus, "Add Rule", "Add Rule").OnClick(func() {
				d.rules.Update(func(rs []*ruleEditor) []*ruleEditor {
					return append(slices.Clip(rs), editRule(newRule(ruleFields[0])))
				})
			})
			ui.Spacer()
			menuButton(func() *ui.SVG { return iconSort }, func() string {
				for _, so := range sortOptions {
					if so.token == d.sort.Get() {
						return so.label
					}
				}
				return d.sort.Get()
			}, "Sort", func(m *ui.Menu) {
				for _, so := range sortOptions {
					m.Item(so.label).Radio(so.token == d.sort.Peek()).OnClick(func() { d.sort.Set(so.token) })
				}
			})
		})
		ui.Row().Style(s.Gap(12), s.Align(s.Center), s.Padding(8, 10), s.Radius(radius), s.Background(s.Palette.SurfaceHover)).Children(func() {
			ui.Text(func() string { return cmp.Or(q.Get(), "All posts") }).Style(small, muted, grow, s.MinWidth(0))
			ui.Text(func() string {
				if n, ok := a.postCount(settled.Get()); ok && settled.Get() == q.Get() {
					return pluralize(n, "post", "posts")
				}
				return ""
			}).Style(small, tnum, oneLine)
		})
		ui.Row().Style(s.Gap(8), s.Justify(s.End)).Children(func() {
			ui.Button("Cancel").OnClick(func() { d.open.Set(false) })
			ui.PrimaryButton("Save").Disabled(func() bool { return !ok() }).OnClick(save)
		})
	})
}

// keepSearch saves a search, in place of the one at index, or as a new one.
func (a *App) keepSearch(index int, ss settings.SavedSearch) {
	id := a.session().profile.ID
	a.setting(func(st *settings.Settings) {
		saved := slices.Clone(st.Saved[id])
		if index >= 0 && index < len(saved) {
			saved[index] = ss
		} else {
			saved = append(saved, ss)
		}
		if st.Saved == nil {
			st.Saved = map[string][]settings.SavedSearch{}
		}
		st.Saved[id] = saved
	})
	a.savedOpen.Set(true)
}

func (a *App) removeSavedSearch(i int) {
	id := a.session().profile.ID
	a.setting(func(st *settings.Settings) {
		saved := st.Saved[id]
		if i < 0 || i >= len(saved) {
			return
		}
		st.Saved[id] = slices.Delete(slices.Clone(saved), i, i+1)
	})
}

// looksButton shows the saved search's icon in its color, and picks them.
func (a *App) looksButton(d *searchEditor) {
	color := func() s.Color {
		if col, ok := searchColor(d.color.Get()); ok {
			return col
		}
		return s.Palette.Accent
	}
	b := ui.ButtonBase().Label("Icon and color").Tooltip("Icon and color").
		Style(s.Size(34, 34), noShrink, s.Radius(radius), centered, s.BorderWidth(1), s.BorderColor(s.Palette.Border),
			s.Hover(s.Background(s.Palette.SurfaceHover))).
		OnClick(func() { d.looks.Set(!d.looks.Peek()) }).
		Children(func() {
			ui.Icon(func() *ui.SVG { return searchIcon(d.icon.Get()) }).Style(s.FontSize(18), s.TextColor(color))
		})
	ui.Popover(b, d.looks, func(ui.Element) {
		ui.Column().Style(s.Gap(10)).Children(func() {
			ui.Row().Style(s.Wrap(true), s.Gap(4), s.Width(8*32+7*4)).Children(func() {
				for _, ic := range searchIcons {
					on(iconButton(ic.svg, ic.name), func() bool { return searchIcon(d.icon.Get()) == ic.svg }).Style(s.Size(32, 32)).OnClick(func() {
						if ic.svg == iconBookmark {
							d.icon.Set("")
						} else {
							d.icon.Set(strings.ToLower(ic.name))
						}
					})
				}
			})
			ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
				swatch := func(name string, col s.Color) {
					chosen := func() bool {
						return strings.EqualFold(name, d.color.Get()) || (name == "Accent" && d.color.Get() == "")
					}
					ui.ButtonBase().Label(name).Tooltip(name).
						Style(s.Size(22, 22), s.Radius(11), s.Background(col), s.When(chosen, s.BorderWidth(2), s.BorderColor(s.Palette.Text))).
						OnClick(func() {
							if name == "Accent" {
								d.color.Set("")
							} else {
								d.color.Set(strings.ToLower(name))
							}
						})
				}
				swatch("Accent", s.Palette.Accent)
				for _, sc := range searchColors {
					swatch(sc.name, s.Hex(sc.hex))
				}
			})
		})
	})
}

var fieldSubmenus = []string{"Size", "Count", "Date"}

// ruleRow edits a rule.
func (a *App) ruleRow(d *searchEditor, re *ruleEditor, env filterEnv) {
	ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
		menuButton(nil, func() string { return re.field.label }, "Field", func(m *ui.Menu) {
			item := func(m *ui.Menu, rf *ruleField) {
				m.Item(rf.label).Radio(re.field == rf).OnClick(func() {
					if re.field == rf {
						return
					}
					d.rules.Update(func(rs []*ruleEditor) []*ruleEditor {
						rs = slices.Clone(rs)
						if i := slices.Index(rs, re); i >= 0 {
							rs[i] = editRule(newRule(rf))
						}
						return rs
					})
				})
			}
			prev, prevSub, first := "", false, true
			for _, rf := range ruleFields {
				if !rf.available(env) {
					continue
				}
				sub := slices.Contains(fieldSubmenus, rf.group)
				if !first && rf.group != prev && !(sub && prevSub) {
					m.Separator()
				}
				switch {
				case !sub:
					item(m, rf)
				case rf.group != prev:
					g := rf.group
					m.Submenu(g, func(sm *ui.Menu) {
						for _, f := range ruleFields {
							if f.group == g && f.available(env) {
								item(sm, f)
							}
						}
					})
				}
				prev, prevSub, first = rf.group, sub, false
			}
		})
		if ops := ruleOps[re.field.kind]; len(ops) > 0 {
			menuButton(nil, func() string {
				if i := slices.IndexFunc(ops, func(o filterOption) bool { return o.value == re.op.Get() }); i >= 0 {
					return ops[i].label
				}
				return ops[0].label
			}, "Match", func(m *ui.Menu) {
				for _, o := range ops {
					m.Item(o.label).Radio(o.value == re.op.Peek()).OnClick(func() { re.op.Set(o.value) })
				}
			})
		}
		ui.Row().Style(grow, s.MinWidth(0), s.Gap(6), s.Align(s.Center), s.Wrap(true)).Children(func() {
			a.ruleValue(re, env)
		})
		iconButton(iconMinus, "Remove rule").OnClick(func() {
			d.rules.Update(func(rs []*ruleEditor) []*ruleEditor {
				return slices.DeleteFunc(slices.Clone(rs), func(r *ruleEditor) bool { return r == re })
			})
		})
	})
}

func (a *App) ruleValue(re *ruleEditor, env filterEnv) {
	rf := re.field
	switch rf.kind {
	case kindTags:
		a.tagField(re.values, re.tags, "Tags").Style(grow, s.MinWidth(0))
	case kindChoice:
		for _, o := range rf.choices(env) {
			chosen := func() bool { return slices.Contains(re.values.Get(), o.value) }
			on(toolButton(nil, o.label, o.label), chosen).OnClick(func() {
				re.values.Update(func(vs []string) []string {
					switch {
					case rf.single:
						return []string{o.value}
					case slices.Contains(vs, o.value):
						return slices.DeleteFunc(slices.Clone(vs), func(v string) bool { return v == o.value })
					}
					return append(slices.Clone(vs), o.value)
				})
			})
		}
	case kindNames:
		placeholder := "Add a name…"
		if rf.key() == "pool" {
			placeholder = "Add a pool ID…"
		}
		ui.TokenField(re.values, []string{}).Label(rf.label).Placeholder(placeholder).Style(grow, s.MinWidth(0))
	case kindText:
		ui.TextInput(re.a).Label(rf.label).Style(grow, s.MinWidth(0))
	case kindNumber, kindDate:
		placeholder := ""
		if rf.kind == kindDate {
			placeholder = "2024-06-30"
		}
		ui.TextInput(re.a).Placeholder(placeholder).Label(rf.label).Style(s.Width(110))
		ui.Show(func() bool { return re.op.Get() == "between" }, func() {
			ui.Text("and")
			ui.TextInput(re.b).Placeholder(placeholder).Label(rf.label + " up to").Style(s.Width(110))
		})
		if rf.unit != "" {
			ui.Text(rf.unit).Style(muted)
		}
	case kindSyntax:
		ui.TextInput(re.a).Placeholder("cat -dog score:5..").Label("Search syntax").Style(grow, s.MinWidth(0))
	}
}
