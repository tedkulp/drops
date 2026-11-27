package core

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/tedkulp/drops/internal/model"
)

// BlockedIssue pairs one candidate with its still-open blockers.
type BlockedIssue struct {
	Issue     model.Issue `json:"issue"`
	BlockedBy []model.ID  `json:"blocked_by"`
}

// Ready returns the live, non-deferred Issues with no open blocks edge, over
// the candidate set filter names. An unset filter.Statuses means the actionable
// statuses, open and in_progress, so a caller that does not ask about status
// gets everything it could pick up rather than only what nobody has started.
func (core *Core) Ready(ctx context.Context, filter IssueFilter) ([]model.Issue, error) {
	limit := filter.Limit
	candidates, err := core.candidates(ctx, filter)
	if err != nil {
		return nil, err
	}
	blockers, err := core.OpenBlockers(ctx)
	if err != nil {
		return nil, err
	}
	now := core.currentTime()
	ready := make([]model.Issue, 0, len(candidates))
	for _, issue := range candidates {
		if deferred(issue, now) || len(blockers[issue.ID]) != 0 {
			continue
		}
		ready = append(ready, issue)
		if limit > 0 && len(ready) == limit {
			break
		}
	}
	return ready, nil
}

// Blocked returns the exact complement of Ready over the same live,
// non-deferred candidates, and reads filter.Statuses the same way. So the two
// partition one set between them: every actionable Issue is in exactly one.
func (core *Core) Blocked(ctx context.Context, filter IssueFilter) ([]BlockedIssue, error) {
	limit := filter.Limit
	candidates, err := core.candidates(ctx, filter)
	if err != nil {
		return nil, err
	}
	blockers, err := core.OpenBlockers(ctx)
	if err != nil {
		return nil, err
	}
	now := core.currentTime()
	blocked := make([]BlockedIssue, 0)
	for _, issue := range candidates {
		if deferred(issue, now) || len(blockers[issue.ID]) == 0 {
			continue
		}
		blocked = append(blocked, BlockedIssue{Issue: issue, BlockedBy: append([]model.ID(nil), blockers[issue.ID]...)})
		if limit > 0 && len(blocked) == limit {
			break
		}
	}
	return blocked, nil
}

// candidates is the row set Ready and Blocked partition: the Issues the filter
// names, unlimited so the limit applies to the answer rather than to the pool.
// The default lives here, once, so the two verbs cannot disagree about what an
// unstated status means.
//
// That default is `list`'s: open AND in_progress. Open alone left the Issue you
// had started in neither answer — `ready` could not offer you the work you were
// already doing, and `blocked` could not tell you what it was waiting on — so
// the two verbs summed to less than the live set they claim to partition
// (8bbam). Closed stays out: a finished Issue is neither actionable nor stuck.
func (core *Core) candidates(ctx context.Context, filter IssueFilter) ([]model.Issue, error) {
	if len(filter.Statuses) == 0 {
		filter.Statuses = []model.Status{model.StatusOpen, model.StatusInProgress}
	}
	filter.Limit = 0
	return core.store.Issues(ctx, filter)
}

// OpenBlockers maps each live, non-terminal Issue that still has an unfinished
// blocker to that Issue's open blocker ids, ascending. An Issue with no open
// blocker is absent rather than present and empty, so len(map[id]) is the
// blocked-by count for any id at all.
//
// It spans the whole store in one pair of reads and takes no filter, which is
// deliberate on both counts. A pane annotating a row set needs one call per
// refresh, never one per row; and a blocker outside the caller's scope still
// blocks, so a scoped map would under-report. The cost is therefore the whole
// store's, not the scope's: two reads and 4.9ms, best of 20, over the
// 1025-issue corpus, which keys 13 Issues (measured for qy3de.8).
func (core *Core) OpenBlockers(ctx context.Context) (map[model.ID][]model.ID, error) {
	issues, err := core.store.Issues(ctx, IssueFilter{IncludeTombstoned: true})
	if err != nil {
		return nil, err
	}
	terminal := make(map[model.ID]bool, len(issues))
	for _, issue := range issues {
		terminal[issue.ID] = issue.Tombstone == model.Tombstoned || issue.Status == model.StatusClosed
	}
	dependencies, err := core.store.Dependencies(ctx)
	if err != nil {
		return nil, err
	}
	blockers := make(map[model.ID][]model.ID)
	for _, dependency := range dependencies {
		if dependency.Tombstone == model.Tombstoned || dependency.Type != model.DepBlocks {
			continue
		}
		if terminal[dependency.FromID] {
			continue
		}
		isTerminal, known := terminal[dependency.ToID]
		if !known || !isTerminal {
			blockers[dependency.FromID] = append(blockers[dependency.FromID], dependency.ToID)
		}
	}
	return blockers, nil
}

func deferred(issue model.Issue, now time.Time) bool {
	if issue.DeferredUntil == nil {
		return false
	}
	until, err := issue.DeferredUntil.Time()
	return err == nil && until.After(now)
}

// BlockerGraph is the open blocker graph as one read of it sees it, asked from
// both ends: how many unfinished blockers an Issue waits on, and how many
// Issues it alone holds back. A caller that needs both — a board card says
// `blocked by N` and `unblocks N` — pays for OpenBlockers once rather than
// once per question.
//
// The zero value is an empty graph: every count is zero.
type BlockerGraph struct {
	blockers map[model.ID][]model.ID
	sole     map[model.ID]int
}

// BlockerGraph reads the open blocker graph once, store-wide, exactly as
// OpenBlockers does and at the same cost.
func (core *Core) BlockerGraph(ctx context.Context) (BlockerGraph, error) {
	blockers, err := core.OpenBlockers(ctx)
	if err != nil {
		return BlockerGraph{}, err
	}
	return newBlockerGraph(blockers), nil
}

// newBlockerGraph is where the "only this blocker" rule lives, once, for every
// caller: an Issue with a second open blocker would not become ready if one of
// them finished, so it is nobody's unblock.
func newBlockerGraph(blockers map[model.ID][]model.ID) BlockerGraph {
	sole := make(map[model.ID]int)
	for _, open := range blockers {
		if len(open) != 1 {
			continue
		}
		sole[open[0]]++
	}
	return BlockerGraph{blockers: blockers, sole: sole}
}

// BlockedBy is how many unfinished blockers id still waits on; zero for an
// Issue the graph does not key, finished or unknown.
func (graph BlockerGraph) BlockedBy(id model.ID) int { return len(graph.blockers[id]) }

// Unblocks is how many open Issues id alone prevents from becoming ready.
func (graph BlockerGraph) Unblocks(id model.ID) int { return graph.sole[id] }

// UnblockImpacts reports how many open candidates each named blocker alone
// prevents from becoming ready. Every named id is keyed, at zero if it frees
// nothing.
func (core *Core) UnblockImpacts(ctx context.Context, ids []model.ID) (map[model.ID]int, error) {
	graph, err := core.BlockerGraph(ctx)
	if err != nil {
		return nil, err
	}
	impact := make(map[model.ID]int, len(ids))
	for _, id := range ids {
		impact[id] = graph.Unblocks(id)
	}
	return impact, nil
}

// LongestBlockerChain returns the deepest simple path of open blockers, with id
// first. Cycles terminate at the first repeated node.
func (core *Core) LongestBlockerChain(ctx context.Context, id model.ID) ([]model.ID, error) {
	if _, err := core.store.Issue(ctx, id); err != nil {
		return nil, err
	}
	graph, err := core.OpenBlockers(ctx)
	if err != nil {
		return nil, err
	}
	onPath := map[model.ID]bool{}
	var walk func(model.ID) []model.ID
	walk = func(node model.ID) []model.ID {
		if onPath[node] {
			return nil
		}
		onPath[node] = true
		defer func() { onPath[node] = false }()
		best := []model.ID{}
		for _, blocker := range graph[node] {
			if candidate := walk(blocker); len(candidate) > len(best) {
				best = candidate
			}
		}
		return append([]model.ID{node}, best...)
	}
	return walk(id), nil
}

// DependencyCycles returns canonical cycles of live blocks edges.
func (core *Core) DependencyCycles(ctx context.Context) ([][]model.ID, error) {
	dependencies, err := core.store.Dependencies(ctx)
	if err != nil {
		return nil, err
	}
	graph := map[model.ID][]model.ID{}
	for _, dependency := range dependencies {
		if dependency.Type == model.DepBlocks && dependency.Tombstone == model.Live {
			graph[dependency.FromID] = append(graph[dependency.FromID], dependency.ToID)
		}
	}
	for node := range graph {
		slices.Sort(graph[node])
	}
	cycles := [][]model.ID{}
	state := map[model.ID]uint8{}
	stack := []model.ID{}
	position := map[model.ID]int{}
	var visit func(model.ID)
	visit = func(node model.ID) {
		state[node], position[node] = 1, len(stack)
		stack = append(stack, node)
		for _, next := range graph[node] {
			if state[next] == 0 {
				visit(next)
			} else if state[next] == 1 {
				// One cycle per back edge, and no two back edges can yield
				// the same one: distinct back edges end at distinct stack
				// positions, and the (from_id, to_id, dep_type) primary key
				// forbids a repeated edge. So no de-duplication is needed
				// here, and a guard for it would be a branch no input reaches.
				cycles = append(cycles, canonicalCycle(append([]model.ID(nil), stack[position[next]:]...)))
			}
		}
		stack = stack[:len(stack)-1]
		delete(position, node)
		state[node] = 2
	}
	nodes := make([]model.ID, 0, len(graph))
	for node := range graph {
		nodes = append(nodes, node)
	}
	slices.Sort(nodes)
	for _, node := range nodes {
		if state[node] == 0 {
			visit(node)
		}
	}
	slices.SortFunc(cycles, func(left, right []model.ID) int {
		return strings.Compare(fmt.Sprint(left), fmt.Sprint(right))
	})
	return cycles, nil
}

func canonicalCycle(cycle []model.ID) []model.ID {
	if len(cycle) == 0 {
		return cycle
	}
	min := 0
	for i := 1; i < len(cycle); i++ {
		if cycle[i] < cycle[min] {
			min = i
		}
	}
	return append(append([]model.ID(nil), cycle[min:]...), cycle[:min]...)
}
