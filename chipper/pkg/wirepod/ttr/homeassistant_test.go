package wirepod_ttr

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
)

func TestHomeAssistantClientAndActions(t *testing.T) {
	var calledPath string
	var calledPayload map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer test-ha-token" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case "/api/":
			_ = json.NewEncoder(w).Encode(map[string]any{"message": "API running."})
		case "/api/states":
			_ = json.NewEncoder(w).Encode([]map[string]any{
				{
					"entity_id": "light.rgbicww_floor_lamp_1a62",
					"state":     "off",
					"attributes": map[string]any{
						"friendly_name": "SwitchBot Floor Lamp",
						"brightness":    128,
					},
				},
				{
					"entity_id": "cover.roller_shade_f9df",
					"state":     "closed",
					"attributes": map[string]any{
						"friendly_name":    "Office Roller Shade",
						"current_position": 0,
					},
				},
				{
					"entity_id":  "sun.sun",
					"state":      "below_horizon",
					"attributes": map[string]any{"friendly_name": "Sun"},
				},
			})
		default:
			calledPath = r.URL.Path
			_ = json.NewDecoder(r.Body).Decode(&calledPayload)
			_ = json.NewEncoder(w).Encode([]any{})
		}
	}))
	defer srv.Close()

	cfgFile := filepath.Join(t.TempDir(), "ha.json")
	t.Setenv("WIRE_POD_HA_CONFIG_PATH", cfgFile)
	haCfgMu.Lock()
	haLoaded = false
	haCfgMu.Unlock()

	if _, err := SetHomeAssistantConfig(HomeAssistantConfig{URL: srv.URL, Token: "test-ha-token"}, false, false); err != nil {
		t.Fatalf("SetHomeAssistantConfig failed: %v", err)
	}

	entities, err := HAListEntities(context.Background(), "", "", 20)
	if err != nil {
		t.Fatalf("HAListEntities failed: %v", err)
	}
	if len(entities) != 2 {
		t.Fatalf("expected 2 smart-home entities (sun excluded), got %d", len(entities))
	}

	pos := 75
	dom, svc, data, err := ResolveHAAction("cover.roller_shade_f9df", "set_position", &pos, nil)
	if err != nil {
		t.Fatalf("ResolveHAAction failed: %v", err)
	}
	if _, err := HACallService(context.Background(), dom, svc, "cover.roller_shade_f9df", data); err != nil {
		t.Fatalf("HACallService failed: %v", err)
	}
	if calledPath != "/api/services/cover/set_cover_position" {
		t.Fatalf("unexpected service path: %s", calledPath)
	}
	if calledPayload["position"] != float64(75) {
		t.Fatalf("unexpected position payload: %+v", calledPayload)
	}
}
