package sdkapp

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os/exec"
	"strings"
	"sync"
	"time"

	"github.com/kercre123/wire-pod/chipper/pkg/logger"
	"github.com/kercre123/wire-pod/chipper/pkg/vars"
	wirepod_ttr "github.com/kercre123/wire-pod/chipper/pkg/wirepod/ttr"
)

type llmPreset struct {
	ID               string   `json:"id"`
	Label            string   `json:"label"`
	Description      string   `json:"description"`
	Host             string   `json:"host"`
	Endpoint         string   `json:"endpoint"`
	Model            string   `json:"model"`
	AEChoice         string   `json:"ae_choice,omitempty"`
	Vision           bool     `json:"vision"`
	SupportedEfforts []string `json:"supported_efforts"`
	OptimalFast      string   `json:"optimal_fast"`
	OptimalDeep      string   `json:"optimal_deep"`
	OptimalVision    string   `json:"optimal_vision"`
	ServerSampling   string   `json:"server_sampling"`
}

var builtinLLMPresets = []llmPreset{
	{
		ID:               "qwen4",
		Label:            "Qwen4 35B A3B",
		Description:      "ae.local Splash · fast tools + vision",
		Host:             "ae.local",
		Endpoint:         "http://ae.local:8000/v1",
		Model:            "qwen4-35b-a3b",
		AEChoice:         "qwen4",
		Vision:           true,
		SupportedEfforts: []string{"server", "none", "low", "high", "xhigh"},
		OptimalFast:      "low",
		OptimalDeep:      "high",
		OptimalVision:    "low",
		ServerSampling:   "temp=1.0, top_p=0.95, top_k=20, default_effort=high",
	},
	{
		ID:               "muse",
		Label:            "Muse Glimmer 1.5 30B",
		Description:      "ae.local Splash · expressive chat + vision",
		Host:             "ae.local",
		Endpoint:         "http://ae.local:8000/v1",
		Model:            "muse-glimmer-1.5-30b",
		AEChoice:         "muse",
		Vision:           true,
		SupportedEfforts: []string{"server", "none", "low", "medium", "high", "xhigh"},
		OptimalFast:      "low",
		OptimalDeep:      "high",
		OptimalVision:    "low",
		ServerSampling:   "temp=1.0, top_p=0.95, top_k=64, default_effort=high",
	},
	{
		ID:               "nano",
		Label:            "Mistral 5 Nano",
		Description:      "ae.local Splash · 95B-A7B heavy reasoning + vision",
		Host:             "ae.local",
		Endpoint:         "http://ae.local:8000/v1",
		Model:            "mistral-5-nano",
		AEChoice:         "nano",
		Vision:           true,
		SupportedEfforts: []string{"server", "low", "high", "max"},
		OptimalFast:      "low",
		OptimalDeep:      "high",
		OptimalVision:    "low",
		ServerSampling:   "temp=1.0, top_p=1.0, min_p=0.005, default_effort=high",
	},
	{
		ID:               "puppetmaster-qwen4",
		Label:            "Qwen4 35B Uncensored",
		Description:      "puppetmaster.local llama.cpp · instant switch (no reload)",
		Host:             "puppetmaster.local",
		Endpoint:         "http://puppetmaster.local:8000/v1",
		Model:            "qwen4-35b-a3b-uncensored",
		Vision:           true,
		SupportedEfforts: []string{"server", "none", "low", "high"},
		OptimalFast:      "",
		OptimalDeep:      "",
		OptimalVision:    "",
		ServerSampling:   "llama.cpp server defaults",
	},
}

type splashSwitchState struct {
	mu          sync.RWMutex
	Switching   bool      `json:"switching"`
	TargetID    string    `json:"target_id,omitempty"`
	TargetModel string    `json:"target_model,omitempty"`
	Message     string    `json:"message,omitempty"`
	Error       string    `json:"error,omitempty"`
	StartedAt   time.Time `json:"started_at,omitempty"`
}

var aeSwitchState splashSwitchState

func (s *splashSwitchState) snapshot() map[string]any {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := map[string]any{
		"switching":    s.Switching,
		"target_id":    s.TargetID,
		"target_model": s.TargetModel,
		"message":      s.Message,
		"error":        s.Error,
	}
	if !s.StartedAt.IsZero() && s.Switching {
		out["elapsed_s"] = int(time.Since(s.StartedAt).Seconds())
	}
	return out
}

func probeOpenAIModels(ctx context.Context, baseURL string) ([]string, string, error) {
	base := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/models", nil)
	if err != nil {
		return nil, "", err
	}
	client := &http.Client{Timeout: 2500 * time.Millisecond}
	resp, err := client.Do(req)
	if err != nil {
		return nil, "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return nil, "", fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, 512*1024))
	if err != nil {
		return nil, "", err
	}
	var parsed struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := json.Unmarshal(b, &parsed); err != nil {
		return nil, "", err
	}
	var ids []string
	preferred := ""
	for _, m := range parsed.Data {
		id := strings.TrimSpace(m.ID)
		if id == "" {
			continue
		}
		ids = append(ids, id)
		if preferred == "" && !strings.Contains(id, "/") {
			preferred = id
		}
	}
	if preferred == "" && len(ids) > 0 {
		preferred = ids[0]
	}
	return ids, preferred, nil
}

func findLLMPreset(idOrModel string) (llmPreset, bool) {
	key := strings.ToLower(strings.TrimSpace(idOrModel))
	for _, p := range builtinLLMPresets {
		if strings.ToLower(p.ID) == key || strings.ToLower(p.Model) == key || (p.AEChoice != "" && strings.ToLower(p.AEChoice) == key) {
			return p, true
		}
	}
	return llmPreset{}, false
}

func applyPresetOptimalProfiles(preset llmPreset) {
	cur := wirepod_ttr.GetAgentRouterConfig()
	setProf := func(name, effort string, maxTok int) {
		p := cur.Profiles[name]
		p.Name = name
		p.Endpoint = ""
		p.Model = ""
		p.Temperature = 0 // Defer to server-side --sampling-default
		p.ReasoningEffort = wirepod_ttr.NormalizeReasoningEffort(effort)
		if p.MaxTokens <= 0 {
			p.MaxTokens = maxTok
		}
		cur.Profiles[name] = p
	}
	setProf("fast", preset.OptimalFast, 512)
	setProf("deep", preset.OptimalDeep, 1536)
	setProf("vision", preset.OptimalVision, 512)
	_, _ = wirepod_ttr.SetAgentRouterConfig(cur)
}

func applyWirePodActiveLLM(endpoint, model, profile string) {
	endpoint = strings.TrimRight(strings.TrimSpace(endpoint), "/")
	model = strings.TrimSpace(model)
	profile = strings.ToLower(strings.TrimSpace(profile))

	if profile == "" || profile == "all" {
		vars.UpdateConfig(func(c *vars.APIConfig) {
			c.Knowledge.Enable = true
			c.Knowledge.Provider = "custom"
			if endpoint != "" {
				c.Knowledge.Endpoint = endpoint
			}
			if model != "" {
				c.Knowledge.Model = model
			}
		})
		vars.WriteConfigToDisk()

		// Clear stale per-profile overrides so fast/deep/vision follow the selected global model cleanly.
		cur := wirepod_ttr.GetAgentRouterConfig()
		changed := false
		for name, p := range cur.Profiles {
			if name == "fast" || name == "deep" || name == "vision" {
				if p.Model != "" || p.Endpoint != "" {
					p.Model = ""
					p.Endpoint = ""
					cur.Profiles[name] = p
					changed = true
				}
			}
		}
		if changed {
			_, _ = wirepod_ttr.SetAgentRouterConfig(cur)
		}
		return
	}

	// Per-profile override
	cur := wirepod_ttr.GetAgentRouterConfig()
	p, ok := cur.Profiles[profile]
	if !ok {
		p = wirepod_ttr.ModelProfile{Name: profile, ReasoningEffort: "low", Temperature: 0.7, MaxTokens: 512}
	}
	p.Endpoint = endpoint
	p.Model = model
	cur.Profiles[profile] = p
	_, _ = wirepod_ttr.SetAgentRouterConfig(cur)
}

func startAESplashSwitch(choice, expectedModel string) {
	aeSwitchState.mu.Lock()
	if aeSwitchState.Switching && aeSwitchState.TargetID == choice {
		aeSwitchState.mu.Unlock()
		return
	}
	aeSwitchState.Switching = true
	aeSwitchState.TargetID = choice
	aeSwitchState.TargetModel = expectedModel
	aeSwitchState.Message = fmt.Sprintf("Restarting Splash on ae.local with %s…", expectedModel)
	aeSwitchState.Error = ""
	aeSwitchState.StartedAt = time.Now()
	aeSwitchState.mu.Unlock()

	go func() {
		cmdStr := fmt.Sprintf("echo %s > ~/llm/model && launchctl kickstart -k gui/$(id -u)/local.homelab.splash", choice)
		ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
		cmd := exec.CommandContext(ctx, "/usr/bin/ssh",
			"-o", "BatchMode=yes",
			"-o", "ConnectTimeout=6",
			"ae", cmdStr)
		out, err := cmd.CombinedOutput()
		cancel()
		if err != nil {
			msg := strings.TrimSpace(string(out))
			if msg == "" {
				msg = err.Error()
			}
			logger.Println("ae.local Splash switch SSH error: " + msg)
			aeSwitchState.mu.Lock()
			aeSwitchState.Switching = false
			aeSwitchState.Error = "SSH switch failed: " + msg
			aeSwitchState.Message = ""
			aeSwitchState.mu.Unlock()
			return
		}

		aeSwitchState.mu.Lock()
		aeSwitchState.Message = fmt.Sprintf("Loading %s into M5 Max memory on ae.local…", expectedModel)
		aeSwitchState.mu.Unlock()

		deadline := time.Now().Add(180 * time.Second)
		for time.Now().Before(deadline) {
			time.Sleep(2 * time.Second)
			pctx, pcancel := context.WithTimeout(context.Background(), 3*time.Second)
			ids, pref, perr := probeOpenAIModels(pctx, "http://ae.local:8000/v1")
			pcancel()
			if perr == nil {
				matched := strings.EqualFold(pref, expectedModel)
				for _, id := range ids {
					if strings.EqualFold(id, expectedModel) || strings.HasSuffix(strings.ToLower(id), "/"+strings.ToLower(expectedModel)) {
						matched = true
						break
					}
				}
				if matched {
					logger.Println("ae.local Splash ready: " + expectedModel)
					aeSwitchState.mu.Lock()
					aeSwitchState.Switching = false
					aeSwitchState.Message = fmt.Sprintf("Ready: %s on ae.local", expectedModel)
					aeSwitchState.Error = ""
					aeSwitchState.mu.Unlock()
					return
				}
			}
		}

		aeSwitchState.mu.Lock()
		aeSwitchState.Switching = false
		aeSwitchState.Error = fmt.Sprintf("Timed out waiting for %s on ae.local after 180s", expectedModel)
		aeSwitchState.mu.Unlock()
	}()
}

func handleLLMModels(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	cfg := vars.Config().Knowledge

	type hostStatus struct {
		Host        string   `json:"host"`
		Endpoint    string   `json:"endpoint"`
		Online      bool     `json:"online"`
		LoadedModel string   `json:"loaded_model,omitempty"`
		Models      []string `json:"models,omitempty"`
		Error       string   `json:"error,omitempty"`
	}

	hosts := []struct {
		name     string
		endpoint string
	}{
		{"ae.local", "http://ae.local:8000/v1"},
		{"puppetmaster.local", "http://puppetmaster.local:8000/v1"},
	}

	statuses := make([]hostStatus, len(hosts))
	var wg sync.WaitGroup
	for i, h := range hosts {
		wg.Add(1)
		go func(idx int, name, ep string) {
			defer wg.Done()
			ctx, cancel := context.WithTimeout(r.Context(), 2500*time.Millisecond)
			defer cancel()
			ids, pref, err := probeOpenAIModels(ctx, ep)
			st := hostStatus{Host: name, Endpoint: ep}
			if err != nil {
				st.Error = err.Error()
			} else {
				st.Online = true
				st.LoadedModel = pref
				st.Models = ids
			}
			statuses[idx] = st
		}(i, h.name, h.endpoint)
	}
	wg.Wait()

	activePreset := ""
	for _, p := range builtinLLMPresets {
		if strings.EqualFold(strings.TrimRight(cfg.Endpoint, "/"), strings.TrimRight(p.Endpoint, "/")) &&
			strings.EqualFold(cfg.Model, p.Model) {
			activePreset = p.ID
			break
		}
	}

	_ = json.NewEncoder(w).Encode(map[string]any{
		"active": map[string]any{
			"endpoint": cfg.Endpoint,
			"model":    cfg.Model,
			"preset":   activePreset,
		},
		"presets":       builtinLLMPresets,
		"hosts":         statuses,
		"switch_status": aeSwitchState.snapshot(),
		"router":        wirepod_ttr.GetAgentRouterConfig(),
	})
}

func handleLLMSwitch(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "POST required", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		Preset     string `json:"preset"`
		Action     string `json:"action"`
		Endpoint   string `json:"endpoint"`
		Model      string `json:"model"`
		Profile    string `json:"profile"`
		SwitchHost *bool  `json:"switch_host"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "invalid json: "+err.Error(), http.StatusBadRequest)
		return
	}

	w.Header().Set("Content-Type", "application/json")

	// Reset custom endpoint, model, sampling, and reasoning profiles back to ae.local server defaults.
	if strings.EqualFold(strings.TrimSpace(req.Action), "reset_defaults") {
		ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
		defer cancel()
		_, pref, err := probeOpenAIModels(ctx, "http://ae.local:8000/v1")
		model := pref
		if err != nil || model == "" {
			model = "qwen4-35b-a3b"
		}
		applyWirePodActiveLLM("http://ae.local:8000/v1", model, "all")
		routerCfg, _ := wirepod_ttr.ResetAgentRouterToServerDefaults()
		_ = json.NewEncoder(w).Encode(map[string]any{
			"status":   "ready",
			"endpoint": "http://ae.local:8000/v1",
			"model":    model,
			"router":   routerCfg,
			"message":  fmt.Sprintf("Reset to ae.local server defaults (%s · server sampling & default reasoning)", model),
		})
		return
	}

	// Quick sync to whatever ae.local is currently serving (e.g., after `pictl use ...`)
	if strings.EqualFold(strings.TrimSpace(req.Action), "sync_ae") {
		ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
		defer cancel()
		_, pref, err := probeOpenAIModels(ctx, "http://ae.local:8000/v1")
		if err != nil || pref == "" {
			w.WriteHeader(http.StatusBadGateway)
			_ = json.NewEncoder(w).Encode(map[string]any{"error": "ae.local:8000 is unreachable or returned no model"})
			return
		}
		applyWirePodActiveLLM("http://ae.local:8000/v1", pref, req.Profile)
		if preset, ok := findLLMPreset(pref); ok && (req.Profile == "" || req.Profile == "all") {
			applyPresetOptimalProfiles(preset)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"status":   "ready",
			"endpoint": "http://ae.local:8000/v1",
			"model":    pref,
			"message":  "Synced wire-pod to live ae.local model with optimal defaults: " + pref,
		})
		return
	}

	if strings.TrimSpace(req.Preset) != "" {
		preset, ok := findLLMPreset(req.Preset)
		if !ok {
			http.Error(w, fmt.Sprintf("unknown preset %q (use qwen4, muse, nano, puppetmaster-qwen4)", req.Preset), http.StatusBadRequest)
			return
		}
		applyWirePodActiveLLM(preset.Endpoint, preset.Model, req.Profile)
		if req.Profile == "" || req.Profile == "all" {
			applyPresetOptimalProfiles(preset)
		}

		switchHost := true
		if req.SwitchHost != nil {
			switchHost = *req.SwitchHost
		}

		if preset.AEChoice != "" && switchHost {
			ctx, cancel := context.WithTimeout(r.Context(), 2500*time.Millisecond)
			ids, pref, err := probeOpenAIModels(ctx, preset.Endpoint)
			cancel()
			alreadyLoaded := false
			if err == nil {
				if strings.EqualFold(pref, preset.Model) {
					alreadyLoaded = true
				}
				for _, id := range ids {
					if strings.EqualFold(id, preset.Model) || strings.HasSuffix(strings.ToLower(id), "/"+strings.ToLower(preset.Model)) {
						alreadyLoaded = true
						break
					}
				}
			}
			if !alreadyLoaded {
				startAESplashSwitch(preset.AEChoice, preset.Model)
				_ = json.NewEncoder(w).Encode(map[string]any{
					"status":        "loading",
					"preset":        preset.ID,
					"endpoint":      preset.Endpoint,
					"model":         preset.Model,
					"switch_status": aeSwitchState.snapshot(),
					"message":       fmt.Sprintf("Loading %s on ae.local (Splash restart in progress)…", preset.Model),
				})
				return
			}
		}

		_ = json.NewEncoder(w).Encode(map[string]any{
			"status":   "ready",
			"preset":   preset.ID,
			"endpoint": preset.Endpoint,
			"model":    preset.Model,
			"message":  fmt.Sprintf("Switched Vector AI to %s (%s)", preset.Label, preset.Host),
		})
		return
	}

	// Custom endpoint/model
	if strings.TrimSpace(req.Model) == "" {
		http.Error(w, "preset or model is required", http.StatusBadRequest)
		return
	}
	ep := strings.TrimSpace(req.Endpoint)
	if ep == "" {
		ep = vars.Config().Knowledge.Endpoint
	}
	applyWirePodActiveLLM(ep, req.Model, req.Profile)
	_ = json.NewEncoder(w).Encode(map[string]any{
		"status":   "ready",
		"endpoint": ep,
		"model":    strings.TrimSpace(req.Model),
		"profile":  req.Profile,
		"message":  fmt.Sprintf("Updated model to %s", strings.TrimSpace(req.Model)),
	})
}
