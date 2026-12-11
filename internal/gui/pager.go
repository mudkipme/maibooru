package gui

import (
	"context"

	"github.com/egoist/mygo/ui"
	"github.com/mudkipme/maibooru/internal/oxibooru"
)

// pager loads the results of a search a page at a time, as they scroll into
// view.
type pager[T any] struct {
	query   string
	items   *ui.Signal[[]T]
	total   *ui.Signal[int]
	loading *ui.Signal[bool]
	err     *ui.Signal[error]
	done    bool
	started bool
	gen     int
	limit   int
	scroll  *ui.ScrollState
	fetch   func(ctx context.Context, c *oxibooru.Client, s oxibooru.Search) (*oxibooru.Page[T], error)
}

func newPager[T any](fetch func(ctx context.Context, c *oxibooru.Client, s oxibooru.Search) (*oxibooru.Page[T], error)) *pager[T] {
	return &pager[T]{
		items:   ui.NewSignalFunc[[]T](nil, nil),
		total:   ui.NewSignal(0),
		loading: ui.NewSignal(false),
		err:     ui.NewSignal[error](nil),
		scroll:  ui.NewScrollState(),
		fetch:   fetch,
	}
}

// search starts the pager on a query, unless it shows that one already.
func (p *pager[T]) search(a *App, q string) {
	if p.started && p.query == q {
		return
	}
	p.query = q
	p.reload(a)
}

// reload loads the query's results again from the first.
func (p *pager[T]) reload(a *App) {
	p.started = true
	p.gen++
	p.items.Set(nil)
	p.total.Set(0)
	p.done = false
	p.loading.Set(false)
	p.err.Set(nil)
	p.more(a)
}

// more loads the next page.
func (p *pager[T]) more(a *App) {
	if p.loading.Peek() || p.done || p.fetch == nil {
		return
	}
	limit := p.limit
	if limit == 0 {
		limit = 50
	}
	p.loading.Set(true)
	p.err.Set(nil)
	gen, s := p.gen, oxibooru.Search{Query: p.query, Offset: len(p.items.Peek()), Limit: limit}
	async(a, func(ctx context.Context, c *oxibooru.Client) (*oxibooru.Page[T], error) {
		return p.fetch(ctx, c, s)
	}, func(page *oxibooru.Page[T], err error) {
		if gen != p.gen {
			return
		}
		p.loading.Set(false)
		if err != nil {
			p.err.Set(err)
			return
		}
		items := append(p.items.Peek()[:len(p.items.Peek()):len(p.items.Peek())], page.Results...)
		p.items.Set(items)
		p.total.Set(page.Total)
		p.done = len(page.Results) == 0 || len(items) >= page.Total
	})
}

// update changes the items loaded, as one edited.
func (p *pager[T]) update(fn func(items []T) []T) {
	items := p.items.Peek()
	p.items.Set(fn(append([]T(nil), items...)))
}

// follow loads more as the view bound to the pager's scroll nears the end,
// for as long as the view calling it lasts.
func (p *pager[T]) follow(a *App) {
	nearEnd(p.scroll, 800, func() {
		if p.started {
			p.more(a)
		}
	})
}

// nearEnd runs more as the content bound to scroll is scrolled to within
// margin of its end, and again as its content grows while it stays there.
// It waits for the content to be laid out, which the end moving tells.
func nearEnd(scroll *ui.ScrollState, margin float32, more func()) {
	ui.Watch(func() float32 {
		if scroll.MaxY()-scroll.Y() < margin {
			return scroll.MaxY()
		}
		return -1
	}, func(end, _ float32) {
		if end >= 0 {
			more()
		}
	})
}
