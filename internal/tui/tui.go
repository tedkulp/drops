package tui

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"charm.land/bubbles/v2/viewport"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/tedkulp/drops/internal/core"
	"github.com/tedkulp/drops/internal/model"
	"github.com/tedkulp/drops/internal/render"
)

// hscrollStep is how far one horizontal keypress moves the detail pane.
const hscrollStep = 8

// pollInterval is how often the pane asks the store whether it has moved.
//
// The number is not chosen on cost — the ask is one primary-key row, measured
// at 4.2µs, so a tick is 1/1300th of the refresh it might provoke. It is
// chosen on how long a reader should look at a stale pane without being told:
// two seconds is faster than you can switch windows, where five is long enough
// to start distrusting the marker and one triples the wakeups for a difference
// no reader can perceive (qy3de.14 §Q4).
const pollInterval = 2 * time.Second

// tickMsg is the poll firing. It carries nothing: what the tick reads it reads
// itself, on the Update goroutine, because it is 4.2µs and a tea.Cmd would put
// a store read on a second goroutine for no gain.
type tickMsg struct{}

// tick re-arms the poll. EVERY path that handles a tickMsg must return this or
// the poll stops permanently and silently — there is no second timer to notice
// that the first one died — which is why it is one function with one caller
// shape rather than a tea.Tick spelled out at each return.
func tick() tea.Cmd {
	return tea.Tick(pollInterval, func(time.Time) tea.Msg { return tickMsg{} })
}

// The pane's colours. Colour, --no-color and NO_COLOR are still fog on the map
// (qy3de.3 and qy3de.5 both left them open), so these are the prototype's
// legible defaults and not a decision: reverse video for the cursor row, one
// colour for the borders, one for the footer.
var (
	borderColor = lipgloss.Color("62")
	dimStyle    = lipgloss.NewStyle().Foreground(lipgloss.Color("240"))
	cursorStyle = lipgloss.NewStyle().Reverse(true)
	headStyle   = lipgloss.NewStyle().Bold(true)
)

// Model is the navigator: the row set and its cursor on the left, one issue in
// full on the right, and the disclosure line under both.
type Model struct {
	source *source
	ctx    context.Context

	// author is who a comment written from here is attributed to. Resolved
	// once at command construction and passed in, because cli imports tui
	// and tui cannot reach back for it. The write set that spends it is
	// qy3de.13; it is carried from here so the constructor does not change
	// shape when that lands.
	author string

	all  []row // the loaded set, in the CLI's order, never re-sorted
	rows []row // what the local narrowing leaves
	// closed is the board's Closed column as core ordered it, loaded
	// whatever `C` says, and cards is the narrowed board, one slice per
	// column. Both are kept current in either view, because `B` reads
	// nothing.
	closed []row
	cards  [columnCount][]row
	scope  scope
	filter string
	typing bool // the `/` prompt is open
	// readyOnly is g7b23's `r`: hide the rows with an open blocker, leaving
	// what you can actually pick up. It is not part of scope, and that is
	// the distinction worth keeping — scope is what the STORE is asked for,
	// and this is a predicate over rows already loaded, so it costs no read
	// and cannot drop a row the pane's own modes put on screen.
	readyOnly bool
	// cursor is ONE cursor for both views: its id is the issue under it,
	// and its position indexes the list's rows or the focused column's
	// cards, whichever is up. So `B` carries the issue across by
	// construction rather than by copying it.
	cursor cursor

	// board is `B`: the left pane is the board rather than the list. focus
	// is the column the cursor is in, and first the leftmost column on
	// screen when the width pages them.
	board bool
	focus column
	first int

	// listTop is the list's first row on screen, and cardTops each board
	// column's first card. They are HELD between frames rather than derived
	// from the cursor (#16), because a window worked out from the cursor
	// alone puts it on the bottom line whenever it is past one screenful —
	// invisible to a key step, but a click moves the cursor a screenful and
	// the row it hit would jump. scroll moves them by windowTop's rule; the
	// frame draws from them and the mouse's hit test reads them.
	listTop  int
	cardTops [columnCount]int

	// now is the clock a card's age is measured against, passed in rather
	// than read at the point of use.
	now func() time.Time

	detail     viewport.Model
	detailID   model.ID
	detailView core.IssueView
	// pageText and pageWidth are the page on screen and the width it was
	// rendered into. Together they are what "the same page" means: the text
	// says whether a redraw changed anything, and the width says whether the
	// reader's line number still points at the line they were reading.
	pageText  string
	pageWidth int

	// modal is the open picker: non-nil exactly while one is open, and while
	// it is open it captures every key. One slot holds all three of the
	// component's call sites — qy3de.6's relation picker under `f`, and
	// qy3de.7's Actions and Priority modals under `x` — because a modal
	// captures input, so exactly one can ever be open. kind says what
	// `enter` does with it.
	//
	// choices and verbs are aligned with their picker's rows by
	// construction, built in the same pass; target is the issue `x` was
	// pressed on, captured then rather than re-read at `enter`.
	modal   *picker
	kind    modalKind
	choices []followChoice
	verbs   []actionVerb
	target  model.ID
	// targets are the move picker's rows under `m`: the status each one
	// moves the card in target to.
	targets []model.Status

	// stack is the trail BEHIND the right pane — the ids you followed out
	// of, deepest last — so its length is the depth and its top is where
	// `backspace` goes. The right pane's current id is not on it.
	stack []model.ID

	// ask is qy3de.7 §7's y/n line: the ONE thing in the write set that
	// confirms, because `reopen` is the one write that destroys something.
	ask *question

	// message is qy3de.7 §10's line above the footer, shared by write
	// failures and by the credential warnings the alt screen would otherwise
	// swallow. It is cleared by the next keypress, and it costs a pane row
	// only while it says something, so qy3de.4's footer and qy3de.5's
	// right-hand indicator are undisturbed.
	message  string
	warnings <-chan core.Warning

	// editor is the argv `$EDITOR` resolved to, cli's discovery rather than
	// this package's: AGENTS.md's seam rule puts a fact about the
	// environment in a parameter, never at the point of use.
	editor []string

	// notice is one transient line for something the pane has to say that is
	// not an error and has nowhere else to go: `f` on an issue with no
	// relations. It lives until the next keypress.
	notice string

	// seq is the store's write sequence as of the last read of the ROW SET,
	// and observed is the one the poll last saw. The pane is stale exactly
	// when they differ, so the marker is DERIVED rather than a flag a write
	// could forget to clear (qy3de.14 §Q5).
	//
	// Both are read before the rows they describe, never after: a write
	// landing mid-refresh then leaves seq behind the rows, which shows a
	// stale marker for a change already on screen. The other order loses the
	// write entirely, and a spurious marker costs one keypress where a
	// missed one costs the whole point of the poll.
	seq      int64
	observed int64

	// mouseOff is `M` (#15): mouse reporting is ON unless the reader turned
	// it off for this session, so the zero value is the default and nothing
	// in New has to remember it. Off gives the terminal its own drag-to-select
	// back, which mouse reporting takes over.
	mouseOff bool

	width, height int
	zoomed        bool
	help          bool
	err           error
}

// New builds the navigator over one core and one already-resolved project.
//
// Every discovered fact is a parameter, per AGENTS.md's seam rule: the core,
// the project cli resolved, the comment author cli worked out, the argv cli
// resolved $VISUAL/$EDITOR/vi to, and the channel cli redirected core's
// warning sink onto. Terminal size is the one thing not passed, because
// bubbletea delivers it as a message.
//
// The warning channel is qy3de.7 §5's fix and it needs no core change: the
// sink is already a core.New parameter, so cli points it here and the pane
// drains it after every write. Under an alt screen the sink's default — a line
// on stderr — is invisible, which would silently discard a credential finding.
func New(issues *core.Core, project model.Project, author string, editor []string, warnings <-chan core.Warning, now func() time.Time) *Model {
	return &Model{
		source:   &source{core: issues, project: project},
		author:   author,
		editor:   editor,
		warnings: warnings,
		now:      now,
		detail:   viewport.New(),
		// A frame is composed before the first tea.WindowSizeMsg arrives;
		// these are the size it is composed at until one does.
		width:  render.DefaultWidth,
		height: 24,
	}
}

// Run reads the row set and runs the program to completion.
//
// The context is threaded to tea.WithContext, so a cancelled context stops the
// program rather than leaving a full-screen process behind, and it is the
// context every read this pane makes is issued under.
func (m *Model) Run(ctx context.Context) error {
	return m.run(ctx)
}

// run is Run with room for the program options a headless test needs.
func (m *Model) run(ctx context.Context, options ...tea.ProgramOption) error {
	m.ctx = ctx
	if err := m.reload(); err != nil {
		return err
	}
	options = append([]tea.ProgramOption{tea.WithContext(ctx)}, options...)
	_, err := tea.NewProgram(m, options...).Run()
	return err
}

// reload re-reads the row set for the current scope and re-points the cursor
// and the detail pane at whatever survived.
func (m *Model) reload() error {
	rows, closed, err := m.readRows()
	if err != nil {
		return err
	}
	m.all, m.closed = rows, closed
	return m.applyFilter()
}

// readRows takes the change token before reading the rows it describes, then
// marks the pane fresh only after that row read succeeds.
//
// The order means a write landing mid-read can leave seq behind what is on
// screen, never ahead of it. Delaying the state change until both reads succeed
// also means a failed refresh leaves the retained row set's marker untouched.
// See the seq field for why lagging is the safe direction.
//
// The board's closed read is part of every row-set read, in either view, so
// that `B` never has to read.
func (m *Model) readRows() ([]row, []row, error) {
	seq, err := m.source.seq(m.ctx)
	if err != nil {
		return nil, nil, err
	}
	labels, err := m.source.core.LiveLabels(m.ctx)
	if err != nil {
		return nil, nil, err
	}
	rows, err := m.source.rows(m.ctx, m.scope, labels)
	if err != nil {
		return nil, nil, err
	}
	closed, err := m.source.closed(m.ctx, m.scope, labels)
	if err != nil {
		return nil, nil, err
	}
	m.seq, m.observed = seq, seq
	return rows, closed, nil
}

// stale reports whether the store has moved since the row set was read. It is
// the whole marker: there is no flag, so nothing can leave one set.
func (m *Model) stale() bool { return m.observed != m.seq }

// poll is what a tickMsg does, and it deliberately does NOT refresh.
//
// The tick's job is NOTICING, not reloading (qy3de.14 §Q1): a surface that
// reorders itself under a reader is the thing this map exists to avoid, and
// this store's common writer is an agent, so "something changed" fires while
// you are mid-thought. So the expensive read stays user-initiated behind `r`
// and the tick buys only the one thing that was actually missing — knowing.
//
// A failed read is dropped rather than routed to m.err: the footer belongs to
// the row set, and a transient poll failure that blanked the disclosure line
// would be a worse outcome than a marker that arrives one tick late.
func (m *Model) poll() {
	if seq, err := m.source.seq(m.ctx); err == nil {
		m.observed = seq
	}
}

// visible is the loaded set narrowed by everything LOCAL to the pane: `r`'s
// unblocked predicate and `/`'s substring. Both preserve the store's order, so
// composing them cannot reorder anything, and neither reads the store — which
// is why `r` is a narrowing and not a scope change.
//
// One function rather than the expression written twice, because applyFilter
// and refresh both need it and they must never disagree about what is on
// screen.
func (m *Model) visible() []row { return m.narrow(m.all) }

// narrow is visible over any loaded rows, so the board's columns are cut by
// exactly the predicate and the substring the list is.
func (m *Model) narrow(rows []row) []row {
	if m.readyOnly {
		rows = ready(rows)
	}
	return matching(rows, m.filter)
}

// derive re-narrows both views from what is loaded and puts the cursor back
// on whichever is up.
func (m *Model) derive() {
	m.rows = m.visible()
	m.cards = m.boardCards()
	m.place()
}

// current is the rows the cursor moves over: the list, or the focused column.
func (m *Model) current() []row {
	if m.board {
		return m.cards[m.focus]
	}
	return m.rows
}

// place restores the cursor onto the view that is up. On the board the
// cursor's issue can be in any column, so the column holding it takes the
// focus first and the cursor rides its id there; the position is only the
// fallback, exactly as it is in the list.
//
// When the card has left the view (tombstoned elsewhere, filtered out, hidden
// by `r`) the cursor stays in its column and restore holds its position, which
// is the next card, or the previous one when it was the last. Only when that
// leaves the column empty does the focus go to the nearest column with a card,
// and only when a card left: a column the reader tabbed onto while it was
// already empty held no card, so nothing moved and the focus stays.
func (m *Model) place() {
	if m.board {
		found := false
		for index, cards := range m.cards {
			if m.cursor.id != "" && slices.ContainsFunc(cards, func(candidate row) bool { return candidate.id == m.cursor.id }) {
				m.focus = column(index)
				found = true
				break
			}
		}
		if !found && m.cursor.id != "" && len(m.cards[m.focus]) == 0 {
			m.focus = nearestColumn(m.cards, m.focus)
		}
		m.pageBoard()
	}
	m.cursor.restore(m.current())
}

// applyFilter narrows the loaded set and restores the cursor onto it.
func (m *Model) applyFilter() error {
	m.clearFollow()
	m.derive()
	return m.showDetail(m.cursor.id)
}

// refresh re-reads the row set after a WRITE, which is a different motion from
// reload: it keeps the follow stack and leaves the right pane on the page it
// was reading, at the line it was read to.
//
// The two consequences qy3de.7 §9 names both fall out of the cursor rule
// rather than being coded here. Closing the cursor's issue with `C` off drops
// its row, and restore holds the position index once the tracked id leaves, so
// the cursor lands on the next issue and close-close-close walks the list.
// Changing priority re-orders the set — `ORDER BY issues.priority` is the
// store's first key — and restore finds the tracked id wherever it moved, so
// the cursor rides the row rather than staying put and selecting someone else.
//
// The right pane follows the cursor only while the stack is EMPTY. Writing to
// a followed issue leaves the left pane alone, because following never moved
// the cursor; showTarget is what handles a followed target that the write
// itself made unreadable.
//
// "Where it is" is not unconditional, and tc2x5 is the case that says so: the
// same restore that walks the cursor onto the NEXT issue retargets the pane
// with it, and that page opens at the top like any other page the reader did
// not scroll. showDetail decides that on identity, so nothing here has to.
func (m *Model) refresh() error {
	rows, closed, err := m.readRows()
	if err != nil {
		return err
	}
	m.all, m.closed = rows, closed
	m.derive()
	if len(m.stack) == 0 {
		return m.showTarget(m.cursor.id)
	}
	return m.showTarget(m.detailID)
}

// showDetail renders one issue into the right pane. It does NOT move the left
// cursor, which is the whole navigational claim this map is built on.
//
// Whether the reader's scroll position survives is decided HERE, on what is
// already on screen, and not by the caller. It survives when this is the same
// issue rendered into the same width, and nothing else: a different issue is a
// page the reader never opened, and a different width has reflowed the page, so
// the line they were on is not the line their offset now names.
//
// Redrawing must not move, because the reader did not: a refresh that reset the
// offsets would throw a reader scrolled deep into a long page back to line 0
// every time an agent wrote anything — which, on this store, is the common case.
// That is qy3de.14 §Q2, whose decision states the rule as identity — "opening a
// different issue starts at the top; redrawing the same one holds".
//
// It was a `keep` flag saying which motion the caller MEANT, and tc2x5 is what
// that costs: refresh redrew with keep=true at whatever id the cursor restore
// landed on, and closing the cursor's own issue with `C` off makes that a
// different issue, so the pane opened a page the reader had never scrolled at
// the offset of the page they were reading. Intent is the caller's belief about
// what is on screen; what is on screen is right here to be read.
//
// Every caller that used to pass keep=false says one of the two facts instead:
// `j` and the `esc` that clears the follow stack change the id, `enter`-zoom and
// the `esc` out of it change the width. What is left over is the motions that
// change NEITHER — a `/` keystroke, `C`, `a`, the `esc` that clears the filter,
// a `k` at the top of the list, a height-only resize — and every one of them
// now holds the reader's place where the flag reset it. None of them puts a
// different page on screen, so that is this rule applying and not an exception
// to it.
//
// The width is a proxy for the line mapping, and a deliberate one. A page whose
// bytes happen to be identical at both widths starts at the top anyway, which
// costs that reader one scroll; measuring the mapping instead would cost a
// branch that nothing on this store could make fail.
//
// Unchanged is tested on the RENDERED TEXT, not on the issue's revision. A
// comment is its own record with its own revision, so `Issue.Revision` is
// unmoved by the one write most likely to change the page you are reading. The
// text is exact and costs nothing worth counting: the read and the render
// together are 104µs+20µs on a typical page and 278µs+286µs on the corpus's
// worst, against 5.24ms for the blocker map the same refresh already paid for.
// So this is a claim about the reading position and never about cost.
func (m *Model) showDetail(id model.ID) error {
	if id == "" {
		m.detailID, m.pageText, m.pageWidth = "", "", 0
		m.detail.SetContent("")
		return nil
	}
	issue, err := m.source.issue(m.ctx, id)
	if err != nil {
		return err
	}
	return m.display(id, issue)
}

// display is showDetail after the read: it renders an issue the pane already
// holds, which is what lets `B` redraw the right pane at its new width without
// asking the store for anything.
func (m *Model) display(id model.ID, issue core.IssueView) error {
	geo := m.geo()
	text, err := m.source.page(issue, geo.detailWidth)
	if err != nil {
		return err
	}
	// The view is taken even when the text is identical: `f` picks over the
	// full core graph, which is wider than the page, so a relation can be
	// added without changing a rendered byte.
	resume := id == m.detailID && geo.detailWidth == m.pageWidth
	same := resume && text == m.pageText
	m.detailID, m.detailView = id, issue
	if same {
		return nil
	}
	y, x := m.detail.YOffset(), m.detail.XOffset()
	m.pageText, m.pageWidth = text, geo.detailWidth
	m.detail.SetContent(text)
	if !resume {
		y, x = 0, 0
	}
	// Both clamp themselves against the content just set — measured, because
	// a hand-rolled clamp here would be a branch no test could ever make
	// fail, which is this repository's dominant defect wearing a costume.
	m.detail.SetYOffset(y)
	m.detail.SetXOffset(x)
	return nil
}

// selectRow moves the cursor and retargets the detail pane with it.
func (m *Model) selectRow(to int) error {
	m.clearFollow()
	m.cursor.move(m.current(), to)
	return m.showDetail(m.cursor.id)
}

// clearFollow drops the follow stack and any open picker.
//
// Moving the left cursor does this, and that is what let a key be REMOVED from
// the design rather than overloaded: euv2e.5 gave `esc` a fourth ordered
// meaning to clear the stack, and it saves nothing, because the right pane has
// already returned to the cursor's own issue by the time you could press it.
// `j` — a key you were about to press anyway — is the clear.
func (m *Model) clearFollow() {
	m.stack = nil
	m.closeModal()
}

// closeModal drops the open picker and everything built alongside it. The
// follow stack is deliberately NOT part of it: `esc` out of a picker leaves
// you exactly where you were reading.
func (m *Model) closeModal() {
	m.modal, m.choices, m.verbs, m.targets, m.target = nil, nil, nil, nil, ""
}

// escape is `esc`, the universal go-back key (m3z5y). It pops ONE layer per
// press, and it NEVER quits: overloading it to exit means a mistyped `/` drops
// you out of a full-screen program (settled in qy3de.4 and unchanged here).
//
// The whole of m3z5y is this ordering, so it is one ordered block rather than
// a condition spread over the layers it competes with. Most transient first:
//
//	a modal · the `/` prompt · the help · the follow stack · the filter · zoom
//
// The first two never reach here — a modal captures every key while it is open
// and the `/` prompt swallows them — which is what kept `esc` unambiguous
// before this and still does. What is left is the four below.
//
// One layer per press, not all of them, because a single mistyped `esc` that
// discarded the filter AND the trail AND the zoom is not a go-back key. The
// follow stack is the one layer popped WHOLE, and that is the reversal m3z5y
// records against qy3de.6 §7: that ticket dropped `esc clears the stack` on the
// argument that `j` already does it, and the hole is that `j` clears it by
// calling selectRow, which MOVES THE CURSOR. So there was no key that returned
// the right pane to the cursor's own issue without leaving it — against the
// founding claim of the whole navigator. `backspace` stays as the fine-grained
// motion, one level a press; `esc` is the coarse one.
//
// Zoom is last, and being last is what makes a sixth meaning safe to add: it
// can only fire on a press that had nothing else to pop.
func (m *Model) escape() {
	switch {
	case m.help:
		m.help = false
	case len(m.stack) > 0:
		// Not selectRow: the cursor does not move, so the pane is
		// retargeted at the id the cursor already holds.
		m.clearFollow()
		m.fail(m.showDetail(m.cursor.id))
	case m.filter != "":
		m.filter = ""
		m.fail(m.applyFilter())
	case m.zoomed:
		m.zoomed = false
		m.resize()
		m.fail(m.showDetail(m.detailID))
	}
}

// geo is the frame's arithmetic for the current mode. The message line's cost
// is taken off the height HERE, once, so every caller — the viewport's own
// resize, the picker's scroll window, ^d's half page — measures the same frame.
func (m *Model) geo() geometry {
	if m.board && !m.zoomed {
		return measureBoard(m.width, m.height-m.messageLines())
	}
	return measure(m.width, m.height-m.messageLines(), m.zoomed)
}

// openFollow is `f`: the relation picker over the FULL core graph, always.
//
// euv2e.5's one-relation shortcut is dropped (qy3de.6 §2). It fires on the
// commonest non-zero case — 44 of 174 issues across the corpus carry exactly
// one relation, against 33 with more — so dropping it is not marginal, and it
// costs one keystroke there. What it buys is one meaning for `f`: a
// conditional follow is a load-bearing branch keyed on state the reader cannot
// see without counting the pane's ref lines, and it skips the one moment that
// says WHICH KIND of relation is about to be taken. That matters most for
// `discovered-from`, whose targets are 100% closed.
func (m *Model) openFollow() {
	if m.detailID == "" {
		return
	}
	rows, choices := followRows(m.detailView)
	if len(choices) == 0 {
		m.notice = "nothing to follow"
		return
	}
	// The title stays empty: the group headers already say what the rows
	// are, and the box's border title is the frame's untruncated id, because
	// you are picking a relation OF that issue.
	opened := newPicker("", rows)
	m.modal, m.kind, m.choices = &opened, modalFollow, choices
	m.modal.scroll(m.detailRows(m.geo()))
}

// pick is `enter` inside whichever modal is open. The row is looked up by the
// index the picker returns, which is aligned with the choices or the verbs by
// construction rather than by a lookup that could drift.
// It returns a command because two of the six verbs behind `x` run $EDITOR,
// which is a tea.ExecProcess and therefore a Cmd rather than a store write
// made here and now.
func (m *Model) pick() tea.Cmd {
	index := m.modal.selected()
	switch m.kind {
	case modalFollow:
		chosen := m.choices[index]
		m.closeModal()
		m.fail(m.pushFollow(chosen.id))
	case modalActions:
		return m.runVerb(m.verbs[index], m.target)
	case modalPriority:
		target := m.target
		m.closeModal()
		m.setPriority(target, index)
	case modalMove:
		target, to := m.target, m.targets[index]
		m.closeModal()
		return m.moveCard(target, to)
	}
	return nil
}

// pushFollow retargets the right pane onto a relation, remembering where it
// came from. The left cursor does not move: that is the whole navigational
// claim this map is built on.
func (m *Model) pushFollow(id model.ID) error {
	m.stack = append(m.stack, m.detailID)
	return m.showTarget(id)
}

// popFollow is `backspace`. At depth 0 it is a NO-OP — there is nothing
// beneath, and popping an empty stack is the defect this shape produces.
func (m *Model) popFollow() error {
	if len(m.stack) == 0 {
		return nil
	}
	back := m.stack[len(m.stack)-1]
	m.stack = m.stack[:len(m.stack)-1]
	return m.showTarget(back)
}

// showTarget retargets the right pane, falling back DOWN the stack when the
// read fails (qy3de.6 §9). A refresh's redraw is the same walk and not a
// second one: a refresh can be the thing that discovers a followed target was
// tombstoned by another replica, and whether the reader's position survives is
// showDetail's question rather than this one's.
//
// Following leaves the row set on purpose: 52% of relation targets in the
// corpus are closed, and `C` governs the left pane only. So a target can be
// tombstoned by another replica between the read that listed it and the read
// that opens it. That is a normal outcome in a replicated store rather than a
// fault, so there is no error modal: pop one level and render what is beneath,
// down to the left cursor's own issue, which is always readable.
func (m *Model) showTarget(id model.ID) error {
	for {
		err := m.showDetail(id)
		if err == nil || len(m.stack) == 0 {
			return err
		}
		id = m.stack[len(m.stack)-1]
		m.stack = m.stack[:len(m.stack)-1]
	}
}

// detailRows is the right pane's BODY height: the pane's rows, less the depth
// line while the follow stack is non-empty. The box still holds geo.rows
// either way, so the frame stays square.
func (m *Model) detailRows(geo geometry) int {
	if len(m.stack) == 0 {
		return geo.rows
	}
	return max(geo.rows-1, 1)
}

// depthLine is qy3de.6 §8: `← <previous id> ·<depth>` at the top of the right
// pane, shown only while the stack is non-empty. Naming the origin says what
// `backspace` will do; the count says how many presses gets home.
//
// It is a body line and not the border title, which was the tempting home
// since it costs no row. The title has exactly ZERO headroom, measured: the
// box is 40 columns, the corners and their spaces take 6, and the corpus's
// longest open id is exactly the 34 that leaves. Any marker there truncates
// the id, destroying the guarantee the title exists for — which is the same
// guarantee qy3de.4 broke the never-truncate rule on the strength of.
func (m *Model) depthLine(width int) string {
	if len(m.stack) == 0 {
		return ""
	}
	previous := m.stack[len(m.stack)-1]
	return dimStyle.Render(render.Ellipsis(
		fmt.Sprintf("← %s ·%d", previous, len(m.stack)), width))
}

// Init satisfies tea.Model. Nothing is deferred to a command: the row set is
// already loaded by the time the program starts, so a failed read is an error
// from Run rather than a pane that renders an apology.
// The one thing it does defer is the poll's first tick, which cannot be armed
// anywhere else: a tea.Cmd is only run by a Program, so arming it in Run would
// drop it on the floor in every test that drives Update directly.
func (m *Model) Init() tea.Cmd { return tick() }

// Update handles the two messages this pane reads: the terminal's size, and a
// key.
func (m *Model) Update(message tea.Msg) (tea.Model, tea.Cmd) {
	switch message := message.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = message.Width, message.Height
		m.resize()
		// The page was rendered at the old pane width, so it is re-rendered
		// at the new one rather than clipped or stretched.
		m.fail(m.showDetail(m.detailID))
		return m, nil
	case tea.KeyPressMsg:
		return m, m.key(message)
	case tea.MouseClickMsg:
		m.click(tea.Mouse(message))
		return m, nil
	case tea.MouseWheelMsg:
		m.wheel(tea.Mouse(message))
		return m, nil
	case editorDoneMsg:
		m.finishEdit(message)
		return m, nil
	case tickMsg:
		m.poll()
		// Re-armed on the ONE path that handles a tick. Returning anything
		// else here — including nil on some branch added later — stops the
		// poll for the rest of the session with nothing to show for it.
		return m, tick()
	}
	return m, nil
}

// halfPage is how far ^d and ^u move the cursor: half the rows a pane shows.
// Both panes get the same row budget, so it is one number — in the list. On
// the board a card is several rows, so it is half the cards a column shows.
func (m *Model) halfPage() int {
	if m.board {
		return max(cardsFit(m.geo().rows)/2, 1)
	}
	return max(m.geo().rows/2, 1)
}

// scroll moves the window of whichever pane is up to keep the cursor on
// screen, by windowTop's rule, at the height the frame will draw it. A board
// column the cursor is not in only has its window clamped, so it keeps the
// scroll it was left with. Under `enter`-zoom no left pane is drawn, so
// nothing moves until it comes back.
//
// It runs as the frame is composed, so the window drawn — and so the one the
// mouse's hit test reads — always holds the cursor at the height it is drawn
// at, the message line's row included. It also runs after every key, so two
// keys with no frame between them scroll as they would with one; the rule
// leaves a window holding the cursor where it is, so running it twice moves
// nothing.
func (m *Model) scroll() {
	if m.zoomed {
		return
	}
	rows := max(m.geo().rows, 1)
	if !m.board {
		m.listTop = windowTop(m.listTop, m.cursor.position, rows, len(m.rows))
		return
	}
	fit := cardsFit(rows)
	for col := range m.cardTops {
		if column(col) == m.focus {
			m.cardTops[col] = windowTop(m.cardTops[col], m.cursor.position, fit, len(m.cards[col]))
			continue
		}
		m.cardTops[col] = clampTop(m.cardTops[col], fit, len(m.cards[col]))
	}
}

// resize hands the viewport the geometry the frame will use.
func (m *Model) resize() {
	geo := m.geo()
	m.detail.SetWidth(geo.detailWidth)
	m.detail.SetHeight(m.detailRows(geo))
	if m.board {
		m.pageBoard()
	}
}

// fail records what a read error does mid-session. There is nowhere to print
// under an alt screen — stderr is invisible there, which is the same reason
// `drops tui` refuses to start rather than exiting 0 with an advisory — so the
// error goes on the footer, which is the pane's disclosure line, and the pane
// keeps the rows it already had rather than blanking.
//
// It takes nil too, so the next read that succeeds clears the message.
func (m *Model) fail(err error) { m.err = err }

// copyID is `y`: put the RIGHT PANE'S id on the system clipboard.
//
// The pane's issue and not the cursor's row. The two are the same thing until
// you follow a relation, and under a trail the right pane is the issue you are
// actually reading — and it is the object `x` already names, so `y` and `x`
// act on one issue rather than two and the trail cannot silently change what a
// key means (bvjgn).
//
// The mechanism is OSC 52, through tea.SetClipboard, which is why there is no
// xclip or pbcopy here: this repository ships one static binary and the
// navigator starts no other process. The honest limit is that OSC 52 is not
// universally supported and the terminal never acknowledges it — it either
// takes the sequence or ignores it, and this program cannot tell which. So the
// notice reports what was SENT and not what was pasted.
//
// m.notice and not m.message. A message costs a pane row — messageLines feeds
// geo, which every caller measures from — so spending one here would relayout
// both panes for a keystroke that changed nothing about the store. This is an
// acknowledgement rather than a state, and dying on the next keypress is
// exactly its lifetime: qy3de.14 §Q5's argument for the stale marker run the
// other way, since the marker had to survive `j` and this must not.
func (m *Model) copyID() tea.Cmd {
	id := m.detailID
	// Nothing on the right is reachable on an empty row set, and it is the
	// same refusal `x` makes there. Without it the footer would report an
	// empty id as sent.
	if id == "" {
		return nil
	}
	m.notice = "sent " + string(id) + " to the clipboard"
	return tea.SetClipboard(string(id))
}

// key is the whole keymap.
func (m *Model) key(pressed tea.KeyPressMsg) tea.Cmd {
	// Every key leaves the windows current (see scroll).
	defer m.scroll()
	key := pressed.String()
	// A notice and a message both live until the next keypress, whatever
	// that key was. Cleared FIRST, so a handler below can set either and
	// have it survive the press that produced it.
	m.notice, m.message = "", ""

	// The y/n line is answered before anything else can be reached: it is up
	// because a write is waiting on it, and `reopen` destroying a close
	// reason behind an unrelated keypress is the whole thing it prevents.
	//
	// `y` alone is yes and EVERY other key is no. A prompt that only two keys
	// dismiss traps a reader who pressed it by accident inside a full-screen
	// program, and the safe answer is the common one.
	if m.ask != nil {
		asked := m.ask
		m.ask = nil
		if key == "y" {
			asked.confirm()
		}
		return nil
	}

	// The help screen replaces the WHOLE frame, so it captures every key.
	// Anything else would act invisibly behind it, and one of those actions
	// broke `esc` outright: `x` opened an Actions modal under the help, and
	// the modal — which captures input — then swallowed the `esc` meant to
	// close the help, so the key did nothing a reader could see and the next
	// `enter` ran a write off a screen that never showed the picker (m3z5y).
	//
	// Capturing here is also what makes the ordering below total: a modal
	// cannot be open under the help, because `?` cannot be pressed inside one.
	// `esc` still goes through escape(), so the ordering has ONE home.
	if m.help {
		switch key {
		case "q", "ctrl+c":
			return tea.Quit
		case "?":
			m.help = false
		case "esc":
			m.escape()
		}
		return nil
	}

	// A modal captures input while it is open, which is what keeps `esc`
	// unambiguous: cancelling the picker is not a fourth meaning in qy3de.4's
	// ordering, because nothing else can be reached from here.
	if m.modal != nil {
		return m.modalKey(key)
	}

	// The `/` prompt swallows every printable key, so a filter may contain
	// `q`, `a` and `C` without quitting or changing scope.
	if m.typing {
		switch key {
		case "ctrl+c":
			return tea.Quit
		case "enter":
			m.typing = false
		case "esc":
			m.typing, m.filter = false, ""
			m.fail(m.applyFilter())
		case "backspace":
			if runes := []rune(m.filter); len(runes) > 0 {
				m.filter = string(runes[:len(runes)-1])
				m.fail(m.applyFilter())
			}
		default:
			// Text is non-empty exactly for a printable keypress, which is
			// how a space reaches the filter: its String() is "space".
			if pressed.Text != "" {
				m.filter += pressed.Text
				m.fail(m.applyFilter())
			}
		}
		return nil
	}

	switch key {
	case "q", "ctrl+c":
		// A full-screen program that swallows ctrl+c is worse than one
		// that does not (qy3de.4).
		return tea.Quit
	case "?":
		m.help = !m.help

	// --- the row set (qy3de.4) ---
	case "/":
		m.typing = true
	case "esc":
		m.escape()
	case "C":
		// Closed is always on the board, so `C` there changes nothing — the
		// list's own setting included, for when `B` goes back — and says so
		// on the footer until the next key, like `y`.
		if m.board {
			m.notice = "closed always shown on the board"
			break
		}
		m.scope.includeClosed = !m.scope.includeClosed
		m.fail(m.reload())
	case "a":
		m.scope.allProjects = !m.scope.allProjects
		m.fail(m.reload())
	case "r":
		// A NARROWING, beside `/`, and not a scope change: it reads nothing,
		// so it goes through applyFilter rather than reload. The follow stack
		// falls with it for the same reason `/` drops it — the row set under
		// it changed.
		m.readyOnly = !m.readyOnly
		m.fail(m.applyFilter())
	case "B":
		// The board is the left pane's other view. It never leaves on
		// `Esc`: escape() has no layer for it, so a stray press backing
		// out of a picker cannot drop you into the list.
		m.fail(m.toggleBoard())
	case "tab", "shift+tab":
		// Columns are the board's; in the list there is nothing to cycle.
		if m.board {
			step := 1
			if key == "shift+tab" {
				step = -1
			}
			m.fail(m.switchColumn(step))
		}
	case "R":
		// UNCONDITIONAL, stale or not (qy3de.14 §Q6). An override that
		// silently declines is the thing you press twice, and making it
		// conditional puts a branch on state the reader cannot see — the
		// argument qy3de.6 already used to drop the one-relation shortcut.
		// It is refresh and not reload: the follow stack survives, because
		// re-reading the store is not a navigation.
		m.fail(m.refresh())

	// --- writing (qy3de.7) ---
	case "x":
		m.openActions()
	case "m":
		// Moving a card is the board's; the list has no cards.
		m.openMove()

	// --- the mouse (#15) ---
	case "M":
		m.mouseOff = !m.mouseOff
		m.notice = "mouse on"
		if m.mouseOff {
			m.notice = "mouse off: drag selects text, M turns it back on"
		}

	// --- getting an id out (bvjgn) ---
	case "y":
		// Beside `x` because it names the same issue, but NOT part of the
		// write set: it touches no store. No guard against the y/n prompt
		// is needed and none is wanted — that branch answers and returns
		// above, so a `y` pressed with a write waiting on an answer never
		// reaches here, and a guard would be a branch whose control could
		// never go red.
		return m.copyID()

	// --- following (qy3de.6) ---
	case "f":
		m.openFollow()
	case "backspace":
		m.fail(m.popFollow())

	// --- the cursor ---
	case "j", "down":
		m.fail(m.selectRow(m.cursor.position + 1))
	case "k", "up":
		m.fail(m.selectRow(m.cursor.position - 1))
	case "g":
		m.fail(m.selectRow(0))
	case "G":
		m.fail(m.selectRow(len(m.current()) - 1))
	case "ctrl+d":
		m.fail(m.selectRow(m.cursor.position + m.halfPage()))
	case "ctrl+u":
		m.fail(m.selectRow(m.cursor.position - m.halfPage()))

	// --- the detail pane ---
	case "J":
		m.scrollDetail(1)
	case "K":
		m.scrollDetail(-1)
	case "space":
		m.detail.PageDown()
	case "b":
		m.detail.PageUp()
	case "h", "left":
		m.detail.ScrollLeft(hscrollStep)
	case "l", "right":
		m.detail.ScrollRight(hscrollStep)
	case "0":
		m.detail.SetXOffset(0)
	case "$":
		m.detail.SetXOffset(m.widest())
	case "w":
		// Soft-wrap on demand. qy3de.3 rejected it as the DEFAULT — a
		// 130-column table row wrapped into four ragged lines at 37 columns
		// is the destruction WrapText refuses to perform — and qy3de.5
		// measured why it earns a key anyway: scrolled to the same row's
		// offset 48, 19 of 21 pane lines are blank and the table's header
		// has gone; wrapped, 3 are blank and every byte reads.
		m.detail.SoftWrap = !m.detail.SoftWrap
		m.detail.SetXOffset(0)
	case "enter":
		// enter drops the two columns for the issue text alone, and brings
		// them back. It is not the wide-line fix — 4.2% of lines still
		// overflow at 78 columns — which is why `w` exists as well.
		m.zoomed = !m.zoomed
		m.resize()
		m.fail(m.showDetail(m.detailID))
	}
	return nil
}

// modalKey is the whole keymap while a modal is open, whichever one it is.
//
// No accelerators and no `/`: the median relation count is 1 and 60 of the
// corpus's 77 non-empty pickers hold three rows or fewer, and `/` one pane
// over already means something entirely different. `g` and `G` are `move` with
// a delta longer than the list, so the 16- and 23-row cases are one press.
//
// ctrl+c still quits, for the same reason it does everywhere else: a
// full-screen program that swallows it is worse than one that does not.
func (m *Model) modalKey(key string) tea.Cmd {
	rows := m.detailRows(m.geo())
	span := len(m.modal.rows)
	switch key {
	case "ctrl+c":
		return tea.Quit
	case "esc":
		m.closeModal()
	case "enter":
		return m.pick()
	case "j", "down":
		m.moveModal(1, rows)
	case "k", "up":
		m.moveModal(-1, rows)
	case "g":
		m.moveModal(-span, rows)
	case "G":
		m.moveModal(span, rows)
	}
	return nil
}

// moveModal walks the picker's cursor and re-windows it. move deliberately
// does not know the geometry, so the scroll is a second call rather than a
// height parameter threaded through the shared component.
func (m *Model) moveModal(delta, rows int) {
	m.modal.move(delta)
	m.modal.scroll(rows)
}

// View composes the frame. Alt screen, window title and content all ride on
// the returned value in bubbletea v2 — there is no tea.WithAltScreen — so they
// are part of the render and visible to a test that never runs a program.
func (m *Model) View() tea.View {
	var view tea.View
	view.SetContent(m.frame())
	view.AltScreen = true
	view.WindowTitle = "drops"
	// Requested per frame, which is how bubbletea v2 turns reporting on and
	// off: there is no program option to hold, so `M` is one field read here.
	// Cell motion reports clicks and the wheel; motion without a button is
	// never asked for, because nothing here reacts to hover.
	if !m.mouseOff {
		view.MouseMode = tea.MouseModeCellMotion
	}
	return view
}

// frame is the whole screen as one string: exactly m.width columns and
// m.height lines, whatever the mode.
//
// The pad here is a guard for a terminal too small to compose a frame in at
// all — under four lines, where the panes cannot fit their own borders. It is
// a no-op at every size above that, which is not an assumption: compose is
// asserted square on its own, so a pane that goes ragged shows up there rather
// than being quietly squared off here.
func (m *Model) frame() string { return pad(m.compose(), m.width, m.height) }

// messageLines is what qy3de.7 §10's line costs the panes: one row while
// there is something to say, none otherwise.
//
// It comes out of the PANES rather than out of the footer, which is the whole
// point of it being a separate line: qy3de.4's disclosure line already carries
// scope, count and every active mode, and qy3de.5's scroll indicator sits on
// the same row. A write failure or a credential finding overwriting either
// would trade one disclosure for another.
func (m *Model) messageLines() int {
	if m.statusLine() == "" {
		return 0
	}
	// Dropped rather than composed on a terminal with no room for it: below
	// five lines the panes are already at minBodyHeight, so taking a row from
	// them would push the frame past its own height and leave the guard in
	// frame to square it off — which is the one thing that guard must never
	// be doing.
	if m.height-footerHeight-1 < minBodyHeight {
		return 0
	}
	return 1
}

// statusLine is the one slot §7's y/n prompt and §10's messages share.
//
// The prompt wins where both could be there, and cannot in practice: it is up
// only while a write is waiting on an answer, so nothing has been written yet
// for a failure or a warning to report on.
func (m *Model) statusLine() string {
	if m.ask != nil {
		return m.ask.prompt
	}
	return m.message
}

// compose builds the frame: the panes, the message line if there is one, then
// the footer.
func (m *Model) compose() string {
	geo := m.geo()
	rows := m.detailRows(geo)
	m.detail.SetWidth(geo.detailWidth)
	m.detail.SetHeight(rows)

	if m.help {
		return pad(helpText(), m.width, m.height)
	}
	m.scroll()

	// The picker takes the detail pane's BODY, keeping qy3de.5's box and its
	// border title. A centred overlay needs lipgloss layer compositing that
	// nothing here has built or measured; replacing the body reuses pad/box
	// geometry already proved off-width-zero. Under `enter`-zoom the body is
	// the full width and the picker follows it there.
	inner := pad(m.detail.View(), geo.detailWidth, rows)
	if m.modal != nil {
		inner = m.modal.view(geo.detailWidth, rows)
	}
	if line := m.depthLine(geo.detailWidth); line != "" {
		inner = line + "\n" + inner
	}
	detail := box(pad(inner, geo.detailWidth, geo.rows), geo.detailWidth, m.detailTitle())
	body := detail
	switch {
	case m.zoomed:
	case m.board:
		body = lipgloss.JoinHorizontal(lipgloss.Top,
			box(m.boardBody(geo.listWidth, geo.rows), geo.listWidth, m.boardTitle(geo.listWidth)), detail)
	default:
		list := listBody(m.rows, m.cursor.position, m.listTop, geo.listWidth, geo.rows,
			m.scope.allProjects, m.emptyState())
		body = lipgloss.JoinHorizontal(lipgloss.Top,
			box(list, geo.listWidth, m.listTitle()), detail)
	}
	if m.messageLines() > 0 {
		body += "\n" + pad(headStyle.Render(render.Ellipsis(m.statusLine(), m.width)), m.width, 1)
	}
	return body + "\n" + m.footer(geo)
}

// listTitle names the scope the left pane is showing.
func (m *Model) listTitle() string {
	if m.scope.allProjects {
		return "all projects"
	}
	return m.source.project.Slug
}

// detailTitle is the FULL untruncated id. It is the whole justification for
// the left pane's 12-column id cap: the row truncates what identifies, and
// this is where it is recovered.
func (m *Model) detailTitle() string { return string(m.detailID) }

// emptyState names the narrowing that emptied the pane. Collapsing the cases
// makes an empty project look like a bad filter or a fully blocked project.
func (m *Model) emptyState() string {
	if m.filter != "" {
		return "No rows match " + m.filter
	}
	if m.readyOnly {
		return "No ready issues · r to show blocked"
	}
	if m.scope.allProjects {
		return "No open issues"
	}
	return "No open issues in " + m.source.project.Slug
}

// widest is the widest line of the rendered page, in columns.
func (m *Model) widest() int {
	widest := 0
	for _, line := range strings.Split(m.pageText, "\n") {
		widest = max(widest, lipgloss.Width(line))
	}
	return widest
}

// footer is qy3de.4's disclosure line on the left and qy3de.5's scroll
// indicator on the right.
//
// Modes read as WORDS because the footer is disclosure: `C` means nothing to
// someone who did not press it. The count is `M of N` while something is
// narrowing and a bare count otherwise, which is one slot that makes both
// `C`'s 6.3x row jump and `/`'s narrowing legible.
func (m *Model) footer(geo geometry) string {
	scope := m.listTitle()
	shown, loaded := len(m.rows), len(m.all)
	if m.board {
		shown, loaded = m.boardCount(), m.boardLoaded()
	}
	count := fmt.Sprintf("%d issues", loaded)
	if shown != loaded {
		count = fmt.Sprintf("%d of %d", shown, loaded)
	}
	parts := []string{scope, count}
	if m.board {
		parts = append(parts, "board")
	}
	if m.filter != "" || m.typing {
		parts = append(parts, "/"+m.filter)
	}
	if m.readyOnly {
		parts = append(parts, "ready")
	}
	if m.scope.includeClosed {
		parts = append(parts, "closed")
	}
	if m.zoomed {
		parts = append(parts, "zoom detail")
	}
	if m.detail.SoftWrap {
		parts = append(parts, "wrap")
	}
	// A FOOTER PART, beside the other persistent mode words, and deliberately
	// neither of the two transient slots (qy3de.14 §Q5). m.message costs a
	// pane row — messageLines feeds geo, which every caller measures from —
	// so a marker there would shrink both panes by a row while a picker was
	// open and re-scroll it under the cursor. m.notice REPLACES this whole
	// left side, which would hide qy3de.4's disclosure line. And both die on
	// the next keypress, where this must survive `j`: it is a state of the
	// store, cleared only by the refresh that reads past it.
	if m.stale() {
		parts = append(parts, "stale · R")
	}
	left := strings.Join(parts, " · ")
	if m.notice != "" {
		left = m.notice
	}
	if m.err != nil {
		left = "error: " + m.err.Error()
	}

	right := m.rightSlot(geo)

	gap := m.width - lipgloss.Width(left) - lipgloss.Width(right)
	if gap < 1 {
		return pad(dimStyle.Render(cut(left, m.width)), m.width, 1)
	}
	return dimStyle.Render(left) + strings.Repeat(" ", gap) + dimStyle.Render(right)
}

// rightSlot is the footer's right-hand indicator: where you are in whatever
// the right pane is showing, and only while something is off-screen.
//
// A picker's overflow shows HERE rather than inside the picker (qy3de.6 §6):
// the worst case is 23 rows under 4 headers, 27 rendered lines against a
// 21-row body, and a 22nd row inside the box would cost the row it is
// reporting on. It counts LINES, not rows, because headers take room too.
func (m *Model) rightSlot(geo geometry) string {
	if m.modal != nil {
		rows := m.detailRows(geo)
		if total := m.modal.lineCount(); total > rows {
			return fmt.Sprintf("↕ %d of %d", m.modal.lineOf(m.modal.selected())+1, total)
		}
		return ""
	}

	// The rest is load-bearing rather than decorative: without it a clipped
	// 130-column table row looks like the whole row.
	right := ""
	if widest := m.widest(); widest > geo.detailWidth && !m.detail.SoftWrap {
		right = fmt.Sprintf("↔ %d–%d of %d",
			m.detail.XOffset()+1, m.detail.XOffset()+geo.detailWidth, widest)
	}
	if m.detail.TotalLineCount() > m.detail.VisibleLineCount() {
		if right != "" {
			right += " · "
		}
		right += fmt.Sprintf("%3.0f%%", m.detail.ScrollPercent()*100)
	}
	return right
}

// helpText is `?`. It is the keymap, grouped by what each group acts on.
func helpText() string {
	return strings.Join([]string{
		headStyle.Render("drops tui"),
		"",
		"  j k ↓ ↑ g G ^d ^u   move the list cursor (retargets the detail pane)",
		"  /                   filter on id and title",
		"  Esc                 go back one layer — this help, the whole relation",
		"                      trail, the filter, the zoom — and never quit",
		"  B                   the board: Ready · Blocked · In progress · Closed",
		"  tab shift+tab       next · previous board column",
		"  m                   move the board's card: open · in progress · closed",
		"  C a                 include closed · span every project",
		"  r                   ready only: hide the rows with an open blocker",
		"  R                   re-read the store (the footer says `stale · R`",
		"                      when someone else has written since you last did)",
		"",
		"  f                   follow a relation: pick one, Enter takes it",
		"  Backspace           back one relation (Esc drops the whole trail)",
		"",
		"  x                   write to the issue on the right: close, reopen,",
		"                      comment, priority, claim, release",
		"  y                   copy the right pane's id to the clipboard",
		"  M                   mouse off, so a drag selects text · and back on",
		"                      (a click selects, the wheel is j k or J K)",
		"",
		"  J K space b         scroll the detail pane vertically",
		"  h l ← → 0 $         scroll the detail pane horizontally",
		"  w                   soft-wrap the detail pane instead of clipping",
		"  enter               the issue text alone, and back",
		"",
		"  ? Esc q             close this help · quit",
	}, "\n")
}
