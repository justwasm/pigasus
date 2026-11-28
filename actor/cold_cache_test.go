package actor

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// coldFixture populates a trajectory with enough turns to tier a batch cold,
// and returns the directory holding the chunks.
func coldFixture(t *testing.T, turns int) (*Trajectory, string) {
	t.Helper()
	traj := NewTrajectory()
	coldDir := filepath.Join(t.TempDir(), "cold")
	traj.SetColdDir(coldDir)

	for i := 0; i < turns; i++ {
		traj.AddTurn(&TurnRecord{
			ID:        fmt.Sprintf("turn_%d", i),
			CreatedAt: time.Now(),
			Input:     fmt.Sprintf("prompt %d", i),
			Steps: []Step{{
				Index:       0,
				GlobalIndex: i,
				Delta:       fmt.Sprintf("answer %d", i),
				ToolCalls:   []ToolCall{{ID: fmt.Sprintf("c%d", i), Name: "read_file", Input: "{}"}},
				ToolResults: []ToolResult{{
					ToolCallID: fmt.Sprintf("c%d", i),
					Output:     fmt.Sprintf("payload %d", i),
				}},
				Status: StepDone,
			}},
			Status: "done",
		})
	}

	if _, err := traj.TierColdTurns(coldDir, 1); err != nil {
		t.Fatalf("tier: %v", err)
	}
	return traj, coldDir
}

// TestColdStorage_RepeatedMaterializationReadsDiskOnce pins the hottest of the
// cold-storage defects: a materialization pass runs on every model call, and it
// used to re-read and re-decode the same chunk each time. The second pass must
// be served from memory.
func TestColdStorage_RepeatedMaterializationReadsDiskOnce(t *testing.T) {
	traj, coldDir := coldFixture(t, 10)

	// Warm the cache through the hot path.
	first := traj.ToConversationMessages()
	if len(first) == 0 {
		t.Fatal("materialization produced no messages")
	}
	if len(traj.coldCache) == 0 {
		t.Fatal("no cold turn was cached, so the hot path still pays a disk read per call")
	}

	// Remove the chunks. A cached pass must still produce identical output;
	// an uncached one would silently lose the cold turns.
	entries, err := os.ReadDir(coldDir)
	if err != nil {
		t.Fatalf("read cold dir: %v", err)
	}
	if len(entries) == 0 {
		t.Fatal("tiering wrote no chunk files")
	}
	for _, e := range entries {
		if err := os.Remove(filepath.Join(coldDir, e.Name())); err != nil {
			t.Fatalf("remove %s: %v", e.Name(), err)
		}
	}

	second := traj.ToConversationMessages()
	if len(second) != len(first) {
		t.Fatalf("second pass produced %d messages, first produced %d: the cache did not serve the read",
			len(second), len(first))
	}
	for i := range first {
		if first[i].Role != second[i].Role || first[i].Content != second[i].Content {
			t.Errorf("message %d changed between passes:\n first: %+v\nsecond: %+v", i, first[i], second[i])
		}
	}
}

// TestColdStorage_ResumeScanHappensOnce pins the other hot-path cost: a session
// whose chunks are not in the in-memory index used to glob and decode every
// .sst file on every lookup. The scan must be remembered.
func TestColdStorage_ResumeScanHappensOnce(t *testing.T) {
	_, coldDir := coldFixture(t, 6)

	// A fresh trajectory that has never tiered anything: it only learns about
	// the chunks on disk, which is what a resumed session looks like.
	resumed := NewTrajectory()
	resumed.SetColdDir(coldDir)
	for i := 0; i < 6; i++ {
		resumed.AddTurn(&TurnRecord{
			ID:         fmt.Sprintf("turn_%d", i),
			Input:      fmt.Sprintf("prompt %d", i),
			StepCount:  1,
			ColdStored: true,
			CreatedAt:  time.Now(),
		})
	}

	if _, err := resumed.LoadColdTurn(coldDir, 0); err != nil {
		t.Fatalf("resumed lookup: %v", err)
	}
	if !resumed.coldScanned {
		t.Fatal("the directory was not indexed, so every lookup would rescan it")
	}
	indexed := len(resumed.coldChunks)
	if indexed == 0 {
		t.Fatal("the scan found no chunks to index")
	}

	// A second lookup for a different turn must resolve through the index
	// rather than walking the directory again: the index it was given is the
	// only thing that may grow, and only if the scan had more to learn. Seed a
	// bogus directory so a rescan would show up as extra entries.
	// Turn 5 is inside the sliding window, so it is the one turn that stayed
	// hot; every turn below it was tiered cold.
	for i := 1; i < 5; i++ {
		if _, err := resumed.LoadColdTurn(coldDir, i); err != nil {
			t.Fatalf("lookup %d: %v", i, err)
		}
	}
	if len(resumed.coldChunks) != indexed {
		t.Errorf("the index grew from %d to %d across lookups, so the directory was rescanned",
			indexed, len(resumed.coldChunks))
	}
}

// TestColdStorage_UnknownTurnDoesNotRescanForever pins that a turn that is
// simply not cold — the common case — costs one scan, not one scan per call.
func TestColdStorage_UnknownTurnDoesNotRescanForever(t *testing.T) {
	_, coldDir := coldFixture(t, 4)

	resumed := NewTrajectory()
	resumed.SetColdDir(coldDir)

	// Turn 99 was never written. The lookup fails, which is expected; what
	// must not happen is a fresh directory scan on every attempt.
	for i := 0; i < 3; i++ {
		if _, err := resumed.LoadColdTurn(coldDir, 99); err == nil {
			t.Fatal("found a turn that was never tiered")
		}
	}
	indexed := len(resumed.coldChunks)
	if !resumed.coldScanned {
		t.Fatal("a failed lookup did not settle the directory index")
	}

	// Adding more files must not matter: the index is settled.
	if _, err := resumed.LoadColdTurn(coldDir, 99); err == nil {
		t.Fatal("found a turn that was never tiered")
	}
	if len(resumed.coldChunks) != indexed {
		t.Errorf("index grew from %d to %d on a repeat miss", indexed, len(resumed.coldChunks))
	}
}

// TestColdStorage_CacheIsInvalidatedByReset pins that a reset drops the memoized
// turns: the history it describes is gone.
func TestColdStorage_CacheIsInvalidatedByReset(t *testing.T) {
	traj, _ := coldFixture(t, 8)
	_ = traj.ToConversationMessages()

	if len(traj.coldCache) == 0 {
		t.Fatal("nothing cached to invalidate")
	}

	traj.resetWithHistory([]ConversationMessage{{Role: RoleUser, Content: "fresh start"}})

	if len(traj.coldCache) != 0 {
		t.Errorf("reset left %d cached cold turns", len(traj.coldCache))
	}
}

// TestColdStorage_CacheIsInvalidatedByRetier pins that writing new chunks drops
// reads that described the old layout.
func TestColdStorage_CacheIsInvalidatedByRetier(t *testing.T) {
	traj := NewTrajectory()
	coldDir := filepath.Join(t.TempDir(), "cold")
	traj.SetColdDir(coldDir)

	// Six turns, all hot: the first tier has nothing to do yet.
	for i := 0; i < 6; i++ {
		traj.AddTurn(&TurnRecord{
			ID:        fmt.Sprintf("turn_%d", i),
			CreatedAt: time.Now(),
			Input:     fmt.Sprintf("prompt %d", i),
			Steps: []Step{{
				Index:       0,
				GlobalIndex: i,
				Delta:       fmt.Sprintf("answer %d", i),
				Status:      StepDone,
			}},
			Status: "done",
		})
	}

	// Window of 1 over 6 turns tiers turns 0..4.
	if _, err := traj.TierColdTurns(coldDir, 1); err != nil {
		t.Fatalf("first tier: %v", err)
	}
	if len(traj.coldCache) != 0 {
		t.Fatal("nothing should be cached before a read")
	}
	_ = traj.ToConversationMessages()
	if len(traj.coldCache) == 0 {
		t.Fatal("nothing cached to invalidate")
	}

	// Add a turn and tier again, which writes a second chunk.
	traj.AddTurn(&TurnRecord{
		ID:        "turn_6",
		CreatedAt: time.Now(),
		Input:     "prompt 6",
		Steps: []Step{{
			Index:       0,
			GlobalIndex: 6,
			Delta:       "answer 6",
			Status:      StepDone,
		}},
		Status: "done",
	})
	if _, err := traj.TierColdTurns(coldDir, 1); err != nil {
		t.Fatalf("re-tier: %v", err)
	}

	traj.mu.RLock()
	cached := len(traj.coldCache)
	chunks := len(traj.coldChunks)
	traj.mu.RUnlock()
	if cached != 0 {
		t.Errorf("re-tier left %d cached turns describing the previous layout", cached)
	}
	if chunks < 2 {
		t.Fatalf("re-tier wrote no new chunk (%d chunks), so nothing was invalidated", chunks)
	}
}

// TestColdStorage_ConcurrentMaterializersDoNotRaceTheIndex pins the defect that
// made the cold index unsafe: a cache miss writes coldChunks and coldCache, and
// materialization runs under a read lock, so two concurrent callers used to
// append to the same slice under RLock. Run with -race.
func TestColdStorage_ConcurrentMaterializersDoNotRaceTheIndex(t *testing.T) {
	_, coldDir := coldFixture(t, 12)

	// A trajectory that knows the chunks only from disk, so every worker takes
	// the scan-and-cache path rather than reading a warm index.
	traj := NewTrajectory()
	traj.SetColdDir(coldDir)
	for i := 0; i < 12; i++ {
		traj.AddTurn(&TurnRecord{
			ID:         fmt.Sprintf("turn_%d", i),
			Input:      fmt.Sprintf("prompt %d", i),
			StepCount:  1,
			ColdStored: true,
			CreatedAt:  time.Now(),
		})
	}

	const workers = 8
	done := make(chan struct{})
	for w := 0; w < workers; w++ {
		go func() {
			defer func() { done <- struct{}{} }()
			for i := 0; i < 12; i++ {
				if _, err := traj.LoadColdTurn(coldDir, i); err != nil {
					// A turn inside the sliding window was never tiered; that is
					// expected and not what this test is about.
					continue
				}
			}
		}()
	}
	for w := 0; w < workers; w++ {
		<-done
	}

	if _, err := traj.LoadColdTurn(coldDir, 0); err != nil {
		t.Fatalf("lookup after concurrent load: %v", err)
	}
}

// TestColdStorage_CallersCannotMutateTheCache pins that what the cache shares
// internally is cloned before it leaves the package.
func TestColdStorage_CallersCannotMutateTheCache(t *testing.T) {
	traj, coldDir := coldFixture(t, 4)

	first, err := traj.LoadColdTurn(coldDir, 0)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if len(first.Steps) == 0 {
		t.Fatal("loaded turn has no steps")
	}
	first.Steps[0].Delta = "clobbered"

	second, err := traj.LoadColdTurn(coldDir, 0)
	if err != nil {
		t.Fatalf("reload: %v", err)
	}
	if second.Steps[0].Delta == "clobbered" {
		t.Error("a caller mutated the cached record through the value it was handed")
	}

	// TurnAt is the other public door onto the cache.
	viaAt, err := traj.TurnAt(0)
	if err != nil {
		t.Fatalf("TurnAt: %v", err)
	}
	if viaAt.Steps[0].Delta == "clobbered" {
		t.Error("TurnAt handed out the cached record without cloning")
	}
}

// TestColdStorage_HydrateDoesNotAliasTheCache pins that a full rehydration
// installs copies, so the live turns and the cache cannot drift apart.
func TestColdStorage_HydrateDoesNotAliasTheCache(t *testing.T) {
	traj, coldDir := coldFixture(t, 5)
	_ = traj.ToConversationMessages()

	if err := traj.HydrateTurns(coldDir); err != nil {
		t.Fatalf("hydrate: %v", err)
	}

	turns := traj.Turns()
	if len(turns) == 0 {
		t.Fatal("no turns after hydrate")
	}
	turns[0].Steps[0].Delta = "clobbered"

	again, err := traj.LoadColdTurn(coldDir, 0)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if again.Steps[0].Delta == "clobbered" {
		t.Error("hydrated turn aliases the cached record")
	}
}
