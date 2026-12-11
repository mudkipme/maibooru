package gui

import (
	"context"
	"slices"
	"strconv"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/mudkipme/maibooru/internal/oxibooru"
)

var tagSorts = []struct{ label, token string }{
	{"Most Used", "usages"}, {"Name", "name"}, {"Recently Created", "creation-date"},
	{"Recently Edited", "edit-date"}, {"Category", "category"}, {"Most Implications", "implication-count"},
}

type tagsPage struct {
	search *ui.Signal[string]
	cat    *ui.Signal[string]
	sort   *ui.Signal[string]
	pg     *pager[oxibooru.Tag]
	row    *ui.Signal[string]
	ed     *tagEditor
}

// tagEditor edits a tag, or makes a new one when tag is nil and open.
type tagEditor struct {
	open         *ui.Signal[bool]
	gen          *ui.Signal[int]
	tag          *oxibooru.Tag
	names        *ui.Signal[[]string]
	category     *ui.Signal[string]
	description  *ui.Signal[string]
	implications *ui.Signal[[]string]
	impTC        *completer
	suggestions  *ui.Signal[[]string]
	sugTC        *completer
	siblings     *ui.Signal[[]oxibooru.TagSibling]
	mergeTC      *completer
	busy         *ui.Signal[bool]
}

func newTagsPage() *tagsPage {
	return &tagsPage{
		search: ui.NewSignal(""),
		cat:    ui.NewSignal("All Categories"),
		sort:   ui.NewSignal("usages"),
		pg: newPager(func(ctx context.Context, cl *oxibooru.Client, s oxibooru.Search) (*oxibooru.Page[oxibooru.Tag], error) {
			return cl.Tags(ctx, s)
		}),
		row: ui.NewSignal(""),
		ed: &tagEditor{
			open:         ui.NewSignal(false),
			gen:          ui.NewSignal(0),
			names:        ui.NewSignalFunc[[]string](nil, slices.Equal),
			category:     ui.NewSignal(""),
			description:  ui.NewSignal(""),
			implications: ui.NewSignalFunc[[]string](nil, slices.Equal),
			impTC:        newCompleter(),
			suggestions:  ui.NewSignalFunc[[]string](nil, slices.Equal),
			sugTC:        newCompleter(),
			siblings:     ui.NewSignalFunc[[]oxibooru.TagSibling](nil, nil),
			mergeTC:      newCompleter(),
			busy:         ui.NewSignal(false),
		},
	}
}

func (tp *tagsPage) query() string {
	q := strings.TrimSpace(tp.search.Get())
	if q != "" && !strings.ContainsAny(q, "*:") {
		q = "*" + oxibooru.Escape(q) + "*"
	}
	if cat := tp.cat.Get(); cat != "All Categories" {
		q = strings.TrimSpace(q + " category:" + oxibooru.Escape(cat))
	}
	return strings.TrimSpace(q + " sort:" + tp.sort.Get())
}

func (tp *tagsPage) reload(a *App) { tp.pg.reload(a) }

func (a *App) tagsView() {
	tp := a.tags
	sess := a.session()
	ui.Watch(tp.query, func(q, _ string) { tp.pg.search(a, q) })
	tp.pg.follow(a)
	ui.Row().Style(fill, s.Align(s.Stretch)).Children(func() {
		ui.Column().Style(grow, s.MinWidth(0)).Children(func() {
			ui.Row().Style(s.Padding(8, 12), s.Gap(8), s.Align(s.Center), s.BorderWidth(s.Pad(0, 0, 1, 0)), s.BorderColor(s.Palette.Border)).Children(func() {
				ui.TextInput(tp.search).Placeholder("Find tags").Search().Label("Find tags").Style(s.Width(240))
				syntaxHelp(tagSyntax, tp.search)
				ui.Select(tp.cat, func() []string { return append([]string{"All Categories"}, sess.tagCategoryNames()...) }).Label("Category")
				menuButton(func() *ui.SVG { return iconSort }, func() string {
					for _, so := range tagSorts {
						if so.token == tp.sort.Get() {
							return so.label
						}
					}
					return "Most Used"
				}, "Sort", func(m *ui.Menu) {
					for _, so := range tagSorts {
						m.Item(so.label).Radio(so.token == tp.sort.Peek()).OnClick(func() { tp.sort.Set(so.token) })
					}
				})
				ui.Spacer()
				ui.Text(func() string { return pluralize(tp.pg.total.Get(), "tag", "tags") }).Style(muted, oneLine)
				if sess.can("tag_create") {
					toolButton(iconPlus, "New Tag", "New Tag").OnClick(a.newTag)
				}
			})
			a.tagsTable()
		})
		ui.Show(tp.ed.open, func() {
			ui.ScrollView().Style(s.Width(380), noShrink, s.BorderWidth(s.Pad(0, 0, 0, 1)), s.BorderColor(s.Palette.Border)).Children(func() {
				ui.Column().Style(s.Padding(14), s.Gap(14)).Children(func() {
					ui.DynamicOn(tp.ed.gen.Get, func(int) { a.tagEditorView() })
				})
			})
		})
	})
}

func (a *App) tagsTable() {
	tp := a.tags
	sess := a.session()
	ui.Show(func() bool { return tp.pg.err.Get() != nil && len(tp.pg.items.Get()) == 0 }, func() {
		ui.Text(func() string {
			if err := tp.pg.err.Get(); err != nil {
				return err.Error()
			}
			return ""
		}).Style(s.TextColor(s.Palette.Danger), s.Padding(16))
	}, func() {
		cols := []ui.TableColumn{
			{Title: "Name", MinWidth: 160},
			{Title: "Category", Width: 130},
			{Title: "Posts", Width: 80, Align: s.End},
			{Title: "Implies", Width: 160},
			{Title: "Suggests", Width: 160},
			{Title: "Edited", Width: 110},
		}
		tagName := func(t oxibooru.Tag) string { return t.Name() }
		ui.Watch(tp.row.Get, func(name, _ string) {
			for _, t := range tp.pg.items.Peek() {
				if name != "" && t.Name() == name {
					a.editTag(&t)
				}
			}
		})
		ui.Table(tp.pg.items, tagName, cols, func(tag oxibooru.Tag, col int) {
			switch col {
			case 0:
				name := a.tagLabel(tag.Name())
				if len(tag.Names) > 1 {
					name += "  (" + a.tagLabel(strings.Join(tag.Names[1:], ", ")) + ")"
				}
				ui.Text(name).Style(oneLine, s.TextColor(sess.tagColor(tag.Category)))
			case 1:
				ui.Text(tag.Category).Style(oneLine, muted)
			case 2:
				ui.Text(formatCount(tag.Usages)).Style(tnum)
			case 3:
				var imp []string
				for _, i := range tag.Implications {
					imp = append(imp, i.Name())
				}
				ui.Text(strings.Join(imp, ", ")).Style(oneLine, muted)
			case 4:
				var sug []string
				for _, sg := range tag.Suggestions {
					sug = append(sug, sg.Name())
				}
				ui.Text(strings.Join(sug, ", ")).Style(oneLine, muted)
			case 5:
				ui.Text(formatTime(tag.LastEditTime)).Style(oneLine, muted)
			}
		}).Select(tp.row).RowLabel(tagName).OnActivate(func(t oxibooru.Tag) {
			a.router.Push(postsURL(tagQuery(t.Name())))
		}).Label("Tags").Style(grow, s.Width(s.Fill)).TrackScroll(tp.pg.scroll)
	})
}

// showTag opens a tag in the editor of the tags page.
func (a *App) showTag(name string) {
	a.router.Push("/tags")
	a.openTag(name)
}

// openTag loads a tag by name into the editor.
func (a *App) openTag(name string) {
	async(a, func(ctx context.Context, cl *oxibooru.Client) (*oxibooru.Tag, error) {
		return cl.Tag(ctx, name)
	}, func(tag *oxibooru.Tag, err error) {
		if err != nil {
			a.fail(err)
			return
		}
		a.editTag(tag)
	})
}

// editTag shows a tag in the editor.
func (a *App) editTag(tag *oxibooru.Tag) {
	ed := a.tags.ed
	cp := *tag
	ed.tag = &cp
	ed.names.Set(slices.Clone(tag.Names))
	ed.category.Set(tag.Category)
	ed.description.Set(tag.Description)
	var imps, sugs []string
	for _, i := range tag.Implications {
		imps = append(imps, i.Name())
	}
	for _, sg := range tag.Suggestions {
		sugs = append(sugs, sg.Name())
	}
	ed.implications.Set(imps)
	ed.suggestions.Set(sugs)
	ed.siblings.Set(nil)
	ed.mergeTC.query.Set("")
	gen := ed.gen.Peek() + 1
	ed.gen.Set(gen)
	ed.open.Set(true)
	name := tag.Name()
	async(a, func(ctx context.Context, cl *oxibooru.Client) ([]oxibooru.TagSibling, error) {
		return cl.TagSiblings(ctx, name)
	}, func(sib []oxibooru.TagSibling, err error) {
		if err == nil && ed.gen.Peek() == gen {
			ed.siblings.Set(sib)
		}
	})
}

func (a *App) newTag() {
	ed := a.tags.ed
	ed.tag = nil
	ed.names.Set(nil)
	ed.category.Set(a.session().defaultTagCategory())
	ed.description.Set("")
	ed.implications.Set(nil)
	ed.suggestions.Set(nil)
	ed.siblings.Set(nil)
	ed.gen.Set(ed.gen.Peek() + 1)
	ed.open.Set(true)
}

func (a *App) tagEditorView() {
	ed := a.tags.ed
	sess := a.session()
	creating := ed.tag == nil
	ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
		title := "New Tag"
		if !creating {
			title = a.tagLabel(ed.tag.Name())
		}
		ui.Text(title).Style(s.FontSize(18), bold, grow, s.TextColor(func() s.Color { return sess.tagColor(ed.category.Get()) }))
		iconButton(iconClose, "Close").OnClick(func() {
			ed.open.Set(false)
			a.tags.row.Set("")
		})
	})
	if !creating {
		name := ed.tag.Name()
		ui.Row().Style(s.Gap(8)).Children(func() {
			ui.Text(pluralize(ed.tag.Usages, "post", "posts")).Style(muted, oneLine)
			ui.Link("Show posts", "").OnClick(func() { a.router.Push(postsURL(tagQuery(name))) })
		})
	}
	canName := creating || sess.can("tag_edit_name")
	section("Names", func() {
		ui.TokenField(ed.names, []string{}).Label("Names").Placeholder("Add a name…").Disabled(!canName)
		ui.Text("The first is the tag's name; the others are aliases.").Style(small, muted)
	})
	section("Category", func() {
		ui.Select(ed.category, sess.tagCategoryNames).Label("Category").Disabled(!creating && !sess.can("tag_edit_category"))
	})
	section("Description", func() {
		ui.TextArea(ed.description).Placeholder("Markdown").Lines(3, 12).
			ReadOnly(!creating && !sess.can("tag_edit_description")).Label("Description")
	})
	section("Implies", func() {
		a.tagField(ed.implications, ed.impTC, "Implied tags").Disabled(!creating && !sess.can("tag_edit_implication"))
		ui.Text("Tagging a post with this tag tags it with these too.").Style(small, muted)
	})
	section("Suggests", func() {
		a.tagField(ed.suggestions, ed.sugTC, "Suggested tags").Disabled(!creating && !sess.can("tag_edit_suggestion"))
	})
	ui.Row().Style(s.Gap(8), s.Justify(s.End)).Children(func() {
		label := "Save"
		if creating {
			label = "Create"
		}
		ui.PrimaryButton(label).Disabled(func() bool { return ed.busy.Get() || len(uniq(ed.names.Get())) == 0 }).OnClick(a.saveTag)
	})
	if creating {
		return
	}
	ui.Show(func() bool { return len(ed.siblings.Get()) > 0 }, func() {
		section("Often Used With", func() {
			ui.Row().Style(s.Wrap(true), s.Gap(4)).Children(func() {
				for i, sib := range ed.siblings.Peek() {
					if i >= 30 {
						break
					}
					name := sib.Tag.Name()
					ui.Link(a.tagLabel(name)+" ("+strconv.Itoa(sib.Occurrences)+")", "").
						Style(small, s.TextColor(sess.tagColor(sib.Tag.Category))).
						OnClick(func() { a.router.Push(postsURL(tagQuery(ed.tag.Name()) + " " + tagQuery(name))) })
				}
			})
		})
	})
	if sess.can("tag_merge") {
		section("Merge Into", func() {
			ui.Text("Moves this tag's posts, implications and suggestions to another tag, then deletes it.").Style(small, muted)
			ui.Row().Style(s.Gap(8)).Children(func() {
				ed.mergeTC.follow(a)
				ui.Autocomplete(ed.mergeTC.query, ed.mergeTC.names).Placeholder("Tag").Label("Tag to merge into").Style(grow)
				ui.Button("Merge…").Disabled(func() bool { return strings.TrimSpace(ed.mergeTC.query.Get()) == "" || ed.busy.Get() }).OnClick(func() {
					target, src := strings.TrimSpace(ed.mergeTC.query.Peek()), *ed.tag
					a.confirm("Merge "+src.Name()+" into "+target+"?", "This can't be undone.", "Merge", func() {
						a.mergeTag(&src, target)
					})
				})
			})
		})
	}
	if sess.can("tag_delete") {
		section("Delete", func() {
			if ed.tag.Usages > 0 {
				ui.Text("Only tags no post uses can be deleted.").Style(small, muted)
			}
			ui.Button("Delete Tag…").Disabled(func() bool { return ed.tag.Usages > 0 || ed.busy.Get() }).
				Style(s.AlignSelf(s.Start), s.TextColor(s.Palette.Danger)).OnClick(func() {
				tag := *ed.tag
				a.confirm("Delete the tag "+tag.Name()+"?", "This can't be undone.", "Delete", func() {
					a.do(func(ctx context.Context, cl *oxibooru.Client) error {
						return cl.DeleteTag(ctx, tag.Name(), tag.Version)
					}, func() {
						ed.open.Set(false)
						a.tags.pg.reload(a)
						a.toast("Deleted " + tag.Name())
					})
				})
			})
		})
	}
}

func (a *App) saveTag() {
	ed := a.tags.ed
	names, imps, sugs := uniq(ed.names.Peek()), uniq(ed.implications.Peek()), uniq(ed.suggestions.Peek())
	cat, desc := ed.category.Peek(), ed.description.Peek()
	ed.busy.Set(true)
	if ed.tag == nil {
		f := oxibooru.TagFields{Names: &names, Category: &cat, Implications: &imps, Suggestions: &sugs}
		if desc != "" {
			f.Description = &desc
		}
		async(a, func(ctx context.Context, cl *oxibooru.Client) (*oxibooru.Tag, error) {
			return cl.CreateTag(ctx, f)
		}, a.tagSaved)
		return
	}
	old := *ed.tag
	f := oxibooru.TagFields{Version: old.Version}
	if !slices.Equal(names, old.Names) {
		f.Names = &names
	}
	if cat != old.Category {
		f.Category = &cat
	}
	if desc != old.Description {
		f.Description = &desc
	}
	var oldImps, oldSugs []string
	for _, i := range old.Implications {
		oldImps = append(oldImps, i.Name())
	}
	for _, sg := range old.Suggestions {
		oldSugs = append(oldSugs, sg.Name())
	}
	if !slices.Equal(imps, oldImps) {
		f.Implications = &imps
	}
	if !slices.Equal(sugs, oldSugs) {
		f.Suggestions = &sugs
	}
	async(a, func(ctx context.Context, cl *oxibooru.Client) (*oxibooru.Tag, error) {
		return cl.UpdateTag(ctx, old.Name(), f)
	}, a.tagSaved)
}

func (a *App) tagSaved(tag *oxibooru.Tag, err error) {
	ed := a.tags.ed
	ed.busy.Set(false)
	if err != nil {
		a.fail(err)
		return
	}
	a.toast("Saved " + tag.Name())
	a.editTag(tag)
	if slices.ContainsFunc(a.tags.pg.items.Peek(), func(t oxibooru.Tag) bool { return t.Name() == tag.Name() }) {
		a.tags.pg.update(func(items []oxibooru.Tag) []oxibooru.Tag {
			for i := range items {
				if items[i].Name() == tag.Name() {
					items[i] = *tag
				}
			}
			return items
		})
		return
	}
	a.tags.pg.reload(a)
}

func (a *App) mergeTag(src *oxibooru.Tag, target string) {
	ed := a.tags.ed
	ed.busy.Set(true)
	async(a, func(ctx context.Context, cl *oxibooru.Client) (*oxibooru.Tag, error) {
		into, err := cl.Tag(ctx, target)
		if err != nil {
			return nil, err
		}
		return cl.MergeTags(ctx, src, into)
	}, func(tag *oxibooru.Tag, err error) {
		ed.busy.Set(false)
		if err != nil {
			a.fail(err)
			return
		}
		a.toast("Merged into " + tag.Name())
		a.editTag(tag)
		a.tags.pg.reload(a)
	})
}
