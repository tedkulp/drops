package core_test

import (
	"slices"
	"testing"

	"github.com/tedkulp/drops/internal/core"
	"github.com/tedkulp/drops/internal/model"
)

func setLabel(t *testing.T, rules *core.Core, id model.ID, name string, present bool) {
	t.Helper()
	if _, err := rules.SetLabel(t.Context(), id, name, present); err != nil {
		t.Fatalf("set label %q on %s to %v: %v", name, id, present, err)
	}
}

// The clause: a removed label is a tombstoned membership, and the live-labels
// read leaves it out. The issue whose only label was removed is left out of
// the map entirely, so the board draws no `#` for it.
func TestLiveLabelsLeaveOutATombstonedMembership(t *testing.T) {
	rules, _ := openCoreWithIDs(t, "kept", "bare")
	project, err := rules.CreateProject(t.Context(), "drops")
	if err != nil {
		t.Fatalf("create project: %v", err)
	}
	kept := createIn(t, rules, project.Key, "kept", 1)
	bare := createIn(t, rules, project.Key, "bare", 1)
	setLabel(t, rules, kept.ID, "board", true)
	setLabel(t, rules, kept.ID, "gone", true)
	setLabel(t, rules, kept.ID, "gone", false)
	setLabel(t, rules, bare.ID, "dropped", true)
	setLabel(t, rules, bare.ID, "dropped", false)

	labels, err := rules.LiveLabels(t.Context())
	if err != nil {
		t.Fatalf("live labels: %v", err)
	}
	if got, want := labels[kept.ID], []string{"board"}; !slices.Equal(got, want) {
		t.Fatalf("labels[%s] = %q, want %q", kept.ID, got, want)
	}
	if got, ok := labels[bare.ID]; ok {
		t.Fatalf("labels[%s] = %q, want no entry: its one label was removed", bare.ID, got)
	}
}

// The clause: each issue's names come back sorted. They are added out of
// order, so a read that returned insertion or reverse order disagrees.
func TestLiveLabelsComeBackSortedByName(t *testing.T) {
	rules, _ := openCoreWithIDs(t, "one", "two")
	project, err := rules.CreateProject(t.Context(), "drops")
	if err != nil {
		t.Fatalf("create project: %v", err)
	}
	one := createIn(t, rules, project.Key, "one", 1)
	two := createIn(t, rules, project.Key, "two", 1)
	for _, name := range []string{"tui", "board", "perf"} {
		setLabel(t, rules, one.ID, name, true)
	}
	setLabel(t, rules, two.ID, "zeta", true)
	setLabel(t, rules, two.ID, "alpha", true)

	labels, err := rules.LiveLabels(t.Context())
	if err != nil {
		t.Fatalf("live labels: %v", err)
	}
	if got, want := labels[one.ID], []string{"board", "perf", "tui"}; !slices.Equal(got, want) {
		t.Fatalf("labels[%s] = %q, want %q", one.ID, got, want)
	}
	if got, want := labels[two.ID], []string{"alpha", "zeta"}; !slices.Equal(got, want) {
		t.Fatalf("labels[%s] = %q, want %q", two.ID, got, want)
	}
	if len(labels) != 2 {
		t.Fatalf("labels = %v, want two issues", labels)
	}
}
