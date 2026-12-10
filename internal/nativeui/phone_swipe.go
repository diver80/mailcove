package nativeui

import (
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// A mail row on the phone slides aside under a finger, as in the phone's own mail app:
// to the right it runs its one leading action (star) as soon as the finger lets go there;
// to the left it opens on its trailing actions (delete, archive) for a tap, and pulled on past
// them it runs the trailing action marked full (delete) at once. One row is open at a time:
// opening another closes the last.

const phoneSwipeActionWidth = 80

// phoneSwipeFullExtra is how far past the open trailing buttons a row is pulled to run its full
// action; letting go more than half of it past them runs it, less opens the buttons.
const phoneSwipeFullExtra = 140

// phoneSwipeAction is a button behind a mail row.
type phoneSwipeAction struct {
	label       string
	destructive bool // red
	star        bool // the star's yellow
	full        bool // a trailing action a full swipe runs
	run         func()
}

func (act phoneSwipeAction) color() style.Color {
	switch {
	case act.destructive:
		return style.Palette.Danger
	case act.star:
		return style.Palette.Warning
	}
	return style.Palette.Accent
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
		var full *phoneSwipeAction
		for i := range trailing {
			if trailing[i].full {
				full = &trailing[i]
				break
			}
		}
		extra := float32(0)
		if full != nil {
			extra = phoneSwipeFullExtra
		}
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
		// Behind the content: the trailing buttons, on a strip of the full action's color that a
		// row pulled past them uncovers; above it, on the other side, the leading action.
		if len(trailing) > 0 {
			strip := ui.Row().Style(style.ColumnStart(1), style.RowStart(1), style.AlignSelf(style.Stretch), style.Align(style.Stretch), style.JustifySelf(style.End))
			if full != nil {
				strip.Style(style.Width(style.Fill), style.Justify(style.End), style.Background(full.color()))
			}
			strip.Children(func() {
				for i, act := range trailing {
					button(i, act, act.color())
				}
			})
		}
		if leading != nil {
			ui.Row().Style(style.ColumnStart(1), style.RowStart(1), style.AlignSelf(style.Stretch), style.Align(style.Stretch), style.JustifySelf(style.Start)).
				Children(func() { button(-1, *leading, leading.color()) })
		}
		points := []ui.Point{{}}
		if trail > 0 {
			points = append(points, ui.Point{X: -trail})
		}
		if extra > 0 {
			points = append(points, ui.Point{X: -trail - extra})
		}
		if lead > 0 {
			points = append(points, ui.Point{X: lead})
		}
		dragging := ui.NewSignal(false)
		face := ui.Box().Style(style.ColumnStart(1), style.RowStart(1), style.Background(style.Palette.Background)).Draggable(off, ui.DraggableOptions{
			Axis:     style.Horizontal,
			Bounds:   &ui.Rect{X: -trail - extra, W: trail + extra + lead},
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
			case full != nil && st.pt.X <= -trail-extra:
				// Pulled all the way: run the full action without a tap.
				off.Set(ui.Point{})
				if sw.open == id {
					sw.open = ""
				}
				full.run()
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
