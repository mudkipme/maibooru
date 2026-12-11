package gui

import (
	"cmp"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// postSyntax is what a search for posts takes, as the server documents it.
var postSyntax = []syntaxExample{
	{"cat", "tagged cat; a tag's names and its aliases match"},
	{"cat*", "a tag starting with cat"},
	{"-dog", "not tagged dog (any token can be negated)"},
	{"id:12 id:10..20", "posts by number, one or a range"},
	{"tag-category:artist", "having tags of a category"},
	{"type:image,animation", "image, animation, video, flash or document"},
	{"safety:safe", "safe, sketchy or unsafe"},
	{"uploader:ada", "uploaded by ada"},
	{"fav:ada comment:ada", "in ada's favorites, commented by ada"},
	{"pool:12 pool-category:series", "in a pool, by ID or name, or of a pool category"},
	{"score:5..", "scored 5 or more"},
	{"tag-count:0", "without tags; also comment-count, fav-count, note-count, relation-count, feature-count"},
	{"note-text:*hello*", "with notes saying something"},
	{"source:*example.com*", "from a source"},
	{"flag:loop flag:sound", "videos that loop, or have sound"},
	{"content-checksum:…", "of a BLAKE3 checksum"},
	{"file-size:..1MB", "files of 1 MB at most"},
	{"width:1920.. height:..1080 area:1000000.. ar:1.7..1.8", "sizes and aspect ratios"},
	{"date:2024-06 edit-date:today", "posted, edited, commented (comment-date), favorited (fav-date), featured (feature-date)"},
	{"special:fav special:liked special:disliked", "your favorites, likes and dislikes"},
	{"special:tumbleweed", "without scores, comments or favorites"},
	{"sort:score sort:random", "sort: id, score, uploader, pool-count, tag-count, comment-count, fav-count, note-count, relation-count, feature-count, type, flag, source, file-size, width, height, area, aspect-ratio, date, edit-date, comment-date, fav-date, feature-date, safety, random"},
	{"sort:date,asc", "sort the other way (or -sort:date)"},
}

var commentFormat = [][2]string{
	{"*italic*  **bold**  ~~struck~~", "Markdown, as on GitHub"},
	{"@426", "a link to post 426"},
	{"#Dragon_Ball", "a link to the posts of a tag"},
	{"+Pirate", "a link to a user"},
	{"[spoiler]…[/spoiler]", "hidden until clicked"},
	{"[sjis]…[/sjis]", "Shift JIS art, in a fixed font"},
	{"[icon]https://…[/icon]", "a link"},
	{"![alt](https://…)", "a picture"},
}

type helpPage struct {
	tab    *ui.Signal[int]
	syntax *ui.Signal[int]
}

func newHelpPage() helpPage {
	return helpPage{tab: ui.NewSignal(0), syntax: ui.NewSignal(0)}
}

func (a *App) helpView() {
	h := a.help
	sess := a.session()
	ui.Column().Style(fill).Children(func() {
		ui.Row().Style(s.Padding(10, 24, 0)).Children(func() {
			ui.Tabs(h.tab, "About", "Search", "Keyboard", "Comments", "Terms").Label("Help")
		})
		ui.ScrollView().Style(grow).Children(func() {
			ui.Column().Style(s.Padding(16, 28, 28), s.Gap(16), s.MaxWidth(820)).Children(func() {
				ui.DynamicOn(h.tab.Get, func(tab int) {
					switch tab {
					case 0:
						a.aboutServer(sess)
					case 1:
						ui.Segmented(h.syntax, "Posts", "Tags", "Pools", "Users", "Comments").Label("Search syntax")
						ui.DynamicOn(h.syntax.Get, func(i int) {
							examples := [][]syntaxExample{postSyntax, tagSyntax, poolSyntax, userSyntax, commentSyntax}[i]
							rows := make([][2]string, len(examples))
							for i, ex := range examples {
								rows[i] = [2]string{ex.token, ex.about}
							}
							table(rows)
						})
						ui.Text("Tokens join with spaces, and all must match. A minus before a token excludes it. Values take ranges (1..4, 1.., ..4) and lists (a,b,c); dates take today, yesterday, a year, a month or a day (2024-06-30). A backslash escapes : * , and a leading minus; quotes take spaces.").
							Style(muted)
					case 2:
						table(shortcutRows)
					case 3:
						ui.Text("Comments, descriptions and notes are Markdown, with a few tags of the server's:").Style(muted)
						table(commentFormat)
					case 4:
						name := ""
						if sess.info != nil {
							name = sess.info.Config.Name
						}
						tos := strings.TrimSuffix(sess.client.SiteURL(), "/") + "/help/tos"
						ui.Text("Using " + cmp.Or(name, "this server") + ", you agree to its terms of service, which its web client shows.")
						ui.Button("Open the Terms of Service").OnClick(func() { a.openURL(tos) })
					}
				})
			})
		})
	})
}

func (a *App) aboutServer(sess *session) {
	info := sess.info
	rows := [][2]string{
		{"Server", cmp.Or(info.Config.Name, "Oxibooru")},
		{"Address", sess.client.SiteURL()},
		{"Posts", formatCount(info.PostCount)},
		{"Disk used", formatBytes(info.DiskUsage)},
	}
	if !info.ServerTime.IsZero() {
		rows = append(rows, [2]string{"Server time", info.ServerTime.Local().Format("Jan 2, 2006 15:04")})
	}
	rows = append(rows, [2]string{"Signed in as", cmp.Or(sess.profile.User, "Guest") + " · " + string(sess.rank())})
	if r := info.Config.DefaultUserRank; r != "" {
		rows = append(rows, [2]string{"New accounts are", string(r)})
	}
	if info.Config.ContactEmail != "" {
		rows = append(rows, [2]string{"Contact", info.Config.ContactEmail})
	}
	rows = append(rows, [2]string{"Maibooru", cmp.Or(a.opts.Version, "dev")})
	ui.Text(cmp.Or(info.Config.Name, "Oxibooru")).Style(s.FontSize(22), bold)
	ui.Text("An image board run by Oxibooru, a server compatible with Szurubooru. Maibooru is a desktop app for it.").Style(muted)
	table(rows)
	section("Accounts", func() {
		ui.Text("The email of an account is only used for its Gravatar and for resetting its password; only its owner and the staff see it. You can delete your account at any time; the posts you uploaded stay.")
	})
}

// table shows rows of a key and what it means.
func table(rows [][2]string) {
	grid2(20, 8).Children(func() {
		for _, r := range rows {
			ui.Text(r[0]).Selectable().Style(tnum, s.MaxWidth(320))
			ui.Text(r[1]).Style(muted)
		}
	})
}
