package tui

import (
	"fmt"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/tedkulp/drops/internal/model"
)

// These are #16's clauses: a scrolled pane keeps its window between frames,
// and moves it only when the cursor would otherwise leave it. Like the mouse
// tests, they read where a row is from the RENDERED frame.

// leftCell is the cell where text is drawn in the left pane, the list or the
// board, read off the frame. The detail pane is cut off first, because it
// shows the cursor's title too.
func leftCell(t *testing.T, pane *Model, text string) (int, int) {
	t.Helper()
	limit := pane.geo().listWidth + 1
	for y, line := range strings.Split(plain(pane.frame()), "\n") {
		runes := []rune(line)
		left := string(runes[:min(len(runes), limit)])
		if at := strings.Index(left, text); at >= 0 {
			return lipgloss.Width(left[:at]), y
		}
	}
	t.Fatalf("%q is not in the left pane:\n%s", text, plain(pane.frame()))
	return 0, 0
}

// numbered is count issues titled `<prefix> 00` onwards, all at one priority.
func numbered(f *fixture, prefix string, count, priority int) []model.ID {
	ids := make([]model.ID, 0, count)
	for index := range count {
		ids = append(ids, f.issue(fmt.Sprintf("%s %02d", prefix, index), priority).ID)
	}
	return ids
}

// scrolledList is 30 rows in a list 9 rows tall, the cursor walked down with
// `j` to row 15, so the window is rows 7 to 15 with the cursor on its bottom
// line — the state the ticket's triage reproduced the jump from.
func scrolledList(t *testing.T) *Model {
	t.Helper()
	fixture := newFixture(t)
	numbered(fixture, "iss", 30, 2)
	// 12 lines is 9 list rows.
	pane := fixture.model(120, 12)
	if rows := pane.geo().rows; rows != 9 {
		t.Fatalf("the list holds %d rows, want 9 for this test to scroll", rows)
	}
	for range 15 {
		press(t, pane, "j")
	}
	return pane
}

// The clause: a click on any row of a scrolled list leaves that row on the
// line it was drawn on — the top, a middle and the bottom row of the window.
func TestAClickLeavesTheListRowOnItsLine(t *testing.T) {
	for _, testcase := range []struct {
		name  string
		index int
	}{
		{"top", 7},
		{"middle", 11},
		{"bottom", 15},
	} {
		t.Run(testcase.name, func(t *testing.T) {
			pane := scrolledList(t)
			title := pane.rows[testcase.index].title
			x, y := leftCell(t, pane, title)
			click(t, pane, x, y)
			if got := pane.rows[pane.cursor.position].title; got != title {
				t.Fatalf("click on %s selected %s", title, got)
			}
			if _, after := leftCell(t, pane, title); after != y {
				t.Fatalf("click on %s, drawn on line %d, moved it to line %d:\n%s", title, y, after, plain(pane.frame()))
			}
		})
	}
}

// scrolledColumn is ten Ready cards in a column four cards tall, the cursor
// walked down with `j` to card 6, so the window is cards 3 to 6 with the
// cursor's card at the bottom.
func scrolledColumn(t *testing.T) *Model {
	t.Helper()
	fixture := newFixture(t)
	numbered(fixture, "card", 10, 2)
	pane := onBoard(t, fixture, 200, 20)
	if fit := cardsFit(pane.geo().rows); fit != 4 {
		t.Fatalf("a column fits %d cards, want 4 for this test to scroll", fit)
	}
	for range 6 {
		press(t, pane, "j")
	}
	return pane
}

// The clause: the same holds for a card in a scrolled board column, clicked on
// its title line.
func TestAClickLeavesTheCardOnItsLine(t *testing.T) {
	for _, testcase := range []struct {
		name  string
		index int
	}{
		{"top", 3},
		{"middle", 4},
		{"bottom", 6},
	} {
		t.Run(testcase.name, func(t *testing.T) {
			pane := scrolledColumn(t)
			title := pane.cards[colReady][testcase.index].title
			x, y := leftCell(t, pane, title)
			click(t, pane, x, y)
			if got := pane.cards[colReady][pane.cursor.position].title; got != title {
				t.Fatalf("click on %s selected %s", title, got)
			}
			if _, after := leftCell(t, pane, title); after != y {
				t.Fatalf("click on %s, drawn on line %d, moved it to line %d:\n%s", title, y, after, plain(pane.frame()))
			}
		})
	}
}

// The clauses: `j` walking down a list keeps the cursor on screen, scrolling
// one row at a time once it reaches the bottom line; `k` walking back up
// leaves the window where it is until the cursor reaches the top line, then
// scrolls one row at a time. The cursor's line is read off the frame.
func TestJAndKKeepTheListCursorOnScreenAtBothEnds(t *testing.T) {
	fixture := newFixture(t)
	numbered(fixture, "iss", 20, 2)
	pane := fixture.model(120, 12)
	height, count := 9, len(pane.rows)
	if rows := pane.geo().rows; rows != height {
		t.Fatalf("the list holds %d rows, want %d for this test to scroll", rows, height)
	}

	line := func() int {
		_, y := leftCell(t, pane, pane.rows[pane.cursor.position].title)
		return y - 1 // the pane's top border is line 0
	}
	for step := range count {
		if step > 0 {
			press(t, pane, "j")
		}
		if want := min(step, height-1); line() != want {
			t.Fatalf("j to row %d: the cursor is on line %d, want %d", step, line(), want)
		}
	}
	top := count - height
	for position := count - 1; position >= 0; position-- {
		if position < count-1 {
			press(t, pane, "k")
		}
		top = min(top, position)
		if want := position - top; line() != want {
			t.Fatalf("k to row %d: the cursor is on line %d, want %d", position, line(), want)
		}
	}
}

// The same clauses on a board column, read off its heading's range: `j`
// scrolls a card at a time at the bottom, `k` leaves the window alone until
// the top, and `G` and `g` jump to either end with the cursor's card shown.
func TestCardMovesKeepTheCursorsCardOnScreenAtBothEnds(t *testing.T) {
	fixture := newFixture(t)
	numbered(fixture, "card", 10, 2)
	pane := onBoard(t, fixture, 200, 20)
	fit, count := 4, 10
	if got := cardsFit(pane.geo().rows); got != fit {
		t.Fatalf("a column fits %d cards, want %d for this test to scroll", got, fit)
	}

	shows := func(top int) {
		t.Helper()
		leftCell(t, pane, fmt.Sprintf("▸ Ready %d · %d–%d", count, top+1, top+fit))
		leftCell(t, pane, pane.cards[colReady][pane.cursor.position].title)
	}
	for step := range count {
		if step > 0 {
			press(t, pane, "j")
		}
		shows(max(0, step-fit+1))
	}
	top := count - fit
	for position := count - 1; position >= 0; position-- {
		if position < count-1 {
			press(t, pane, "k")
		}
		top = min(top, position)
		shows(top)
	}
	press(t, pane, "G")
	shows(count - fit)
	press(t, pane, "g")
	shows(0)
}

// listFills asserts the list pane draws a row on every line and the cursor's
// row among them: no blank line past the last row while rows above could
// have filled it.
func listFills(t *testing.T, pane *Model) {
	t.Helper()
	geo := pane.geo()
	if len(pane.rows) < geo.rows {
		t.Fatalf("only %d rows are left, want more than the %d lines for this test", len(pane.rows), geo.rows)
	}
	lines := strings.Split(plain(pane.frame()), "\n")
	for line := 1; line <= geo.rows; line++ {
		cell := []rune(lines[line])[1 : geo.listWidth+1]
		if strings.TrimSpace(string(cell)) == "" {
			t.Fatalf("line %d of the list is blank with %d rows to fill %d lines:\n%s",
				line, len(pane.rows), geo.rows, plain(pane.frame()))
		}
	}
	leftCell(t, pane, pane.rows[pane.cursor.position].title)
}

// The clause: a narrowing that shrinks the list under a window scrolled near
// its end keeps the cursor on screen and pulls the window back so the list is
// full, rather than drawing the few rows left at the top of an empty pane.
func TestANarrowingThatShrinksTheListKeepsItFull(t *testing.T) {
	fixture := newFixture(t)
	numbered(fixture, "iss", 30, 2)
	pane := fixture.model(120, 12)
	press(t, pane, "G")
	filterBy(t, pane, "iss1")
	if len(pane.rows) != 10 {
		t.Fatalf("`/iss1` left %d rows, want 10", len(pane.rows))
	}
	listFills(t, pane)
}

// The clause: so does `R` once issues have left the list behind its back.
func TestARefreshThatShrinksTheListKeepsItFull(t *testing.T) {
	fixture := newFixture(t)
	numbered(fixture, "iss", 30, 2)
	pane := fixture.model(120, 12)
	press(t, pane, "G")
	for _, gone := range pane.rows[:20] {
		fixture.close(gone.id, "finished")
	}
	press(t, pane, "R")
	if len(pane.rows) != 10 {
		t.Fatalf("R left %d rows, want 10", len(pane.rows))
	}
	listFills(t, pane)
}

// The clause: a column the cursor is not in keeps the window it was left
// with, and is clamped when a narrowing shrinks it, so it still shows a full
// window of cards rather than none.
func TestAColumnLeftScrolledIsClampedWhenItShrinks(t *testing.T) {
	fixture := newFixture(t)
	ready := numbered(fixture, "keep", 5, 1)
	numbered(fixture, "drop", 5, 1)
	waiting := fixture.issue("keep waiting", 2)
	fixture.blocks(waiting.ID, ready[0])

	pane := onBoard(t, fixture, 200, 20)
	press(t, pane, "G")
	pressNamed(t, pane, tea.KeyTab)
	if pane.focus != colBlocked {
		t.Fatalf("tab focused column %d, want Blocked", pane.focus)
	}
	leftCell(t, pane, "  Ready 10 · 7–10")

	filterBy(t, pane, "keep")
	if pane.focus != colBlocked || len(pane.cards[colReady]) != 5 {
		t.Fatalf("`/keep`: focus %d with %d Ready cards, want Blocked and 5", pane.focus, len(pane.cards[colReady]))
	}
	leftCell(t, pane, "  Ready 5 · 2–5")
	for _, candidate := range pane.cards[colReady][1:] {
		leftCell(t, pane, candidate.title)
	}
}

// The clause: `tab` into a column left scrolled lands on the card at the same
// screen row in THAT column's window, and the window stays where it was.
func TestTabLandsOnTheSameScreenRowOfAScrolledColumn(t *testing.T) {
	fixture := newFixture(t)
	ready := numbered(fixture, "ready", 10, 1)
	for _, blocked := range numbered(fixture, "waiting", 10, 2) {
		fixture.blocks(blocked, ready[0])
	}

	pane := onBoard(t, fixture, 200, 20)
	pressNamed(t, pane, tea.KeyTab)
	press(t, pane, "G")
	shiftTab(t, pane)
	if pane.focus != colReady || pane.cursor.position != 3 {
		t.Fatalf("shift+tab from Blocked's bottom card = column %d card %d, want Ready card 3", pane.focus, pane.cursor.position)
	}
	press(t, pane, "k")
	press(t, pane, "k")
	pressNamed(t, pane, tea.KeyTab)
	if pane.focus != colBlocked || pane.cursor.position != 7 {
		t.Fatalf("tab from Ready's second card on screen = column %d card %d, want Blocked card 7, its second on screen",
			pane.focus, pane.cursor.position)
	}
	leftCell(t, pane, "▸ Blocked 10 · 7–10")
}

// The clause: the wheel still scrolls under the rule. A notch moves the
// cursor through Update with no key, and the frame drawn next scrolls the
// window to it, a row at a time at the bottom line.
func TestTheWheelKeepsTheCursorOnScreen(t *testing.T) {
	fixture := newFixture(t)
	numbered(fixture, "iss", 20, 2)
	pane := fixture.model(120, 12)
	height := 9
	if rows := pane.geo().rows; rows != height {
		t.Fatalf("the list holds %d rows, want %d for this test to scroll", rows, height)
	}

	for step := 1; step < len(pane.rows); step++ {
		wheel(t, pane, 2, 1, tea.MouseWheelDown)
		_, y := leftCell(t, pane, pane.rows[pane.cursor.position].title)
		if want := min(step, height-1) + 1; y != want {
			t.Fatalf("notch %d: the cursor is on screen line %d, want %d", step, y, want)
		}
	}
}

// The same over a board column: each notch moves the cursor a card, and the
// column's heading range follows it a card at a time at the bottom.
func TestTheWheelKeepsTheCursorsCardOnScreen(t *testing.T) {
	fixture := newFixture(t)
	numbered(fixture, "card", 10, 2)
	pane := onBoard(t, fixture, 200, 20)
	fit := 4
	if got := cardsFit(pane.geo().rows); got != fit {
		t.Fatalf("a column fits %d cards, want %d for this test to scroll", got, fit)
	}
	x, y := leftCell(t, pane, "Ready 10")
	for step := 1; step < 10; step++ {
		wheel(t, pane, x, y, tea.MouseWheelDown)
		top := max(0, step-fit+1)
		leftCell(t, pane, fmt.Sprintf("▸ Ready 10 · %d–%d", top+1, top+fit))
		leftCell(t, pane, pane.cards[colReady][pane.cursor.position].title)
	}
}
