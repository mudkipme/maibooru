package gui

import (
	"context"
	"fmt"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/mudkipme/maibooru/internal/oxibooru"
)

type categoriesPage struct {
	newTag  newCategory
	newPool newCategory
}

type newCategory struct {
	name  *ui.Signal[string]
	color *ui.Signal[s.Color]
}

func newCategoriesPage() *categoriesPage {
	nc := func() newCategory {
		return newCategory{name: ui.NewSignal(""), color: ui.NewSignal(s.Hex("#6b7280"))}
	}
	return &categoriesPage{newTag: nc(), newPool: nc()}
}

// hexColor writes a color as CSS's #rrggbb.
func hexColor(c s.Color) string {
	c = c.SRGB()
	return fmt.Sprintf("#%02x%02x%02x", c.R, c.G, c.B)
}

// category is a tag or pool category, as the page edits it.
type category struct {
	name, color string
	usages      int
	order       *int
	isDefault   bool
	update      func(oxibooru.CategoryFields)
	makeDefault func()
	remove      func()
}

func (a *App) categoriesView() {
	sess := a.session()
	cp := a.cats
	ui.ScrollView().Style(fill).Children(func() {
		ui.Column().Style(s.Padding(20, 24), s.Gap(28), s.MaxWidth(760)).Children(func() {
			ui.Column().Style(s.Gap(10)).Children(func() {
				ui.Text("Tag Categories").Style(s.FontSize(18), bold)
				ui.Text("Tags show in the colors of their categories, in the categories' order.").Style(muted)
				card().Style(s.Gap(0), s.Padding(0)).Children(func() {
					ui.For(sess.tagCats, func(c oxibooru.TagCategory) string { return c.Name }, func(cat oxibooru.TagCategory) {
						order := cat.Order
						a.categoryRow(category{
							name: cat.Name, color: cat.Color, usages: cat.Usages, order: &order, isDefault: cat.Default,
							update: func(f oxibooru.CategoryFields) {
								f.Version = cat.Version
								a.do(func(ctx context.Context, cl *oxibooru.Client) error {
									_, err := cl.UpdateTagCategory(ctx, cat.Name, f)
									return err
								}, a.refreshCategories)
							},
							makeDefault: func() {
								a.do(func(ctx context.Context, cl *oxibooru.Client) error {
									_, err := cl.SetDefaultTagCategory(ctx, cat.Name)
									return err
								}, a.refreshCategories)
							},
							remove: func() {
								a.do(func(ctx context.Context, cl *oxibooru.Client) error {
									return cl.DeleteTagCategory(ctx, cat.Name, cat.Version)
								}, a.refreshCategories)
							},
						}, "tags", "tag_category")
					})
				})
				if sess.can("tag_category_create") {
					a.newCategoryRow("tag", cp.newTag, func(name, color string) {
						a.do(func(ctx context.Context, cl *oxibooru.Client) error {
							order := len(sess.tagCats.Peek()) + 1
							_, err := cl.CreateTagCategory(ctx, oxibooru.CategoryFields{Name: &name, Color: &color, Order: &order})
							return err
						}, func() {
							cp.newTag.name.Set("")
							a.refreshCategories()
						})
					})
				}
			})
			ui.Column().Style(s.Gap(10)).Children(func() {
				ui.Text("Pool Categories").Style(s.FontSize(18), bold)
				card().Style(s.Gap(0), s.Padding(0)).Children(func() {
					ui.For(sess.poolCats, func(c oxibooru.PoolCategory) string { return c.Name }, func(cat oxibooru.PoolCategory) {
						a.categoryRow(category{
							name: cat.Name, color: cat.Color, usages: cat.Usages, isDefault: cat.Default,
							update: func(f oxibooru.CategoryFields) {
								f.Version = cat.Version
								a.do(func(ctx context.Context, cl *oxibooru.Client) error {
									_, err := cl.UpdatePoolCategory(ctx, cat.Name, f)
									return err
								}, a.refreshCategories)
							},
							makeDefault: func() {
								a.do(func(ctx context.Context, cl *oxibooru.Client) error {
									_, err := cl.SetDefaultPoolCategory(ctx, cat.Name)
									return err
								}, a.refreshCategories)
							},
							remove: func() {
								a.do(func(ctx context.Context, cl *oxibooru.Client) error {
									return cl.DeletePoolCategory(ctx, cat.Name, cat.Version)
								}, a.refreshCategories)
							},
						}, "pools", "pool_category")
					})
				})
				if sess.can("pool_category_create") {
					a.newCategoryRow("pool", cp.newPool, func(name, color string) {
						a.do(func(ctx context.Context, cl *oxibooru.Client) error {
							_, err := cl.CreatePoolCategory(ctx, oxibooru.CategoryFields{Name: &name, Color: &color})
							return err
						}, func() {
							cp.newPool.name.Set("")
							a.refreshCategories()
						})
					})
				}
			})
		})
	})
}

// categoryRow shows a category, editing its name, color and order in
// place.
func (a *App) categoryRow(cat category, of, priv string) {
	sess := a.session()
	color := ui.NewSignal(categoryColor(cat.color))
	name := ui.NewSignal(cat.name)
	ui.Watch(color.Get, func(c, _ s.Color) {
		if hex := hexColor(c); hex != hexColor(categoryColor(cat.color)) {
			cat.update(oxibooru.CategoryFields{Color: &hex})
		}
	})
	ui.Watch(name.Get, func(n, _ string) {
		if nn := strings.TrimSpace(n); nn != "" && nn != cat.name {
			cat.update(oxibooru.CategoryFields{Name: &nn})
		}
	})
	ui.Row().Style(s.Padding(10, 14), s.Gap(12), s.Align(s.Center), s.BorderWidth(s.Pad(0, 0, 1, 0)), s.BorderColor(s.Palette.Border)).Children(func() {
		ui.ColorWell(color).Label("Color of " + cat.name).Disabled(!sess.can(priv + "_edit_color"))
		ui.EditableText(name).Label("Name").Disabled(!sess.can(priv+"_edit_name")).Style(grow, bold, s.TextColor(color.Get))
		ui.Text(pluralize(cat.usages, strings.TrimSuffix(of, "s"), of)).Style(small, muted, s.Width(90))
		if cat.order != nil {
			order := ui.NewSignal(float64(*cat.order))
			ui.Watch(order.Get, func(v, _ float64) {
				if o := int(v); o != *cat.order {
					cat.update(oxibooru.CategoryFields{Order: &o})
				}
			})
			ui.NumberInput(order, -999, 999, 1).Label("Order").Disabled(!sess.can(priv + "_edit_order")).Style(s.Width(90))
		}
		ui.Row().Style(s.Width(150), s.Gap(6), s.Justify(s.End), s.Align(s.Center)).Children(func() {
			if cat.isDefault {
				ui.Badge("Default")
			} else if sess.can(priv + "_set_default") {
				ui.Button("Make Default").OnClick(cat.makeDefault)
			}
			if sess.can(priv+"_delete") && !cat.isDefault {
				iconButton(iconTrash, "Delete "+cat.name).Tooltip("Delete").OnClick(func() {
					a.confirm("Delete the category "+cat.name+"?", "Its "+of+" go to the default category.", "Delete", cat.remove)
				})
			}
		})
	})
}

func (a *App) newCategoryRow(of string, nc newCategory, create func(name, color string)) {
	ok := func() bool { return strings.TrimSpace(nc.name.Get()) != "" }
	add := func() {
		if ui.Untrack(ok) {
			create(strings.TrimSpace(nc.name.Peek()), hexColor(nc.color.Peek()))
		}
	}
	ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
		ui.ColorWell(nc.color).Label("Color of the new category")
		ui.TextInput(nc.name).Placeholder("New " + of + " category").OnSubmit(add).Label("Name of the new " + of + " category").Style(s.Width(240))
		ui.Button("Add").Disabled(func() bool { return !ok() }).OnClick(add)
	})
}
