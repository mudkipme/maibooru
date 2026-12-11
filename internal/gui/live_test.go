package gui

import (
	"context"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/egoist/mygo/transfer"
	"github.com/mudkipme/maibooru/internal/oxibooru"
)

// TestLiveApp goes through the app against the server at
// $MAIBOORU_TEST_SERVER as the user $MAIBOORU_TEST_USER, whose password is
// $MAIBOORU_TEST_PASSWORD, saving what it shows into $MAIBOORU_SHOTS.
func TestLiveApp(t *testing.T) {
	server, user, pass := os.Getenv("MAIBOORU_TEST_SERVER"), os.Getenv("MAIBOORU_TEST_USER"), os.Getenv("MAIBOORU_TEST_PASSWORD")
	if server == "" || user == "" {
		t.Skip("MAIBOORU_TEST_SERVER and MAIBOORU_TEST_USER are not set")
	}
	h := newHarness(t, nil)
	a := h.app
	h.shot("01-connect")

	a.connect.url.Set(server)
	a.discover()
	h.until("the server", func() bool { return a.connect.step.Peek() == stepSignIn })
	h.shot("02-signin")

	a.connect.user.Set(user)
	a.connect.password.Set(pass)
	a.signIn(false)
	h.until("signing in", a.ready)
	if a.session().client.Credentials().Token == "" {
		t.Fatal("no token after signing in")
	}

	a.router.Push("/posts")
	h.settle(0)
	f := a.feedOf("")
	h.until("the posts", func() bool { return len(f.posts.Peek()) > 0 })
	h.settle(1500 * time.Millisecond)
	h.shot("03-library")

	first := f.posts.Peek()[0]
	f.cursor.Set(first.ID)
	f.chosen.Replace(first.ID)
	h.until("the inspector", func() bool { p := a.insp.post.Peek(); return p != nil && p.ID == first.ID })
	h.settle(800 * time.Millisecond)
	h.shot("04-inspector")

	// Edit the tags in the inspector, and save.
	tag := "maibooru_ui_" + strconv.FormatInt(time.Now().UnixNano()%1e6, 10)
	a.insp.draft.tags.Update(func(tags []string) []string { return append(slices.Clip(tags), tag) })
	a.insp.save(a)
	h.until("saving", func() bool { return !a.insp.saving.Peek() })
	if names := a.insp.post.Peek().TagNames(); !slices.Contains(names, tag) {
		t.Errorf("tags after saving: %v", names)
	}

	// Several chosen: the bulk editor.
	for _, p := range f.posts.Peek()[1:4] {
		f.chosen.Add(p.ID)
	}
	h.settle(500 * time.Millisecond)
	h.shot("05-bulk")
	f.chosen.Replace(first.ID)

	a.openPost(f, first.ID)
	shown := func() bool {
		m := a.viewer.media.Peek()
		return m != nil && m.state.Peek() != ""
	}
	h.until("the viewer", shown)
	a.viewer.showPanel.Set(true)
	h.settle(500 * time.Millisecond)
	h.shot("06-viewer")

	// An animation plays as a video of its frames, and a video with the
	// system's media framework.
	for _, typ := range []oxibooru.PostType{oxibooru.TypeAnimation, oxibooru.TypeVideo} {
		posts := f.posts.Peek()
		i := slices.IndexFunc(posts, func(p oxibooru.Post) bool { return p.Type == typ })
		if i < 0 {
			continue
		}
		a.openPost(f, posts[i].ID)
		h.until("the "+string(typ), func() bool {
			m := a.viewer.media.Peek()
			return m != nil && m.postID == posts[i].ID && (m.state.Peek() == "player" || m.state.Peek() == "thumb")
		})
		if m := a.viewer.media.Peek(); typ == oxibooru.TypeAnimation && m.player == nil {
			t.Errorf("the animation doesn't play: %v", m.err)
		}
		h.settle(1500 * time.Millisecond)
		h.shot("06-" + string(typ))
	}

	h.tt.SetDark(true)
	a.router.Push(postsURL(""))
	h.settle(800 * time.Millisecond)
	h.shot("07-dark")
	a.openPost(f, first.ID)
	h.settle(800 * time.Millisecond)
	h.shot("07-dark-viewer")
	h.tt.SetDark(false)

	a.router.Push(postsURL("sort:score type:image"))
	h.settle(1200 * time.Millisecond)
	h.shot("07-search")

	a.router.Push("/tags")
	h.until("the tags", func() bool { return len(a.tags.pg.items.Peek()) > 0 })
	a.editTag(&a.tags.pg.items.Peek()[0])
	h.settle(800 * time.Millisecond)
	h.shot("08-tags")

	a.router.Push("/pools")
	h.until("the pools", func() bool { return a.pools.pg.started && !a.pools.pg.loading.Peek() })
	h.settle(1000 * time.Millisecond)
	h.shot("09-pools")
	if pools := a.pools.pg.items.Peek(); len(pools) > 0 {
		id := pools[0].ID
		a.router.Push("/pool/" + strconv.FormatInt(id, 10))
		h.until("the pool", func() bool { pd := a.pools.details[id]; return pd != nil && pd.pool.Peek() != nil })
		h.settle(1000 * time.Millisecond)
		h.shot("10-pool")
	}

	a.router.Push("/categories")
	h.settle(300 * time.Millisecond)
	h.shot("11-categories")

	a.router.Push("/history")
	h.until("the history", func() bool { return len(a.history.pg.items.Peek()) > 0 })
	h.shot("12-history")

	a.router.Push("/user/" + user)
	h.until("the account", func() bool { return a.account != nil && a.account.user.Peek() != nil })
	h.settle(500 * time.Millisecond)
	h.shot("13-account")

	a.router.Push("/")
	h.until("the overview", func() bool { o := a.home.ov.Peek(); return o != nil && len(o.recent) > 0 })
	h.settle(1000 * time.Millisecond)
	h.shot("14-overview")

	// Upload a picture made here, with a tag, as dropping it does.
	dir := t.TempDir()
	file := filepath.Join(dir, "made.png")
	img := image.NewRGBA(image.Rect(0, 0, 120, 90))
	seed := uint8(time.Now().UnixNano())
	for y := range 90 {
		for x := range 120 {
			img.Set(x, y, color.RGBA{uint8(x * 2), seed, uint8(y * 2), 255})
		}
	}
	out, _ := os.Create(file)
	png.Encode(out, img)
	out.Close()
	drop, err := transfer.FileData(file)
	if err != nil {
		t.Fatal(err)
	}
	a.received(drop)
	if a.router.Path() != "/uploads" || len(a.up.items.Peek()) != 1 {
		t.Fatalf("after the drop: page %s, %d uploads", a.router.Path(), len(a.up.items.Peek()))
	}
	a.up.tags.Set([]string{"maibooru_upload_test"})
	h.settle(300 * time.Millisecond)
	h.shot("15-uploads")
	a.up.start()
	h.until("the upload", func() bool { return !a.up.running.Peek() })
	it := a.up.items.Peek()[0]
	if it.state != upDone || it.post == nil {
		t.Fatalf("upload state %d: %v", it.state, it.err)
	}
	h.settle(500 * time.Millisecond)
	h.shot("16-uploaded")

	// The same file again is a duplicate.
	a.up.addFiles([]string{file})
	a.up.start()
	h.until("the second upload", func() bool { return !a.up.running.Peek() })
	items := a.up.items.Peek()
	if last := items[len(items)-1]; last.state != upDuplicate || last.exact == nil || last.exact.ID != it.post.ID {
		t.Errorf("second upload: state %d, exact %v", last.state, last.exact)
	}

	// Delete the post made.
	id, version := it.post.ID, it.post.Version
	a.do(func(ctx context.Context, c *oxibooru.Client) error { return c.DeletePost(ctx, id, version) }, nil)
	h.settle(300 * time.Millisecond)

	a.router.Push("/settings")
	h.settle(300 * time.Millisecond)
	h.shot("17-settings")
	a.router.Push("/help")
	h.settle(300 * time.Millisecond)
	h.shot("18-help")

	a.signOut()
	h.settle(300 * time.Millisecond)
	if a.session() != nil || a.connect.step.Peek() != stepSignIn {
		t.Errorf("after signing out: session %v, step %d", a.session() != nil, a.connect.step.Peek())
	}
}
