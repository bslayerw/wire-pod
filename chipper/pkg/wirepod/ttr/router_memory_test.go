package wirepod_ttr

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestSelectModelProfileRouting(t *testing.T) {
	cfg := defaultRouterConfig()

	pFast := SelectModelProfile(cfg, "Hey Vector, how are you?", "", false)
	if pFast.Name != "fast" || pFast.ReasoningEffort != "low" {
		t.Fatalf("expected fast/low profile, got %+v", pFast)
	}

	pDeep := SelectModelProfile(cfg, "Can you explain in detail how quantum tunneling works?", "", false)
	if pDeep.Name != "deep" || pDeep.ReasoningEffort != "high" {
		t.Fatalf("expected deep/high profile, got %+v", pDeep)
	}

	pVision := SelectModelProfile(cfg, "What is this?", "", true)
	if pVision.Name != "vision" {
		t.Fatalf("expected vision profile, got %+v", pVision)
	}

	pOverride := SelectModelProfile(cfg, "Hello", "deep", false)
	if pOverride.Name != "deep" {
		t.Fatalf("expected override deep profile, got %+v", pOverride)
	}
}

func TestMemoryStorePersistenceAndPromptFormatting(t *testing.T) {
	memPath := filepath.Join(t.TempDir(), "agentMemory.json")
	store1 := NewMemoryStore(memPath)

	if _, err := store1.Remember("008024c1", "Owner Name", "Byron", "user"); err != nil {
		t.Fatalf("Remember failed: %v", err)
	}
	if _, err := store1.Remember("008024c1", "favorite drink", "espresso", "preference"); err != nil {
		t.Fatalf("Remember failed: %v", err)
	}

	// Reload from disk in a brand new MemoryStore (simulates wire-pod restart)
	store2 := NewMemoryStore(memPath)
	facts := store2.List("008024c1", "")
	if len(facts) != 2 {
		t.Fatalf("expected 2 persisted facts after reload, got %d", len(facts))
	}

	filtered := store2.List("008024c1", "espresso")
	if len(filtered) != 1 || filtered[0].Key != "favorite_drink" {
		t.Fatalf("unexpected filtered facts: %+v", filtered)
	}

	promptBlock := store2.FormatForPrompt("008024c1")
	if !strings.Contains(promptBlock, "owner_name") || !strings.Contains(promptBlock, "Byron") {
		t.Fatalf("expected owner_name/Byron in prompt block, got %q", promptBlock)
	}

	removed, err := store2.Forget("008024c1", "favorite_drink")
	if err != nil || !removed {
		t.Fatalf("expected Forget to remove favorite_drink (removed=%v err=%v)", removed, err)
	}
	store3 := NewMemoryStore(memPath)
	if got := len(store3.List("008024c1", "")); got != 1 {
		t.Fatalf("expected 1 fact remaining after forget+reload, got %d", got)
	}
}
