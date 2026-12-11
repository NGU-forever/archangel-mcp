package orchestrate

import (
	"context"
	"sync"
	"testing"
	"time"
)

func TestFocusStackCapacityEviction(t *testing.T) {
	focus := NewFocusStack(5, 15*time.Minute)
	for i := 1; i <= 6; i++ {
		focus.PushEntity("Ship "+string(rune('A'+i)), "ship", "")
	}
	snap := focus.Snapshot()
	if len(snap) != 5 {
		t.Fatalf("len=%d want 5: %+v", len(snap), snap)
	}
	if snap[0].CanonicalName != "Ship G" {
		t.Fatalf("newest=%q want Ship G", snap[0].CanonicalName)
	}
	if snap[len(snap)-1].CanonicalName != "Ship C" {
		t.Fatalf("oldest=%q want Ship C (B evicted)", snap[len(snap)-1].CanonicalName)
	}
}

func TestFocusStackTTLExpiry(t *testing.T) {
	base := time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)
	focus := NewFocusStack(5, 15*time.Minute)
	focus.now = func() time.Time { return base }
	focus.PushEntity("Anvil Carrack", "ship", "卡拉克")
	if focus.Len() != 1 {
		t.Fatalf("len=%d want 1", focus.Len())
	}
	focus.now = func() time.Time { return base.Add(15*time.Minute + time.Second) }
	if focus.Len() != 0 {
		t.Fatalf("expired entry still live: %+v", focus.Snapshot())
	}
	if _, ok := focus.Latest("ship"); ok {
		t.Fatal("Latest returned an expired entry")
	}
}

func TestFocusStackDedupAndConcurrency(t *testing.T) {
	focus := NewFocusStack(5, 15*time.Minute)
	var wg sync.WaitGroup
	for i := 0; i < 24; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			focus.PushEntity("Entity", "ship", "")
			_ = focus.Snapshot()
			_ = focus.Len()
			_, _ = focus.ResolvePronoun("它多少钱")
		}(i)
	}
	wg.Wait()
	if got := focus.Len(); got != 1 {
		t.Fatalf("dedup len=%d want 1", got)
	}
}

func TestFocusStackPronounGating(t *testing.T) {
	focus := NewFocusStack(5, 15*time.Minute)
	focus.PushEntity("Anvil Carrack", "ship", "卡拉克")
	focus.PushEntity("Bit Zeros", "faction", "比特零")

	for _, q := range []string{"它多少钱", "这艘船在哪买", "那个任务手续费多少", "手续费多少"} {
		if !HasPronounCue(q) {
			t.Fatalf("%q should be a follow-up cue", q)
		}
	}
	for _, q := range []string{"卡拉克货舱多大", "任务要交多少钱", "Nova Intergalactic 任务手续费", "Bit Zeros 手续费区间"} {
		if HasPronounCue(q) {
			t.Fatalf("%q must not borrow the previous focus subject", q)
		}
	}
	if entry, ok := focus.ResolvePronoun("它多少钱"); !ok || entry.CanonicalName != "Bit Zeros" {
		t.Fatalf("pronoun should bind newest focus entry, got %+v ok=%v", entry, ok)
	}
	if entry, ok := focus.ResolvePronounKind("这艘船在哪买", "ship"); !ok || entry.Kind != "ship" {
		t.Fatalf("kind-specific ship focus got %+v ok=%v", entry, ok)
	}
}

// TestEngineSessionFocusFollowUp proves the per-session stack carries the
// canonical entity into a pronoun-only follow-up and audits the source.
func TestEngineSessionFocusFollowUp(t *testing.T) {
	eng := testEngine(t)
	first := eng.Ask(context.Background(), AskInput{Question: "卡拉克货舱多大"})
	if !first.OK || first.Status == StatusNotFact {
		t.Fatalf("first turn failed: %+v", first.Error)
	}
	second := eng.Ask(context.Background(), AskInput{Question: "它多少钱"})
	if second.Audit == nil {
		t.Fatal("second turn audit is nil")
	}
	found := false
	for _, binding := range second.Audit.BoundEntities {
		if binding.MatchSource == "session_focus" && binding.CanonicalName == "Anvil Carrack" {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected session_focus binding for Anvil Carrack, got %+v", second.Audit.BoundEntities)
	}
}
