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

// The clause: `m` → closed is the `x close` $EDITOR flow, not a write of its
// own. Choosing the row returns the editor's command and writes nothing; the
// real editor's text, trimmed, is the stored reason, and the claim is kept.
func TestMovingACardToClosedGoesThroughTheEditor(t *testing.T) {
	requireShell(t)
	fixture := newFixture(t, "work")
	fixture.issue("work", 2)
	fixture.setStatus("work", model.StatusInProgress)
	fixture.claim("work", "owner")
	fixture.editor = editorWrites("  done on the board\n\n")

	pane := onBoard(t, fixture, 200, 50)
	openMoveOn(t, pane, "work")
	if cmd := chooseRow(t, pane, "closed"); cmd == nil {
		t.Fatal("enter on `closed` returned no command; nothing would run the editor")
	}
	if got := fixture.reread("work").Status; got != model.StatusInProgress {
		t.Fatalf("status = %s before the editor ran, want in_progress", got)
	}
	runEditor(t, pane, editClose, "work")

	stored := fixture.reread("work")
	if stored.Status != model.StatusClosed {
		t.Fatalf("status = %s, want closed", stored.Status)
	}
	if stored.CloseReason == nil || *stored.CloseReason != "done on the board" {
		t.Fatalf("close reason = %v, want the editor's trimmed text", stored.CloseReason)
	}
	if stored.Assignee == nil || *stored.Assignee != "owner" {
		t.Fatalf("assignee = %v, want the claim kept: closing never releases", stored.Assignee)
	}
	if pane.focus != colClosed || pane.cursor.id != "work" {
		t.Fatalf("cursor = %s in %s, want work in Closed", pane.cursor.id, columnNames[pane.focus])
	}
}

// The clause: a move out of Closed, when there is a close reason to lose,
// first asks reopen's y/N, which says how long that reason is. Choosing the
// row writes nothing; `y` reopens, and the cursor follows the card out.
func TestLeavingClosedAsksTheReopenQuestionFirst(t *testing.T) {
	fixture := newFixture(t, "done")
	fixture.issue("done", 2)
	fixture.close("done", "finished")

	pane := onBoard(t, fixture, 200, 50)
	openMoveOn(t, pane, "done")
	chooseRow(t, pane, "open")
	if got := fixture.reread("done").Status; got != model.StatusClosed {
		t.Fatalf("status = %s before the answer, want closed", got)
	}
	if pane.ask == nil {
		t.Fatal("leaving Closed put up no question; the close reason would be lost unasked")
	}
	want := "reopen done? this discards its 8-character close reason  [y/N]"
	if pane.ask.prompt != want {
		t.Fatalf("prompt = %q, want %q", pane.ask.prompt, want)
	}
	press(t, pane, "y")
	if got := fixture.reread("done").Status; got != model.StatusOpen {
		t.Fatalf("status = %s after y, want open", got)
	}
	if pane.focus != colReady || pane.cursor.id != "done" {
		t.Fatalf("cursor = %s in %s, want done in Ready", pane.cursor.id, columnNames[pane.focus])
	}
}

// The clause: with no close reason there is nothing to lose, so leaving
// Closed asks nothing and writes at once.
func TestLeavingClosedWithNoReasonAsksNothing(t *testing.T) {
	fixture := newFixture(t, "bare")
	fixture.issue("bare", 2)
	fixture.close("bare", "")
	if reason := fixture.reread("bare").CloseReason; reason != nil {
		t.Fatalf("precondition: close reason = %q, want none", *reason)
	}

	pane := onBoard(t, fixture, 200, 50)
	openMoveOn(t, pane, "bare")
	chooseRow(t, pane, "open")
	if pane.ask != nil {
		t.Fatalf("asked %q with no close reason to lose", pane.ask.prompt)
	}
	if got := fixture.reread("bare").Status; got != model.StatusOpen {
		t.Fatalf("status = %s, want open with no question asked", got)
	}
}

// pressM presses `m` again on the card a closed picker was opened over,
// without moving the cursor, so nothing re-reads the issue between selecting
// the card and the move: the detail pane still holds the page as it was.
func pressM(t *testing.T, pane *Model) {
	t.Helper()
	press(t, pane, "m")
	if pane.modal == nil {
		t.Fatalf("m opened no picker; the notice says %q", pane.notice)
	}
}

// The clause: whether leaving Closed asks is decided from the issue as it is
// when the move is made, not from the card the last refresh drew. Another
// writer re-closes the card behind the board's back: a reason the card never
// showed is still asked about, and a reason the card showed but the issue no
// longer has asks nothing.
func TestLeavingClosedAsksFromTheIssueAsItIsNowNotFromTheCard(t *testing.T) {
	t.Run("a reason added since the refresh", func(t *testing.T) {
		fixture := newFixture(t, "done")
		fixture.issue("done", 2)
		fixture.close("done", "")

		pane := onBoard(t, fixture, 200, 50)
		openMoveOn(t, pane, "done")
		pressNamed(t, pane, tea.KeyEscape)
		fixture.close("done", "closed again, with a reason")
		pressM(t, pane)
		chooseRow(t, pane, "open")
		if pane.ask == nil {
			t.Fatal("asked nothing: the reason another writer added would be lost unasked")
		}
		want := "reopen done? this discards its 27-character close reason  [y/N]"
		if pane.ask.prompt != want {
			t.Fatalf("prompt = %q, want %q", pane.ask.prompt, want)
		}
		if got := fixture.reread("done").Status; got != model.StatusClosed {
			t.Fatalf("status = %s before the answer, want closed", got)
		}
	})

	t.Run("a reason dropped since the refresh", func(t *testing.T) {
		fixture := newFixture(t, "done")
		fixture.issue("done", 2)
		fixture.close("done", "finished")

		pane := onBoard(t, fixture, 200, 50)
		openMoveOn(t, pane, "done")
		pressNamed(t, pane, tea.KeyEscape)
		fixture.setStatus("done", model.StatusOpen)
		fixture.close("done", "")
		pressM(t, pane)
		chooseRow(t, pane, "open")
		if pane.ask != nil {
			t.Fatalf("asked %q, but the issue has no close reason left to lose", pane.ask.prompt)
		}
		if got := fixture.reread("done").Status; got != model.StatusOpen {
			t.Fatalf("status = %s, want open with no question asked", got)
		}
	})
}

// Closed → in progress asks reopen's question first, then applies the
// start-and-claim rule: an unclaimed card comes back in_progress and claimed
// for the author.
func TestClosedToInProgressAsksThenStartsAndClaims(t *testing.T) {
	fixture := newFixture(t, "done")
	fixture.issue("done", 2)
	fixture.close("done", "finished")

	pane := onBoard(t, fixture, 200, 50)
	openMoveOn(t, pane, "done")
	chooseRow(t, pane, "in progress")
	if pane.ask == nil {
		t.Fatal("Closed → in progress put up no question")
	}
	if got := fixture.reread("done").Status; got != model.StatusClosed {
		t.Fatalf("status = %s before the answer, want closed", got)
	}
	press(t, pane, "y")
	stored := fixture.reread("done")
	if stored.Status != model.StatusInProgress {
		t.Fatalf("status = %s after y, want in_progress", stored.Status)
	}
	if stored.Assignee == nil || *stored.Assignee != "tester" {
		t.Fatalf("assignee = %v, want the author, tester", stored.Assignee)
	}
	if stored.CloseReason != nil {
		t.Fatalf("close reason = %q, want it gone with the reopen", *stored.CloseReason)
	}
	if pane.focus != colInProgress || pane.cursor.id != "done" {
		t.Fatalf("cursor = %s in %s, want done in In progress", pane.cursor.id, columnNames[pane.focus])
	}
}

// Backing out writes nothing and leaves the card and cursor where they were:
// an empty editor file, a non-zero editor exit, and any answer but `y` to the
// reopen question. The refusals themselves are owned by the list's controls;
// this is the board path through them.
func TestBackingOutOfAMoveWritesNothingAndLeavesTheCursor(t *testing.T) {
	requireShell(t)
	for _, want := range []struct {
		name   string
		card   model.ID
		row    string
		editor []string
		status model.Status
		column column
	}{
		{"an empty reason", "work", "closed", shEditor(":"), model.StatusOpen, colReady},
		{"a whitespace-only reason", "work", "closed",
			shEditor(`printf ' \n\t\n  ' > "$1"`), model.StatusOpen, colReady},
		{"a non-zero exit", "work", "closed",
			shEditor(`printf %s 'typed then abandoned' > "$1"; exit 1`), model.StatusOpen, colReady},
		{"a declined reopen", "done", "open", nil, model.StatusClosed, colClosed},
	} {
		t.Run(want.name, func(t *testing.T) {
			fixture := newFixture(t, "work", "done")
			fixture.issue("work", 2)
			fixture.issue("done", 2)
			fixture.close("done", "finished")
			if want.editor != nil {
				fixture.editor = want.editor
			}

			pane := onBoard(t, fixture, 200, 50)
			openMoveOn(t, pane, want.card)
			cmd := chooseRow(t, pane, want.row)
			if want.editor != nil {
				if cmd == nil {
					t.Fatal("closing returned no editor command")
				}
				runEditor(t, pane, editClose, want.card)
			} else {
				press(t, pane, "n")
			}

			stored := fixture.reread(want.card)
			if stored.Status != want.status {
				t.Fatalf("status = %s, want %s: backing out writes nothing", stored.Status, want.status)
			}
			if want.card == "done" && (stored.CloseReason == nil || *stored.CloseReason != "finished") {
				t.Fatalf("close reason = %v, want it kept", stored.CloseReason)
			}
			if pane.focus != want.column || pane.cursor.id != want.card {
				t.Fatalf("cursor = %s in %s, want %s left in %s",
					pane.cursor.id, columnNames[pane.focus], want.card, columnNames[want.column])
			}
		})
	}
}
