package gui

import (
	"context"
	"encoding/json/v2"
	"math"
	"slices"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/mudkipme/maibooru/internal/oxibooru"
)

// noteDraft is a note being edited.
type noteDraft struct {
	polygon []oxibooru.Point
	text    *ui.Signal[string]
}

// noteEditor edits a post's notes: rectangles drawn over the picture by
// dragging, moved by dragging them, and their texts.
type noteEditor struct {
	open   *ui.Signal[bool]
	postID int64
	notes  *ui.Signal[[]*noteDraft]
	sel    *ui.Signal[int]
	busy   *ui.Signal[bool]

	// The gesture under way: drawing a new note from start to cur, or
	// moving the note chosen by cur−start.
	dragging bool
	moving   bool
	start    oxibooru.Point
	cur      oxibooru.Point
	orig     []oxibooru.Point
}

func newNoteEditor() *noteEditor {
	return &noteEditor{
		open:  ui.NewSignal(false),
		notes: ui.NewSignalFunc[[]*noteDraft](nil, nil),
		sel:   ui.NewSignal(-1),
		busy:  ui.NewSignal(false),
	}
}

func (ne *noteEditor) begin(p *oxibooru.Post) {
	ne.postID = p.ID
	ne.dragging, ne.moving = false, false
	var notes []*noteDraft
	for _, n := range p.Notes {
		notes = append(notes, &noteDraft{polygon: slices.Clone(n.Polygon), text: ui.NewSignal(n.Text)})
	}
	ne.notes.Set(notes)
	ne.sel.Set(-1)
	ne.open.Set(true)
}

// editing reports whether the notes of post id are being edited.
func (ne *noteEditor) editing(id int64) bool { return ne.open.Get() && ne.postID == id }

// values returns the notes as they are now.
func (ne *noteEditor) values() []oxibooru.Note {
	var out []oxibooru.Note
	for _, n := range ne.notes.Peek() {
		out = append(out, oxibooru.Note{Polygon: slices.Clone(n.polygon), Text: n.text.Peek()})
	}
	return out
}

func (ne *noteEditor) remove(i int) {
	notes := ne.notes.Peek()
	if i < 0 || i >= len(notes) {
		return
	}
	ne.notes.Set(slices.Delete(slices.Clone(notes), i, i+1))
	ne.sel.Set(-1)
}

// clamp01 keeps a coordinate in the picture, to four decimals, which is
// finer than a pixel of pictures up to 10,000 pixels.
func clamp01(v float64) float64 { return math.Round(min(1, max(0, v))*1e4) / 1e4 }

// handle takes the pointer over the picture, which shows in area.
func (ne *noteEditor) handle(ev ui.PointerEvent, area ui.Rect) bool {
	if area.W <= 0 || area.H <= 0 {
		return false
	}
	pt := oxibooru.Point{clamp01(float64((ev.X - area.X) / area.W)), clamp01(float64((ev.Y - area.Y) / area.H))}
	notes := ne.notes.Peek()
	switch ev.Kind {
	case ui.PointerPress:
		if ev.Button != 0 {
			return false
		}
		hit := -1
		for i, n := range notes {
			if pointInPolygon(n.polygon, float32(pt[0]), float32(pt[1])) {
				hit = i
			}
		}
		ne.dragging, ne.start, ne.cur = true, pt, pt
		ne.moving = hit >= 0
		ne.sel.Set(hit)
		if hit >= 0 {
			ne.orig = slices.Clone(notes[hit].polygon)
		}
		return true
	case ui.PointerMove:
		if !ne.dragging {
			return false
		}
		ne.cur = pt
		if sel := ne.sel.Peek(); ne.moving && sel >= 0 {
			dx, dy := pt[0]-ne.start[0], pt[1]-ne.start[1]
			minX, minY, maxX, maxY := bounds(ne.orig)
			dx = min(max(dx, -minX), 1-maxX)
			dy = min(max(dy, -minY), 1-maxY)
			for i, p := range ne.orig {
				notes[sel].polygon[i] = oxibooru.Point{clamp01(p[0] + dx), clamp01(p[1] + dy)}
			}
		}
		return true
	case ui.PointerRelease, ui.PointerCancel:
		if !ne.dragging {
			return false
		}
		ne.dragging = false
		if !ne.moving && ev.Kind == ui.PointerRelease {
			x0, x1 := min(ne.start[0], pt[0]), max(ne.start[0], pt[0])
			y0, y1 := min(ne.start[1], pt[1]), max(ne.start[1], pt[1])
			if x1-x0 > 0.01 && y1-y0 > 0.01 {
				n := &noteDraft{polygon: []oxibooru.Point{{x0, y0}, {x0, y1}, {x1, y1}, {x1, y0}}, text: ui.NewSignal("")}
				ne.notes.Set(append(slices.Clone(notes), n))
				ne.sel.Set(len(notes))
			}
		}
		ne.moving = false
		return true
	}
	return false
}

// validNotes reports whether notes, as pasted, are polygons in the picture.
func validNotes(notes []oxibooru.Note) bool {
	if len(notes) == 0 {
		return false
	}
	for _, n := range notes {
		if len(n.Polygon) < 3 {
			return false
		}
		for _, p := range n.Polygon {
			if p[0] < 0 || p[0] > 1 || p[1] < 0 || p[1] > 1 {
				return false
			}
		}
	}
	return true
}

func bounds(pts []oxibooru.Point) (minX, minY, maxX, maxY float64) {
	minX, minY, maxX, maxY = 1, 1, 0, 0
	for _, p := range pts {
		minX, maxX = min(minX, p[0]), max(maxX, p[0])
		minY, maxY = min(minY, p[1]), max(maxY, p[1])
	}
	return
}

// notesEditingOverlay draws the notes being edited over the picture, and
// takes the pointer drawing and moving them.
func (a *App) notesEditingOverlay(w, h float32, grow bool) {
	ne := a.viewer.notes
	el := ui.Box().Focusable().TabStop(false).Label("Notes").Style(overlay, s.Cursor(s.CursorCrosshair))
	area := func() ui.Rect {
		sz := el.Size().Peek()
		return fitRect(ui.Rect{W: sz.Width, H: sz.Height}, w, h, grow)
	}
	el.OnPointer(func(ev ui.PointerEvent) {
		if ne.handle(ev, area()) {
			el.Repaint()
		}
	})
	del := func() { ne.remove(ne.sel.Peek()) }
	el.OnShortcut(0, ui.KeyDelete, del).OnShortcut(0, ui.KeyBackspace, del)
	el.Draw(func(p *ui.Painter, r ui.Rect) {
		ar := fitRect(r, w, h, grow)
		sel := ne.sel.Peek()
		for i, n := range ne.notes.Peek() {
			path := polygonPath(n.polygon, ar)
			if path == nil {
				continue
			}
			fill, stroke := s.RGBA(255, 236, 140, 0.22), s.RGBA(255, 214, 10, 0.9)
			if i == sel {
				fill, stroke = s.RGBA(120, 180, 255, 0.28), s.RGBA(60, 140, 255, 1)
			}
			p.FillPath(path, fill)
			p.StrokePath(path, 2, stroke)
		}
		if ne.dragging && !ne.moving {
			x0, x1 := min(ne.start[0], ne.cur[0]), max(ne.start[0], ne.cur[0])
			y0, y1 := min(ne.start[1], ne.cur[1]), max(ne.start[1], ne.cur[1])
			rect := ui.Rect{X: ar.X + float32(x0)*ar.W, Y: ar.Y + float32(y0)*ar.H, W: float32(x1-x0) * ar.W, H: float32(y1-y0) * ar.H}
			p.Fill(rect, s.RGBA(120, 180, 255, 0.2), 0)
			p.StrokeDashed(rect, s.RGBA(60, 140, 255, 1), 0, 1.5)
		}
	})
	ui.Effect(func() {
		ne.notes.Get()
		ne.sel.Get()
		el.Repaint()
	})
}

// notesPanel lists the notes being edited, with their texts.
func (a *App) notesPanel(p *oxibooru.Post) {
	ne := a.viewer.notes
	ui.ScrollView().Style(grow, s.Width(s.Fill)).Children(func() {
		ui.Column().Style(s.Padding(4, 14, 14), s.Gap(12)).Children(func() {
			ui.Text("Drag over the picture to add a note; drag a note to move it.").Style(small, muted)
			ui.Show(func() bool { return len(ne.notes.Get()) == 0 }, func() { ui.Text("No notes").Style(muted) })
			ui.Dynamic(func() {
				for i, n := range ne.notes.Get() {
					ui.Column().Style(s.Gap(6), s.Padding(8), s.Radius(radius+2), s.BorderWidth(1), s.BorderColor(s.Palette.Border),
						s.When(func() bool { return ne.sel.Get() == i }, s.BorderWidth(2), s.BorderColor(s.Palette.Accent)),
					).OnPressInside(func() { ne.sel.Set(i) }).Children(func() {
						ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
							ui.Text("Note "+itoa(i+1)).Style(bold, grow)
							iconButton(iconTrash, "Delete note").OnClick(func() { ne.remove(i) })
						})
						ui.TextArea(n.text).Placeholder("Markdown").Lines(2, 8).Label("Text of note " + itoa(i+1))
					})
				}
			})
		})
	})
	ui.Row().Style(s.Padding(10, 14), s.Gap(8), topBorder, s.Background(s.Palette.Surface)).Children(func() {
		iconButton(iconMore, "More").PopoverMenuButton(func(m *ui.Menu) {
			m.Item("Copy Notes").Disabled(len(ne.notes.Peek()) == 0).OnClick(func() {
				if b, err := json.Marshal(ne.values()); err == nil {
					a.copyText(string(b))
				}
			})
			m.Item("Paste Notes").OnClick(func() {
				var pasted []oxibooru.Note
				if err := json.Unmarshal([]byte(a.ctx.Clipboard().Text()), &pasted); err != nil || !validNotes(pasted) {
					a.toast("The clipboard holds no notes")
					return
				}
				notes := slices.Clone(ne.notes.Peek())
				for _, n := range pasted {
					notes = append(notes, &noteDraft{polygon: n.Polygon, text: ui.NewSignal(n.Text)})
				}
				ne.notes.Set(notes)
			})
		}, ui.PopoverMenuButtonOptions{Placement: ui.Placement{Side: ui.SideTop}})
		ui.Spacer()
		ui.Button("Cancel").OnClick(func() { ne.open.Set(false) })
		ui.PrimaryButton("Save Notes").Disabled(ne.busy.Get).OnClick(func() {
			notes := ne.values()
			if notes == nil {
				notes = []oxibooru.Note{}
			}
			id, version := p.ID, p.Version
			if cur := a.viewer.post(); cur != nil && cur.ID == id {
				version = cur.Version
			}
			ne.busy.Set(true)
			async(a, func(ctx context.Context, cl *oxibooru.Client) (*oxibooru.Post, error) {
				return cl.UpdatePost(ctx, id, oxibooru.PostFields{Version: version, Notes: &notes})
			}, func(np *oxibooru.Post, err error) {
				ne.busy.Set(false)
				if err != nil {
					a.fail(err)
					return
				}
				ne.open.Set(false)
				a.viewer.notesSaved(np)
				a.postChanged(np)
				a.toast("Saved the notes")
			})
		})
	})
}

// polygonPath returns the path of a note's polygon over a picture showing in
// r, nil for a polygon of fewer than three points.
func polygonPath(pts []oxibooru.Point, r ui.Rect) *ui.Path {
	if len(pts) < 3 {
		return nil
	}
	path := &ui.Path{}
	for i, pt := range pts {
		x, y := r.X+float32(pt[0])*r.W, r.Y+float32(pt[1])*r.H
		if i == 0 {
			path.MoveTo(x, y)
		} else {
			path.LineTo(x, y)
		}
	}
	return path.Close()
}

// pointInPolygon reports whether a point, in fractions of the picture, is
// in a polygon.
func pointInPolygon(pts []oxibooru.Point, x, y float32) bool {
	in := false
	for i, j := 0, len(pts)-1; i < len(pts); j, i = i, i+1 {
		xi, yi := float32(pts[i][0]), float32(pts[i][1])
		xj, yj := float32(pts[j][0]), float32(pts[j][1])
		if (yi > y) != (yj > y) && x < (xj-xi)*(y-yi)/(yj-yi)+xi {
			in = !in
		}
	}
	return in
}

func pointInNote(n oxibooru.Note, x, y float32) bool { return pointInPolygon(n.Polygon, x, y) }
