package gui

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"

	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"
	"github.com/mudkipme/maibooru/internal/cache"
	"github.com/mudkipme/maibooru/internal/oxibooru"
	"github.com/mudkipme/maibooru/internal/settings"
)

func urlQueryEscape(s string) string { return url.QueryEscape(s) }

// postsMenu fills the menu of posts chosen in the library.
func (a *App) postsMenu(m *ui.Menu, f *feed, posts []*oxibooru.Post) {
	s := a.session()
	if len(posts) == 0 {
		return
	}
	one := len(posts) == 1
	if one {
		m.Item("Open").Shortcut(0, ui.KeyEnter).OnClick(func() {
			a.openPost(f, posts[0].ID)
		})
		m.Item("Open in Default App").OnClick(func() {
			a.openExternally(posts[0])
		})
		m.Item("Open in Browser").OnClick(func() {
			a.openURL(a.postLink(posts[0].ID))
		})
		m.Separator()
	}
	if s.me() != nil && s.can("post_favorite") {
		allFav := true
		for _, p := range posts {
			allFav = allFav && p.OwnFavorite
		}
		label := "Add to Favorites"
		if allFav {
			label = "Remove from Favorites"
		}
		m.Item(label).Shortcut(0, ui.KeyL).OnClick(func() {
			a.toggleFavorites(posts)
		})
	}
	if s.me() != nil && s.can("post_score") && one {
		p := posts[0]
		m.Submenu("Rate", func(m *ui.Menu) {
			for _, r := range []struct {
				label string
				score int
			}{{"Like", 1}, {"Neutral", 0}, {"Dislike", -1}} {
				m.Item(r.label).Radio(p.OwnScore == r.score).OnClick(func() {
					a.ratePost(p.ID, r.score)
				})
			}
		})
	}
	if s.safetyEnabled() && s.can("post_edit_safety") {
		m.Submenu("Safety", func(m *ui.Menu) {
			for _, sf := range oxibooru.Safeties {
				all := true
				for _, p := range posts {
					all = all && p.Safety == sf
				}
				m.Item(safetyLabel(sf)).Radio(all).OnClick(func() {
					a.bulkEdit(posts, bulkChange{safety: sf})
				})
			}
		})
	}
	if s.can("pool_edit_post") || s.can("pool_create") {
		m.Item("Add to Pool…").OnClick(func() {
			a.pickPool(postIDs(posts))
		})
	}
	m.Separator()
	if one {
		m.Item("Copy Link").Shortcut(ui.Cmd, ui.KeyC).OnClick(func() {
			a.copyText(a.postLink(posts[0].ID))
		})
		if share := a.opts.ShareLink; share != nil {
			m.Item("Share Link…").OnClick(func() {
				a.fail(share(a.postLink(posts[0].ID)))
			})
		}
		m.Item("Copy Content Address").OnClick(func() {
			a.copyText(s.client.DataURL(posts[0].ContentURL))
		})
		m.Item("Copy ID").OnClick(func() {
			a.copyText(strconv.FormatInt(posts[0].ID, 10))
		})
	}
	label := "Save As…"
	if !one {
		label = fmt.Sprintf("Save %d Posts to Folder…", len(posts))
	}
	m.Item(label).OnClick(func() {
		a.export(posts)
	})
	if one {
		if path, ok := a.opts.Cache.Cached(s.client.SiteURL(), posts[0]); ok {
			if a.opts.Desktop != nil {
				m.Item("Show in Folder").OnClick(func() { a.opts.Desktop.ShowInFolder(path) })
			}
		}
	}
	if one && s.can("post_reverse_search") {
		m.Item("Find Similar Posts").OnClick(func() {
			a.findSimilar(posts[0])
		})
	}
	if one {
		p := posts[0]
		content := url.QueryEscape(s.client.DataURL(p.ContentURL))
		m.Submenu("Search Elsewhere", func(m *ui.Menu) {
			m.Item("IQDB").OnClick(func() {
				a.openURL("https://iqdb.org/?url=" + content)
			})
			if p.ChecksumMD5 != "" {
				m.Item("Danbooru").OnClick(func() {
					a.openURL("https://danbooru.donmai.us/posts?tags=md5:" + p.ChecksumMD5)
				})
			}
			m.Item("Google Lens").OnClick(func() {
				a.openURL("https://lens.google.com/uploadbyurl?url=" + content)
			})
		})
	}
	if one && (s.can("post_edit_content") || s.can("post_edit_thumbnail")) {
		m.Submenu("Replace", func(m *ui.Menu) {
			if s.can("post_edit_content") {
				m.Item("Content…").OnClick(func() {
					a.replaceFile(posts[0], false)
				})
			}
			if s.can("post_edit_thumbnail") {
				m.Item("Thumbnail…").OnClick(func() {
					a.replaceFile(posts[0], true)
				})
			}
			if s.can("post_edit_thumbnail") && posts[0].HasCustomThumbnail {
				m.Item("Discard Custom Thumbnail").OnClick(func() {
					id, version := posts[0].ID, posts[0].Version
					async(a, func(ctx context.Context, c *oxibooru.Client) (*oxibooru.Post, error) {
						return c.DiscardThumbnail(ctx, id, version)
					}, func(np *oxibooru.Post, err error) {
						if err != nil {
							a.fail(err)
							return
						}
						a.postChanged(np)
					})
				})
			}
		})
	}
	if s.can("post_feature") && one {
		m.Item("Feature on Front Page").OnClick(func() {
			a.featurePost(posts[0].ID)
		})
	}
	if s.can("post_merge") && len(posts) == 2 {
		m.Item("Merge…").OnClick(func() {
			a.askMerge(*posts[1], *posts[0])
		})
	}
	if s.can("post_delete") {
		m.Separator()
		label := "Delete"
		if !one {
			label = fmt.Sprintf("Delete %d Posts", len(posts))
		}
		m.Item(label+"…").Danger().Shortcut(0, ui.KeyDelete).OnClick(func() {
			a.deletePosts(posts)
		})
	}
}

func postIDs(posts []*oxibooru.Post) []int64 {
	ids := make([]int64, len(posts))
	for i, p := range posts {
		ids[i] = p.ID
	}
	return ids
}

func (a *App) openURL(u string) {
	a.ctx.OpenURLThen(u, a.fail)
}

// dragOut lets el drag posts into other apps, as files.
func (a *App) dragOut(el ui.Element, posts func() []*oxibooru.Post) {
	el.DragDataFrom(func() transfer.Data {
		a.draggingOut.Set(true)
		return a.dragData(posts())
	}, transfer.DragOptions{Done: func(transfer.Result) { a.draggingOut.Set(false) }})
}

// dragData offers the files of posts, downloading those not kept yet as
// the drag goes: the app they're dropped on waits for them.
func (a *App) dragData(posts []*oxibooru.Post) transfer.Data {
	s := a.session()
	items := make([]transfer.Item, 0, len(posts))
	for _, p := range posts {
		post := *p
		var (
			path string
			err  error
			done = make(chan struct{})
		)
		go func() {
			defer close(done)
			path, err = a.opts.Cache.Fetch(s.ctx, s.client, &post, nil)
		}()
		items = append(items, transfer.NewItem(transfer.Lazy(transfer.FileList, func() ([]byte, error) {
			<-done
			if err != nil {
				return nil, err
			}
			d, err := transfer.FileData(path)
			if err != nil {
				return nil, err
			}
			return d.Read(transfer.FileList)
		})))
	}
	return transfer.New(items...)
}

// toggleFavorites adds posts to the favorites, or takes them out when all
// are in already.
func (a *App) toggleFavorites(posts []*oxibooru.Post) {
	if len(posts) == 0 || a.session().me() == nil {
		return
	}
	fav := false
	for _, p := range posts {
		fav = fav || !p.OwnFavorite
	}
	ids := postIDs(posts)
	for _, id := range ids {
		async(a, func(ctx context.Context, c *oxibooru.Client) (*oxibooru.Post, error) {
			return c.SetFavorite(ctx, id, fav)
		}, func(p *oxibooru.Post, err error) {
			if err != nil {
				a.fail(err)
				return
			}
			a.postChanged(p)
		})
	}
}

func (a *App) ratePost(id int64, score int) {
	async(a, func(ctx context.Context, c *oxibooru.Client) (*oxibooru.Post, error) {
		return c.RatePost(ctx, id, score)
	}, func(p *oxibooru.Post, err error) {
		if err != nil {
			a.fail(err)
			return
		}
		a.postChanged(p)
	})
}

func (a *App) featurePost(id int64) {
	async(a, func(ctx context.Context, c *oxibooru.Client) (*oxibooru.Post, error) {
		return c.FeaturePost(ctx, id)
	}, func(p *oxibooru.Post, err error) {
		if err != nil {
			a.fail(err)
			return
		}
		a.toast("Featured on the front page")
		a.home.stale()
	})
}

// deletePosts asks, then deletes posts.
func (a *App) deletePosts(posts []*oxibooru.Post) {
	if len(posts) == 0 || !a.session().can("post_delete") {
		return
	}
	title := "Delete this post?"
	if len(posts) > 1 {
		title = fmt.Sprintf("Delete %d posts?", len(posts))
	}
	type target struct {
		id      int64
		version oxibooru.Version
	}
	var targets []target
	for _, p := range posts {
		targets = append(targets, target{p.ID, p.Version})
	}
	a.confirm(title, "The server deletes them for everyone. This can't be undone.", "Delete", func() {
		async(a, func(ctx context.Context, c *oxibooru.Client) ([]int64, error) {
			var done []int64
			var errs []error
			for _, t := range targets {
				version := t.version
				if version == "" {
					p, err := c.Post(ctx, t.id, "version")
					if err != nil {
						errs = append(errs, err)
						continue
					}
					version = p.Version
				}
				if err := c.DeletePost(ctx, t.id, version); err != nil {
					errs = append(errs, fmt.Errorf("post %d: %w", t.id, err))
					continue
				}
				done = append(done, t.id)
			}
			return done, errors.Join(errs...)
		}, func(done []int64, err error) {
			a.postsDeleted(done...)
			if err != nil {
				a.fail(err)
			} else {
				a.toast(pluralize(len(done), "post", "posts") + " deleted")
			}
			if p := a.viewer.post(); p != nil && slices.Contains(done, p.ID) {
				a.router.Back()
			}
		})
	})
}

// export saves posts' content: one where the user chooses, several into a
// folder.
func (a *App) export(posts []*oxibooru.Post) {
	desk := a.opts.Desktop
	if desk == nil || len(posts) == 0 {
		return
	}
	snapshot := make([]oxibooru.Post, len(posts))
	for i, p := range posts {
		snapshot[i] = *p
	}
	s := a.session()
	go func() {
		var dests []string
		if len(snapshot) == 1 {
			dest, err := desk.SaveFile(fileName(&snapshot[0]))
			if err != nil || dest == "" {
				a.post(func() { a.fail(err) })
				return
			}
			dests = []string{dest}
		} else {
			dir, err := desk.ChooseFolder()
			if err != nil || dir == "" {
				a.post(func() { a.fail(err) })
				return
			}
			for i := range snapshot {
				dests = append(dests, filepath.Join(dir, fileName(&snapshot[i])))
			}
		}
		var errs []error
		for i := range snapshot {
			src, err := a.opts.Cache.Fetch(s.ctx, s.client, &snapshot[i], nil)
			if err == nil {
				err = copyFile(src, dests[i])
			}
			if err != nil {
				errs = append(errs, fmt.Errorf("post %d: %w", snapshot[i].ID, err))
			}
		}
		a.post(func() {
			if err := errors.Join(errs...); err != nil {
				a.fail(err)
				return
			}
			a.toast("Saved " + pluralize(len(snapshot), "file", "files"))
		})
	}()
}

// fileName names a post's file when saved.
func fileName(p *oxibooru.Post) string {
	return "post-" + strconv.FormatInt(p.ID, 10) + cache.Ext(p)
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

// openExternally opens a post's content in the app the system has for it,
// downloading it first.
func (a *App) openExternally(p *oxibooru.Post) {
	desk := a.opts.Desktop
	if desk == nil {
		return
	}
	post := *p
	s := a.session()
	a.toast("Opening post " + strconv.FormatInt(post.ID, 10) + "…")
	go func() {
		path, err := a.opts.Cache.Fetch(s.ctx, s.client, &post, nil)
		if err == nil {
			err = desk.OpenPath(path)
		}
		if err != nil {
			a.post(func() { a.fail(err) })
		}
	}()
}

// replaceFile asks for a file, and makes it the post's content, or its
// thumbnail.
func (a *App) replaceFile(p *oxibooru.Post, thumbnail bool) {
	desk := a.opts.Desktop
	if desk == nil {
		return
	}
	id := p.ID
	go func() {
		files, err := desk.OpenFiles()
		if err != nil || len(files) == 0 {
			a.post(func() { a.fail(err) })
			return
		}
		path := files[0]
		a.post(func() {
			a.toast("Uploading " + filepath.Base(path) + "…")
			async(a, func(ctx context.Context, c *oxibooru.Client) (*oxibooru.Post, error) {
				f, err := os.Open(path)
				if err != nil {
					return nil, err
				}
				defer f.Close()
				info, err := f.Stat()
				if err != nil {
					return nil, err
				}
				token, err := c.Upload(ctx, path, f, info.Size(), nil)
				if err != nil {
					return nil, err
				}
				cur, err := c.Post(ctx, id, "id", "version")
				if err != nil {
					return nil, err
				}
				fields := oxibooru.PostFields{Version: cur.Version}
				if thumbnail {
					fields.ThumbnailToken = token
				} else {
					fields.ContentToken = token
				}
				return c.UpdatePost(ctx, id, fields)
			}, func(np *oxibooru.Post, err error) {
				if err != nil {
					a.fail(err)
					return
				}
				a.postChanged(np)
				if v := a.viewer.post(); v != nil && v.ID == np.ID {
					a.viewer.reloadMedia(a)
				}
				a.toast("Replaced")
			})
		})
	}()
}

// findSimilar searches for the posts that look like a post.
func (a *App) findSimilar(p *oxibooru.Post) {
	sd := a.similar
	sd.post = *p
	sd.found.Set(nil)
	sd.err.Set(nil)
	sd.busy.Set(true)
	sd.open.Set(true)
	sess := a.session()
	u := sess.client.DataURL(p.ContentURL)
	if p.Type != oxibooru.TypeImage && p.Type != oxibooru.TypeAnimation {
		u = sess.client.DataURL(p.ThumbnailURL)
	}
	id := p.ID
	async(a, func(ctx context.Context, c *oxibooru.Client) (*oxibooru.ImageSearch, error) {
		return c.ReverseSearchURL(ctx, u)
	}, func(r *oxibooru.ImageSearch, err error) {
		if sd.post.ID != id {
			return
		}
		sd.busy.Set(false)
		sd.err.Set(err)
		if err != nil {
			return
		}
		var found []oxibooru.SimilarPost
		if r.ExactPost != nil && r.ExactPost.ID != id {
			found = append(found, oxibooru.SimilarPost{Post: *r.ExactPost})
		}
		for _, sp := range r.SimilarPosts {
			if sp.Post.ID != id {
				found = append(found, sp)
			}
		}
		sd.found.Set(found)
	})
}

// bulkChange is what editing several posts at once changes.
type bulkChange struct {
	add, remove []string
	safety      oxibooru.Safety
}

// bulkEdit applies a change to posts, one after another.
func (a *App) bulkEdit(posts []*oxibooru.Post, ch bulkChange) {
	ids := postIDs(posts)
	a.insp.bulkBusy.Set(true)
	async(a, func(ctx context.Context, c *oxibooru.Client) ([]*oxibooru.Post, error) {
		var out []*oxibooru.Post
		var errs []error
		for _, id := range ids {
			p, err := c.Post(ctx, id, "id", "version", "tags", "safety")
			if err != nil {
				errs = append(errs, err)
				continue
			}
			var f oxibooru.PostFields
			f.Version = p.Version
			if len(ch.add) > 0 || len(ch.remove) > 0 {
				tags := p.TagNames()
				tags = slices.DeleteFunc(tags, func(t string) bool { return slices.Contains(ch.remove, t) })
				for _, t := range ch.add {
					if !slices.Contains(tags, t) {
						tags = append(tags, t)
					}
				}
				f.Tags = &tags
			}
			if ch.safety != "" && ch.safety != p.Safety {
				f.Safety = &ch.safety
			}
			if f.Tags == nil && f.Safety == nil {
				continue
			}
			np, err := c.UpdatePost(ctx, id, f)
			if err != nil {
				errs = append(errs, fmt.Errorf("post %d: %w", id, err))
				continue
			}
			out = append(out, np)
		}
		return out, errors.Join(errs...)
	}, func(changed []*oxibooru.Post, err error) {
		a.insp.bulkBusy.Set(false)
		for _, p := range changed {
			a.postChanged(p)
		}
		if len(ch.add) > 0 {
			profile := a.session().profile.ID
			a.setting(func(st *settings.Settings) { st.AddRecentTags(profile, ch.add...) })
		}
		if err != nil {
			a.fail(err)
			return
		}
		a.toast("Changed " + pluralize(len(changed), "post", "posts"))
	})
}
