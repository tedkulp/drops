package tui

import (
	"slices"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/tedkulp/drops/internal/model"
)

// openMoveOn tabs the board's focus to want's column, puts the cursor on its
// card, and presses `m`.
func openMoveOn(t *testing.T, pane *Model, want model.ID) {
	t.Helper()
	for range columnCount {
		if slices.Contains(ids(pane.current()), want) {
			break
		}
		pressNamed(t, pane, tea.KeyTab)
	}
	position := slices.Index(ids(pane.current()), want)
	if position < 0 {
		t.Fatalf("no column holds %s: %v", want, columnIDs(pane))
	}
	if err := pane.selectRow(position); err != nil {
		t.Fatalf("select %s: %v", want, err)
	}
	press(t, pane, "m")
	if pane.modal == nil {
		t.Fatalf("m opened no picker on %s; the notice says %q", want, pane.notice)
	}
}

// rowTexts is the open picker's rows as text.
func rowTexts(pane *Model) []string {
	out := make([]string, 0, len(pane.modal.rows))
	for _, row := range pane.modal.rows {
		out = append(out, row.Text)
	}
	return out
}

// The clause: the picker offers every status the card could move to and never
// its own, and Ready and Blocked are ONE `open` row, because a card moved to
// open lands wherever its readiness puts it. One card per column, so each of
// the four leaves out the right row.
func TestTheMovePickerLeavesOutTheCardsOwnStatusAndOffersOneOpenRow(t *testing.T) {
	fixture := newFixture(t, "ready", "waiting", "doing", "done", "wall")
	fixture.issue("ready", 2)
	fixture.issue("waiting", 2)
	fixture.issue("doing", 2)
	fixture.issue("done", 2)
	fixture.issue("wall", 2)
	fixture.blocks("waiting", "wall")
	fixture.setStatus("doing", model.StatusInProgress)
	fixture.close("done", "finished")

	for _, want := range []struct {
		card model.ID
		rows []string
	}{
		{"ready", []string{"in progress", "closed"}},
		{"waiting", []string{"in progress", "closed"}},
		{"doing", []string{"open", "closed"}},
		{"done", []string{"open", "in progress"}},
	} {
		pane := onBoard(t, fixture, 200, 50)
		openMoveOn(t, pane, want.card)
		if got := rowTexts(pane); !slices.Equal(got, want.rows) {
			t.Errorf("%s offers %v, want %v", want.card, got, want.rows)
		}
	}
}

// `m` moves a card, and the list has no cards.
func TestMIsABoardKey(t *testing.T) {
	fixture := newFixture(t, "work")
	fixture.issue("work", 2)
	pane := fixture.model(200, 50)
	press(t, pane, "m")
	if pane.modal != nil {
		t.Fatalf("m opened %q in the list", pane.modal.title)
	}
}

// The clause: moving a card into In progress is the start-and-claim write,
// never SetIssueStatus: it starts the issue AND claims it for the author when
// nobody holds it. Re-read through core.
func TestMovingACardToInProgressStartsItAndClaimsItWhenUnclaimed(t *testing.T) {
	fixture := newFixture(t, "work", "theirs")
	fixture.issue("work", 2)
	fixture.issue("theirs", 2)
	fixture.claim("theirs", "owner")

	pane := onBoard(t, fixture, 200, 50)
	openMoveOn(t, pane, "work")
	chooseRow(t, pane, "in progress")
	stored := fixture.reread("work")
	if stored.Status != model.StatusInProgress {
		t.Fatalf("status = %s, want in_progress", stored.Status)
	}
	if stored.Assignee == nil || *stored.Assignee != "tester" {
		t.Fatalf("assignee = %v, want the author, tester", stored.Assignee)
	}

	openMoveOn(t, pane, "theirs")
	chooseRow(t, pane, "in progress")
	stored = fixture.reread("theirs")
	if stored.Status != model.StatusInProgress {
		t.Fatalf("someone else's issue: status = %s, want in_progress", stored.Status)
	}
	if stored.Assignee == nil || *stored.Assignee != "owner" {
		t.Fatalf("someone else's issue: assignee = %v, want owner's claim kept", stored.Assignee)
	}
	if pane.message != "" {
		t.Fatalf("message = %q, want none: a held claim never refuses the move", pane.message)
	}
}

// The clause: a card moved to open says `open — blocked by N` when, and only
// when, it lands in Blocked. Both cards start In progress and claimed; one has
// an open blocker. The move writes open through core and keeps the claim.
func TestMovingACardToOpenSaysBlockedByNOnlyWhenItLandsInBlocked(t *testing.T) {
	fixture := newFixture(t, "stuck", "free", "wall", "gate")
	fixture.issue("stuck", 2)
	fixture.issue("free", 2)
	fixture.issue("wall", 2)
	fixture.issue("gate", 2)
	fixture.blocks("stuck", "wall")
	fixture.blocks("stuck", "gate")
	fixture.setStatus("stuck", model.StatusInProgress)
	fixture.setStatus("free", model.StatusInProgress)
	fixture.claim("stuck", "owner")

	pane := onBoard(t, fixture, 200, 50)
	openMoveOn(t, pane, "stuck")
	chooseRow(t, pane, "open")
	stored := fixture.reread("stuck")
	if stored.Status != model.StatusOpen {
		t.Fatalf("status = %s, want open", stored.Status)
	}
	if stored.Assignee == nil || *stored.Assignee != "owner" {
		t.Fatalf("assignee = %v, want the claim kept: a move never releases", stored.Assignee)
	}
	if !slices.Contains(ids(pane.cards[colBlocked]), "stuck") {
		t.Fatalf("stuck landed in %v, want Blocked", columnIDs(pane))
	}
	if pane.message != "open — blocked by 2" {
		t.Fatalf("message = %q, want %q", pane.message, "open — blocked by 2")
	}

	openMoveOn(t, pane, "free")
	chooseRow(t, pane, "open")
	if !slices.Contains(ids(pane.cards[colReady]), "free") {
		t.Fatalf("free landed in %v, want Ready", columnIDs(pane))
	}
	if pane.message != "" {
		t.Fatalf("message = %q, want none for a card that landed in Ready", pane.message)
	}
}

// The clause: after a move the cursor rides its id into whichever column the
// card landed in, and the focus goes with it.
func TestAMovedCardTakesTheCursorIntoItsNewColumn(t *testing.T) {
	fixture := newFixture(t, "first", "second")
	fixture.issue("first", 1)
	fixture.issue("second", 2)

	pane := onBoard(t, fixture, 200, 50)
	openMoveOn(t, pane, "second")
	chooseRow(t, pane, "in progress")

	if pane.focus != colInProgress {
		t.Fatalf("focus = %s, want In progress", columnNames[pane.focus])
	}
	if pane.cursor.id != "second" {
		t.Fatalf("cursor = %s, want the moved card, second", pane.cursor.id)
	}
	if pane.detailID != "second" {
		t.Fatalf("detail pane = %s, want the moved card", pane.detailID)
	}
}

// Until the next ticket wires them, the two moves that must ask first — into
// Closed, and out of it — write nothing rather than skip the asking.
func TestTheMovesThatMustAskWriteNothingYet(t *testing.T) {
	fixture := newFixture(t, "work", "done")
	fixture.issue("work", 2)
	fixture.issue("done", 2)
	fixture.close("done", "finished")

	pane := onBoard(t, fixture, 200, 50)
	openMoveOn(t, pane, "work")
	if cmd := chooseRow(t, pane, "closed"); cmd != nil {
		t.Fatal("closing returned a command; it is not wired yet")
	}
	if got := fixture.reread("work").Status; got != model.StatusOpen {
		t.Fatalf("work status = %s, want open", got)
	}
	openMoveOn(t, pane, "done")
	chooseRow(t, pane, "open")
	if got := fixture.reread("done"); got.Status != model.StatusClosed || got.CloseReason == nil {
		t.Fatalf("done = %s with reason %v, want closed with its reason", got.Status, got.CloseReason)
	}
}
