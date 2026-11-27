package tui

import (
	"fmt"
	"slices"

	tea "charm.land/bubbletea/v2"

	"github.com/tedkulp/drops/internal/model"
)

// moveTarget is one row of the board's move picker: a STATUS, not a column.
// Ready and Blocked are both open, so there is no way to ask for one of them;
// a card moved to open lands wherever its readiness puts it, which keeps the
// columns derived.
type moveTarget int

const (
	moveOpen moveTarget = iota
	moveInProgress
	moveClosed
)

var moveTargets = [...]struct {
	target moveTarget
	status model.Status
	text   string
}{
	{moveOpen, model.StatusOpen, "open"},
	{moveInProgress, model.StatusInProgress, "in progress"},
	{moveClosed, model.StatusClosed, "closed"},
}

// moveRows is the picker over a card in status from: every target but the one
// it is already in, so every row changes something. Rows and targets are
// built in one pass and aligned by construction, as the Actions modal's are.
func moveRows(from model.Status) ([]pickerRow, []moveTarget) {
	rows, targets := []pickerRow{}, []moveTarget{}
	for _, candidate := range moveTargets {
		if candidate.status == from {
			continue
		}
		rows = append(rows, pickerRow{Text: candidate.text})
		targets = append(targets, candidate.target)
	}
	return rows, targets
}

// openMove is `m`: the move picker over the cursor's card. It acts on the
// CARD, not on whatever the right pane is showing, because moving is
// something done to the board; the card's status is read from the row the
// board drew, so opening the picker reads nothing.
func (m *Model) openMove() {
	if !m.board {
		return
	}
	cards := m.current()
	if m.cursor.position < 0 || m.cursor.position >= len(cards) {
		return
	}
	card := cards[m.cursor.position]
	rows, targets := moveRows(card.status)
	opened := newPicker("Move "+string(card.id), rows)
	m.modal, m.kind, m.targets, m.target, m.moving = &opened, modalMove, targets, card.id, card.status
	m.modal.scroll(m.detailRows(m.geo()))
}

// moveCard is `enter` on one of the move picker's rows: card id, which was in
// status from when `m` was pressed, goes to target.
//
// It returns a command because a move into Closed will run $EDITOR, as
// `x close` does. Every move is last-write-wins, like every `x` write, and no
// move releases a claim. Afterwards refresh carries the cursor on the card's
// id into whichever column it landed in.
func (m *Model) moveCard(id model.ID, from model.Status, target moveTarget) tea.Cmd {
	if target == moveClosed || from == model.StatusClosed {
		// Into Closed asks for a reason and out of it asks before
		// discarding one; until both are wired here they write nothing,
		// rather than move without asking.
		m.notice = "not on the board yet: use x to close or reopen"
		return nil
	}
	switch target {
	case moveOpen:
		if m.write(func() error {
			_, err := m.source.core.SetIssueStatus(m.ctx, id, model.StatusOpen, "")
			return err
		}) {
			m.sayWhereOpenLanded(id)
		}
	case moveInProgress:
		m.start(id)
	}
	return nil
}

// start is the board's ONE way into In progress: core's start-and-claim
// write, which claims for the author only when nobody holds the claim and
// never refuses because someone does.
func (m *Model) start(id model.ID) bool {
	return m.write(func() error {
		_, err := m.source.core.StartIssue(m.ctx, id, m.author)
		return err
	})
}

// sayWhereOpenLanded explains a card moved to open that did not land in
// Ready: it has open blockers, so it is in Blocked, and the status line says
// how many. It reads the loaded rows rather than the narrowed cards, so a `/`
// filter or `r` hiding the card does not hide the reason.
func (m *Model) sayWhereOpenLanded(id model.ID) {
	at := slices.IndexFunc(m.all, func(candidate row) bool { return candidate.id == id })
	if at >= 0 && columnOf(m.all[at]) == colBlocked {
		m.note(fmt.Sprintf("open — blocked by %d", m.all[at].blockedBy))
	}
}
