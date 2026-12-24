package gui

import (
	"bytes"
	"encoding/json/v2"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"
	"github.com/mudkipme/maibooru/internal/oxibooru"
	"github.com/mudkipme/maibooru/internal/settings"
)

// fakeServer is enough of Oxibooru for the app's tests: posts, their
// updates, uploads and the user signing in.
type fakeServer struct {
	*httptest.Server
	mu      sync.Mutex
	posts   []oxibooru.Post
	updates []map[string]any
	created []map[string]any
	nextID  int64
	thumb   []byte
	// similar is what reverse searches find.
	similar []oxibooru.SimilarPost
	tags    []oxibooru.Tag
	pools   []oxibooru.Pool
}

func (fs *fakeServer) updated() []map[string]any {
	fs.mu.Lock()
	defer fs.mu.Unlock()
	return slices.Clone(fs.updates)
}

func (fs *fakeServer) made() []map[string]any {
	fs.mu.Lock()
	defer fs.mu.Unlock()
	return slices.Clone(fs.created)
}

func newFakeServer(t *testing.T, n int) *fakeServer {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 4, 4))
	for i := range img.Pix {
		img.Pix[i] = 0x80
	}
	img.Set(0, 0, color.RGBA{255, 0, 0, 255})
	var buf bytes.Buffer
	png.Encode(&buf, img)
	fs := &fakeServer{thumb: buf.Bytes()}
	for i := range n {
		id := int64(n - i)
		fs.posts = append(fs.posts, oxibooru.Post{
			ID: id, Version: "v1", Type: oxibooru.TypeImage, Safety: oxibooru.Safe, MimeType: "image/png",
			ThumbnailURL: fmt.Sprintf("data/generated-thumbnails/%d.png", id),
			ContentURL:   fmt.Sprintf("data/posts/%d.png", id),
			CanvasWidth:  4, CanvasHeight: 4,
			Tags: []oxibooru.MicroTag{{Names: []string{"cat"}, Category: "default", Usages: n}},
		})
	}
	fs.nextID = int64(n) + 1
	mux := http.NewServeMux()
	write := func(w http.ResponseWriter, v any) {
		w.Header().Set("Content-Type", "application/json")
		json.MarshalWrite(w, v)
	}
	mux.HandleFunc("GET /api/info", func(w http.ResponseWriter, r *http.Request) {
		write(w, map[string]any{"postCount": len(fs.posts), "config": map[string]any{
			"name": "Fake", "enableSafety": true,
			"privileges": map[string]string{"post_create": "regular", "post_edit_tag": "regular", "post_delete": "moderator"},
		}})
	})
	mux.HandleFunc("GET /api/user/{name}", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") == "" {
			w.WriteHeader(http.StatusUnauthorized)
			write(w, map[string]string{"name": "NotLoggedIn", "title": "Not Logged In", "description": "no"})
			return
		}
		write(w, map[string]any{"name": r.PathValue("name"), "rank": "regular", "version": "u1"})
	})
	mux.HandleFunc("POST /api/user-token/{name}", func(w http.ResponseWriter, r *http.Request) {
		write(w, map[string]any{"token": "tok-" + r.PathValue("name"), "enabled": true, "version": "t1"})
	})
	mux.HandleFunc("GET /api/tag-categories", func(w http.ResponseWriter, r *http.Request) {
		write(w, map[string]any{"results": []map[string]any{{"name": "default", "color": "default", "default": true}}})
	})
	mux.HandleFunc("GET /api/pool-categories", func(w http.ResponseWriter, r *http.Request) {
		write(w, map[string]any{"results": []map[string]any{{"name": "default", "color": "default", "default": true}}})
	})
	mux.HandleFunc("GET /api/posts/", func(w http.ResponseWriter, r *http.Request) {
		fs.mu.Lock()
		defer fs.mu.Unlock()
		offset, _ := strconv.Atoi(r.URL.Query().Get("offset"))
		limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
		end := min(len(fs.posts), offset+limit)
		page := fs.posts[min(offset, end):end]
		write(w, map[string]any{"total": len(fs.posts), "offset": offset, "limit": limit, "results": page})
	})
	mux.HandleFunc("GET /api/tags/", func(w http.ResponseWriter, r *http.Request) {
		fs.mu.Lock()
		defer fs.mu.Unlock()
		write(w, map[string]any{"total": len(fs.tags), "results": fs.tags})
	})
	mux.HandleFunc("GET /api/pools/", func(w http.ResponseWriter, r *http.Request) {
		fs.mu.Lock()
		defer fs.mu.Unlock()
		write(w, map[string]any{"total": len(fs.pools), "results": fs.pools})
	})
	mux.HandleFunc("GET /api/post/{id}", func(w http.ResponseWriter, r *http.Request) {
		fs.mu.Lock()
		defer fs.mu.Unlock()
		id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
		for _, p := range fs.posts {
			if p.ID == id {
				write(w, p)
				return
			}
		}
		w.WriteHeader(http.StatusNotFound)
	})
	mux.HandleFunc("PUT /api/post/{id}", func(w http.ResponseWriter, r *http.Request) {
		fs.mu.Lock()
		defer fs.mu.Unlock()
		var body map[string]any
		json.UnmarshalRead(r.Body, &body)
		fs.updates = append(fs.updates, body)
		id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
		for i := range fs.posts {
			p := &fs.posts[i]
			if p.ID != id {
				continue
			}
			if tags, ok := body["tags"].([]any); ok {
				p.Tags = nil
				for _, t := range tags {
					p.Tags = append(p.Tags, oxibooru.MicroTag{Names: []string{t.(string)}, Category: "default"})
				}
			}
			if s, ok := body["safety"].(string); ok {
				p.Safety = oxibooru.Safety(s)
			}
			p.Version += "+"
			write(w, p)
			return
		}
		w.WriteHeader(http.StatusNotFound)
	})
	mux.HandleFunc("POST /api/uploads", func(w http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body)
		write(w, map[string]string{"token": "upload-token"})
	})
	mux.HandleFunc("POST /api/posts/reverse-search", func(w http.ResponseWriter, r *http.Request) {
		fs.mu.Lock()
		defer fs.mu.Unlock()
		write(w, map[string]any{"exactPost": nil, "similarPosts": append([]oxibooru.SimilarPost{}, fs.similar...)})
	})
	mux.HandleFunc("POST /api/posts/", func(w http.ResponseWriter, r *http.Request) {
		fs.mu.Lock()
		defer fs.mu.Unlock()
		var body map[string]any
		json.UnmarshalRead(r.Body, &body)
		fs.created = append(fs.created, body)
		p := oxibooru.Post{ID: fs.nextID, Version: "v1", Type: oxibooru.TypeImage, Safety: oxibooru.Safe,
			ThumbnailURL: fmt.Sprintf("data/generated-thumbnails/%d.png", fs.nextID)}
		fs.nextID++
		fs.posts = append([]oxibooru.Post{p}, fs.posts...)
		write(w, p)
	})
	mux.HandleFunc("GET /data/", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		w.Write(fs.thumb)
	})
	fs.Server = httptest.NewServer(mux)
	t.Cleanup(fs.Close)
	return fs
}

// signedIn returns a harness signed in to the fake server.
func signedIn(t *testing.T, fs *fakeServer) *harness {
	t.Helper()
	h := newHarness(t, nil)
	signIn(t, h, fs)
	return h
}

// signIn signs a harness in to the fake server, as the user would.
func signIn(t *testing.T, h *harness, fs *fakeServer) {
	t.Helper()
	a := h.app
	cp := &a.connect
	cp.url.Set(fs.URL)
	a.discover()
	h.until("the server", func() bool { return cp.step.Peek() == stepSignIn || cp.err.Peek() != "" })
	if err := cp.err.Peek(); err != "" {
		t.Fatal(err)
	}
	cp.user.Set("ada")
	cp.password.Set("secret")
	a.signIn(false)
	h.until("signing in", func() bool {
		sess := a.session()
		return (sess != nil && sess.ready.Peek()) || cp.err.Peek() != ""
	})
	if err := cp.err.Peek(); err != "" {
		t.Fatal(err)
	}
}

// choose chooses a menu's item: the system's, or one drawn in the window.
func (h *harness) choose(label string) error {
	if err := h.tt.ChooseMenuItem(label); err == nil {
		return nil
	}
	return h.tt.Click(label)
}

// center returns the middle of what label names.
func (h *harness) center(label string) ui.Point {
	h.t.Helper()
	r, ok := h.tt.Find(label)
	if !ok {
		h.t.Fatalf("no %s", label)
	}
	return ui.Point{X: r.X + r.W/2, Y: r.Y + r.H/2}
}

func TestFilesOpenedAtLaunchWaitForTheServer(t *testing.T) {
	fs := newFakeServer(t, 1)
	h := newHarness(t, nil)
	file := filepath.Join(t.TempDir(), "opened.png")
	os.WriteFile(file, fs.thumb, 0o600)
	h.app.Upload(file)
	signIn(t, h, fs)
	items := h.app.up.items.Peek()
	if h.app.router.Path() != "/uploads" || len(items) != 1 || items[0].path != file {
		t.Errorf("page %s, %d uploads", h.app.router.Path(), len(items))
	}
}

func TestSignInKeepsATokenAndAProfile(t *testing.T) {
	fs := newFakeServer(t, 3)
	h := signedIn(t, fs)
	a := h.app
	if got := a.session().client.Credentials(); got.Token != "tok-ada" || got.Password != "" {
		t.Errorf("credentials %+v", got)
	}
	st := a.cfg.Peek()
	p, ok := st.Profile(st.Active)
	if !ok || p.User != "ada" || p.Name != "Fake" || p.API != fs.URL+"/api/" {
		t.Errorf("profile %+v", p)
	}
	tok, _ := a.opts.Secrets.Get(tokenKey(p.ID))
	if string(tok) != "tok-ada" {
		t.Errorf("secret %q", tok)
	}

	// Another start resumes with the token, without asking.
	h2 := newHarness(t, &st)
	h2.app.opts.Secrets.Set(tokenKey(p.ID), tok)
	h2.app.resume(*p)
	h2.until("resuming", func() bool { return h2.app.ready() })
	if u := h2.app.session().me(); u == nil || u.Name != "ada" {
		t.Errorf("resumed as %+v", u)
	}
}

func TestLibraryLoadsPagesAsTheyShow(t *testing.T) {
	fs := newFakeServer(t, 250)
	h := signedIn(t, fs)
	a := h.app
	a.router.Push("/posts")
	h.settle(0)
	f := a.feedOf("")
	h.until("the first page", func() bool { return len(f.posts.Peek()) > 0 })
	if len(f.posts.Peek()) != a.cfg.Peek().PageSize || f.total.Peek() != 250 {
		t.Fatalf("%d posts of %d after the first page", len(f.posts.Peek()), f.total.Peek())
	}
	h.settle(0)
	if !h.tt.HasText("250 posts") {
		t.Error("the count isn't shown")
	}
	// Scrolling to the end loads the rest.
	h.until("every page", func() bool {
		h.tt.Scroll(ui.Point{X: 500, Y: 400}, 0, 4000)
		return f.done.Peek()
	})
	if len(f.posts.Peek()) != 250 {
		t.Errorf("%d posts loaded", len(f.posts.Peek()))
	}
}

func TestSearchOffersRecentTags(t *testing.T) {
	h := signedIn(t, newFakeServer(t, 2))
	a := h.app
	a.setting(func(st *settings.Settings) { st.AddRecentTags(a.session().profile.ID, "re:zero") })
	if err := h.tt.Click("Search"); err != nil {
		t.Fatal(err)
	}
	if err := h.tt.Click(`re\:zero`); err != nil {
		t.Fatal(err)
	}
	h.tt.Key(0, ui.KeyEnter)
	if got := a.router.Query("q"); got != `re\:zero` {
		t.Errorf("search for recent tag went to %q", got)
	}
}

func TestInspectorSavesOnlyWhatChanged(t *testing.T) {
	fs := newFakeServer(t, 5)
	h := signedIn(t, fs)
	a := h.app
	a.router.Push("/posts")
	h.settle(0)
	f := a.feedOf("")
	h.until("the posts", func() bool { return len(f.posts.Peek()) == 5 })
	f.cursor.Set(f.posts.Peek()[0].ID)
	h.until("the inspector", func() bool { return a.insp.post.Peek() != nil })
	a.insp.draft.tags.Update(func(tags []string) []string { return append(slices.Clip(tags), "dog") })
	a.insp.draft.safety.Set(oxibooru.Sketchy)
	h.settle(0)
	if err := h.tt.Click("Save"); err != nil {
		t.Fatal(err)
	}
	h.until("saving", func() bool { return len(fs.updated()) == 1 && !a.insp.saving.Peek() })
	got := fs.updated()[0]
	if got["version"] != "v1" || got["safety"] != "sketchy" || len(got) != 3 {
		t.Errorf("update %v", got)
	}
	if tags := got["tags"].([]any); len(tags) != 2 || tags[1] != "dog" {
		t.Errorf("tags %v", tags)
	}
	h.until("the grid to follow", func() bool { return len(f.posts.Peek()[0].Tags) == 2 })
	if p := f.posts.Peek()[0]; p.Safety != oxibooru.Sketchy {
		t.Errorf("the grid's post %+v", p)
	}
	if recent := a.recentTags(); !slices.Contains(recent, "dog") {
		t.Errorf("recent tags %v", recent)
	}
}

func TestBulkEditAddsTagsToEveryPost(t *testing.T) {
	fs := newFakeServer(t, 4)
	h := signedIn(t, fs)
	a := h.app
	a.router.Push("/posts")
	h.settle(0)
	f := a.feedOf("")
	h.until("the posts", func() bool { return len(f.posts.Peek()) == 4 })
	var ids []int64
	for _, p := range f.posts.Peek()[:3] {
		ids = append(ids, p.ID)
	}
	f.chosen.Replace(ids...)
	h.settle(0)
	if !h.tt.HasText("3 posts chosen") {
		t.Fatalf("no bulk editor: %q", h.tt.Texts())
	}
	a.bulkEdit(f.chosenPosts(), bulkChange{add: []string{"bird"}})
	h.until("the bulk edit", func() bool { return !a.insp.bulkBusy.Peek() })
	if n := len(fs.updated()); n != 3 {
		t.Fatalf("%d updates", n)
	}
	posts := f.posts.Peek()
	for _, p := range posts[:3] {
		if !slices.Contains(p.TagNames(), "bird") {
			t.Errorf("post %d tags %v", p.ID, p.TagNames())
		}
	}
	if slices.Contains(posts[3].TagNames(), "bird") {
		t.Error("the post not chosen changed")
	}
}

func TestDroppedFilesUploadWithTheSearchTags(t *testing.T) {
	fs := newFakeServer(t, 2)
	h := signedIn(t, fs)
	a := h.app
	a.router.Push(postsURL("cat type:image"))
	h.settle(0)

	dir := t.TempDir()
	var files []string
	for _, name := range []string{"a.png", "b.jpg", "notes.txt"} {
		p := filepath.Join(dir, name)
		os.WriteFile(p, fs.thumb, 0o600)
		files = append(files, p)
	}
	d, err := transfer.FileData(filepath.Join(dir, "a.png"), filepath.Join(dir, "b.jpg"))
	if err != nil {
		t.Fatal(err)
	}
	a.received(d)
	// The same file dropped twice is queued once; folders bring their media.
	a.up.addFiles([]string{files[0], dir})
	if a.router.Path() != "/uploads" {
		t.Fatalf("page %s", a.router.Path())
	}
	if n := len(a.up.items.Peek()); n != 2 {
		t.Fatalf("%d uploads queued", n)
	}
	if tags := a.up.tags.Peek(); !slices.Equal(tags, []string{"cat"}) {
		t.Errorf("tags of the uploads %v", tags)
	}
	h.settle(0)
	if err := h.tt.Click("Upload 2 Files"); err != nil {
		t.Fatal(err)
	}
	h.until("the uploads", func() bool { return !a.up.running.Peek() && len(fs.made()) == 2 })
	for _, c := range fs.made() {
		if c["contentToken"] != "upload-token" || c["safety"] != "safe" {
			t.Errorf("created %v", c)
		}
		if tags := c["tags"].([]any); len(tags) != 1 || tags[0] != "cat" {
			t.Errorf("tags %v", tags)
		}
	}
	for _, it := range a.up.items.Peek() {
		if it.state != upDone {
			t.Errorf("%s: state %d, %v", it.name, it.state, it.err)
		}
	}
	h.settle(0)
	if !strings.Contains(strings.Join(h.tt.Texts(), " "), "Open") {
		t.Error("the finished uploads don't open their posts")
	}
}

func TestViewerGoesThroughTheSearch(t *testing.T) {
	fs := newFakeServer(t, 3)
	h := signedIn(t, fs)
	a := h.app
	a.router.Push("/posts")
	h.settle(0)
	f := a.feedOf("")
	h.until("the posts", func() bool { return len(f.posts.Peek()) == 3 })
	posts := f.posts.Peek()
	a.openPost(f, posts[0].ID)
	picture := func(id int64) bool {
		m := a.viewer.media.Peek()
		return a.viewer.id.Peek() == id && m != nil && m.postID == id && m.image != nil
	}
	h.until("the picture", func() bool { return picture(posts[0].ID) })

	h.tt.Key(0, ui.KeyRight)
	next := posts[1].ID
	h.until("the next picture", func() bool { return picture(next) })
	m := a.viewer.media.Peek()
	h.settle(200 * time.Millisecond)
	if a.viewer.media.Peek() != m || m.closed {
		t.Error("the next post's picture was dropped")
	}
	if f.cursor.Peek() != next || !f.chosen.PeekHas(next) {
		t.Errorf("the library's cursor %d", f.cursor.Peek())
	}
	h.tt.Key(0, ui.KeyEscape)
	h.settle(0)
	if a.router.Path() != "/posts" {
		t.Errorf("Escape went to %s", a.router.Path())
	}
}

func TestFilesDroppedOnTheWindowQueueUploads(t *testing.T) {
	fs := newFakeServer(t, 1)
	h := signedIn(t, fs)
	a := h.app
	h.settle(0)
	file := filepath.Join(t.TempDir(), "dropped.png")
	os.WriteFile(file, fs.thumb, 0o600)
	if !h.tt.DropFiles(ui.Point{X: 700, Y: 400}, file) {
		t.Fatal("the window took no files")
	}
	h.settle(0)
	items := a.up.items.Peek()
	if a.router.Path() != "/uploads" || len(items) != 1 || items[0].path != file {
		t.Errorf("page %s, %d uploads", a.router.Path(), len(items))
	}
}

func TestUploadsLikePostsThereWaitForTheUser(t *testing.T) {
	fs := newFakeServer(t, 1)
	fs.similar = []oxibooru.SimilarPost{{Distance: 0.1, Post: oxibooru.Post{ID: 1, ThumbnailURL: "data/t.png",
		Tags: []oxibooru.MicroTag{{Names: []string{"cat"}}, {Names: []string{"orange"}}}}}}
	h := signedIn(t, fs)
	a := h.app
	file := filepath.Join(t.TempDir(), "alike.png")
	os.WriteFile(file, fs.thumb, 0o600)
	a.up.addFiles([]string{file})
	a.up.start()
	h.until("the review", func() bool { return !a.up.running.Peek() })
	it := a.up.items.Peek()[0]
	if it.state != upReview || len(it.lookalikes) != 1 || !it.lookalikes[0].relate.Peek() || len(fs.made()) != 0 {
		t.Fatalf("state %d, lookalikes %+v, %d made", it.state, it.lookalikes, len(fs.made()))
	}
	a.router.Push("/uploads")
	h.settle(0)
	if !h.tt.HasText("Copy tags") || !h.tt.HasText("Upload 1 File") {
		t.Errorf("no review: %q", h.tt.Texts())
	}
	it.lookalikes[0].copyTags.Set(true)
	a.up.start()
	h.until("the upload", func() bool { return !a.up.running.Peek() })
	if it.state != upDone || len(fs.made()) != 1 {
		t.Fatalf("state %d: %v", it.state, it.err)
	}
	made := fs.made()[0]
	if rel := made["relations"].([]any); len(rel) != 1 || rel[0] != float64(1) {
		t.Errorf("relations %v", made["relations"])
	}
	if tags := made["tags"].([]any); len(tags) != 2 || tags[0] != "cat" {
		t.Errorf("tags %v", tags)
	}
}

func TestHelpShowsTheServerAndTheSyntax(t *testing.T) {
	fs := newFakeServer(t, 2)
	h := signedIn(t, fs)
	h.settle(0)
	if err := h.tt.Click("Help"); err != nil {
		t.Fatal(err)
	}
	h.settle(0)
	if !h.tt.HasText("Fake") || !h.tt.HasText(fs.URL+"/") {
		t.Errorf("no server: %q", h.tt.Texts())
	}
	h.app.help.tab.Set(1)
	h.settle(0)
	if !h.tt.HasText("special:tumbleweed") {
		t.Errorf("no syntax: %q", h.tt.Texts())
	}
}

func TestLockWaitsForThePIN(t *testing.T) {
	fs := newFakeServer(t, 1)
	s := &settings.Settings{PINHash: hashPIN("1234")}
	h := newHarness(t, s)
	a := h.app
	if !a.lock.locked.Peek() {
		t.Fatal("a PIN doesn't lock the app as it starts")
	}
	signIn(t, h, fs)
	file := filepath.Join(t.TempDir(), "opened.png")
	os.WriteFile(file, fs.thumb, 0o600)
	a.Upload(file)
	h.tt.Frame()
	if len(a.up.items.Peek()) != 0 {
		t.Fatal("files upload while locked")
	}

	a.lock.pin.Set("4321")
	a.tryPIN()
	if !a.lock.locked.Peek() || a.lock.err.Peek() == "" {
		t.Fatal("a wrong PIN unlocks")
	}
	a.lock.pin.Set("1234")
	a.tryPIN()
	if a.lock.locked.Peek() {
		t.Fatal("the PIN doesn't unlock")
	}
	if a.router.Path() != "/uploads" || len(a.up.items.Peek()) != 1 {
		t.Errorf("page %s, %d uploads after unlocking", a.router.Path(), len(a.up.items.Peek()))
	}

	a.Lock()
	if !a.lock.locked.Peek() {
		t.Error("Lock doesn't lock")
	}
	a.cfg.Update(func(st *settings.Settings) { st.PINHash = "" })
	a.unlock()
	a.Lock()
	if a.lock.locked.Peek() {
		t.Error("Lock locks without a PIN")
	}
}

func TestClickingAThumbnailChoosesIt(t *testing.T) {
	fs := newFakeServer(t, 6)
	h := signedIn(t, fs)
	a := h.app
	a.router.Push("/posts")
	h.until("the posts", func() bool { _, ok := h.tt.Find("Post 5"); return ok })
	f := a.feedOf("")
	click := func(mods ui.Modifiers, label string) {
		t.Helper()
		p := h.center(label)
		h.tt.HoldModifiers(mods)
		h.tt.ClickAt(p)
		h.tt.HoldModifiers(0)
		h.settle(0)
	}
	chosen := func() []int64 { return slices.Sorted(slices.Values(f.chosen.PeekKeys())) }

	click(0, "Post 3")
	if p := f.current(); p == nil || p.ID != 3 || !slices.Equal(chosen(), []int64{3}) || a.insp.id.Peek() != 3 {
		t.Fatalf("a click chose %v, the inspector shows %d", chosen(), a.insp.id.Peek())
	}
	click(ui.Cmd, "Post 5")
	if !slices.Equal(chosen(), []int64{3, 5}) {
		t.Errorf("Cmd-click chose %v", chosen())
	}
	click(ui.Shift, "Post 1")
	if !slices.Equal(chosen(), []int64{1, 2, 3, 4, 5}) {
		t.Errorf("Shift-click chose %v", chosen())
	}
	h.tt.ClickAt(h.center("Post 2"))
	h.tt.ClickCount(h.center("Post 2"), 2)
	h.settle(0)
	if a.router.Path() != "/post/2" {
		t.Errorf("a double click went to %s", a.router.Path())
	}
}

func TestSharePostLink(t *testing.T) {
	fs := newFakeServer(t, 3)
	h := signedIn(t, fs)
	var shared string
	h.app.opts.ShareLink = func(link string) error {
		shared = link
		return nil
	}
	h.app.router.Push("/posts")
	h.until("the posts", func() bool { _, ok := h.tt.Find("Post 2"); return ok })
	if err := h.tt.RightClick("Post 2"); err != nil {
		t.Fatal(err)
	}
	if err := h.choose("Share Link…"); err != nil {
		t.Fatal(err)
	}
	if shared != fs.URL+"/post/2" {
		t.Errorf("shared %q", shared)
	}
}

func TestDraggingPostsOutGivesTheirFiles(t *testing.T) {
	fs := newFakeServer(t, 3)
	h := signedIn(t, fs)
	a := h.app
	a.router.Push("/posts")
	h.until("the posts", func() bool { _, ok := h.tt.Find("Post 2"); return ok })

	p := h.center("Post 2")
	to := ui.Point{X: p.X + 40, Y: p.Y + 40}
	h.tt.Press(p, 0)
	h.tt.MoveTo(to)
	h.tt.Frame()
	if !a.draggingOut.Peek() {
		t.Fatal("dragging a post doesn't start a drag")
	}
	dropped := filepath.Join(t.TempDir(), "post-2.png")
	os.WriteFile(dropped, fs.thumb, 0o600)
	h.tt.DropFiles(to, dropped)
	h.tt.Frame()
	if len(a.up.items.Peek()) != 0 {
		t.Errorf("a post dragged onto the window uploads again")
	}

	f := a.feedOf("")
	post := f.posts.Peek()[f.index(2)]
	d := a.dragData([]*oxibooru.Post{&post})
	files, err := d.Files()
	if err != nil || len(files) != 1 || filepath.Base(files[0]) != "post-2.png" {
		t.Fatalf("dragged %v, %v", files, err)
	}
	if _, err := os.Stat(files[0]); err != nil {
		t.Errorf("the dragged file isn't there: %v", err)
	}
}

func TestFilterBarSetsTokensOfTheSearch(t *testing.T) {
	fs := newFakeServer(t, 3)
	h := signedIn(t, fs)
	a := h.app
	a.router.Replace(postsURL("cat aspect-ratio:1..2"))
	h.settle(0)
	if err := h.tt.Click("Show or hide filters"); err != nil {
		t.Fatal(err)
	}
	h.settle(0)
	if !h.tt.HasText("Shape 1..2") {
		t.Error("a shape typed in the search isn't shown")
	}
	if err := h.tt.Click("Shape"); err != nil {
		t.Fatal(err)
	}
	h.settle(0)
	if err := h.choose("Portrait"); err != nil {
		t.Fatalf("%v; menu %v", err, h.tt.Menu())
	}
	h.settle(0)
	if q := a.router.Query("q"); q != "cat ar:..0.95" {
		t.Errorf("query %q", q)
	}
	if err := h.tt.Click("Notes"); err != nil {
		t.Fatal(err)
	}
	h.settle(0)
	h.choose("Without Notes")
	h.settle(0)
	h.shot("filters")
	if err := h.tt.Click("Clear"); err != nil {
		t.Fatal(err)
	}
	h.settle(0)
	if q := a.router.Query("q"); q != "cat" {
		t.Errorf("query %q after clearing", q)
	}
}

func TestLayoutsShowThePosts(t *testing.T) {
	fs := newFakeServer(t, 40)
	thumb := image.NewRGBA(image.Rect(0, 0, 8, 8))
	for i := range 64 {
		v := uint8(150)
		if i%8 == 0 || i%8 == 7 || i < 8 || i >= 56 {
			v = 60
		}
		thumb.Set(i%8, i/8, color.RGBA{v, v, 200, 255})
	}
	var buf bytes.Buffer
	png.Encode(&buf, thumb)
	fs.thumb = buf.Bytes()
	for i := range fs.posts {
		fs.posts[i].FileSize = int64(1000 * (i + 1) * 937)
		fs.posts[i].CanvasWidth, fs.posts[i].CanvasHeight = []int{400, 300, 200, 600}[i%4], []int{300, 300, 400, 200}[i%4]
	}
	h := signedIn(t, fs)
	a := h.app
	a.router.Replace(postsURL(""))
	h.settle(0)
	f := a.feedOf("")
	h.until("the posts", func() bool { return len(f.posts.Peek()) == 40 })

	for _, layout := range []string{layoutJustified, layoutMasonry} {
		a.cfg.Update(func(st *settings.Settings) { st.Layout = layout })
		h.settle(100 * time.Millisecond)
		h.shot("layout-" + layout)
		fl := f.flow.Peek()
		if len(fl.rects) != 40 {
			t.Fatalf("%s placed %d posts", layout, len(fl.rects))
		}
		posts := f.posts.Peek()
		f.click(posts[0].ID, 0)
		h.settle(0)
		h.tt.Key(0, ui.KeyDown)
		h.settle(0)
		i := f.index(f.cursor.Peek())
		first, below := fl.rects[0], fl.rects[max(i, 0)]
		if i <= 0 || below.Y <= first.Y || below.X >= first.X+first.W {
			t.Errorf("%s: Down went to post %d at %+v from %+v", layout, i, below, first)
		}
		h.tt.Key(ui.Shift, ui.KeyRight)
		h.settle(0)
		if n := f.chosen.PeekLen(); n != 2 {
			t.Errorf("%s: Shift+Right chose %d posts", layout, n)
		}
	}

	a.cfg.Update(func(st *settings.Settings) { st.Layout = layoutList })
	h.settle(100 * time.Millisecond)
	h.shot("layout-list")
	if !h.tt.HasText("#40") || !h.tt.HasText("400 × 300") {
		t.Error("the list doesn't show the posts' details")
	}
	if err := h.tt.Click("Dimensions"); err != nil {
		t.Fatal(err)
	}
	h.settle(0)
	if q := a.router.Query("q"); q != "sort:area,asc" {
		t.Errorf("sorting by dimensions searched %q", q)
	}
}

func TestSavedSearchEditorMakesTheQuery(t *testing.T) {
	fs := newFakeServer(t, 3)
	h := signedIn(t, fs)
	a := h.app
	a.router.Replace(postsURL("cat"))
	h.settle(0)
	if err := h.tt.Click("Save this search in the sidebar"); err != nil {
		t.Fatal(err)
	}
	h.settle(0)
	d := a.saveSearch
	rules := d.rules.Peek()
	if len(rules) != 1 || rules[0].field.label != "Tag" || !slices.Equal(rules[0].values.Peek(), []string{"cat"}) {
		t.Fatalf("the editor read %d rules from the search", len(rules))
	}
	if err := h.tt.Click("Field"); err != nil {
		t.Fatal(err)
	}
	h.settle(0)
	if err := h.choose("Type"); err != nil {
		t.Fatalf("%v; menu %v", err, h.tt.Menu())
	}
	h.settle(0)
	if err := h.tt.Click("Video"); err != nil {
		t.Fatal(err)
	}
	h.settle(0)
	if err := h.tt.Click("Match"); err != nil {
		t.Fatal(err)
	}
	h.settle(0)
	h.choose("Is Not")
	h.settle(0)
	if err := h.tt.Click("Add Rule"); err != nil {
		t.Fatal(err)
	}
	h.settle(0)
	d.rules.Peek()[1].values.Set([]string{"cat"})
	d.name.Set("Stills")
	if err := h.tt.Click("Icon and color"); err != nil {
		t.Fatal(err)
	}
	h.settle(0)
	h.tt.Click("Star")
	h.tt.Click("Green")
	h.settle(0)
	h.tt.Key(0, ui.KeyEscape)
	h.settle(time.Second)
	h.shot("saved-search-editor")
	if err := h.tt.Click("Save"); err != nil {
		t.Fatal(err)
	}
	h.settle(0)
	saved := a.cfg.Peek().Saved[a.session().profile.ID]
	want := settings.SavedSearch{Name: "Stills", Query: "-type:video cat", Icon: "star", Color: "green"}
	if len(saved) != 1 || saved[0] != want {
		t.Fatalf("saved %+v", saved)
	}
	h.until("the count", func() bool { n, ok := a.postCount(want.Query); return ok && n == 3 })
	h.settle(0)
	h.shot("saved-search-sidebar")

	if err := h.tt.RightClick("Stills"); err != nil {
		t.Fatal(err)
	}
	h.settle(0)
	h.choose("Edit…")
	h.settle(0)
	if r := d.rules.Peek()[0]; !d.open.Peek() || d.index != 0 || r.field.label != "Type" || r.op.Peek() != "not" {
		t.Errorf("editing read the rules %+v", d.rules.Peek())
	}
	h.tt.Click("Cancel")
	h.settle(0)
	a.savedOpen.Set(false)
	h.settle(0)
	loc := a.router.Location()
	if err := h.tt.Click("New Saved Search…"); err != nil {
		t.Fatal(err)
	}
	h.settle(0)
	if !d.open.Peek() || d.index != -1 || d.name.Peek() != "" {
		t.Error("New Saved Search didn't open an empty editor")
	}
	if a.savedOpen.Peek() || a.router.Location() != loc {
		t.Error("New Saved Search changed the sidebar or navigated away")
	}
}

func TestPaletteGoesToWhatItFinds(t *testing.T) {
	fs := newFakeServer(t, 3)
	fs.tags = []oxibooru.Tag{
		{Names: []string{"cat"}, Category: "default", Usages: 50},
		{Names: []string{"black_cat"}, Category: "default", Usages: 3},
		{Names: []string{"sky", "blue_sky"}, Category: "default", Usages: 9},
	}
	fs.pools = []oxibooru.Pool{{ID: 7, Names: []string{"Summer_Trip"}, Category: "default", PostCount: 12}}
	h := signedIn(t, fs)
	a := h.app
	a.keepSearch(-1, settings.SavedSearch{Name: "Best Cats", Query: "cat score:5.."})
	h.settle(0)
	listed := func() []paletteItem {
		var items []paletteItem
		for _, g := range ui.Untrack(a.paletteGroups) {
			items = append(items, g.items...)
		}
		return items
	}
	find := func(q, want string) []paletteItem {
		t.Helper()
		h.tt.Key(ui.Cmd, ui.KeyJ)
		h.settle(0)
		if !a.pal.open.Peek() {
			t.Fatal("Ctrl+J didn't open the palette")
		}
		h.tt.Type(q)
		h.tt.Advance(time.Second)
		h.until("the palette's search", func() bool {
			return a.pal.asked.Peek() == q && slices.ContainsFunc(listed(), func(it paletteItem) bool { return it.name == want })
		})
		h.settle(0)
		return listed()
	}

	items := find("bc", "black_cat")
	var names []string
	for _, it := range items {
		names = append(names, it.name)
	}
	if !slices.Equal(names, []string{"Best Cats", "black_cat"}) {
		t.Fatalf("found %q", names)
	}
	h.shot("palette")
	h.tt.Key(0, ui.KeyDown)
	h.tt.Key(0, ui.KeyEnter)
	h.settle(0)
	if a.pal.open.Peek() || a.router.Query("q") != "black_cat" {
		t.Errorf("went to %q", a.router.Location())
	}

	if items := find("bluesky", "sky"); len(items) != 1 || items[0].name != "sky" || items[0].alias != "blue_sky" {
		t.Errorf("an alias found %+v", items)
	}
	h.tt.Key(0, ui.KeyEscape)
	h.settle(0)

	find("sumtrip", "Summer_Trip")
	h.tt.Key(0, ui.KeyEnter)
	h.settle(0)
	if a.router.Location() != "/pool/7" {
		t.Errorf("went to %q", a.router.Location())
	}
}
