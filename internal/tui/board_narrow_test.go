package tui

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/tedkulp/drops/internal/model"
)

// filterBy types a `/` filter and accepts it, as a reader would.
func filterBy(t *testing.T, pane *Model, text string) {
	t.Helper()
	press(t, pane, "/")
	for _, key := range text {
		press(t, pane, string(key))
	}
	pressNamed(t, pane, tea.KeyEnter)
}

// `/` cuts every column, not just the focused one: one card in each column
// matches and one does not.
func TestSlashFiltersTheCardsInEveryColumn(t *testing.T) {
	fixture := newFixture(t, "ra", "rb", "ba", "bb", "pa", "pb", "ca", "cb", "wall")
	fixture.issue("keep ready", 1)
	fixture.issue("drop ready", 1)
	fixture.issue("keep waiting", 1)
	fixture.issue("drop waiting", 1)
	fixture.issue("keep doing", 1)
	fixture.issue("drop doing", 1)
	fixture.issue("keep done", 1)
	fixture.issue("drop done", 1)
	fixture.issue("drop wall", 1)
	fixture.blocks("ba", "wall")
	fixture.blocks("bb", "wall")
	fixture.setStatus("pa", model.StatusInProgress)
	fixture.setStatus("pb", model.StatusInProgress)
	fixture.close("ca", "finished")
	fixture.close("cb", "finished")

	pane := onBoard(t, fixture, 200, 50)
	filterBy(t, pane, "keep")

	want := [columnCount][]model.ID{
		colReady:      {"ra"},
		colBlocked:    {"ba"},
		colInProgress: {"pa"},
		colClosed:     {"ca"},
	}
	if got := columnIDs(pane); !equalColumns(got, want) {
		t.Fatalf("columns = %v, want %v: `/` cuts every column", got, want)
	}
}

// `r` on the board is the list's own predicate: Blocked empties and says how
// to get it back, and a blocked In progress card goes too, while an unblocked
// one and Closed stay. Pressing it again brings them back.
func TestROnTheBoardHidesBlockedAndBlockedInProgressCards(t *testing.T) {
	fixture := newFixture(t, "ready", "waiting", "stuck", "doing", "done", "wall")
	fixture.issue("ready", 2)
	fixture.issue("waiting", 2)
	fixture.issue("stuck", 2)
	fixture.issue("doing", 2)
	fixture.issue("done", 2)
	fixture.issue("wall", 1)
	fixture.blocks("waiting", "wall")
	fixture.blocks("stuck", "wall")
	fixture.setStatus("stuck", model.StatusInProgress)
	fixture.setStatus("doing", model.StatusInProgress)
	fixture.close("done", "finished")

	pane := onBoard(t, fixture, 200, 50)
	all := columnIDs(pane)

	press(t, pane, "r")
	want := [columnCount][]model.ID{
		colReady:      {"wall", "ready"},
		colBlocked:    nil,
		colInProgress: {"doing"},
		colClosed:     {"done"},
	}
	if got := columnIDs(pane); !equalColumns(got, want) {
		t.Fatalf("under r: columns = %v, want %v", got, want)
	}
	if frame := plain(pane.frame()); !strings.Contains(frame, "r to show blocked") {
		t.Fatalf("under r, Blocked does not say how to get it back:\n%s", frame)
	}

	press(t, pane, "r")
	if got := columnIDs(pane); !equalColumns(got, all) {
		t.Fatalf("r again: columns = %v, want %v back", got, all)
	}
}

// The clause: `r to show blocked` is said only under `r` and only in Blocked.
// Every other empty column keeps its own hint under `r`, and an empty Blocked
// without `r` says `none`.
func TestRToShowBlockedOnlyUnderRAndOnlyInBlocked(t *testing.T) {
	now := time.Date(2026, 9, 4, 12, 0, 0, 0, time.UTC)
	for _, testcase := range []struct {
		col       column
		readyOnly bool
		hint      string
	}{
		{colBlocked, true, "r to show blocked"},
		{colBlocked, false, "none"},
		{colReady, true, "none"},
		{colInProgress, true, "none"},
		{colClosed, true, "nothing closed"},
	} {
		lines := strings.Split(columnBody(testcase.col, nil, -1, 0, 28, 8, now, testcase.readyOnly), "\n")
		want := fmt.Sprintf("%-28s", testcase.hint)
		if got := plain(lines[1]); got != want {
			t.Fatalf("%s, r %v: hint = %q, want %q", columnNames[testcase.col], testcase.readyOnly, got, want)
		}
	}
}

// The clauses: `C` on the board changes nothing and says so on the footer
// until the next key, and the list's own `C` is left as it was, in either
// state, for when `B` goes back.
func TestCOnTheBoardSaysClosedIsAlwaysShownAndLeavesTheListsCAlone(t *testing.T) {
	for _, listClosed := range []bool{false, true} {
		t.Run(fmt.Sprintf("list C %v", listClosed), func(t *testing.T) {
			fixture := newFixture(t, "open", "other", "done")
			fixture.issue("open", 1)
			fixture.issue("other", 2)
			fixture.issue("done", 3)
			fixture.close("done", "finished")

			pane := fixture.model(200, 50)
			if listClosed {
				press(t, pane, "C")
			}
			press(t, pane, "B")
			before := columnIDs(pane)

			press(t, pane, "C")
			if footer := pane.footer(pane.geo()); !strings.Contains(footer, "closed always shown on the board") {
				t.Fatalf("footer = %q, want the notice", footer)
			}
			if pane.scope.includeClosed != listClosed {
				t.Fatalf("C on the board set the list's C to %v, want it left %v", pane.scope.includeClosed, listClosed)
			}
			if got := columnIDs(pane); !equalColumns(got, before) {
				t.Fatalf("columns = %v after C, want %v unchanged", got, before)
			}

			press(t, pane, "j")
			if footer := pane.footer(pane.geo()); strings.Contains(footer, "closed always shown") {
				t.Fatalf("footer = %q, want the notice gone after the next key", footer)
			}

			press(t, pane, "B")
			if got := hasID(pane.rows, "done"); got != listClosed {
				t.Fatalf("back in the list: closed row shown = %v, want %v as the list left it", got, listClosed)
			}
		})
	}
}

// longPage is a description long enough that the detail pane scrolls, so a
// page opened at line 0 can be told from one carried down.
var longPage = strings.Repeat("A line of the body that is worth scrolling past.\n\n", 60)

// The clauses: when the cursor's card leaves the view, it goes to the next
// card in the same column, else the previous card, and the detail pane opens
// that issue at line 0.
func TestWhenTheCursorsCardLeavesItGoesToTheNextCardElseThePrevious(t *testing.T) {
	for _, testcase := range []struct {
		name         string
		start, leave model.ID
		land         model.ID
	}{
		{"the next card", "bravo", "bravo", "charlie"},
		{"else the previous card", "delta", "delta", "charlie"},
	} {
		t.Run(testcase.name, func(t *testing.T) {
			fixture := newFixture(t, "alpha", "bravo", "charlie", "delta")
			for priority, title := range []string{"alpha", "bravo", "charlie", "delta"} {
				fixture.issueWith(title, longPage, priority)
			}
			pane := onBoard(t, fixture, 200, 50)
			for range len(pane.cards[colReady]) {
				if pane.cursor.id == testcase.start {
					break
				}
				press(t, pane, "j")
			}
			if pane.cursor.id != testcase.start {
				t.Fatalf("cursor = %s, the fixture could not reach %s", pane.cursor.id, testcase.start)
			}
			scrollDetail(t, pane)

			fixture.tombstone(testcase.leave)
			press(t, pane, "R")

			if pane.focus != colReady || pane.cursor.id != testcase.land || pane.detailID != testcase.land {
				t.Fatalf("focus %d, cursor %s, detail %s: want Ready, %s, %s",
					pane.focus, pane.cursor.id, pane.detailID, testcase.land, testcase.land)
			}
			if got := pane.detail.YOffset(); got != 0 {
				t.Fatalf("y offset = %d on the issue landed on, want 0", got)
			}
		})
	}
}

// The clause: when the cursor's card leaves and its column is left empty, the
// cursor goes to the nearest column with a card in it. Next to Blocked, Ready
// is empty and In progress is not, so the nearest is to the right; from In
// progress, with Closed empty, it is to the left.
func TestWhenTheCursorsColumnEmptiesItGoesToTheNearestNonEmptyColumn(t *testing.T) {
	t.Run("hidden by r", func(t *testing.T) {
		fixture := newFixture(t, "waiting", "doing", "done", "wall")
		fixture.issue("waiting", 1)
		fixture.issueWith("doing", longPage, 2)
		fixture.issue("done", 3)
		fixture.issue("wall", 3)
		fixture.blocks("waiting", "wall")
		fixture.setStatus("wall", model.StatusInProgress)
		fixture.setStatus("doing", model.StatusInProgress)
		fixture.close("done", "finished")

		pane := onBoard(t, fixture, 200, 50)
		if pane.focus != colBlocked || pane.cursor.id != "waiting" {
			t.Fatalf("focus %d, cursor %s: the fixture is not on waiting in Blocked", pane.focus, pane.cursor.id)
		}
		if len(pane.cards[colReady]) != 0 {
			t.Fatalf("Ready = %v, want it empty so the nearest column is not a tie", ids(pane.cards[colReady]))
		}

		press(t, pane, "r")
		if pane.focus != colInProgress || pane.cursor.id != "doing" || pane.detailID != "doing" {
			t.Fatalf("focus %d, cursor %s, detail %s: want In progress, doing, doing",
				pane.focus, pane.cursor.id, pane.detailID)
		}
	})

	t.Run("tombstoned elsewhere", func(t *testing.T) {
		fixture := newFixture(t, "ready", "doing")
		fixture.issue("ready", 1)
		fixture.issue("doing", 2)
		fixture.setStatus("doing", model.StatusInProgress)

		pane := onBoard(t, fixture, 200, 50)
		press(t, pane, "tab")
		press(t, pane, "tab")
		if pane.focus != colInProgress || pane.cursor.id != "doing" {
			t.Fatalf("focus %d, cursor %s: the fixture is not on doing", pane.focus, pane.cursor.id)
		}

		fixture.tombstone("doing")
		press(t, pane, "R")
		if pane.focus != colReady || pane.cursor.id != "ready" || pane.detailID != "ready" {
			t.Fatalf("focus %d, cursor %s, detail %s: want Ready, ready, ready",
				pane.focus, pane.cursor.id, pane.detailID)
		}
	})

	// Ready and In progress are both one column from Blocked and both hold a
	// card, so the tie goes right, the next column before the previous one.
	t.Run("right before left at the same distance", func(t *testing.T) {
		fixture := newFixture(t, "waiting", "doing", "wall")
		fixture.issue("waiting", 1)
		fixture.issue("doing", 2)
		fixture.issue("wall", 3)
		fixture.blocks("waiting", "wall")
		fixture.setStatus("doing", model.StatusInProgress)

		pane := onBoard(t, fixture, 200, 50)
		if pane.focus != colBlocked || pane.cursor.id != "waiting" {
			t.Fatalf("focus %d, cursor %s: the fixture is not on waiting in Blocked", pane.focus, pane.cursor.id)
		}
		if len(pane.cards[colReady]) == 0 || len(pane.cards[colInProgress]) == 0 {
			t.Fatalf("columns = %v, want Ready and In progress both holding a card", columnIDs(pane))
		}

		fixture.tombstone("waiting")
		press(t, pane, "R")
		if pane.focus != colInProgress || pane.cursor.id != "doing" {
			t.Fatalf("focus %d, cursor %s: want In progress, doing — right wins a tie",
				pane.focus, pane.cursor.id)
		}
	})

	// A column the reader tabbed onto while it was already empty held no
	// card, so nothing left it, and a refresh leaves the focus where it is.
	t.Run("an empty column the reader chose stays", func(t *testing.T) {
		fixture := newFixture(t, "ready")
		fixture.issue("ready", 1)

		pane := onBoard(t, fixture, 200, 50)
		press(t, pane, "tab")
		press(t, pane, "R")
		if pane.focus != colBlocked {
			t.Fatalf("focus %d after R, want Blocked kept", pane.focus)
		}
	})
}

// The poll and the stale marker work on the board as in the list, and `R`
// refreshes the board: another writer's issue arrives as a card.
func TestTheStaleMarkerAppearsOnTheBoardAndRRefreshesIt(t *testing.T) {
	fixture := newFixture(t, "mine", "theirs")
	fixture.issue("mine", 1)
	pane := onBoard(t, fixture, 200, 50)

	fixture.issue("theirs", 2)
	tickPane(t, pane)
	if footer := pane.footer(pane.geo()); !strings.Contains(footer, "stale · R") {
		t.Fatalf("footer = %q, want the stale marker on the board", footer)
	}
	if slices.Contains(ids(pane.cards[colReady]), "theirs") {
		t.Fatal("the tick put the new card on the board; it must only notice")
	}

	press(t, pane, "R")
	if !pane.board {
		t.Fatal("R left the board")
	}
	if got := ids(pane.cards[colReady]); !slices.Equal(got, []model.ID{"mine", "theirs"}) {
		t.Fatalf("Ready = %v after R, want [mine theirs]", got)
	}
	if footer := pane.footer(pane.geo()); strings.Contains(footer, "stale") {
		t.Fatalf("footer = %q after R, want the marker cleared", footer)
	}
}
