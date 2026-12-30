package sdkapp

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/kercre123/wire-pod/chipper/pkg/botconn"
	"github.com/kercre123/wire-pod/chipper/pkg/vars"
	wirepod_ttr "github.com/kercre123/wire-pod/chipper/pkg/wirepod/ttr"
)

func handleAgentPrompt(w http.ResponseWriter, r *http.Request) {
	var reqBody struct {
		Serial  string `json:"serial"`
		Prompt  string `json:"prompt"`
		Profile string `json:"profile"`
		Speak   *bool  `json:"speak"`
	}
	if strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
		if err := json.NewDecoder(r.Body).Decode(&reqBody); err != nil {
			http.Error(w, "invalid json: "+err.Error(), http.StatusBadRequest)
			return
		}
	}
	if reqBody.Serial == "" {
		reqBody.Serial = r.FormValue("serial")
	}
	if reqBody.Serial == "" {
		info := vars.GetBotInfo()
		if len(info.Robots) > 0 {
			reqBody.Serial = info.Robots[0].Esn
		}
	}
	if reqBody.Prompt == "" {
		reqBody.Prompt = r.FormValue("prompt")
	}
	if strings.TrimSpace(reqBody.Prompt) == "" {
		http.Error(w, "missing prompt", http.StatusBadRequest)
		return
	}
	speak := true
	if reqBody.Speak != nil {
		speak = *reqBody.Speak
	} else if r.FormValue("speak") == "false" {
		speak = false
	}

	if reqBody.Profile == "" {
		reqBody.Profile = r.FormValue("profile")
	}
	res, err := wirepod_ttr.RunAgentForRobotWithProfile(r.Context(), nil, reqBody.Serial, reqBody.Prompt, reqBody.Profile, true, speak)
	w.Header().Set("Content-Type", "application/json")
	if err != nil {
		w.WriteHeader(http.StatusInternalServerError)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"error":  err.Error(),
			"result": res,
		})
		return
	}
	_ = json.NewEncoder(w).Encode(res)
}

func handleTTSConfig(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	if r.Method == http.MethodPost {
		var req wirepod_ttr.TTSConfig
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "invalid json: "+err.Error(), http.StatusBadRequest)
			return
		}
		updated, err := wirepod_ttr.SetTTSConfig(req)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		updated.APIKey = ""
		_ = json.NewEncoder(w).Encode(updated)
		return
	}
	cfg := wirepod_ttr.GetTTSConfig()
	if cfg.APIKey != "" {
		cfg.APIKey = "<redacted>"
	}
	_ = json.NewEncoder(w).Encode(cfg)
}

func handleSpeakTest(w http.ResponseWriter, r *http.Request) {
	var reqBody struct {
		Serial string `json:"serial"`
		Text   string `json:"text"`
	}
	if strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
		if err := json.NewDecoder(r.Body).Decode(&reqBody); err != nil {
			http.Error(w, "invalid json: "+err.Error(), http.StatusBadRequest)
			return
		}
	}
	if reqBody.Serial == "" {
		reqBody.Serial = r.FormValue("serial")
	}
	if reqBody.Serial == "" {
		info := vars.GetBotInfo()
		if len(info.Robots) > 0 {
			reqBody.Serial = info.Robots[0].Esn
		}
	}
	if reqBody.Text == "" {
		reqBody.Text = r.FormValue("text")
	}
	if strings.TrimSpace(reqBody.Text) == "" {
		http.Error(w, "missing text", http.StatusBadRequest)
		return
	}
	robot, err := botconn.Get(reqBody.Serial)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 25*time.Second)
	defer cancel()
	start := make(chan bool)
	stop := make(chan bool, 1)
	wirepod_ttr.BControl(robot, ctx, start, stop)
	granted := false
	for range start {
		granted = true
		break
	}
	if !granted {
		http.Error(w, "failed to acquire behavior control", http.StatusInternalServerError)
		return
	}
	defer func() {
		time.Sleep(100 * time.Millisecond)
		select {
		case stop <- true:
		default:
		}
	}()
	started := time.Now()
	err = wirepod_ttr.SpeakWithConfiguredTTS(ctx, robot, reqBody.Text)
	w.Header().Set("Content-Type", "application/json")
	if err != nil {
		w.WriteHeader(http.StatusInternalServerError)
		_ = json.NewEncoder(w).Encode(map[string]any{"error": err.Error()})
		return
	}
	cfg := wirepod_ttr.GetTTSConfig()
	_ = json.NewEncoder(w).Encode(map[string]any{
		"status":     "ok",
		"provider":   cfg.Provider,
		"voice":      cfg.Voice,
		"latency_ms": time.Since(started).Milliseconds(),
	})
}

func handleAgentConfig(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	if r.Method == http.MethodPost {
		var update wirepod_ttr.AgentRouterConfig
		if err := json.NewDecoder(r.Body).Decode(&update); err != nil {
			http.Error(w, "invalid json: "+err.Error(), http.StatusBadRequest)
			return
		}
		updated, err := wirepod_ttr.SetAgentRouterConfig(update)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		_ = json.NewEncoder(w).Encode(updated)
		return
	}
	_ = json.NewEncoder(w).Encode(wirepod_ttr.GetAgentRouterConfig())
}

func handleAgentMemory(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	serial := r.FormValue("serial")
	if serial == "" {
		info := vars.GetBotInfo()
		if len(info.Robots) > 0 {
			serial = info.Robots[0].Esn
		}
	}
	switch r.Method {
	case http.MethodPost:
		var req struct {
			Serial   string `json:"serial"`
			Key      string `json:"key"`
			Value    string `json:"value"`
			Category string `json:"category"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "invalid json: "+err.Error(), http.StatusBadRequest)
			return
		}
		if req.Serial != "" {
			serial = req.Serial
		}
		fact, err := wirepod_ttr.RememberMemoryFact(serial, req.Key, req.Value, req.Category)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"status": "saved", "fact": fact})
	case http.MethodDelete:
		key := r.FormValue("key")
		removed, err := wirepod_ttr.ForgetMemoryFact(serial, key)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"status": "ok", "removed": removed, "key": key})
	default:
		query := r.FormValue("q")
		facts := wirepod_ttr.ListMemoryFacts(serial, query)
		_ = json.NewEncoder(w).Encode(map[string]any{"serial": serial, "count": len(facts), "memories": facts})
	}
}

func handleLastVisionImage(w http.ResponseWriter, r *http.Request) {
	data, err := os.ReadFile(wirepod_ttr.LastVisionImagePath())
	if err != nil {
		http.Error(w, "no vision image captured yet", http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", "image/jpeg")
	_, _ = w.Write(data)
}
