package tui

import (
	"fmt"
	"slices"

	tea "charm.land/bubbletea/v2"

	"github.com/tedkulp/drops/internal/model"
)

// moveTargets are the board's move picker's rows: STATUSES, not columns.
// Ready and Blocked are both open, so there is no way to ask for one of them;
// a card moved to open lands wherever its readiness puts it, which keeps the
// columns derived.
var moveTargets = [...]struct {
	status model.Status
	text   string
}{
	{model.StatusOpen, "open"},
	{model.StatusInProgress, "in progress"},
	{model.StatusClosed, "closed"},
}

// moveRows is the picker over a card in status from: every target but the one
// it is already in, so every row changes something. Rows and targets are
// built in one pass and aligned by construction, as the Actions modal's are.
func moveRows(from model.Status) ([]pickerRow, []model.Status) {
	rows, targets := []pickerRow{}, []model.Status{}
	for _, candidate := range moveTargets {
		if candidate.status == from {
			continue
		}
		rows = append(rows, pickerRow{Text: candidate.text})
		targets = append(targets, candidate.status)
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
	m.modal, m.kind, m.targets, m.target = &opened, modalMove, targets, card.id
	m.modal.scroll(m.detailRows(m.geo()))
}

// moveCard is `enter` on one of the move picker's rows: issue id goes to
// status target.
//
// A move out of Closed first asks reopen's y/N, because leaving Closed nulls
// the close reason, and asks only when there is a reason to lose: the
// question states what is discarded, and with nothing discarded it would be
// an "are you sure". Anything but `y` writes nothing. Whether there is a
// reason is read from the issue NOW, not from the card the last refresh drew:
// another writer may have closed it with a reason since, and a move that went
// by the card would discard that reason unasked.
//
// Every move is last-write-wins, like every `x` write, and no move releases a
// claim. Afterwards refresh carries the cursor on the card's id into
// whichever column it landed in; a move that wrote nothing leaves it put.
func (m *Model) moveCard(id model.ID, target model.Status) tea.Cmd {
	current, err := m.source.core.Issue(m.ctx, id)
	if err != nil {
		m.message = "error: " + err.Error()
		return nil
	}
	if reason := closeReasonOf(current); current.Status == model.StatusClosed && reason != "" {
		m.confirmReopen(id, reason, func() { m.moveTo(id, target) })
		return nil
	}
	return m.moveTo(id, target)
}

// moveTo is the write a move makes once nothing is left to ask. It returns a
// command because a move into Closed runs $EDITOR, the same flow as
// `x close`: an empty reason or a non-zero exit writes nothing.
//
// In progress is core's start-and-claim write, the board's ONE way there: it
// claims for the author only when nobody holds the claim and never refuses
// because someone does.
func (m *Model) moveTo(id model.ID, target model.Status) tea.Cmd {
	switch target {
	case model.StatusOpen:
		if m.reopen(id) {
			m.sayWhereOpenLanded(id)
		}
	case model.StatusInProgress:
		m.write(func() error {
			_, err := m.source.core.StartIssue(m.ctx, id, m.author)
			return err
		})
	case model.StatusClosed:
		return m.edit(editClose, id)
	}
	return nil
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
