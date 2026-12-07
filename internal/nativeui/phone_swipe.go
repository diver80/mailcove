package nativeui

import (
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// A mail row on the phone slides aside under a finger, as in the phone's own mail app:
// to the right it runs its one leading action (read/unread) as soon as the finger lets go there;
// to the left it opens on its trailing actions (archive, delete) for a tap. One row is open at a
// time: opening another closes the last.

const phoneSwipeActionWidth = 80

// phoneSwipeAction is a button behind a mail row.
type phoneSwipeAction struct {
	label       string
	destructive bool
	run         func()
}

// phoneSwipes keeps where each row rests, by mail ID, and which one is open.
type phoneSwipes struct {
	offsets map[string]*ui.Signal[ui.Point]
	open    string
}

func (s *phoneSwipes) offset(id string) *ui.Signal[ui.Point] {
	if s.offsets == nil {
		s.offsets = map[string]*ui.Signal[ui.Point]{}
	}
	p := s.offsets[id]
	if p == nil {
		p = ui.NewSignal(ui.Point{})
		s.offsets[id] = p
	}
	return p
}

// closeAll puts every row back, as when the list shows other mails.
func (s *phoneSwipes) closeAll() {
	for _, p := range s.offsets {
		if p != nil {
			p.Set(ui.Point{})
		}
	}
	s.offsets, s.open = nil, ""
}

type swipeWatchState struct {
	pt            ui.Point
	dragging      bool
	transitioning bool
}

func (a *App) phoneSwipeRow(id string, leading *phoneSwipeAction, trailing []phoneSwipeAction, content func()) {
	if leading == nil && len(trailing) == 0 {
		content()
		return
	}

	sw := &a.phone.swipes
	off := sw.offset(id)
	box := ui.Box().Style(style.Columns(style.Repeat(1, style.Fr(1))), style.Overflow(style.Clip), style.Width(style.Fill))
	box.Children(func() {
		lead := float32(0)
		if leading != nil {
			lead = phoneSwipeActionWidth
		}
		trail := float32(len(trailing)) * phoneSwipeActionWidth
		button := func(key int, act phoneSwipeAction, bg style.Color) {
			b := ui.Row().Key(key).Style(style.Width(phoneSwipeActionWidth), style.Align(style.Center), style.Justify(style.Center), style.Background(bg)).Role(ui.RoleButton).Label(act.label).Children(func() {
				ui.Text(act.label).Style(style.TextColor(style.RGB(255, 255, 255)), style.FontSize(14), style.TextAlign(style.Center))
			})
			b.OnClick(func() {
				off.Set(ui.Point{})
				sw.open = ""
				act.run()
				a.notifyUI()
			})
		}
		// Behind the content: the leading action fills the side it shows on, so the whole strip a
		// finger uncovers says what letting go does.
		if leading != nil {
			ui.Row().Style(style.ColumnStart(1), style.RowStart(1), style.AlignSelf(style.Stretch), style.Align(style.Stretch), style.JustifySelf(style.Start)).
				Children(func() { button(-1, *leading, style.Palette.Accent) })
		}
		if len(trailing) > 0 {
			ui.Row().Style(style.ColumnStart(1), style.RowStart(1), style.AlignSelf(style.Stretch), style.Align(style.Stretch), style.JustifySelf(style.End)).Children(func() {
				for i, act := range trailing {
					bg := style.Palette.Accent
					if act.destructive {
						bg = style.Palette.Danger
					}
					button(i, act, bg)
				}
			})
		}
		points := []ui.Point{{}}
		if trail > 0 {
			points = append(points, ui.Point{X: -trail})
		}
		if lead > 0 {
			points = append(points, ui.Point{X: lead})
		}
		dragging := ui.NewSignal(false)
		face := ui.Box().Style(style.ColumnStart(1), style.RowStart(1), style.Background(style.Palette.Background)).Draggable(off, ui.DraggableOptions{
			Axis:     style.Horizontal,
			Bounds:   &ui.Rect{X: -trail, W: trail + lead},
			Snap:     ui.Nearest(points...),
			Dragging: dragging,
		})
		face.Children(content)
		ui.Watch(func() swipeWatchState {
			return swipeWatchState{
				pt:            off.Get(),
				dragging:      dragging.Get(),
				transitioning: face.Transitioning().Get(),
			}
		}, func(st, _ swipeWatchState) {
			if st.dragging || st.transitioning {
				return
			}
			switch {
			case lead > 0 && st.pt.X >= lead:
				// Let go on the leading side: run it, and the row slides back.
				off.Set(ui.Point{})
				if sw.open == id {
					sw.open = ""
				}
				leading.run()
				a.notifyUI()
			case st.pt.X != 0:
				if sw.open != id {
					if prev := sw.offsets[sw.open]; prev != nil {
						prev.Set(ui.Point{})
					}
					sw.open = id
				}
			case sw.open == id:
				sw.open = ""
			}
		})
	})
}
