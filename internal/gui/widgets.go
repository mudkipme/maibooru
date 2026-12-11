package gui

import (
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// flat is the look of the app's flat buttons, which show only as the
// pointer comes.
var flat = s.Of(
	s.Radius(radius), noShrink, s.Align(s.Center),
	s.Hover(s.Background(s.Palette.SurfaceHover)),
	s.Pressed(s.Background(s.Palette.SurfacePressed)),
)

// switchedOn is the look of a flat button switched on.
var switchedOn = s.Of(s.Background(s.Palette.Accent.Alpha(0.16)), s.TextColor(s.Palette.Accent))

// iconButton is a flat button showing an icon, named and explained by
// label.
func iconButton[V ui.SVGValue](ic V, label string) ui.Element {
	return ui.ButtonBase().Label(label).Tooltip(label).Style(flat, s.Size(30, 30), s.Justify(s.Center)).Children(func() {
		ui.Icon(ic).Style(s.FontSize(16))
	})
}

// toolButton is a flat button showing an icon and a text.
func toolButton[V ui.StringValue](ic *ui.SVG, text V, label string) ui.Element {
	return ui.ButtonBase().Label(label).Style(flat, s.Direction(s.Horizontal), s.Height(30), s.Padding(0, 10), s.Gap(6)).Children(func() {
		if ic != nil {
			ui.Icon(ic).Style(s.FontSize(15))
		}
		ui.Text(text).Style(oneLine)
	})
}

// menuButton is a flat button opening a menu, showing an icon, a text and
// an arrow; either may be nil.
func menuButton(ic func() *ui.SVG, text func() string, label string, build func(m *ui.Menu)) ui.Element {
	return ui.ButtonBase().Label(label).Tooltip(label).Style(flat, s.Direction(s.Horizontal), s.Height(30), s.Padding(0, 8, 0, 10), s.Gap(6)).Children(func() {
		if ic != nil {
			ui.Icon(ic).Style(s.FontSize(15))
		}
		if text != nil {
			ui.Text(text).Style(oneLine)
		}
		ui.Icon(iconChevronD).Style(s.FontSize(12), muted)
	}).PopoverMenuButton(build)
}

// on marks a flat button as switched on while active.
func on[V s.BoolValue](b ui.Element, active V) ui.Element {
	return b.Style(s.When(active, switchedOn))
}

// grid2 is a grid of two columns, the first as wide as what it holds.
func grid2(gapX, gapY float32) ui.Element {
	return ui.Box().Style(s.Columns(s.Tracks(s.FitContent(), s.Fr(1))), s.GapX(gapX), s.GapY(gapY))
}

// syntaxExample is a token of a search, and what it finds.
type syntaxExample struct{ token, about string }

var (
	tagSyntax = []syntaxExample{
		{"cat*", "names starting with cat"},
		{"category:artist", "of a category"},
		{"usages:10..", "used in 10 posts or more"},
		{"implies:animal", "implying a tag"},
		{"suggests:cute", "suggesting a tag"},
		{"implication-count:1..", "with implications"},
		{"creation-date:2024", "made in 2024"},
		{"sort:usages", "sort: name, category, usages, creation-date, edit-date, implication-count, suggestion-count, random"},
	}
	poolSyntax = []syntaxExample{
		{"comic*", "names starting with comic"},
		{"category:series", "of a category"},
		{"post-count:5..", "with 5 posts or more"},
		{"edit-date:today", "edited today"},
		{"sort:post-count", "sort: name, category, post-count, creation-date, edit-date, random"},
	}
	userSyntax = []syntaxExample{
		{"ada*", "names starting with ada"},
		{"creation-date:2024", "joined in 2024"},
		{"last-login-date:yesterday", "seen yesterday"},
		{"sort:last-login-date", "sort: name, creation-date, last-login-date, random"},
	}
	commentSyntax = []syntaxExample{
		{"user:ada", "by a user"},
		{"post:12", "under post 12"},
		{"text:*great*", "saying something"},
		{"score:1..", "scored 1 or more"},
		{"sort:score", "sort: user, post, score, creation-date, edit-date, random"},
	}
)

// syntaxHelp is a button showing the tokens a page's search takes, each
// added to the search by a click.
func syntaxHelp(examples []syntaxExample, query *ui.Signal[string]) {
	open := ui.NewSignal(false)
	b := iconButton(iconInfo, "Search syntax").OnClick(func() { open.Set(!open.Peek()) })
	ui.Popover(b, open, func(ui.Element) {
		grid2(14, 6).Style(s.Width(440)).Children(func() {
			for _, ex := range examples {
				ui.Link(ex.token, "").Style(s.FontSize(13)).OnClick(func() {
					q := query.Peek()
					if q != "" && !strings.ContainsAny(q, ":*") {
						q = "*" + q + "*"
					}
					query.Set(strings.TrimSpace(q + " " + ex.token))
					open.Set(false)
				})
				ui.Text(ex.about).Style(small, muted)
			}
		})
		ui.Text("A minus before a token excludes it; ranges take a..b, lists a,b,c.").Style(small, muted, s.Width(440), s.Wrap(true))
	})
}
