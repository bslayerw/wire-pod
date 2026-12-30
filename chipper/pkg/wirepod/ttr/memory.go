package wirepod_ttr

import (
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/kercre123/wire-pod/chipper/pkg/vars"
)

const (
	defaultMemoryFilename = "./agentMemory.json"
	maxPromptMemoryFacts  = 25
)

// MemoryFact stores a single persistent fact remembered for a robot.
type MemoryFact struct {
	Key       string `json:"key"`
	Value     string `json:"value"`
	Category  string `json:"category,omitempty"`
	UpdatedAt string `json:"updated_at"`
}

// MemoryStore manages persistent per-robot facts backed by a JSON file.
type MemoryStore struct {
	mu     sync.RWMutex
	path   string
	loaded bool
	robots map[string]map[string]MemoryFact // esn -> normalized key -> fact
}

var defaultMemoryStore = NewMemoryStore(defaultMemoryFilename)

func NewMemoryStore(path string) *MemoryStore {
	return &MemoryStore{
		path:   path,
		robots: map[string]map[string]MemoryFact{},
	}
}

func normalizeMemoryKey(k string) string {
	k = strings.ToLower(strings.TrimSpace(k))
	k = strings.ReplaceAll(k, " ", "_")
	return k
}

func normalizeMemoryESN(esn string) string {
	esn = strings.ToLower(strings.TrimSpace(esn))
	if esn == "" {
		return "default"
	}
	return esn
}

func (m *MemoryStore) loadLocked() {
	if m.loaded {
		return
	}
	m.loaded = true
	raw, err := os.ReadFile(m.path)
	if err != nil {
		return
	}
	var disk map[string]map[string]MemoryFact
	if err := json.Unmarshal(raw, &disk); err == nil && disk != nil {
		m.robots = disk
	}
}

func (m *MemoryStore) saveLocked() error {
	raw, err := json.MarshalIndent(m.robots, "", "  ")
	if err != nil {
		return err
	}
	return vars.WriteFileAtomic(m.path, raw, 0600)
}

func (m *MemoryStore) Remember(esn, key, value, category string) (MemoryFact, error) {
	normKey := normalizeMemoryKey(key)
	val := strings.TrimSpace(value)
	if normKey == "" || val == "" {
		return MemoryFact{}, fmt.Errorf("key and value are required")
	}
	cat := strings.ToLower(strings.TrimSpace(category))
	if cat == "" {
		cat = "fact"
	}
	normESN := normalizeMemoryESN(esn)

	m.mu.Lock()
	defer m.mu.Unlock()
	m.loadLocked()
	if m.robots[normESN] == nil {
		m.robots[normESN] = map[string]MemoryFact{}
	}
	fact := MemoryFact{
		Key:       normKey,
		Value:     val,
		Category:  cat,
		UpdatedAt: time.Now().UTC().Format(time.RFC3339),
	}
	m.robots[normESN][normKey] = fact
	if err := m.saveLocked(); err != nil {
		return fact, err
	}
	return fact, nil
}

func (m *MemoryStore) Forget(esn, key string) (bool, error) {
	normKey := normalizeMemoryKey(key)
	normESN := normalizeMemoryESN(esn)

	m.mu.Lock()
	defer m.mu.Unlock()
	m.loadLocked()
	botMap := m.robots[normESN]
	if botMap == nil {
		return false, nil
	}
	if _, exists := botMap[normKey]; !exists {
		return false, nil
	}
	delete(botMap, normKey)
	return true, m.saveLocked()
}

func (m *MemoryStore) List(esn, query string) []MemoryFact {
	normESN := normalizeMemoryESN(esn)
	q := strings.ToLower(strings.TrimSpace(query))

	m.mu.Lock()
	defer m.mu.Unlock()
	m.loadLocked()
	botMap := m.robots[normESN]
	if len(botMap) == 0 {
		return nil
	}
	out := make([]MemoryFact, 0, len(botMap))
	for _, f := range botMap {
		if q != "" && !strings.Contains(strings.ToLower(f.Key+" "+f.Value+" "+f.Category), q) {
			continue
		}
		out = append(out, f)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].UpdatedAt == out[j].UpdatedAt {
			return out[i].Key < out[j].Key
		}
		return out[i].UpdatedAt > out[j].UpdatedAt
	})
	return out
}

func (m *MemoryStore) FormatForPrompt(esn string) string {
	facts := m.List(esn, "")
	if len(facts) == 0 {
		return ""
	}
	if len(facts) > maxPromptMemoryFacts {
		facts = slices.Clone(facts[:maxPromptMemoryFacts])
	}
	var sb strings.Builder
	sb.WriteString("\n\nPersistent memories you already know about your owner and environment:")
	for _, f := range facts {
		sb.WriteString(fmt.Sprintf("\n- %s (%s): %s", f.Key, f.Category, f.Value))
	}
	return sb.String()
}

// Package-level helpers using the default persistent memory store.
func RememberMemoryFact(esn, key, value, category string) (MemoryFact, error) {
	return defaultMemoryStore.Remember(esn, key, value, category)
}

func ForgetMemoryFact(esn, key string) (bool, error) {
	return defaultMemoryStore.Forget(esn, key)
}

func ListMemoryFacts(esn, query string) []MemoryFact {
	return defaultMemoryStore.List(esn, query)
}

func FormatMemoriesForPrompt(esn string) string {
	return defaultMemoryStore.FormatForPrompt(esn)
}
