package gui

import (
	"context"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/mudkipme/maibooru/internal/oxibooru"
)

// completer looks tags up on the server as the user types them, once they
// pause.
type completer struct {
	// query is the text typed, which a field binds.
	query *ui.Signal[string]
	found *ui.Signal[[]oxibooru.MicroTag]
	asked string
	// pools completes pools' names in place of tags'.
	pools bool
}

func newCompleter() *completer {
	return &completer{query: ui.NewSignal(""), found: ui.NewSignalFunc[[]oxibooru.MicroTag](nil, nil)}
}

const typingPause = 250 * time.Millisecond

// names returns the names of the tags found.
func (tc *completer) names() []string {
	found := tc.found.Get()
	out := make([]string, 0, len(found))
	for _, t := range found {
		out = append(out, t.Name())
	}
	return out
}

// tag returns the tag found of a name.
func (tc *completer) tag(name string) (oxibooru.MicroTag, bool) {
	for _, t := range tc.found.Peek() {
		for _, n := range t.Names {
			if strings.EqualFold(n, name) {
				return t, true
			}
		}
	}
	return oxibooru.MicroTag{}, false
}

// follow looks up what is typed once the user pauses, for as long as the
// view calling it lasts.
func (tc *completer) follow(a *App) {
	c := ui.Current()
	cancel := func() {}
	ui.OnCleanup(func() { cancel() })
	ui.Watch(func() string { return strings.TrimSpace(tc.query.Get()) }, func(term, _ string) {
		cancel()
		if term == tc.asked {
			return
		}
		cancel = c.After(typingPause, func() { tc.lookup(a, term) })
	})
}

func (tc *completer) lookup(a *App, asked string) {
	tc.asked = asked
	if asked == "" {
		tc.found.Set(nil)
		return
	}
	done := func(found []oxibooru.MicroTag, err error) {
		if err == nil && tc.asked == asked {
			tc.found.Set(found)
		}
	}
	if tc.pools {
		async(a, func(ctx context.Context, cl *oxibooru.Client) ([]oxibooru.MicroTag, error) {
			page, err := cl.Pools(ctx, oxibooru.Search{Query: oxibooru.Escape(asked) + "* sort:post-count", Limit: 15,
				Fields: []string{"id", "names", "category", "postCount"}})
			if err != nil {
				return nil, err
			}
			out := make([]oxibooru.MicroTag, 0, len(page.Results))
			for _, p := range page.Results {
				out = append(out, oxibooru.MicroTag{Names: p.Names, Category: p.Category, Usages: p.PostCount})
			}
			return out, nil
		}, done)
		return
	}
	async(a, func(ctx context.Context, cl *oxibooru.Client) ([]oxibooru.MicroTag, error) {
		page, err := cl.Tags(ctx, oxibooru.Search{Query: oxibooru.Escape(asked) + "* sort:usages", Limit: 15,
			Fields: []string{"names", "category", "usages"}})
		if err != nil {
			return nil, err
		}
		out := make([]oxibooru.MicroTag, 0, len(page.Results))
		for _, t := range page.Results {
			out = append(out, t.Micro())
		}
		return out, nil
	}, done)
}

// tagField is a token field of tag names, suggesting tags of the server and
// the recent ones as the user types.
func (a *App) tagField(tags *ui.Signal[[]string], tc *completer, label string) *ui.TokenFieldElement {
	tc.follow(a)
	suggestions := func() []string {
		if strings.TrimSpace(tc.query.Get()) == "" {
			return a.recentTags()
		}
		return tc.names()
	}
	return ui.TokenField(tags, suggestions).Query(tc.query).Label(label).Placeholder("Add a tag…")
}

// recentTags returns the tags used last on this server.
func (a *App) recentTags() []string {
	sess := a.session()
	if sess == nil {
		return nil
	}
	return a.conf().Recent[sess.profile.ID]
}

// lastToken returns the query's last token being typed, as a tag to
// complete, and what comes before it; ok is false when the last token is
// not a tag.
func lastToken(q string) (prefix, term string, ok bool) {
	if q == "" || strings.HasSuffix(q, " ") {
		return q, "", false
	}
	i := strings.LastIndexByte(q, ' ')
	prefix, term = q[:i+1], q[i+1:]
	if strings.HasPrefix(term, "-") {
		prefix, term = prefix+"-", term[1:]
	}
	tok := oxibooru.ParseToken(term)
	if tok.Key != "" && tok.Key != "tag" {
		return prefix, term, false
	}
	if tok.Key == "tag" {
		prefix, term = prefix+"tag:", tok.Value
	}
	return prefix, term, term != ""
}
