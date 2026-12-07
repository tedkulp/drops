package tui

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/tedkulp/drops/internal/model"
)

// Mouse tests locate what they click from the RENDERED frame, never from the
// hit-test's own arithmetic: a click map derived the way the drawing is would
// agree with itself whatever either one said, which is the tautology a click
// test exists to rule out.

// locate is the cell (x, y) where text first appears in the frame, skipping
// the first skip matches. It fails the test when the text is not on screen.
func locate(t *testing.T, pane *Model, text string, skip int) (int, int) {
	t.Helper()
	for y, line := range strings.Split(plain(pane.frame()), "\n") {
		rest, offset := line, 0
		for {
			at := strings.Index(rest, text)
			if at < 0 {
				break
			}
			if skip == 0 {
				return lipgloss.Width(line[:offset+at]), y
			}
			skip--
			offset += at + len(text)
			rest = line[offset:]
		}
	}
	t.Fatalf("%q is not on screen:\n%s", text, plain(pane.frame()))
	return 0, 0
}

// click feeds one left click at a cell, the way bubbletea delivers it.
func click(t *testing.T, pane *Model, x, y int) {
	t.Helper()
	clickButton(t, pane, x, y, tea.MouseLeft)
}

func clickButton(t *testing.T, pane *Model, x, y int, button tea.MouseButton) {
	t.Helper()
	pane.Update(tea.MouseClickMsg{X: x, Y: y, Button: button})
	if pane.err != nil {
		t.Fatalf("a click at %d,%d left an error on the pane: %v", x, y, pane.err)
	}
}

// clickOn clicks the first cell of text where it is drawn.
func clickOn(t *testing.T, pane *Model, text string) {
	t.Helper()
	x, y := locate(t, pane, text, 0)
	click(t, pane, x, y)
}

// wheel feeds one notch of the wheel at a cell.
func wheel(t *testing.T, pane *Model, x, y int, button tea.MouseButton) {
	t.Helper()
	pane.Update(tea.MouseWheelMsg{X: x, Y: y, Button: button})
	if pane.err != nil {
		t.Fatalf("a wheel notch at %d,%d left an error on the pane: %v", x, y, pane.err)
	}
}

// The clauses: mouse reporting is on by default; `M` turns it off for the
// session and says how to select text, a second `M` turns it back on and
// says so, and either notice dies on the next key.
func TestMTogglesMouseReportingAndSaysSo(t *testing.T) {
	fixture := newFixture(t)
	fixture.issue("an issue", 2)
	pane := fixture.model(120, 30)

	if mode := pane.View().MouseMode; mode != tea.MouseModeCellMotion {
		t.Fatalf("a new pane requests mouse mode %v, want cell motion", mode)
	}

	press(t, pane, "M")
	if mode := pane.View().MouseMode; mode != tea.MouseModeNone {
		t.Fatalf("after M the frame requests mouse mode %v, want none", mode)
	}
	if want := "mouse off: drag selects text, M turns it back on"; !strings.Contains(plain(pane.frame()), want) {
		t.Fatalf("after M the frame does not say %q:\n%s", want, plain(pane.frame()))
	}
	press(t, pane, "j")
	if strings.Contains(plain(pane.frame()), "mouse off") {
		t.Fatalf("the notice survived the next key:\n%s", plain(pane.frame()))
	}

	press(t, pane, "M")
	if mode := pane.View().MouseMode; mode != tea.MouseModeCellMotion {
		t.Fatalf("a second M requests mouse mode %v, want cell motion", mode)
	}
	if pane.notice != "mouse on" {
		t.Fatalf("a second M says %q, want %q", pane.notice, "mouse on")
	}
}

// The clause: a click on a list row's line moves the cursor to that row's
// issue, and the detail pane follows it as it does for `j`. Clicked at the
// row's far end too, past its title, because the whole line is the row.
func TestAClickOnAListRowSelectsItsIssue(t *testing.T) {
	fixture := newFixture(t, "alpha", "bravo", "charlie")
	for _, title := range []string{"alpha", "bravo", "charlie"} {
		fixture.issue(title+" title", 2)
	}
	pane := fixture.model(120, 30)

	clickOn(t, pane, "charlie title")
	if pane.cursor.id != "charlie" || pane.detailID != "charlie" {
		t.Fatalf("click on charlie: cursor %s, detail %s, want both charlie", pane.cursor.id, pane.detailID)
	}

	// The last content cell of bravo's line, just inside the pane's border.
	_, y := locate(t, pane, "bravo title", 0)
	click(t, pane, pane.geo().listWidth, y)
	if pane.cursor.id != "bravo" {
		t.Fatalf("click at the end of bravo's line: cursor %s, want bravo", pane.cursor.id)
	}
}

// The clause: a list scrolled to keep the cursor on screen maps a click to the
// row DRAWN there, not to the row at that index from the top.
func TestAClickOnAScrolledListSelectsTheRowDrawnThere(t *testing.T) {
	fixture := newFixture(t)
	for index := range 30 {
		fixture.issue(fmt.Sprintf("row %02d", index), 2)
	}
	// 12 lines is 9 list rows.
	pane := fixture.model(120, 12)
	press(t, pane, "G")
	clickOn(t, pane, "row 07")
	if got := pane.rows[pane.cursor.position].title; got != "row 07" {
		t.Fatalf("click on row 07 of a scrolled list selected %q", got)
	}
}

// state is everything a click could change, read back as one string: the
// frame as drawn, the cursor, the board's focus and paging, the trail, the
// modal's highlight, the transient lines, and the store's write sequence —
// which is how "writes nothing" is asserted, through the store and never
// through the pane's own copy.
func state(t *testing.T, pane *Model) string {
	t.Helper()
	seq, err := pane.source.seq(t.Context())
	if err != nil {
		t.Fatalf("read seq: %v", err)
	}
	highlight := -1
	if pane.modal != nil {
		highlight = pane.modal.selected()
	}
	return fmt.Sprintf("%s\ncursor=%+v focus=%d first=%d detail=%s stack=%v modal=%d notice=%q message=%q y=%d seq=%d",
		pane.frame(), pane.cursor, pane.focus, pane.first, pane.detailID, pane.stack, highlight,
		pane.notice, pane.message, pane.detail.YOffset(), seq)
}

// boardFixture is three Ready cards, two Blocked and one closed, so every
// column but In progress holds something and In progress is the empty one.
func boardFixture(t *testing.T) *fixture {
	t.Helper()
	fixture := newFixture(t, "r1", "r2", "r3", "b1", "b2", "done")
	for _, title := range []string{"r1", "r2", "r3"} {
		fixture.issue(title+" ready card", 1)
	}
	for _, title := range []string{"b1", "b2", "done"} {
		fixture.issue(title+" other card", 2)
	}
	fixture.blocks("b1", "r1")
	fixture.blocks("b2", "r1")
	fixture.close("done", "finished")
	return fixture
}

// The clause: a click on ANY line of a 3-line card moves the cursor to that
// card and focuses its column, and the detail pane follows.
func TestAClickOnAnyLineOfACardSelectsItAndFocusesItsColumn(t *testing.T) {
	for line, text := range []string{"task b2", "b2 other card", "blocked by 1"} {
		pane := onBoard(t, boardFixture(t), 200, 40)
		if pane.focus != colReady {
			t.Fatalf("the board opened on column %d, want Ready", pane.focus)
		}
		// b2 is Blocked's first card, so its `blocked by 1` is the first on
		// screen; b1's is under it.
		x, y := locate(t, pane, text, 0)
		click(t, pane, x, y)
		if pane.focus != colBlocked || pane.cursor.id != "b2" || pane.detailID != "b2" {
			t.Fatalf("click on line %d of b2 (%q): column %d, cursor %s, detail %s; want Blocked, b2, b2",
				line+1, text, pane.focus, pane.cursor.id, pane.detailID)
		}
	}
}

// The clause: the click map follows a column the cursor has scrolled, and a
// column paged in sideways at a narrow width.
func TestAClickFindsTheCardInAScrolledOrPagedColumn(t *testing.T) {
	t.Run("scrolled", func(t *testing.T) {
		fixture := newFixture(t)
		for _, title := range []string{"alpha", "bravo", "charlie", "delta", "echo"} {
			fixture.issue(title, 2)
		}
		// 12 lines is 9 pane rows: a heading and two cards.
		pane := onBoard(t, fixture, 200, 12)
		press(t, pane, "G")
		top := pane.cards[colReady][len(pane.cards[colReady])-2]
		x, y := locate(t, pane, top.title, 0)
		click(t, pane, x, y)
		if pane.cursor.id != top.id {
			t.Fatalf("click on %s, the top card of a scrolled column: cursor %s", top.title, pane.cursor.id)
		}
	})
	t.Run("paged", func(t *testing.T) {
		// One column shows at 80; shift+tab pages Closed in from the right.
		pane := onBoard(t, boardFixture(t), 80, 30)
		shiftTab(t, pane)
		press(t, pane, "g")
		if pane.first != int(colClosed) {
			t.Fatalf("shift+tab left column %d first, want Closed", pane.first)
		}
		clickOn(t, pane, "Closed")
		if pane.focus != colClosed {
			t.Fatalf("click on the paged column's heading focused %d, want Closed", pane.focus)
		}
		press(t, pane, "B")
		press(t, pane, "B")
		pressNamed(t, pane, tea.KeyTab)
		clickOn(t, pane, "b2 other card")
		if pane.focus != colBlocked || pane.cursor.id != "b2" {
			t.Fatalf("click on b2 in the paged Blocked column: column %d, cursor %s", pane.focus, pane.cursor.id)
		}
	})
}

// The clause: a click on a column's heading, its empty hint or the blank
// space under its cards focuses that column, and does not leave the cursor on
// a card in another column. An empty column chosen this way keeps the focus
// across a refresh, as one reached by `tab` does.
func TestAClickOffTheCardsFocusesTheColumn(t *testing.T) {
	pane := onBoard(t, boardFixture(t), 200, 40)
	// The space under Blocked's two cards, from Ready's first card: `tab`'s
	// rule lands on Blocked's first card, never on whatever is under the click.
	under, _ := locate(t, pane, "Blocked 2", 0)
	click(t, pane, under, 20)
	if pane.focus != colBlocked || pane.cursor.id != "b2" {
		t.Fatalf("click under Blocked's cards: column %d, cursor %s; want Blocked on b2, its first card", pane.focus, pane.cursor.id)
	}
	press(t, pane, "B")
	press(t, pane, "B")
	shiftTab(t, pane)
	clickOn(t, pane, "Blocked 2")
	if pane.focus != colBlocked || !slices.Contains(ids(pane.cards[colBlocked]), pane.cursor.id) {
		t.Fatalf("click on Blocked's heading: column %d, cursor %s; want Blocked and one of its cards", pane.focus, pane.cursor.id)
	}

	// The blank space under Closed's one card.
	x, _ := locate(t, pane, "Closed 1", 0)
	click(t, pane, x, pane.geo().rows-1)
	if pane.focus != colClosed || pane.cursor.id != "done" {
		t.Fatalf("click under Closed's cards: column %d, cursor %s; want Closed on done", pane.focus, pane.cursor.id)
	}

	clickOn(t, pane, "none")
	if pane.focus != colInProgress || pane.cursor.id != "" {
		t.Fatalf("click on In progress's hint: column %d, cursor %q; want In progress on no card", pane.focus, pane.cursor.id)
	}
	press(t, pane, "R")
	if pane.focus != colInProgress {
		t.Fatalf("after R the focus is column %d, want the empty In progress the reader clicked", pane.focus)
	}
}

// The clause: a click on a column that is already focused, off its cards,
// changes nothing: the cursor stays on the card it was on. The column is
// scrolled, because that is where `tab`'s landing rule would move it: 13 lines
// is a 10-row body, a heading, two cards and two lines over.
func TestAClickOffTheFocusedColumnsCardsLeavesTheCursor(t *testing.T) {
	pane := onBoard(t, boardFixture(t), 200, 13)
	if fit := cardsFit(pane.geo().rows); fit != 2 || pane.geo().rows != 10 {
		t.Fatalf("a column fits %d cards in %d rows, want 2 in 10", fit, pane.geo().rows)
	}
	unchanged := func(what string, x, y int) {
		t.Helper()
		before := state(t, pane)
		click(t, pane, x, y)
		if after := state(t, pane); after != before {
			t.Fatalf("a click on %s changed the pane:\n%s\nwant\n%s", what, after, before)
		}
	}
	press(t, pane, "G")
	// A follow trail is up, so "changes nothing" covers the trail too: a
	// column focused again is not the cursor moving, and must not clear it.
	press(t, pane, "f")
	pressNamed(t, pane, tea.KeyEnter)
	if len(pane.stack) != 1 {
		t.Fatalf("f then enter left a trail %d deep, want 1", len(pane.stack))
	}
	x, y := locate(t, pane, "Ready 3", 0)
	unchanged("the focused column's heading", x, y)
	// The blank line between the two cards on screen, r2 and r1.
	unchanged("the blank line between two cards", x, y+cardLines+1)

	press(t, pane, "g")
	// The last line of the body: under the two cards that fit, where the
	// third card would start if it were drawn.
	unchanged("the space under the cards that fit", x, pane.geo().rows)
}

// The clauses: the borders above and below a column and the `│` between two
// columns are in no column, so a click on them focuses nothing.
func TestAClickOnTheBoardsLinesIsIgnored(t *testing.T) {
	pane := onBoard(t, boardFixture(t), 200, 40)
	x, _ := locate(t, pane, "Blocked 2", 0)
	// The third `│` on b2's title line: the pane's border, the one after
	// Ready, then the one after Blocked.
	_, y := locate(t, pane, "b2 other card", 0)
	separator, bars := -1, 0
	for cell, glyph := range []rune(plain(strings.Split(pane.frame(), "\n")[y])) {
		if glyph == '│' {
			if bars++; bars == 3 {
				separator = cell
				break
			}
		}
	}
	for _, cell := range []struct {
		what string
		x, y int
	}{
		{"the top border", x, 0},
		{"the bottom border", x, pane.geo().rows + 1},
		{"the separator after Blocked", separator, y},
	} {
		before := state(t, pane)
		click(t, pane, cell.x, cell.y)
		if after := state(t, pane); after != before {
			t.Fatalf("a click on %s at %d,%d changed the pane:\n%s\nwant\n%s", cell.what, cell.x, cell.y, after, before)
		}
	}
}

// openPriority opens the priority picker over the cursor's issue the way a
// reader does: `x`, then `enter` on its priority row.
func openPriority(t *testing.T, pane *Model) {
	t.Helper()
	press(t, pane, "x")
	// Keys rather than a click, so a broken click cannot break the setup:
	// an open issue's actions are close, comment, priority.
	if !strings.HasPrefix(pane.modal.rows[2].Text, "priority") {
		t.Fatalf("the third action is %q, want priority", pane.modal.rows[2].Text)
	}
	press(t, pane, "j")
	press(t, pane, "j")
	pressNamed(t, pane, tea.KeyEnter)
	if pane.modal == nil || pane.kind != modalPriority {
		t.Fatal("x then enter on priority opened no priority picker")
	}
}

// The clauses: a click on a picker row moves the highlight and writes
// nothing, a second click on that row writes nothing either, and `enter` still
// confirms what the click highlighted.
func TestAClickOnAPickerRowHighlightsAndNeverConfirms(t *testing.T) {
	fixture := newFixture(t, "one")
	fixture.issue("an issue", 2)
	pane := fixture.model(120, 30)
	openPriority(t, pane)

	seq, _ := pane.source.seq(t.Context())
	before := state(t, pane)
	clickOn(t, pane, "Priority")
	if after := state(t, pane); after != before {
		t.Fatalf("a click on the picker's title changed the pane:\n%s\nwant\n%s", after, before)
	}
	clickOn(t, pane, "P0")
	if pane.modal == nil || pane.modal.selected() != 0 {
		t.Fatalf("click on P0: modal %v, want it open on row 0", pane.modal)
	}
	clickOn(t, pane, "P0")
	if after, _ := pane.source.seq(t.Context()); after != seq || pane.modal == nil {
		t.Fatalf("two clicks on P0: seq %d → %d, modal open %v; want no write and the picker open", seq, after, pane.modal != nil)
	}
	if got := fixture.reread("one").Priority; got != 2 {
		t.Fatalf("two clicks on P0 wrote priority %d", got)
	}
	pressNamed(t, pane, tea.KeyEnter)
	if got := fixture.reread("one").Priority; got != 0 {
		t.Fatalf("enter after clicking P0 left priority %d, want 0", got)
	}
}

// The clause: the follow trail's depth line sits above the picker, so a
// picker opened under a trail maps a click one line further down.
func TestAClickOnAPickerUnderATrailCountsTheDepthLine(t *testing.T) {
	fixture := newFixture(t, "one", "two")
	fixture.issue("first", 2)
	fixture.issue("second", 2)
	fixture.dep("one", "two", model.DepRelated)
	pane := fixture.model(120, 30)
	if pane.cursor.id != "one" {
		press(t, pane, "j")
	}
	press(t, pane, "f")
	pressNamed(t, pane, tea.KeyEnter)
	if len(pane.stack) == 0 {
		t.Fatal("f then enter followed nothing")
	}
	openPriority(t, pane)
	clickOn(t, pane, "P4")
	if pane.modal.selected() != 4 {
		t.Fatalf("click on P4 under a trail highlighted row %d", pane.modal.selected())
	}
}

// The clauses: every click the ticket lists as ignored leaves the pane exactly
// as it was and writes nothing. The cursor is on the first row, and a click
// "on a row" is on the SECOND: so a guard that let the click through would
// move the cursor or an open picker's highlight off row 0, and one that let a
// blank-space click through would clamp onto the last row.
func TestIgnoredClicksChangeNothing(t *testing.T) {
	fixture := newFixture(t, "alpha", "bravo", "charlie")
	for _, title := range []string{"alpha", "bravo", "charlie"} {
		fixture.issue(title+" title", 2)
	}
	second := func(*Model) (int, int) { return 5, 2 }

	for _, testcase := range []struct {
		name  string
		setup func(*Model)
		cell  func(*Model) (int, int)
		btn   tea.MouseButton
	}{
		{"blank list space", nil, func(p *Model) (int, int) { return 5, p.geo().rows }, tea.MouseLeft},
		{"the pane separator", nil, func(p *Model) (int, int) { return p.geo().listWidth + 1, 2 }, tea.MouseLeft},
		{"the top border", nil, func(*Model) (int, int) { return 5, 0 }, tea.MouseLeft},
		{"the footer", nil, func(p *Model) (int, int) { return 2, p.height - 1 }, tea.MouseLeft},
		{"the status line", func(p *Model) { p.message = "error: something" }, func(p *Model) (int, int) { return 2, p.height - 2 }, tea.MouseLeft},
		{"the detail pane", nil, func(p *Model) (int, int) { return p.geo().listWidth + 5, 2 }, tea.MouseLeft},
		{"under the help", func(p *Model) { press(t, p, "?") }, second, tea.MouseLeft},
		{"while typing /", func(p *Model) { press(t, p, "/") }, second, tea.MouseLeft},
		{"in full-width mode", func(p *Model) { pressNamed(t, p, tea.KeyEnter) }, second, tea.MouseLeft},
		{"on a picker in full-width mode", func(p *Model) { pressNamed(t, p, tea.KeyEnter); press(t, p, "x") }, func(p *Model) (int, int) { return locate(t, p, "comment", 0) }, tea.MouseLeft},
		{"while the y/n line waits", func(p *Model) { p.ask = &question{prompt: "discard it? y/N", confirm: func() {}} }, second, tea.MouseLeft},
		{"the right button", nil, second, tea.MouseRight},
		{"the middle button", nil, second, tea.MouseMiddle},
		{"with the mouse off", func(p *Model) { press(t, p, "M"); press(t, p, "k") }, second, tea.MouseLeft},
		{"outside an open picker", func(p *Model) { press(t, p, "x") }, second, tea.MouseLeft},
	} {
		t.Run(testcase.name, func(t *testing.T) {
			pane := fixture.model(120, 30)
			if _, y := locate(t, pane, pane.rows[1].title, 0); y != 2 || pane.cursor.position != 0 {
				t.Fatalf("the second row is on line %d with the cursor on row %d, want line 2 and row 0", y, pane.cursor.position)
			}
			if testcase.setup != nil {
				testcase.setup(pane)
			}
			x, y := testcase.cell(pane)
			before := state(t, pane)
			clickButton(t, pane, x, y, testcase.btn)
			if after := state(t, pane); after != before {
				t.Fatalf("a click at %d,%d changed the pane:\n%s\nwant\n%s", x, y, after, before)
			}
		})
	}
}

// The clauses: a wheel notch over the list moves the cursor one row like `j`
// and `k`; over the detail pane, and anywhere in full-width mode, it scrolls
// one line like `J` and `K`; sideways notches change nothing.
func TestAWheelNotchIsOneKeyPress(t *testing.T) {
	fixture := newFixture(t, "long", "two", "three")
	fixture.issueWith("A long page", strings.Repeat("A line worth scrolling past.\n\n", 60), 1)
	fixture.issue("two title", 2)
	fixture.issue("three title", 2)

	pane := fixture.model(120, 30)
	x, y := locate(t, pane, "two title", 0)
	wheel(t, pane, x, y, tea.MouseWheelDown)
	if want := pane.rows[1].id; pane.cursor.id != want || pane.detailID != want {
		t.Fatalf("wheel down over the list: cursor %s, detail %s; want both on the second row, %s", pane.cursor.id, pane.detailID, want)
	}
	wheel(t, pane, x, y, tea.MouseWheelUp)
	if pane.cursor.id != "long" {
		t.Fatalf("wheel up over the list: cursor %s, want long", pane.cursor.id)
	}

	detailX := pane.geo().listWidth + 5
	wheel(t, pane, detailX, 3, tea.MouseWheelDown)
	wheel(t, pane, detailX, 3, tea.MouseWheelDown)
	if got := pane.detail.YOffset(); got != 2 || pane.cursor.id != "long" {
		t.Fatalf("two notches down over the detail pane: offset %d, cursor %s; want 2 and the cursor unmoved", got, pane.cursor.id)
	}
	wheel(t, pane, detailX, 3, tea.MouseWheelUp)
	if got := pane.detail.YOffset(); got != 1 {
		t.Fatalf("a notch up over the detail pane: offset %d, want 1", got)
	}

	for _, sideways := range []tea.MouseButton{tea.MouseWheelLeft, tea.MouseWheelRight} {
		before := state(t, pane)
		wheel(t, pane, x, y, sideways)
		wheel(t, pane, detailX, 3, sideways)
		if after := state(t, pane); after != before {
			t.Fatalf("a sideways notch changed the pane:\n%s\nwant\n%s", after, before)
		}
	}

	// enter reflows the page at the full width, which starts it at the top.
	pressNamed(t, pane, tea.KeyEnter)
	// Over the footer, because ANYWHERE in full-width mode scrolls.
	wheel(t, pane, 3, pane.height-1, tea.MouseWheelDown)
	if got := pane.detail.YOffset(); got != 1 || pane.cursor.id != "long" {
		t.Fatalf("a notch in full-width mode: offset %d, cursor %s; want 1 and the cursor unmoved", got, pane.cursor.id)
	}
}

// The clause: a notch over a column that is not focused focuses it first, as
// a click on it would, and then moves like `j` there.
func TestAWheelNotchOverAnotherColumnFocusesItFirst(t *testing.T) {
	pane := onBoard(t, boardFixture(t), 200, 40)
	x, y := locate(t, pane, "Blocked 2", 0)
	wheel(t, pane, x, y, tea.MouseWheelDown)
	if pane.focus != colBlocked || pane.cursor.id != "b1" {
		t.Fatalf("wheel down over Blocked: column %d, cursor %s; want Blocked on its second card, b1", pane.focus, pane.cursor.id)
	}
	closed, _ := locate(t, pane, "Closed 1", 0)
	before := state(t, pane)
	wheel(t, pane, closed, y, tea.MouseWheelRight)
	if after := state(t, pane); after != before {
		t.Fatalf("a sideways notch over Closed changed the pane:\n%s\nwant\n%s", after, before)
	}
	wheel(t, pane, x, y, tea.MouseWheelUp)
	if pane.focus != colBlocked || pane.cursor.id != "b2" {
		t.Fatalf("wheel up over the focused Blocked: column %d, cursor %s; want b2", pane.focus, pane.cursor.id)
	}
}

// The clauses: over an open picker a notch moves its highlight and writes
// nothing, and a notch outside it changes nothing.
func TestAWheelNotchOverAPickerMovesItsHighlight(t *testing.T) {
	fixture := newFixture(t, "one")
	fixture.issue("an issue", 2)
	pane := fixture.model(120, 30)
	openPriority(t, pane)
	seq, _ := pane.source.seq(t.Context())

	x, y := locate(t, pane, "P0", 0)
	wheel(t, pane, x, y, tea.MouseWheelDown)
	if pane.modal.selected() != 3 {
		t.Fatalf("a notch down over the picker on P2: row %d, want 3", pane.modal.selected())
	}
	before := state(t, pane)
	wheel(t, pane, 5, 3, tea.MouseWheelDown)
	if after := state(t, pane); after != before {
		t.Fatalf("a notch over the list behind the picker changed the pane:\n%s\nwant\n%s", after, before)
	}
	if after, _ := pane.source.seq(t.Context()); after != seq {
		t.Fatalf("wheeling the picker wrote: seq %d → %d", seq, after)
	}
}

// The clause: a card cut off at the bottom of a column can be clicked. The
// board only draws the cards that fit whole, so the one cut card there can be
// is the only card a column shorter than a card has room for: 6 lines is a
// 3-row body, a heading and two of a card's three lines.
func TestAClickOnACutCardSelectsIt(t *testing.T) {
	pane := onBoard(t, boardFixture(t), 200, 6)
	clickOn(t, pane, "b2 other card")
	if pane.focus != colBlocked || pane.cursor.id != "b2" {
		t.Fatalf("click on the cut b2 card: column %d, cursor %s; want Blocked on b2", pane.focus, pane.cursor.id)
	}
}

// The clause: the `?` keymap lists `M`.
func TestTheKeymapListsM(t *testing.T) {
	if !strings.Contains(helpText(), "  M                   mouse off") {
		t.Fatalf("the keymap does not list M:\n%s", helpText())
	}
}

// The clause: a picker scrolled to keep its highlight on screen maps a click
// to the row drawn there. 8 lines is a 5-row body against the priority
// picker's six lines, its title and five rows.
func TestAClickOnAScrolledPickerSelectsTheRowDrawnThere(t *testing.T) {
	fixture := newFixture(t, "one")
	fixture.issue("an issue", 2)
	pane := fixture.model(120, 8)
	openPriority(t, pane)
	press(t, pane, "G")
	press(t, pane, "k")
	clickOn(t, pane, "P4")
	if pane.modal.selected() != 4 {
		t.Fatalf("click on P4 in a scrolled picker highlighted row %d", pane.modal.selected())
	}
}
