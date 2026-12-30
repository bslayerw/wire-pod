package sdkapp

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	wirepod_ttr "github.com/kercre123/wire-pod/chipper/pkg/wirepod/ttr"
)

func handleHAConfig(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	if r.Method == http.MethodPost {
		var req struct {
			URL                string `json:"url"`
			Token              string `json:"token"`
			WebhookSecret      string `json:"webhook_secret"`
			ClearToken         bool   `json:"clear_token"`
			ClearWebhookSecret bool   `json:"clear_webhook_secret"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "invalid json: "+err.Error(), http.StatusBadRequest)
			return
		}
		_, err := wirepod_ttr.SetHomeAssistantConfig(wirepod_ttr.HomeAssistantConfig{
			URL:           req.URL,
			Token:         req.Token,
			WebhookSecret: req.WebhookSecret,
		}, req.ClearToken, req.ClearWebhookSecret)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		out := wirepod_ttr.GetHomeAssistantConfigRedacted()
		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
		defer cancel()
		if testRes, terr := wirepod_ttr.HATestConnection(ctx); terr == nil {
			out["connection"] = testRes
		} else {
			out["connection_error"] = terr.Error()
		}
		_ = json.NewEncoder(w).Encode(out)
		return
	}

	out := wirepod_ttr.GetHomeAssistantConfigRedacted()
	if r.FormValue("test") == "1" || r.FormValue("test") == "true" {
		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
		defer cancel()
		if testRes, terr := wirepod_ttr.HATestConnection(ctx); terr == nil {
			out["connection"] = testRes
		} else {
			out["connection_error"] = terr.Error()
		}
	}
	_ = json.NewEncoder(w).Encode(out)
}

func handleHAEntities(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	ctx, cancel := context.WithTimeout(r.Context(), 7*time.Second)
	defer cancel()
	domain := r.FormValue("domain")
	query := r.FormValue("q")
	entities, err := wirepod_ttr.HAListEntities(ctx, domain, query, 100)
	if err != nil {
		w.WriteHeader(http.StatusBadGateway)
		_ = json.NewEncoder(w).Encode(map[string]any{"error": err.Error()})
		return
	}
	_ = json.NewEncoder(w).Encode(map[string]any{
		"count":    len(entities),
		"entities": entities,
	})
}

func handleHAService(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "POST required", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		EntityID      string         `json:"entity_id"`
		Action        string         `json:"action"`
		Domain        string         `json:"domain"`
		Service       string         `json:"service"`
		Position      *int           `json:"position"`
		BrightnessPct *int           `json:"brightness_pct"`
		Data          map[string]any `json:"data"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "invalid json: "+err.Error(), http.StatusBadRequest)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
	defer cancel()

	dom, svc, data := req.Domain, req.Service, req.Data
	if dom == "" || svc == "" {
		var err error
		dom, svc, data, err = wirepod_ttr.ResolveHAAction(req.EntityID, req.Action, req.Position, req.BrightnessPct)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
	}
	res, err := wirepod_ttr.HACallService(ctx, dom, svc, req.EntityID, data)
	w.Header().Set("Content-Type", "application/json")
	if err != nil {
		w.WriteHeader(http.StatusBadGateway)
		_ = json.NewEncoder(w).Encode(map[string]any{"error": err.Error()})
		return
	}
	_ = json.NewEncoder(w).Encode(res)
}

// handleHAWebhook allows Home Assistant automations to trigger Vector's on-robot C++ BehaviorCustomTriggers.
func handleHAWebhook(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "POST required", http.StatusMethodNotAllowed)
		return
	}
	cfg := wirepod_ttr.GetHomeAssistantConfig()
	if cfg.WebhookSecret != "" {
		provided := strings.TrimSpace(r.Header.Get("X-Vector-Secret"))
		if provided == "" {
			provided = strings.TrimSpace(r.FormValue("secret"))
		}
		if provided != cfg.WebhookSecret {
			http.Error(w, "invalid webhook secret", http.StatusUnauthorized)
			return
		}
	}
	var req struct {
		Serial      string `json:"serial"`
		Action      string `json:"action"`
		Level       int    `json:"level"`
		DurationSec int    `json:"duration_sec"`
		Message     string `json:"message"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "invalid json: "+err.Error(), http.StatusBadRequest)
		return
	}
	if strings.TrimSpace(req.Action) == "" {
		req.Action = "alert"
	}
	serial, ip, err := resolveRobotTarget(req.Serial)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	var funcName, args string
	switch strings.ToLower(strings.TrimSpace(req.Action)) {
	case "alert":
		if req.Level < 0 {
			req.Level = 0
		}
		if req.Level > 2 {
			req.Level = 2
		}
		msg := escapeConsoleStringArg(req.Message)
		if msg == "" {
			msg = "Home_Assistant_alert."
		}
		funcName = "TriggerAlert"
		args = fmt.Sprintf(`%d %s`, req.Level, msg)
	case "desk_checkin", "checkin", "greet":
		msg := escapeConsoleStringArg(req.Message)
		if msg == "" {
			msg = "Welcome_home!"
		}
		funcName = "TriggerDeskCheckIn"
		args = msg
	case "party", "party_mode":
		dur := req.DurationSec
		if dur <= 0 {
			dur = 8
		}
		if dur > 30 {
			dur = 30
		}
		msg := escapeConsoleStringArg(req.Message)
		if msg == "" {
			msg = "Party_time!"
		}
		funcName = "TriggerPartyMode"
		args = fmt.Sprintf(`%d %s`, dur, msg)
	case "stop":
		funcName = "TriggerCustomBehaviorStop"
	default:
		http.Error(w, fmt.Sprintf("unknown webhook action %q", req.Action), http.StatusBadRequest)
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 6*time.Second)
	defer cancel()
	client := &http.Client{Timeout: 5 * time.Second}
	out, err := callConsoleFuncHTTP(ctx, client, ip, 8888, funcName, args)
	w.Header().Set("Content-Type", "application/json")
	if err != nil {
		w.WriteHeader(http.StatusBadGateway)
		_ = json.NewEncoder(w).Encode(map[string]any{"error": err.Error()})
		return
	}
	_ = json.NewEncoder(w).Encode(map[string]any{
		"status":         "ok",
		"source":         "home_assistant",
		"serial":         serial,
		"action":         req.Action,
		"robot_response": out,
	})
}
