package sdkapp

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestFindLLMPresetAndProbeModels(t *testing.T) {
	for _, key := range []string{"qwen4", "muse", "nano", "mistral-5-nano", "puppetmaster-qwen4"} {
		if _, ok := findLLMPreset(key); !ok {
			t.Fatalf("expected preset lookup to find %q", key)
		}
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/models" {
			http.NotFound(w, r)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"data": []map[string]any{
				{"id": "local/mistral-5-nano"},
				{"id": "mistral-5-nano"},
			},
		})
	}))
	defer srv.Close()

	ids, pref, err := probeOpenAIModels(context.Background(), srv.URL)
	if err != nil {
		t.Fatalf("probeOpenAIModels failed: %v", err)
	}
	if len(ids) != 2 {
		t.Fatalf("expected 2 model IDs, got %d", len(ids))
	}
	if pref != "mistral-5-nano" {
		t.Fatalf("expected preferred model mistral-5-nano, got %q", pref)
	}

	nano, ok := findLLMPreset("nano")
	if !ok {
		t.Fatalf("nano preset missing")
	}
	for _, e := range nano.SupportedEfforts {
		if e == "none" || e == "medium" {
			t.Fatalf("mistral-5-nano must not advertise unsupported effort %q", e)
		}
	}
	if nano.OptimalFast != "low" || nano.OptimalDeep != "high" {
		t.Fatalf("unexpected nano optimal efforts: fast=%q deep=%q", nano.OptimalFast, nano.OptimalDeep)
	}
}
