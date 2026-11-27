package tui

import (
	"context"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/tedkulp/drops/internal/core"
	"github.com/tedkulp/drops/internal/model"
	"github.com/tedkulp/drops/internal/store"
)

// BenchmarkBoardRefresh checks a COST rather than a behaviour, which is why it
// is a benchmark and not a catalogued control (#9): a board refresh reads the
// blocker graph once, not once for `blocked by N` and again for `unblocks N`.
//
// The `graph-reads` metric is a refresh's reads, less the four that are not
// the graph (the write_seq token, the live-labels read, the open and
// in-progress listing, and the closed read), in units of one
// core.BlockerGraph read: about 1 as built, about 2 with a second
// OpenBlockers read put back into source.rows.
//
//	DROPS_DB=/dev/null/x go test ./internal/tui -run '^$' -bench BoardRefresh
func BenchmarkBoardRefresh(b *testing.B) {
	ctx := context.Background()
	opened, err := store.Open(ctx, filepath.Join(b.TempDir(), "drops.db"))
	if err != nil {
		b.Fatalf("open store: %v", err)
	}
	b.Cleanup(func() { _ = opened.Close() })
	replica, err := model.ParseReplicaKey("aaaaaaaaaaaaaaaaaaaaaaaaae")
	if err != nil {
		b.Fatalf("parse replica: %v", err)
	}
	clock := fixedClock{now: time.Date(2026, 9, 4, 12, 0, 0, 0, time.UTC)}
	rules := core.New(opened, replica, clock, &namedIDs{}, func(core.Warning) {})
	project, err := rules.CreateProject(ctx, "drops")
	if err != nil {
		b.Fatalf("create project: %v", err)
	}

	const issues = 500
	ids := make([]model.ID, 0, issues)
	for n := range issues {
		created, err := rules.CreateIssue(ctx, core.CreateIssue{
			Project: project.Key, Title: fmt.Sprintf("issue %d", n), Type: model.TypeTask, Priority: n % 5,
		})
		if err != nil {
			b.Fatalf("create issue: %v", err)
		}
		ids = append(ids, created.ID)
	}
	for n := 1; n < issues; n += 7 {
		if _, err := rules.SetDependency(ctx, ids[n], ids[n-1], model.DepBlocks, true); err != nil {
			b.Fatalf("block: %v", err)
		}
	}

	pane := New(rules, project, "tester", nil, nil, clock.Now)
	pane.ctx = ctx
	pane.width, pane.height = 200, 50
	pane.resize()
	if err := pane.reload(); err != nil {
		b.Fatalf("reload: %v", err)
	}
	pane.board = true

	// Each of the refresh's reads on its own, best of a few runs, so the
	// metric below can subtract the ones that are not the graph.
	best := func(read func() error) time.Duration {
		fastest := time.Duration(1<<63 - 1)
		for range 20 {
			start := time.Now()
			if err := read(); err != nil {
				b.Fatalf("read: %v", err)
			}
			fastest = min(fastest, time.Since(start))
		}
		return fastest
	}
	graph := best(func() error { _, err := rules.BlockerGraph(ctx); return err })
	others := best(func() error {
		if _, err := pane.source.seq(ctx); err != nil {
			return err
		}
		if _, err := rules.LiveLabels(ctx); err != nil {
			return err
		}
		filter := core.IssueFilter{Statuses: pane.scope.statuses(), Project: pane.source.scoped(pane.scope)}
		if _, err := rules.Issues(ctx, filter); err != nil {
			return err
		}
		_, err := rules.ClosedIssues(ctx, pane.source.scoped(pane.scope))
		return err
	})
	whole := best(func() error { _, _, err := pane.readRows(); return err })

	b.ResetTimer()
	for b.Loop() {
		if _, _, err := pane.readRows(); err != nil {
			b.Fatalf("read rows: %v", err)
		}
	}
	// What a refresh's reads cost beyond the four that are not the graph,
	// in units of one graph read: about 1, or about 2 if it read twice.
	b.ReportMetric(float64(whole-others)/float64(graph), "graph-reads")
}
