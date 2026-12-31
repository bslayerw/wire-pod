package sdkapp

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/fforchino/vector-go-sdk/pkg/vectorpb"
	"github.com/kercre123/wire-pod/chipper/pkg/botconn"
	"github.com/kercre123/wire-pod/chipper/pkg/vars"
	wirepod_ttr "github.com/kercre123/wire-pod/chipper/pkg/wirepod/ttr"
)

func resolveRobotTarget(serial string) (string, string, error) {
	info := vars.GetBotInfo()
	if len(info.Robots) == 0 {
		return "", "", fmt.Errorf("no authenticated robots found")
	}
	if serial == "" {
		return info.Robots[0].Esn, info.Robots[0].IPAddress, nil
	}
	for _, r := range info.Robots {
		if strings.EqualFold(r.Esn, serial) {
			return r.Esn, r.IPAddress, nil
		}
	}
	return "", "", fmt.Errorf("robot %q not found in botSdkInfo", serial)
}

func escapeConsoleStringArg(s string) string {
	// Anki CONSOLE_FUNC splits arguments strictly on whitespace (VIC-4364 convention: '_' -> space).
	s = strings.ReplaceAll(s, "\r", " ")
	s = strings.ReplaceAll(s, "\n", " ")
	s = strings.ReplaceAll(s, `"`, "")
	s = strings.ReplaceAll(s, `+`, `\+`)
	fields := strings.Fields(s)
	return strings.Join(fields, "_")
}

func buildConsoleFuncBody(funcName, args string) string {
	if strings.TrimSpace(args) == "" {
		return "func=" + funcName
	}
	return "func=" + funcName + "&args=" + args
}

func parseConsoleVarValue(raw string) string {
	// /consolevarget returns e.g. "30<br>\n" or "true<br>\n"
	s := strings.TrimSpace(raw)
	s = strings.ReplaceAll(s, "<br>", "")
	s = strings.ReplaceAll(s, "<br/>", "")
	s = strings.ReplaceAll(s, "<BR>", "")
	return strings.TrimSpace(s)
}

func fetchConsoleVar(ctx context.Context, client *http.Client, host string, port int, key string) (string, bool) {
	url := fmt.Sprintf("http://%s:%d/consolevarget?key=%s", host, port, key)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return "", false
	}
	resp, err := client.Do(req)
	if err != nil {
		return "", false
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return "", false
	}
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	val := parseConsoleVarValue(string(b))
	if val == "" || strings.Contains(strings.ToLower(val), "not found") || strings.Contains(strings.ToLower(val), "error") {
		return "", false
	}
	return val, true
}

func setConsoleVarHTTP(ctx context.Context, client *http.Client, host string, port int, key, value string) (string, error) {
	url := fmt.Sprintf("http://%s:%d/consolevarset?key=%s&value=%s", host, port, key, value)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return "", err
	}
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if resp.StatusCode >= 300 {
		return "", fmt.Errorf("HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(b)))
	}
	return parseConsoleVarValue(string(b)), nil
}

func callConsoleFuncHTTP(ctx context.Context, client *http.Client, host string, port int, funcName, args string) (string, error) {
	url := fmt.Sprintf("http://%s:%d/consolefunccall", host, port)
	body := buildConsoleFuncBody(funcName, args)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, strings.NewReader(body))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "text/plain")
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if resp.StatusCode >= 300 {
		return "", fmt.Errorf("HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(b)))
	}
	return parseConsoleVarValue(string(b)), nil
}

func handleModsOverview(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	serial, ip, err := resolveRobotTarget(r.FormValue("serial"))
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 4*time.Second)
	defer cancel()
	httpClient := &http.Client{Timeout: 2500 * time.Millisecond}

	overview := map[string]any{
		"serial":          serial,
		"ip":              ip,
		"online":          false,
		"whisper_online":  false,
		"has_last_vision": false,
		"consolevars":     map[string]any{},
	}

	// 1. Robot SDK telemetry
	if robot, rerr := botconn.Get(serial); rerr == nil && robot != nil {
		if batt, berr := robot.Conn.BatteryState(ctx, &vectorpb.BatteryStateRequest{}); berr == nil && batt != nil {
			overview["online"] = true
			statusLabel := "normal"
			switch batt.BatteryLevel {
			case 1:
				statusLabel = "low"
			case 2:
				statusLabel = "normal"
			case 3:
				statusLabel = "full"
			}
			overview["battery"] = map[string]any{
				"volts":         batt.BatteryVolts,
				"level":         batt.BatteryLevel,
				"status":        statusLabel,
				"is_charging":   batt.IsCharging,
				"is_on_charger": batt.IsOnChargerPlatform,
			}
		}
		if ver, verr := robot.Conn.VersionState(ctx, &vectorpb.VersionStateRequest{}); verr == nil && ver != nil {
			overview["os_version"] = ver.OsVersion
		}
		if jresp, jerr := robot.Conn.PullJdocs(ctx, &vectorpb.PullJdocsRequest{
			JdocTypes: []vectorpb.JdocType{vectorpb.JdocType_ROBOT_SETTINGS},
		}); jerr == nil && jresp != nil && len(jresp.NamedJdocs) > 0 && jresp.NamedJdocs[0].Doc != nil {
			jdocJSON := jresp.NamedJdocs[0].Doc.JsonDoc
			var settings map[string]any
			if json.Unmarshal([]byte(jdocJSON), &settings) == nil {
				if mv, exists := settings["master_volume"]; exists {
					if f, ok := mv.(float64); ok {
						lvl := int(f)
						labels := []string{"Mute", "Low", "Med-Low", "Medium", "Med-High", "High"}
						label := fmt.Sprintf("Level %d", lvl)
						if lvl >= 0 && lvl < len(labels) {
							label = labels[lvl]
						}
						overview["volume"] = map[string]any{
							"level": lvl,
							"label": label,
						}
					}
				}
			}
		}
	}

	// 2. WireOS :8888 / :8889 live consolevars
	cvars := map[string]any{}
	if v, ok := fetchConsoleVar(ctx, httpClient, ip, 8888, "RainbowEyes_StepDelayMs"); ok {
		if n, err := strconv.Atoi(v); err == nil {
			cvars["RainbowEyes_StepDelayMs"] = n
		} else {
			cvars["RainbowEyes_StepDelayMs"] = v
		}
	}
	if v, ok := fetchConsoleVar(ctx, httpClient, ip, 8888, "CustomTriggers_AutoFaceGreet"); ok {
		cvars["CustomTriggers_AutoFaceGreet"] = (v == "1" || strings.EqualFold(v, "true"))
		overview["has_custom_triggers"] = true
	} else {
		overview["has_custom_triggers"] = false
	}
	if v, ok := fetchConsoleVar(ctx, httpClient, ip, 8888, "CustomTriggers_FaceGreetCooldownSec"); ok {
		if n, err := strconv.Atoi(v); err == nil {
			cvars["CustomTriggers_FaceGreetCooldownSec"] = n
		}
	}
	if v, ok := fetchConsoleVar(ctx, httpClient, ip, 8888, "Audio_SfxVolumePct"); ok {
		if n, err := strconv.Atoi(v); err == nil {
			cvars["Audio_SfxVolumePct"] = n
		}
	}
	if v, ok := fetchConsoleVar(ctx, httpClient, ip, 8888, "Audio_ProceduralVolumePct"); ok {
		if n, err := strconv.Atoi(v); err == nil {
			cvars["Audio_ProceduralVolumePct"] = n
		}
	}
	if v, ok := fetchConsoleVar(ctx, httpClient, ip, 8889, "ProcFace_CustomEyes"); ok {
		cvars["ProcFace_CustomEyes"] = (v == "1" || strings.EqualFold(v, "true"))
	}
	if v, ok := fetchConsoleVar(ctx, httpClient, ip, 8889, "ProcFace_FlavorOfGay"); ok {
		cvars["ProcFace_FlavorOfGay"] = v
	}
	if v, ok := fetchConsoleVar(ctx, httpClient, ip, 8889, "VoicePitch"); ok {
		if n, err := strconv.Atoi(v); err == nil {
			cvars["VoicePitch"] = n
		}
	}
	overview["consolevars"] = cvars

	// 2b. Fallback master speaker volume from cached vic.RobotSettings jdoc if PullJdocs unavailable
	if _, hasVol := overview["volume"]; !hasVol {
		if jdoc, ok := vars.GetJdoc("vic:"+serial, "vic.RobotSettings"); ok && jdoc.JsonDoc != "" {
			var settings map[string]any
			if json.Unmarshal([]byte(jdoc.JsonDoc), &settings) == nil {
				if mv, exists := settings["master_volume"]; exists {
					if f, ok := mv.(float64); ok {
						lvl := int(f)
						labels := []string{"Mute", "Low", "Med-Low", "Medium", "Med-High", "High"}
						label := fmt.Sprintf("Level %d", lvl)
						if lvl >= 0 && lvl < len(labels) {
							label = labels[lvl]
						}
						overview["volume"] = map[string]any{
							"level": lvl,
							"label": label,
						}
					}
				}
			}
		}
	}

	// 3. Whisper Metal server health
	if req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://127.0.0.1:8178/health", nil); err == nil {
		if resp, err := httpClient.Do(req); err == nil {
			resp.Body.Close()
			if resp.StatusCode < 400 {
				overview["whisper_online"] = true
			}
		}
	}

	// 4. Local TTS, Agent Router, Memory, Vision
	ttsCfg := wirepod_ttr.GetTTSConfig()
	if ttsCfg.APIKey != "" {
		ttsCfg.APIKey = "<redacted>"
	}
	overview["tts_config"] = ttsCfg
	overview["agent_config"] = wirepod_ttr.GetAgentRouterConfig()
	overview["home_assistant"] = wirepod_ttr.GetHomeAssistantConfigRedacted()
	know := vars.Config().Knowledge
	overview["active_llm"] = map[string]any{
		"endpoint": know.Endpoint,
		"model":    know.Model,
	}
	memories := wirepod_ttr.ListMemoryFacts(serial, "")
	overview["memory_count"] = len(memories)
	if st, err := os.Stat(wirepod_ttr.LastVisionImagePath()); err == nil && st.Size() > 0 {
		overview["has_last_vision"] = true
		overview["last_vision_mtime"] = st.ModTime().Format(time.RFC3339)
	}

	_ = json.NewEncoder(w).Encode(overview)
}

func handleModsTrigger(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "POST required", http.StatusMethodNotAllowed)
		return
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
	serial, ip, err := resolveRobotTarget(req.Serial)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	action := strings.ToLower(strings.TrimSpace(req.Action))
	var funcName, args string
	switch action {
	case "alert":
		if req.Level < 0 {
			req.Level = 0
		}
		if req.Level > 2 {
			req.Level = 2
		}
		msg := escapeConsoleStringArg(req.Message)
		if msg == "" {
			msg = "Heads up! You have an alert."
		}
		funcName = "TriggerAlert"
		args = fmt.Sprintf(`%d %s`, req.Level, msg)
	case "desk_checkin", "checkin":
		msg := escapeConsoleStringArg(req.Message)
		if msg == "" {
			msg = "Hey_there!_Just_checking_in."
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
		args = ""
	default:
		http.Error(w, fmt.Sprintf("unknown trigger action %q (use alert, desk_checkin, party, stop)", req.Action), http.StatusBadRequest)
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
		"serial":         serial,
		"action":         action,
		"func":           funcName,
		"robot_response": out,
	})
}

func handleModsConsoleVar(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "POST required", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		Serial      string `json:"serial"`
		Key         string `json:"key"`
		Value       string `json:"value"`
		FaceOverlay string `json:"face_overlay"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "invalid json: "+err.Error(), http.StatusBadRequest)
		return
	}
	_, ip, err := resolveRobotTarget(req.Serial)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 6*time.Second)
	defer cancel()
	client := &http.Client{Timeout: 5 * time.Second}
	w.Header().Set("Content-Type", "application/json")

	if req.FaceOverlay != "" {
		ov := strings.ToLower(strings.TrimSpace(req.FaceOverlay))
		if ov == "off" {
			out, err := setConsoleVarHTTP(ctx, client, ip, 8889, "ProcFace_CustomEyes", "0")
			if err != nil {
				w.WriteHeader(http.StatusBadGateway)
				_ = json.NewEncoder(w).Encode(map[string]any{"error": err.Error()})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"status": "ok", "face_overlay": "off", "robot_response": out})
			return
		}
		overlayEnum := map[string]string{"frog": "5", "all": "6", "galaxy": "7", "custom": "8"}
		idx, ok := overlayEnum[ov]
		if !ok {
			http.Error(w, "invalid face_overlay (use off, galaxy, frog, all, custom)", http.StatusBadRequest)
			return
		}
		if _, err := setConsoleVarHTTP(ctx, client, ip, 8889, "ProcFace_CustomEyes", "1"); err != nil {
			w.WriteHeader(http.StatusBadGateway)
			_ = json.NewEncoder(w).Encode(map[string]any{"error": err.Error()})
			return
		}
		if _, err := setConsoleVarHTTP(ctx, client, ip, 8889, "ProcFace_FlavorOfGay", idx); err != nil {
			w.WriteHeader(http.StatusBadGateway)
			_ = json.NewEncoder(w).Encode(map[string]any{"error": err.Error()})
			return
		}
		out, err := callConsoleFuncHTTP(ctx, client, ip, 8889, "LOOK_LoadFaceOverlay", "")
		if err != nil {
			w.WriteHeader(http.StatusBadGateway)
			_ = json.NewEncoder(w).Encode(map[string]any{"error": err.Error()})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"status": "ok", "face_overlay": ov, "robot_response": out})
		return
	}

	allowed8888 := map[string]bool{
		"RainbowEyes_StepDelayMs":             true,
		"CustomTriggers_AutoFaceGreet":        true,
		"CustomTriggers_FaceGreetCooldownSec": true,
		"Audio_SfxVolumePct":                  true,
		"Audio_ProceduralVolumePct":           true,
	}
	allowed8889 := map[string]bool{
		"VoicePitch": true,
	}
	port := 8888
	if allowed8889[req.Key] {
		port = 8889
	} else if !allowed8888[req.Key] {
		http.Error(w, fmt.Sprintf("consolevar %q is not in VectorMods allowlist", req.Key), http.StatusBadRequest)
		return
	}
	val := strings.TrimSpace(req.Value)
	out, err := setConsoleVarHTTP(ctx, client, ip, port, req.Key, val)
	if err != nil {
		w.WriteHeader(http.StatusBadGateway)
		_ = json.NewEncoder(w).Encode(map[string]any{"error": err.Error()})
		return
	}
	_ = json.NewEncoder(w).Encode(map[string]any{"status": "ok", "key": req.Key, "value": out})
}
