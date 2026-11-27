package core_test

import (
	"errors"
	"testing"

	"github.com/tedkulp/drops/internal/core"
	"github.com/tedkulp/drops/internal/model"
)

// startable is a stepping-clock core holding one open Issue, so every write a
// test makes lands on a timestamp of its own and "set once" can be told apart
// from "set again".
func startable(t *testing.T) (*core.Core, model.ID) {
	t.Helper()
	rules := closedCore(t, "work")
	project, err := rules.CreateProject(t.Context(), "drops")
	if err != nil {
		t.Fatalf("create project: %v", err)
	}
	createIn(t, rules, project.Key, "work", 2)
	return rules, "work"
}

// The clause: starting an unclaimed Issue claims it for the author, in the
// same write that makes it in_progress, so starting and taking are one motion.
func TestStartIssueClaimsAnUnclaimedIssueForTheAuthor(t *testing.T) {
	rules, id := startable(t)
	before, err := rules.Issue(t.Context(), id)
	if err != nil {
		t.Fatalf("read: %v", err)
	}

	started, err := rules.StartIssue(t.Context(), id, "tester")
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	stored, err := rules.Issue(t.Context(), id)
	if err != nil {
		t.Fatalf("reread: %v", err)
	}
	if stored.Status != model.StatusInProgress {
		t.Fatalf("status = %s, want in_progress", stored.Status)
	}
	if stored.Assignee == nil || *stored.Assignee != "tester" {
		t.Fatalf("assignee = %v, want tester", stored.Assignee)
	}
	if stored.Revision.Generation != before.Revision.Generation+1 {
		t.Fatalf("generation %d -> %d, want one revision for status and claim together",
			before.Revision.Generation, stored.Revision.Generation)
	}
	if started.Revision != stored.Revision {
		t.Fatalf("returned revision %v, stored %v", started.Revision, stored.Revision)
	}
}

// The clause: someone else's claim is left alone, and holding it never makes
// the start refuse. The historical empty-string assignee counts as unclaimed.
func TestStartIssueLeavesAnExistingClaimAloneAndStillStarts(t *testing.T) {
	rules, id := startable(t)
	if _, err := rules.ClaimIssue(t.Context(), id, "owner"); err != nil {
		t.Fatalf("claim: %v", err)
	}

	if _, err := rules.StartIssue(t.Context(), id, "tester"); err != nil {
		t.Fatalf("start someone else's issue: %v", err)
	}
	stored, err := rules.Issue(t.Context(), id)
	if err != nil {
		t.Fatalf("reread: %v", err)
	}
	if stored.Status != model.StatusInProgress {
		t.Fatalf("status = %s, want in_progress", stored.Status)
	}
	if stored.Assignee == nil || *stored.Assignee != "owner" {
		t.Fatalf("assignee = %v, want the existing claim, owner", stored.Assignee)
	}
}

// The clause: the historical empty-string assignee is no claim at all, so
// starting such an Issue claims it for the author.
func TestStartIssueCountsAnEmptyAssigneeAsUnclaimed(t *testing.T) {
	rules := closedCore(t, "work")
	project, err := rules.CreateProject(t.Context(), "drops")
	if err != nil {
		t.Fatalf("create project: %v", err)
	}
	empty := ""
	if _, err := rules.CreateIssue(t.Context(), core.CreateIssue{
		Project: project.Key, Title: "work", Type: model.TypeTask, Priority: 2, Assignee: &empty,
	}); err != nil {
		t.Fatalf("create: %v", err)
	}

	started, err := rules.StartIssue(t.Context(), "work", "tester")
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	if started.Assignee == nil || *started.Assignee != "tester" {
		t.Fatalf("assignee = %v, want tester over the historical empty claim", started.Assignee)
	}
}

// The clause: an Issue already in progress and already claimed has nothing to
// change, so starting it writes no revision and leaves updated_at alone.
func TestStartIssueOnAnIssueAlreadyStartedAndClaimedWritesNothing(t *testing.T) {
	rules, id := startable(t)
	first, err := rules.StartIssue(t.Context(), id, "tester")
	if err != nil {
		t.Fatalf("first start: %v", err)
	}

	again, err := rules.StartIssue(t.Context(), id, "someone else")
	if err != nil {
		t.Fatalf("second start: %v", err)
	}
	stored, err := rules.Issue(t.Context(), id)
	if err != nil {
		t.Fatalf("reread: %v", err)
	}
	if stored.Revision != first.Revision || stored.UpdatedAt != first.UpdatedAt {
		t.Fatalf("revision %v at %v -> %v at %v, want no write", first.Revision, first.UpdatedAt,
			stored.Revision, stored.UpdatedAt)
	}
	if again.Revision != first.Revision {
		t.Fatalf("returned revision %v, want the unchanged %v", again.Revision, first.Revision)
	}
}

// The clause: started_at records the FIRST time the Issue entered In
// progress. Moving it back to open and starting it again keeps that moment.
func TestStartIssueSetsStartedAtOnlyTheFirstTime(t *testing.T) {
	rules, id := startable(t)
	first, err := rules.StartIssue(t.Context(), id, "tester")
	if err != nil {
		t.Fatalf("first start: %v", err)
	}
	if first.StartedAt == nil {
		t.Fatal("started_at unset after the first start")
	}
	if _, err := rules.SetIssueStatus(t.Context(), id, model.StatusOpen, ""); err != nil {
		t.Fatalf("back to open: %v", err)
	}
	again, err := rules.StartIssue(t.Context(), id, "tester")
	if err != nil {
		t.Fatalf("second start: %v", err)
	}
	if again.UpdatedAt == first.UpdatedAt {
		t.Fatal("the clock did not step, so this test cannot tell once from twice")
	}
	if again.StartedAt == nil {
		t.Fatal("started_at unset after the second start")
	}
	if *again.StartedAt != *first.StartedAt {
		t.Fatalf("started_at = %v, want the first start's %v", *again.StartedAt, *first.StartedAt)
	}
}

// The clause: core's refusal of a tombstoned Issue holds for this write too,
// and refusing writes nothing.
func TestStartIssueRefusesATombstonedIssue(t *testing.T) {
	rules, id := startable(t)
	if _, err := rules.SetIssueTombstone(t.Context(), id, model.Tombstoned); err != nil {
		t.Fatalf("tombstone: %v", err)
	}

	if _, err := rules.StartIssue(t.Context(), id, "tester"); !errors.Is(err, model.ErrConflict) {
		t.Fatalf("start a tombstoned issue: err = %v, want ErrConflict", err)
	}
	stored, err := rules.Issue(t.Context(), id)
	if err != nil {
		t.Fatalf("reread: %v", err)
	}
	if stored.Status != model.StatusOpen || stored.Assignee != nil {
		t.Fatalf("refused start still wrote: status %s, assignee %v", stored.Status, stored.Assignee)
	}
}

// Starting a closed Issue reopens it as in_progress, so the close metadata
// goes, exactly as SetIssueStatus(in_progress) clears it.
func TestStartIssueOnAClosedIssueClearsItsCloseMetadata(t *testing.T) {
	rules, id := startable(t)
	closeIssue(t, rules, id)

	started, err := rules.StartIssue(t.Context(), id, "tester")
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	if started.Status != model.StatusInProgress || started.ClosedAt != nil || started.CloseReason != nil {
		t.Fatalf("started = status %s, closed_at %v, reason %v; want in_progress with no close metadata",
			started.Status, started.ClosedAt, started.CloseReason)
	}
}

// An empty author would make the claim half of the write meaningless, so it
// is refused the way ClaimIssue refuses it.
func TestStartIssueRefusesAnEmptyAuthor(t *testing.T) {
	rules, id := startable(t)
	if _, err := rules.StartIssue(t.Context(), id, ""); !errors.Is(err, model.ErrInvalid) {
		t.Fatalf("err = %v, want ErrInvalid", err)
	}
}
