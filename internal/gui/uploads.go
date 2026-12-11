package gui

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/netimage"
	"github.com/mudkipme/maibooru/internal/oxibooru"
	"github.com/mudkipme/maibooru/internal/settings"
)

type uploadState int

const (
	upQueued uploadState = iota
	upSending
	upChecking
	upCreating
	upReview // posts look like it: the user says what to take from them
	upDone
	upDuplicate
	upFailed
)

// upload is a file, a link or a picture to make a post of.
type upload struct {
	id   int
	path string
	url  string
	temp bool // path is a file the app made, deleted once done
	name string
	size int64

	tags   *ui.Signal[[]string]
	tc     *completer
	safety *ui.Signal[int] // -1 for the queue's
	source *ui.Signal[string]

	// rev changes as what follows does, for the views to follow it.
	rev      *ui.Signal[int]
	preview  ui.ImageSource
	state    uploadState
	progress float64
	exact    *oxibooru.Post
	similar  []oxibooru.SimilarPost
	// lookalikes are the similar posts under review, with what the post
	// takes of each; reviewed is set once the user went through them.
	lookalikes []lookalike
	reviewed   bool
	post       *oxibooru.Post
	err        error
}

// lookalike is a post that looks like an upload: the upload copies its
// tags, and is related to it, as the user chooses.
type lookalike struct {
	post     oxibooru.Post
	distance float64
	copyTags *ui.Signal[bool]
	relate   *ui.Signal[bool]
}

func newUpload(it upload) *upload {
	it.tags = ui.NewSignalFunc[[]string](nil, slices.Equal)
	it.tc = newCompleter()
	it.safety = ui.NewSignal(-1)
	if it.source == nil {
		it.source = ui.NewSignal("")
	}
	it.rev = ui.NewSignal(0)
	return &it
}

// changed tells the views the upload changed.
func (it *upload) changed() { it.rev.Set(it.rev.Peek() + 1) }

// status returns the upload's state, followed by a binding reading it.
func (it *upload) status() uploadState {
	it.rev.Get()
	return it.state
}

// inFlight reports whether an upload is on its way.
func (it *upload) inFlight() bool {
	return it.state == upSending || it.state == upChecking || it.state == upCreating
}

// pending reports whether an upload waits to be uploaded.
func (it *upload) pending() bool {
	return it.state == upQueued || it.state == upFailed || it.state == upReview
}

// uploads is the queue of uploads, and what they share.
type uploads struct {
	app     *App
	profile string
	items   *ui.Signal[[]*upload]
	next    int

	tags      *ui.Signal[[]string]
	tc        *completer
	safety    *ui.Signal[int]
	source    *ui.Signal[string]
	pool      *ui.Signal[int64]
	poolName  *ui.Signal[string]
	anonymous *ui.Signal[bool]
	running   *ui.Signal[bool]
	created   []int64
	selected  *ui.Signal[int]
	poolFind  *completer
	poolOpen  *ui.Signal[bool]
	fresh     bool
	paused    bool
	linkOpen  *ui.Signal[bool]
	link      *ui.Signal[string]
}

func newUploads(a *App, profile string) *uploads {
	poolFind := newCompleter()
	poolFind.pools = true
	return &uploads{
		app:       a,
		profile:   profile,
		items:     ui.NewSignalFunc[[]*upload](nil, nil),
		tags:      ui.NewSignalFunc[[]string](nil, slices.Equal),
		tc:        newCompleter(),
		safety:    ui.NewSignal(0),
		source:    ui.NewSignal(""),
		pool:      ui.NewSignal[int64](0),
		poolName:  ui.NewSignal(""),
		anonymous: ui.NewSignal(false),
		running:   ui.NewSignal(false),
		selected:  ui.NewSignal(0),
		poolFind:  poolFind,
		poolOpen:  ui.NewSignal(false),
		linkOpen:  ui.NewSignal(false),
		link:      ui.NewSignal(""),
	}
}

var mediaExts = []string{".jpg", ".jpeg", ".jpe", ".jfif", ".png", ".gif", ".webp", ".bmp", ".avif", ".jxl",
	".mp4", ".m4v", ".mov", ".webm", ".swf", ".pdf"}

func isMedia(path string) bool {
	return slices.Contains(mediaExts, strings.ToLower(filepath.Ext(path)))
}

// pendingCount returns how many uploads wait, followed by a binding
// reading it.
func (u *uploads) pendingCount() int {
	n := 0
	for _, it := range u.items.Get() {
		if st := it.status(); st < upDone || st == upFailed {
			n++
		}
	}
	return n
}

// defaults takes the tags and the pool of the page files were dropped on:
// for a new batch in place of the last one's, else where the queue has
// none yet.
func (u *uploads) defaults(tags []string, pool int64) {
	if u.running.Peek() {
		return
	}
	if u.fresh {
		u.fresh = false
		u.tags.Set(nil)
		u.pool.Set(0)
		u.poolName.Set("")
		u.source.Set("")
	}
	if len(u.tags.Peek()) == 0 {
		u.tags.Set(slices.Clone(tags))
	}
	if pool != 0 && u.pool.Peek() == 0 {
		u.pool.Set(pool)
		name := "#" + strconv.FormatInt(pool, 10)
		if p := u.app.pools.find(pool); p != nil {
			name = p.Name()
		}
		u.poolName.Set(name)
	}
}

func (u *uploads) add(it *upload) {
	items := u.items.Peek()
	if len(items) > 0 && !slices.ContainsFunc(items, func(it *upload) bool { return it.state < upDone || it.state == upFailed }) {
		// What was there is done: this starts a new batch.
		u.fresh = true
	}
	u.next++
	it.id = u.next
	u.items.Set(append(slices.Clone(items), it))
	if len(items) == 0 {
		u.selected.Set(it.id)
	}
}

// addFiles queues files, and the media in folders.
func (u *uploads) addFiles(paths []string) {
	for _, path := range paths {
		info, err := os.Stat(path)
		if err != nil {
			continue
		}
		if info.IsDir() {
			var inner []string
			filepath.WalkDir(path, func(p string, d fs.DirEntry, err error) error {
				if err == nil && !d.IsDir() && isMedia(p) {
					inner = append(inner, p)
				}
				return nil
			})
			slices.Sort(inner)
			u.addFiles(inner)
			continue
		}
		if slices.ContainsFunc(u.items.Peek(), func(it *upload) bool { return it.path == path && it.state != upDone }) {
			continue
		}
		it := newUpload(upload{path: path, name: filepath.Base(path), size: info.Size()})
		u.add(it)
		u.makePreview(it)
	}
}

// addURLs queues links, for the server to download.
func (u *uploads) addURLs(urls []string) {
	for _, raw := range urls {
		if slices.ContainsFunc(u.items.Peek(), func(it *upload) bool { return it.url == raw && it.state != upDone }) {
			continue
		}
		name := raw
		if i := strings.LastIndexByte(strings.TrimRight(raw, "/"), '/'); i >= 0 {
			name = raw[i+1:]
		}
		u.add(newUpload(upload{url: raw, name: name, size: -1, source: ui.NewSignal(raw)}))
	}
}

// addImage queues a picture, as a pasted or dropped one.
func (u *uploads) addImage(png []byte) {
	f, err := os.CreateTemp("", "maibooru-paste-*.png")
	if err != nil {
		u.app.fail(err)
		return
	}
	_, err = f.Write(png)
	f.Close()
	if err != nil {
		u.app.fail(err)
		return
	}
	it := newUpload(upload{path: f.Name(), temp: true, name: "Pasted picture.png", size: int64(len(png))})
	u.add(it)
	u.makePreview(it)
}

// makePreview decodes a small picture of an image file.
func (u *uploads) makePreview(it *upload) {
	switch strings.ToLower(filepath.Ext(it.path)) {
	case ".jpg", ".jpeg", ".jpe", ".jfif", ".png", ".gif", ".webp", ".bmp":
	default:
		return
	}
	if it.size > 128<<20 {
		return
	}
	path := it.path
	go func() {
		data, err := os.ReadFile(path)
		if err != nil {
			return
		}
		bm, err := ui.DecodeBitmapScaled(data, 256)
		if err != nil {
			return
		}
		u.app.post(func() {
			it.preview = bm
			it.changed()
		})
	}()
}

func (u *uploads) remove(id int) {
	u.items.Set(slices.DeleteFunc(slices.Clone(u.items.Peek()), func(it *upload) bool {
		if it.id == id && it.temp {
			os.Remove(it.path)
		}
		return it.id == id
	}))
}

func (u *uploads) clearFinished() {
	u.items.Set(slices.DeleteFunc(slices.Clone(u.items.Peek()), func(it *upload) bool {
		done := it.state == upDone || it.state == upDuplicate
		if done && it.temp {
			os.Remove(it.path)
		}
		return done
	}))
}

// start uploads the queue, two at a time.
func (u *uploads) start() {
	if u.running.Peek() {
		return
	}
	for _, it := range u.items.Peek() {
		switch it.state {
		case upFailed:
			it.state, it.err, it.progress = upQueued, nil, 0
		case upReview:
			it.state, it.reviewed, it.progress = upQueued, true, 0
		}
		it.changed()
	}
	u.running.Set(true)
	u.paused = false
	u.created = nil
	for range 2 {
		u.pump()
	}
}

// pump starts the next upload queued, or finishes the queue.
func (u *uploads) pump() {
	a := u.app
	items := u.items.Peek()
	i := slices.IndexFunc(items, func(it *upload) bool { return it.state == upQueued })
	if i < 0 || u.paused {
		if !slices.ContainsFunc(items, (*upload).inFlight) {
			u.finish()
		}
		return
	}
	it := items[i]
	it.state = upSending
	it.changed()
	tags := uniq(append(slices.Clone(u.tags.Peek()), it.tags.Peek()...))
	safety := oxibooru.Safeties[max(0, u.safety.Peek())]
	if v := it.safety.Peek(); v >= 0 {
		safety = oxibooru.Safeties[v]
	}
	if !a.session().safetyEnabled() {
		safety = oxibooru.Safe
	}
	source := strings.TrimSpace(cmp.Or(it.source.Peek(), u.source.Peek()))
	anonymous := u.anonymous.Peek()
	cfg := a.cfg.Peek()
	keepDuplicates, askSimilar := cfg.KeepDuplicates, !cfg.UploadSimilar && !it.reviewed
	var relations []int64
	for _, l := range it.lookalikes {
		if l.copyTags.Peek() {
			tags = uniq(append(tags, l.post.TagNames()...))
		}
		if l.relate.Peek() {
			relations = append(relations, l.post.ID)
		}
	}
	path, rawURL := it.path, it.url
	report := func(st uploadState, progress float64) {
		a.post(func() {
			it.state, it.progress = st, progress
			it.changed()
		})
	}
	type result struct {
		post    *oxibooru.Post
		exact   *oxibooru.Post
		similar []oxibooru.SimilarPost
	}
	profile := a.session().profile.ID
	async(a, func(ctx context.Context, c *oxibooru.Client) (result, error) {
		var r result
		f := oxibooru.PostFields{Tags: &tags, Safety: &safety}
		if source != "" {
			f.Source = &source
		}
		if anonymous {
			f.Anonymous = &anonymous
		}
		if len(relations) > 0 {
			f.Relations = &relations
		}
		if path != "" {
			file, err := os.Open(path)
			if err != nil {
				return r, err
			}
			defer file.Close()
			info, err := file.Stat()
			if err != nil {
				return r, err
			}
			token, err := c.Upload(ctx, filepath.Base(path), file, info.Size(), func(done, total int64) {
				if total > 0 {
					report(upSending, float64(done)/float64(total))
				}
			})
			if err != nil {
				return r, err
			}
			report(upChecking, 1)
			found, err := c.ReverseSearch(ctx, token)
			if err == nil {
				r.exact, r.similar = found.ExactPost, found.SimilarPosts
				if r.exact != nil && !keepDuplicates {
					return r, nil
				}
				if len(r.similar) > 0 && askSimilar {
					return r, errLookalikes
				}
			}
			f.ContentToken = token
		} else {
			f.ContentURL = rawURL
		}
		report(upCreating, 1)
		post, err := c.CreatePost(ctx, f)
		r.post = post
		return r, err
	}, func(r result, err error) {
		it.exact, it.similar = r.exact, r.similar
		switch {
		case err == errLookalikes:
			it.state = upReview
			it.lookalikes = nil
			for _, sp := range r.similar {
				it.lookalikes = append(it.lookalikes, lookalike{post: sp.Post, distance: sp.Distance,
					copyTags: ui.NewSignal(false), relate: ui.NewSignal(true)})
			}
		case err != nil:
			it.state, it.err = upFailed, err
			if !a.cfg.Peek().KeepGoingOnError {
				u.paused = true
			}
		case r.post == nil:
			it.state = upDuplicate
		default:
			it.state, it.post = upDone, r.post
			u.created = append(u.created, r.post.ID)
			a.cfg.Update(func(st *settings.Settings) { st.AddRecentTags(profile, tags...) })
		}
		it.changed()
		u.pump()
	})
}

// errLookalikes stops an upload that looks like posts there already, for
// the user to say what to take from them.
var errLookalikes = errors.New("posts look like it")

// finish adds what was made to the pool chosen, and shows it.
func (u *uploads) finish() {
	a := u.app
	u.running.Set(false)
	a.save()
	if u.paused {
		a.toast("Uploads paused after an error")
	}
	if len(u.created) == 0 {
		return
	}
	a.postsAdded()
	n := len(u.created)
	if pool := u.pool.Peek(); pool != 0 {
		created := slices.Clone(u.created)
		async(a, func(ctx context.Context, c *oxibooru.Client) (*oxibooru.Pool, error) {
			p, err := c.Pool(ctx, pool)
			if err != nil {
				return nil, err
			}
			ids := append(p.PostIDs(), created...)
			return c.UpdatePool(ctx, pool, oxibooru.PoolFields{Version: p.Version, Posts: &ids})
		}, func(p *oxibooru.Pool, err error) {
			if err != nil {
				a.fail(err)
				return
			}
			a.poolChanged(p)
		})
	}
	show := func() { a.router.Push(postsURL("")) }
	a.addToast(ui.Toast{Title: "Uploaded " + pluralize(n, "post", "posts"), Action: "Show", OnAction: show})
	if a.opts.Desktop != nil && a.ctx != nil && !ui.Untrack(a.ctx.WindowActive().Get) {
		a.opts.Desktop.Notify("Uploads finished", "Uploaded "+pluralize(n, "post", "posts")+" to "+cmpOr(a.session().profile.Name, "the server"), show)
	}
}

func (a *App) uploadsView() {
	u := a.up
	a.linkView()
	ui.Row().Style(fill, s.Align(s.Stretch)).Children(func() {
		ui.Column().Style(grow, s.MinWidth(0)).Children(func() {
			ui.Row().Style(s.Padding(10, 14), s.Gap(8), s.Align(s.Center), s.BorderWidth(s.Pad(0, 0, 1, 0)), s.BorderColor(s.Palette.Border)).Children(func() {
				ui.Text("Uploads").Style(s.FontSize(16), bold)
				ui.Text(func() string { return pluralize(len(u.items.Get()), "file", "files") }).Style(muted)
				ui.Spacer()
				toolButton(iconPlus, "Add Files…", "Add Files…").OnClick(a.chooseUploads)
				toolButton(iconLink, "Add Link…", "Add Link…").OnClick(func() {
					u.link.Set("")
					u.linkOpen.Set(true)
				})
				ui.Button("Clear Finished").Disabled(func() bool {
					return !slices.ContainsFunc(u.items.Get(), func(it *upload) bool {
						st := it.status()
						return st == upDone || st == upDuplicate
					})
				}).OnClick(u.clearFinished)
			})
			ui.Show(func() bool { return len(u.items.Get()) == 0 }, func() {
				ui.Column().Style(grow, s.Width(s.Fill), centered, s.Gap(10)).Children(func() {
					ui.Icon(iconUpload).Style(s.FontSize(44), muted)
					ui.Text("Drop files or folders here").Style(s.FontSize(18), bold)
					ui.Text("or links and pictures from a browser, or paste them with Ctrl+V").Style(muted)
					ui.PrimaryButton("Choose Files…").OnClick(a.chooseUploads)
				})
			}, func() {
				ui.List(u.items, func(it *upload) int { return it.id }, func(it *upload, r ui.ListRow) {
					a.uploadRow(it, r.Selected)
				}).Select(u.selected).RowLabel(func(it *upload) string { return it.name }).Label("Files to upload").Style(grow, s.Width(s.Fill))
			})
		})
		ui.ScrollView().Style(s.Width(340), noShrink, s.BorderWidth(s.Pad(0, 0, 0, 1)), s.BorderColor(s.Palette.Border)).Children(func() {
			ui.Column().Style(s.Padding(14), s.Gap(14)).Children(a.uploadOptions)
		})
	})
}

// linkView asks for the address of a file the server downloads.
func (a *App) linkView() {
	u := a.up
	ui.Dialog(u.linkOpen, func(ui.Element) {
		ok := func() bool {
			l := u.link.Get()
			return strings.HasPrefix(l, "http://") || strings.HasPrefix(l, "https://")
		}
		add := func() {
			if ui.Untrack(ok) {
				u.addURLs(strings.Fields(u.link.Peek()))
				u.linkOpen.Set(false)
			}
		}
		ui.Text("Add a Link").Style(s.FontSize(16), bold)
		ui.Text("The server downloads what it points to, as a picture, a video, or a page its downloader knows.").
			Style(muted, s.MaxWidth(400))
		ui.TextInput(u.link).Placeholder("https://").OnSubmit(add).AutoFocus().Label("Address").Style(s.Width(400))
		ui.Row().Style(s.Gap(8), s.Justify(s.End)).Children(func() {
			ui.Button("Cancel").OnClick(func() { u.linkOpen.Set(false) })
			ui.PrimaryButton("Add").Disabled(func() bool { return !ok() }).OnClick(add)
		})
	})
}

func (a *App) uploadRow(it *upload, chosen func() bool) {
	sess := a.session()
	u := a.up
	tint := func(color s.Color) s.Attr {
		return s.TextColor(func() s.Color {
			if chosen() {
				return s.Palette.AccentText
			}
			return color
		})
	}
	ui.Row().Style(s.Padding(8, 14), s.Gap(12), s.Align(s.Center)).Children(func() {
		ui.Box().Style(s.Size(56), s.Radius(radius), s.Overflow(s.Clip), s.Background(s.Palette.Surface), centered, noShrink).Children(func() {
			ui.Dynamic(func() {
				it.rev.Get()
				switch {
				case it.preview != nil:
					ui.Image(func() ui.ImageSource { return it.preview }).Fit(ui.Cover).Style(fill)
				case it.post != nil:
					netimage.Image(sess.client.DataURL(it.post.ThumbnailURL), netimage.Options{MaxSide: 160}).Style(fill)
				case it.url != "":
					ui.Icon(iconLink).Style(s.FontSize(20), tint(s.Palette.TextMuted))
				default:
					ic := iconFile
					switch strings.ToLower(filepath.Ext(it.name)) {
					case ".mp4", ".m4v", ".mov", ".webm":
						ic = iconVideo
					}
					ui.Icon(ic).Style(s.FontSize(20), tint(s.Palette.TextMuted))
				}
			})
		})
		ui.Column().Style(grow, s.MinWidth(0), s.Gap(3)).Children(func() {
			ui.Text(it.name).TruncateMiddle().Style(oneLine)
			ui.Dynamic(func() {
				st := it.status()
				meta := it.url
				if it.size >= 0 {
					meta = formatBytes(it.size)
				}
				if len(it.tags.Get()) > 0 || it.safety.Get() >= 0 || it.source.Get() != "" && it.url == "" {
					meta += " · own details"
				}
				switch st {
				case upSending:
					ui.ProgressBar(it.progress).Style(s.Width(200))
				case upChecking:
					meta = "Looking for duplicates…"
				case upCreating:
					meta = "Making the post…"
				case upFailed:
					meta = it.err.Error()
				case upReview:
					meta = "Posts there look like it. Choose what it takes from them, then upload again."
				}
				color := s.Palette.TextMuted
				if st == upFailed {
					color = s.Palette.Danger
				}
				if st != upSending {
					ui.Text(meta).Style(small, tint(color), s.MaxLines(2))
				}
				if st == upDuplicate && it.exact != nil {
					id := it.exact.ID
					ui.Row().Style(s.Gap(6)).Children(func() {
						ui.Text("Already there:").Style(small, tint(s.Palette.Warning))
						ui.Link("post "+strconv.FormatInt(id, 10), "").Style(small).OnClick(func() { a.openPost(nil, id) })
					})
				}
				if st == upReview {
					ui.Row().Style(s.Wrap(true), s.Gap(10), s.Padding(4, 0)).Children(func() {
						for _, l := range it.lookalikes {
							ui.Row().Style(s.Gap(8), s.Padding(6), s.Radius(radius), s.BorderWidth(1), s.BorderColor(s.Palette.Border),
								s.Background(s.Palette.Background), s.TextColor(s.Palette.Text)).Children(func() {
								ui.ButtonBase().Label("Post "+strconv.FormatInt(l.post.ID, 10)).Style(s.Size(56), s.Radius(radius), s.Overflow(s.Clip)).
									OnClick(func() { a.openPost(nil, l.post.ID) }).Children(func() {
									netimage.Image(sess.client.DataURL(l.post.ThumbnailURL), netimage.Options{MaxSide: 160}).Style(fill)
								})
								ui.Column().Style(s.Gap(2)).Children(func() {
									ui.Text(fmt.Sprintf("#%d · %d%% alike", l.post.ID, int((1-l.distance)*100))).Style(small)
									ui.Checkbox(l.copyTags, "Copy tags")
									ui.Checkbox(l.relate, "Add relation")
								})
							})
						}
					})
				} else if len(it.similar) > 0 && st != upDuplicate {
					ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
						ui.Text("Looks like").Style(small, tint(s.Palette.TextMuted))
						for i, sp := range it.similar {
							if i >= 4 {
								break
							}
							ui.Link(fmt.Sprintf("#%d (%d%%)", sp.Post.ID, int((1-sp.Distance)*100)), "").Style(small).
								OnClick(func() { a.openPost(nil, sp.Post.ID) })
						}
					})
				}
			})
		})
		ui.DynamicOn(it.status, func(st uploadState) {
			switch st {
			case upDone:
				ui.Icon(iconCheck).Style(tint(s.Palette.Success))
				if it.post != nil {
					id := it.post.ID
					ui.Button("Open").OnClick(func() { a.openPost(nil, id) })
				}
			case upDuplicate:
				ui.Icon(iconAlert).Style(tint(s.Palette.Warning))
			case upSending, upChecking, upCreating:
				ui.Spinner()
			default:
				iconButton(iconClose, "Remove "+it.name).Tooltip("Remove").OnClick(func() { u.remove(it.id) })
			}
		})
	})
}

func (a *App) uploadOptions() {
	u := a.up
	sess := a.session()
	pending := func() int {
		n := 0
		for _, it := range u.items.Get() {
			it.status()
			if it.pending() {
				n++
			}
		}
		return n
	}
	ui.Text("For every file").Style(s.FontSize(16), bold)
	section("Tags", func() {
		a.tagField(u.tags, u.tc, "Tags of every file")
	})
	if sess.safetyEnabled() {
		section("Safety", func() {
			ui.Segmented(u.safety, "Safe", "Sketchy", "Unsafe").FillEqually().Label("Safety")
		})
	}
	section("Source", func() {
		ui.TextInput(u.source).Placeholder("Where they come from").Label("Source")
	})
	section("Pool", func() {
		ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
			ui.Show(func() bool { return u.pool.Get() == 0 }, func() {
				ui.Text("None").Style(muted, grow)
			}, func() {
				ui.Icon(iconLayers).Style(muted)
				ui.Text(u.poolName.Get).Style(grow, oneLine)
				iconButton(iconClose, "No pool").OnClick(func() {
					u.pool.Set(0)
					u.poolName.Set("")
				})
			})
			choose := ui.Button("Choose…").OnClick(func() { u.poolOpen.Set(!u.poolOpen.Peek()) })
			ui.Popover(choose, u.poolOpen, func(ui.Element) {
				u.poolFind.follow(a)
				ui.TextInput(u.poolFind.query).Placeholder("Find a pool").Search().AutoFocus().Label("Find a pool").Style(s.Width(260))
				ui.For(u.poolFind.found, func(p oxibooru.MicroTag) string { return p.Name() }, func(p oxibooru.MicroTag) {
					name := p.Name()
					ui.Button(name).Style(s.Width(s.Fill)).OnClick(func() {
						u.poolName.Set(name)
						u.poolOpen.Set(false)
						async(a, func(ctx context.Context, cl *oxibooru.Client) (*oxibooru.Pool, error) {
							page, err := cl.Pools(ctx, oxibooru.Search{Query: "name:" + oxibooru.Escape(name), Limit: 1, Fields: []string{"id", "names"}})
							if err != nil || len(page.Results) == 0 {
								return nil, cmp.Or(err, errNotFound("pool "+name))
							}
							return &page.Results[0], nil
						}, func(p *oxibooru.Pool, err error) {
							if err != nil {
								a.fail(err)
								return
							}
							u.pool.Set(p.ID)
						})
					})
				})
			})
		})
	})
	if sess.can("post_create_anonymous") {
		ui.Checkbox(u.anonymous, "Upload anonymously")
	}
	ui.Checkbox(a.settingBool(func(st *settings.Settings) *bool { return &st.KeepDuplicates }), "Upload files the server has already")
	ui.Checkbox(a.settingBool(func(st *settings.Settings) *bool { return &st.UploadSimilar }), "Upload files like posts there without asking")
	ui.Checkbox(a.settingBool(func(st *settings.Settings) *bool { return &st.KeepGoingOnError }), "Keep going after an error")

	ui.PrimaryButton(func() string {
		if n := pending(); n > 0 {
			return "Upload " + pluralize(n, "File", "Files")
		}
		return "Upload"
	}).Disabled(func() bool { return pending() == 0 || u.running.Get() || !sess.can("post_create") }).Style(s.Width(s.Fill)).OnClick(func() {
		a.save()
		u.start()
	})
	ui.Show(u.running, func() {
		ui.Row().Style(s.Gap(8)).Children(func() {
			ui.Spinner()
			ui.Text("Uploading…").Style(muted)
		})
	})

	ui.DynamicOn(func() *upload {
		id := u.selected.Get()
		for _, it := range u.items.Get() {
			if it.id == id && func() bool { it.status(); return it.pending() }() {
				return it
			}
		}
		return nil
	}, func(it *upload) {
		if it == nil {
			return
		}
		ui.Divider()
		ui.Text("For "+it.name).Style(s.FontSize(16), bold, s.MaxLines(2))
		section("Its Own Tags", func() {
			a.tagField(it.tags, it.tc, "Tags of this file")
		})
		if sess.safetyEnabled() {
			section("Its Safety", func() {
				i := ui.NewSignal(it.safety.Peek() + 1)
				ui.Watch(i.Get, func(v, _ int) { it.safety.Set(v - 1) })
				ui.Segmented(i, "Same", "Safe", "Sketchy", "Unsafe").FillEqually().Label("Safety of this file")
			})
		}
		section("Its Source", func() {
			ui.TextInput(it.source).Placeholder("Same as every file").Label("Source of this file")
		})
	})
}
