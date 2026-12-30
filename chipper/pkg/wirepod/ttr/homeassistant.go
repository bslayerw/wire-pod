package wirepod_ttr

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

const defaultHAURL = "http://homeass.home.arpa"

// HomeAssistantConfig holds local connection settings for Home Assistant.
// Secrets are kept out of git in the runtime directory (0600) or via env vars.
type HomeAssistantConfig struct {
	URL           string `json:"url"`
	Token         string `json:"token,omitempty"`
	WebhookSecret string `json:"webhook_secret,omitempty"`
}

// HomeAssistantEntitySummary is a compact representation of an HA entity state.
type HomeAssistantEntitySummary struct {
	EntityID     string         `json:"entity_id"`
	Domain       string         `json:"domain"`
	FriendlyName string         `json:"friendly_name"`
	State        string         `json:"state"`
	Attributes   map[string]any `json:"attributes,omitempty"`
}

var (
	haCfgMu sync.RWMutex
	haCfg   HomeAssistantConfig
	haLoaded bool
)

func haConfigPath() string {
	if p := strings.TrimSpace(os.Getenv("WIRE_POD_HA_CONFIG_PATH")); p != "" {
		return p
	}
	return "./homeAssistantConfig.json"
}

func loadHAConfigLocked() HomeAssistantConfig {
	if haLoaded {
		return haCfg
	}
	cfg := HomeAssistantConfig{URL: defaultHAURL}
	if b, err := os.ReadFile(haConfigPath()); err == nil {
		_ = json.Unmarshal(b, &cfg)
	}
	if strings.TrimSpace(cfg.URL) == "" {
		if envURL := strings.TrimSpace(os.Getenv("HOME_ASSISTANT_URL")); envURL != "" {
			cfg.URL = envURL
		} else {
			cfg.URL = defaultHAURL
		}
	}
	cfg.URL = strings.TrimRight(strings.TrimSpace(cfg.URL), "/")
	if strings.TrimSpace(cfg.Token) == "" {
		cfg.Token = strings.TrimSpace(os.Getenv("HOME_ASSISTANT_TOKEN"))
	}
	if strings.TrimSpace(cfg.WebhookSecret) == "" {
		cfg.WebhookSecret = strings.TrimSpace(os.Getenv("VECTOR_HA_WEBHOOK_SECRET"))
	}
	haCfg = cfg
	haLoaded = true
	return haCfg
}

// GetHomeAssistantConfig returns the current HA config (including live token for internal calls).
func GetHomeAssistantConfig() HomeAssistantConfig {
	haCfgMu.Lock()
	defer haCfgMu.Unlock()
	return loadHAConfigLocked()
}

// GetHomeAssistantConfigRedacted returns safe config metadata without exposing secrets.
func GetHomeAssistantConfigRedacted() map[string]any {
	cfg := GetHomeAssistantConfig()
	return map[string]any{
		"url":                cfg.URL,
		"configured":         cfg.Token != "",
		"has_webhook_secret": cfg.WebhookSecret != "",
	}
}

// SetHomeAssistantConfig persists updated HA config atomically with 0600 permissions.
// Empty token or webhook_secret fields preserve existing saved values unless clear flags are used.
func SetHomeAssistantConfig(update HomeAssistantConfig, clearToken, clearWebhookSecret bool) (HomeAssistantConfig, error) {
	haCfgMu.Lock()
	defer haCfgMu.Unlock()
	cur := loadHAConfigLocked()

	if u := strings.TrimRight(strings.TrimSpace(update.URL), "/"); u != "" {
		if !strings.HasPrefix(u, "http://") && !strings.HasPrefix(u, "https://") {
			return cur, fmt.Errorf("Home Assistant URL must start with http:// or https://")
		}
		cur.URL = u
	}
	if clearToken {
		cur.Token = ""
	} else if t := strings.TrimSpace(update.Token); t != "" && t != "<redacted>" {
		cur.Token = t
	}
	if clearWebhookSecret {
		cur.WebhookSecret = ""
	} else if s := strings.TrimSpace(update.WebhookSecret); s != "" && s != "<redacted>" {
		cur.WebhookSecret = s
	}

	p := haConfigPath()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return cur, err
	}
	b, err := json.MarshalIndent(cur, "", "  ")
	if err != nil {
		return cur, err
	}
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return cur, err
	}
	if err := os.Rename(tmp, p); err != nil {
		return cur, err
	}
	haCfg = cur
	haLoaded = true
	return cur, nil
}

func haHTTPRequest(ctx context.Context, method, path string, body any) ([]byte, int, error) {
	cfg := GetHomeAssistantConfig()
	if cfg.Token == "" {
		return nil, 0, fmt.Errorf("Home Assistant token is not configured (set it in Vector Mods Dashboard or HOME_ASSISTANT_TOKEN)")
	}
	var reader io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return nil, 0, err
		}
		reader = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, cfg.URL+path, reader)
	if err != nil {
		return nil, 0, err
	}
	req.Header.Set("Authorization", "Bearer "+cfg.Token)
	req.Header.Set("Content-Type", "application/json")
	client := &http.Client{Timeout: 7 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return nil, 0, err
	}
	defer resp.Body.Close()
	respBytes, err := io.ReadAll(io.LimitReader(resp.Body, 4*1024*1024))
	if err != nil {
		return nil, resp.StatusCode, err
	}
	if resp.StatusCode >= 300 {
		return respBytes, resp.StatusCode, fmt.Errorf("Home Assistant HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(respBytes)))
	}
	return respBytes, resp.StatusCode, nil
}

// HATestConnection verifies the HA URL & Bearer token and returns status + entity count.
func HATestConnection(ctx context.Context) (map[string]any, error) {
	b, _, err := haHTTPRequest(ctx, http.MethodGet, "/api/", nil)
	if err != nil {
		return nil, err
	}
	var apiResp map[string]any
	_ = json.Unmarshal(b, &apiResp)
	states, err := HAListEntities(ctx, "", "", 500)
	if err != nil {
		return map[string]any{"status": "ok", "message": apiResp["message"]}, nil
	}
	return map[string]any{
		"status":                "ok",
		"message":               apiResp["message"],
		"controllable_entities": len(states),
	}, nil
}

var defaultHADomains = map[string]bool{
	"light":         true,
	"switch":        true,
	"cover":         true,
	"vacuum":        true,
	"media_player":  true,
	"climate":       true,
	"fan":           true,
	"lock":          true,
	"scene":         true,
	"script":        true,
	"input_boolean": true,
}

func filterUsefulHAAttrs(attrs map[string]any) map[string]any {
	keep := []string{
		"brightness", "current_position", "battery", "battery_level",
		"temperature", "current_temperature", "hvac_action", "volume_level",
		"media_title", "source", "device_class", "unit_of_measurement",
	}
	out := map[string]any{}
	for _, k := range keep {
		if v, ok := attrs[k]; ok && v != nil {
			out[k] = v
		}
	}
	return out
}

// HAListEntities fetches and filters Home Assistant entities.
func HAListEntities(ctx context.Context, domainFilter, query string, maxResults int) ([]HomeAssistantEntitySummary, error) {
	if maxResults <= 0 {
		maxResults = 40
	}
	b, _, err := haHTTPRequest(ctx, http.MethodGet, "/api/states", nil)
	if err != nil {
		return nil, err
	}
	var raw []struct {
		EntityID   string         `json:"entity_id"`
		State      string         `json:"state"`
		Attributes map[string]any `json:"attributes"`
	}
	if err := json.Unmarshal(b, &raw); err != nil {
		return nil, err
	}
	domFilter := strings.ToLower(strings.TrimSpace(domainFilter))
	q := strings.ToLower(strings.TrimSpace(query))

	var out []HomeAssistantEntitySummary
	for _, item := range raw {
		parts := strings.SplitN(item.EntityID, ".", 2)
		if len(parts) != 2 {
			continue
		}
		dom := strings.ToLower(parts[0])
		if domFilter != "" && domFilter != "all" {
			if dom != domFilter {
				continue
			}
		} else if domFilter == "" && q == "" {
			if !defaultHADomains[dom] {
				continue
			}
		}
		fname, _ := item.Attributes["friendly_name"].(string)
		if q != "" {
			hay := strings.ToLower(item.EntityID + " " + fname)
			if !strings.Contains(hay, q) {
				continue
			}
		}
		out = append(out, HomeAssistantEntitySummary{
			EntityID:     item.EntityID,
			Domain:       dom,
			FriendlyName: fname,
			State:        item.State,
			Attributes:   filterUsefulHAAttrs(item.Attributes),
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].EntityID < out[j].EntityID })
	if len(out) > maxResults {
		out = out[:maxResults]
	}
	return out, nil
}

// HAGetState fetches a single Home Assistant entity's state and key attributes.
func HAGetState(ctx context.Context, entityID string) (*HomeAssistantEntitySummary, error) {
	entityID = strings.TrimSpace(entityID)
	if entityID == "" || !strings.Contains(entityID, ".") {
		return nil, fmt.Errorf("invalid entity_id %q", entityID)
	}
	b, _, err := haHTTPRequest(ctx, http.MethodGet, "/api/states/"+entityID, nil)
	if err != nil {
		return nil, err
	}
	var raw struct {
		EntityID   string         `json:"entity_id"`
		State      string         `json:"state"`
		Attributes map[string]any `json:"attributes"`
	}
	if err := json.Unmarshal(b, &raw); err != nil {
		return nil, err
	}
	fname, _ := raw.Attributes["friendly_name"].(string)
	dom := strings.SplitN(raw.EntityID, ".", 2)[0]
	return &HomeAssistantEntitySummary{
		EntityID:     raw.EntityID,
		Domain:       dom,
		FriendlyName: fname,
		State:        raw.State,
		Attributes:   filterUsefulHAAttrs(raw.Attributes),
	}, nil
}

// HACallService executes a Home Assistant service call (e.g., light/turn_on, cover/open_cover).
func HACallService(ctx context.Context, domain, service, entityID string, data map[string]any) (map[string]any, error) {
	domain = strings.ToLower(strings.TrimSpace(domain))
	service = strings.ToLower(strings.TrimSpace(service))
	entityID = strings.TrimSpace(entityID)
	if domain == "" && strings.Contains(entityID, ".") {
		domain = strings.SplitN(entityID, ".", 2)[0]
	}
	if domain == "" || service == "" {
		return nil, fmt.Errorf("domain and service are required")
	}
	payload := map[string]any{}
	for k, v := range data {
		payload[k] = v
	}
	if entityID != "" {
		payload["entity_id"] = entityID
	}
	_, _, err := haHTTPRequest(ctx, http.MethodPost, fmt.Sprintf("/api/services/%s/%s", domain, service), payload)
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"status":    "ok",
		"domain":    domain,
		"service":   service,
		"entity_id": entityID,
	}, nil
}

// ResolveHAAction maps friendly action verbs to the proper HA domain & service call.
func ResolveHAAction(entityID, action string, position, brightnessPct *int) (string, string, map[string]any, error) {
	entityID = strings.TrimSpace(entityID)
	if !strings.Contains(entityID, ".") {
		return "", "", nil, fmt.Errorf("entity_id must look like domain.name (got %q)", entityID)
	}
	dom := strings.ToLower(strings.SplitN(entityID, ".", 2)[0])
	act := strings.ToLower(strings.TrimSpace(action))
	data := map[string]any{}

	switch act {
	case "turn_on", "on":
		if dom == "cover" {
			return dom, "open_cover", data, nil
		}
		if dom == "vacuum" {
			return dom, "start", data, nil
		}
		if brightnessPct != nil && dom == "light" {
			bp := *brightnessPct
			if bp < 0 {
				bp = 0
			}
			if bp > 100 {
				bp = 100
			}
			data["brightness_pct"] = bp
		}
		return dom, "turn_on", data, nil
	case "turn_off", "off":
		if dom == "cover" {
			return dom, "close_cover", data, nil
		}
		if dom == "vacuum" {
			return dom, "return_to_base", data, nil
		}
		return dom, "turn_off", data, nil
	case "toggle":
		return dom, "toggle", data, nil
	case "open", "open_cover":
		return "cover", "open_cover", data, nil
	case "close", "close_cover":
		return "cover", "close_cover", data, nil
	case "stop", "stop_cover":
		if dom == "vacuum" {
			return "vacuum", "stop", data, nil
		}
		return "cover", "stop_cover", data, nil
	case "set_position", "set_cover_position":
		if position == nil {
			return "", "", nil, fmt.Errorf("position (0-100) is required for set_position")
		}
		pos := *position
		if pos < 0 {
			pos = 0
		}
		if pos > 100 {
			pos = 100
		}
		data["position"] = pos
		return "cover", "set_cover_position", data, nil
	case "start":
		return dom, "start", data, nil
	case "pause":
		return dom, "pause", data, nil
	case "return_to_base", "dock":
		return "vacuum", "return_to_base", data, nil
	default:
		if act == "" {
			return "", "", nil, fmt.Errorf("action is required")
		}
		return dom, act, data, nil
	}
}
