package tui

import (
	tea "charm.land/bubbletea/v2"
)

// target is what sits under one cell of the frame, as far as the mouse cares.
type target int

const (
	targetNone   target = iota // a border, the status line, the footer, a column separator
	targetList                 // the list's body, a row or the blank space under the last
	targetColumn               // a board column: its heading, a card, its hint or blank space
	targetDetail               // the detail pane's body
	targetModal                // the open picker's body, which replaces the detail pane's
)

// hit is what a cell maps to. index is the list row, the column's card or the
// picker's row under the cell, and -1 where the cell is in that place but on
// none of them: blank list space, a column's heading, a picker's group header.
type hit struct {
	target target
	index  int
	col    column
}

var miss = hit{target: targetNone, index: -1}

// hitAt maps a cell to what the current frame draws there (#15).
//
// It reads the SAME geometry the frame is composed from — geo, listTop,
// columnSpans, cardTop and the picker's own window — rather than a second
// description of the layout, so the click map and the drawing cannot drift
// apart. The panes are boxes: the top border is line 0, the content starts a
// cell in, and the detail pane's box starts where the left pane's ends.
func (m *Model) hitAt(x, y int) hit {
	geo := m.geo()
	line := y - 1
	if line < 0 || line >= geo.rows {
		return miss
	}
	detailLeft := geo.listWidth + 3
	if m.zoomed {
		detailLeft = 1
	} else if x >= 1 && x <= geo.listWidth {
		if m.board {
			return m.columnAt(x-1, line, geo)
		}
		index := listTop(m.cursor.position, geo.rows, len(m.rows)) + line
		if index >= len(m.rows) {
			index = -1
		}
		return hit{target: targetList, index: index}
	}
	if x < detailLeft || x >= detailLeft+geo.detailWidth {
		return miss
	}
	if m.modal == nil {
		return hit{target: targetDetail, index: -1}
	}
	// The depth line sits above the picker while the follow trail is up, and
	// is not the picker's.
	body := line - (geo.rows - m.detailRows(geo))
	if body < 0 {
		return hit{target: targetModal, index: -1}
	}
	return hit{target: targetModal, index: m.modal.rowAt(m.modal.top(m.detailRows(geo)) + body)}
}

// columnAt maps a cell of the board's body to the column drawn there and the
// card under it. The `│` between two columns is in neither.
func (m *Model) columnAt(x, line int, geo geometry) hit {
	start := 0
	for slot, span := range columnSpans(geo.listWidth) {
		if x < start {
			return miss
		}
		if x < start+span {
			col := column(m.first + slot)
			return hit{target: targetColumn, col: col, index: m.cardAt(col, line, geo.rows)}
		}
		start += span + 1
	}
	return miss
}

// cardAt is the card drawn on one line of a column, or -1 for the heading,
// the hint, a blank line between cards and the space under the last. The
// window is columnBody's: scrolled to the cursor's card in the focused column,
// and from the top in every other.
func (m *Model) cardAt(col column, line, rows int) int {
	if line == 0 {
		return -1
	}
	fit := cardsFit(rows)
	top := cardTop(max(m.selectedIn(col), 0), fit)
	slot, within := (line-1)/(cardLines+1), (line-1)%(cardLines+1)
	if within == cardLines || slot >= fit || top+slot >= len(m.cards[col]) {
		return -1
	}
	return top + slot
}

// selectedIn is the cursor's card in a column, or -1 in a column that is not
// focused, which is what columnBody is drawn with.
func (m *Model) selectedIn(col column) int {
	if col == m.focus {
		return m.cursor.position
	}
	return -1
}

// heedsMouse is whether the mouse can act at all: not while it is switched
// off, nor while the y/n line waits on a key, the help covers the frame, or
// the `/` prompt is taking text. Each of those owns the keyboard, and a click
// acting behind one would be acting on a screen the reader is not using.
func (m *Model) heedsMouse() bool {
	return !m.mouseOff && m.ask == nil && !m.help && !m.typing
}

// click is a mouse button pressed (#15). It SELECTS and never acts: it moves
// the list cursor, focuses a board column and moves to its card, or moves a
// picker's highlight. `enter` is still what confirms, so no click — not even
// a second one on the highlighted row — can write.
//
// Only the left button, and nothing in full-width mode, where the one pane on
// screen is the issue text and there is nothing to select.
func (m *Model) click(event tea.Mouse) {
	if !m.heedsMouse() || m.zoomed || event.Button != tea.MouseLeft {
		return
	}
	at := m.hitAt(event.X, event.Y)
	if m.modal != nil {
		// A modal captures input, the mouse's included: a click outside it
		// leaves it open, exactly as an unbound key does.
		if at.target == targetModal && at.index >= 0 {
			m.moveModal(at.index-m.modal.selected(), m.detailRows(m.geo()))
		}
		return
	}
	switch at.target {
	case targetList:
		if at.index >= 0 {
			m.fail(m.selectRow(at.index))
		}
	case targetColumn:
		if at.index < 0 {
			m.fail(m.focusColumn(at.col))
			return
		}
		m.focus = at.col
		m.pageBoard()
		m.fail(m.selectRow(at.index))
	}
}

// wheel is one notch of the wheel, and one notch is one key press (#15): `j`
// or `k` over the list or a column, `J` or `K` over the detail pane and
// anywhere in full-width mode, and `j` or `k` inside an open picker. Over a
// column that is not focused, it focuses that column first, as a click would.
// Sideways notches are ignored: nothing here pages sideways by mouse.
func (m *Model) wheel(event tea.Mouse) {
	if !m.heedsMouse() {
		return
	}
	var step int
	switch event.Button {
	case tea.MouseWheelDown:
		step = 1
	case tea.MouseWheelUp:
		step = -1
	default:
		return
	}
	at := m.hitAt(event.X, event.Y)
	if m.modal != nil {
		if at.target == targetModal {
			m.moveModal(step, m.detailRows(m.geo()))
		}
		return
	}
	if m.zoomed {
		m.scrollDetail(step)
		return
	}
	switch at.target {
	case targetList:
		m.fail(m.selectRow(m.cursor.position + step))
	case targetColumn:
		if at.col != m.focus {
			if err := m.focusColumn(at.col); err != nil {
				m.fail(err)
				return
			}
		}
		m.fail(m.selectRow(m.cursor.position + step))
	case targetDetail:
		m.scrollDetail(step)
	}
}

// scrollDetail is `J` for a positive step and `K` for a negative one.
func (m *Model) scrollDetail(step int) {
	if step > 0 {
		m.detail.ScrollDown(step)
		return
	}
	m.detail.ScrollUp(-step)
}
