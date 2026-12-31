package wirepod_ttr

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"

	"github.com/kercre123/wire-pod/chipper/pkg/vars"
	"github.com/sashabaranov/go-openai"
)

const agentRouterFilename = "./agentRouter.json"

// ModelProfile configures a model endpoint, reasoning effort, and sampling params for a routing tier.
type ModelProfile struct {
	Name            string  `json:"name"`
	Endpoint        string  `json:"endpoint,omitempty"`
	Model           string  `json:"model,omitempty"`
	APIKeyEnv       string  `json:"api_key_env,omitempty"`
	ReasoningEffort string  `json:"reasoning_effort,omitempty"`
	Temperature     float32 `json:"temperature,omitempty"`
	MaxTokens       int     `json:"max_tokens,omitempty"`
}

// AgentRouterConfig defines routing rules and named model profiles.
type AgentRouterConfig struct {
	DefaultProfile string                  `json:"default_profile"`
	DeepKeywords   []string                `json:"deep_keywords"`
	Profiles       map[string]ModelProfile `json:"profiles"`
}

var (
	routerMu     sync.RWMutex
	routerLoaded bool
	routerCfg    = defaultRouterConfig()
)

func defaultRouterConfig() AgentRouterConfig {
	return AgentRouterConfig{
		DefaultProfile: "fast",
		DeepKeywords: []string{
			"explain in detail",
			"think carefully",
			"step by step",
			"analyze",
			"compare",
			"pros and cons",
			"deep dive",
			"solve this",
			"calculate",
			"debug",
		},
		Profiles: map[string]ModelProfile{
			"fast": {
				Name:            "fast",
				ReasoningEffort: "low",
				Temperature:     0,
				MaxTokens:       512,
			},
			"deep": {
				Name:            "deep",
				ReasoningEffort: "high",
				Temperature:     0,
				MaxTokens:       1536,
			},
			"vision": {
				Name:            "vision",
				ReasoningEffort: "low",
				Temperature:     0,
				MaxTokens:       512,
			},
		},
	}
}

func loadRouterConfigLocked() {
	if routerLoaded {
		return
	}
	routerLoaded = true
	if raw, err := os.ReadFile(agentRouterFilename); err == nil {
		var disk AgentRouterConfig
		if json.Unmarshal(raw, &disk) == nil {
			mergeRouterConfig(&routerCfg, disk)
		}
	}
}

func mergeRouterConfig(dst *AgentRouterConfig, src AgentRouterConfig) {
	if p := strings.TrimSpace(src.DefaultProfile); p != "" {
		dst.DefaultProfile = p
	}
	if len(src.DeepKeywords) > 0 {
		dst.DeepKeywords = src.DeepKeywords
	}
	if dst.Profiles == nil {
		dst.Profiles = map[string]ModelProfile{}
	}
	for k, v := range src.Profiles {
		name := strings.TrimSpace(k)
		if name == "" {
			name = strings.TrimSpace(v.Name)
		}
		if name == "" {
			continue
		}
		v.Name = name
		dst.Profiles[name] = v
	}
}

// GetAgentRouterConfig returns a deep copy of the active router configuration.
func GetAgentRouterConfig() AgentRouterConfig {
	routerMu.Lock()
	defer routerMu.Unlock()
	loadRouterConfigLocked()
	cp := routerCfg
	cp.DeepKeywords = append([]string(nil), routerCfg.DeepKeywords...)
	cp.Profiles = make(map[string]ModelProfile, len(routerCfg.Profiles))
	for k, v := range routerCfg.Profiles {
		cp.Profiles[k] = v
	}
	return cp
}

// SetAgentRouterConfig merges and persists router configuration updates.
func SetAgentRouterConfig(update AgentRouterConfig) (AgentRouterConfig, error) {
	routerMu.Lock()
	defer routerMu.Unlock()
	loadRouterConfigLocked()
	next := routerCfg
	next.Profiles = make(map[string]ModelProfile, len(routerCfg.Profiles))
	for k, v := range routerCfg.Profiles {
		next.Profiles[k] = v
	}
	mergeRouterConfig(&next, update)
	if _, ok := next.Profiles[next.DefaultProfile]; !ok {
		return routerCfg, fmt.Errorf("default_profile %q not found in profiles", next.DefaultProfile)
	}
	routerCfg = next
	if raw, err := json.MarshalIndent(routerCfg, "", "  "); err == nil {
		_ = vars.WriteFileAtomic(agentRouterFilename, raw, 0600)
	}
	return GetAgentRouterConfigLocked(), nil
}

func GetAgentRouterConfigLocked() AgentRouterConfig {
	cp := routerCfg
	cp.DeepKeywords = append([]string(nil), routerCfg.DeepKeywords...)
	cp.Profiles = make(map[string]ModelProfile, len(routerCfg.Profiles))
	for k, v := range routerCfg.Profiles {
		cp.Profiles[k] = v
	}
	return cp
}

// NormalizeReasoningEffort maps UI sentinel values ("server", "default") to "" so
// OpenAI-compatible servers (e.g. Splash on ae.local) apply their own configured default.
func NormalizeReasoningEffort(effort string) string {
	e := strings.ToLower(strings.TrimSpace(effort))
	if e == "" || e == "server" || e == "default" {
		return ""
	}
	return e
}

// ResetAgentRouterToServerDefaults clears custom per-profile endpoints, models, sampling overrides,
// and reasoning_effort overrides so the active LLM server's native defaults apply.
func ResetAgentRouterToServerDefaults() (AgentRouterConfig, error) {
	routerMu.Lock()
	defer routerMu.Unlock()
	loadRouterConfigLocked()
	next := defaultRouterConfig()
	next.Profiles = map[string]ModelProfile{
		"fast": {
			Name:            "fast",
			ReasoningEffort: "",
			Temperature:     0,
			MaxTokens:       512,
		},
		"deep": {
			Name:            "deep",
			ReasoningEffort: "",
			Temperature:     0,
			MaxTokens:       1536,
		},
		"vision": {
			Name:            "vision",
			ReasoningEffort: "",
			Temperature:     0,
			MaxTokens:       512,
		},
	}
	routerCfg = next
	if raw, err := json.MarshalIndent(routerCfg, "", "  "); err == nil {
		_ = vars.WriteFileAtomic(agentRouterFilename, raw, 0600)
	}
	return GetAgentRouterConfigLocked(), nil
}

// SelectModelProfile chooses the best ModelProfile for a prompt, optional explicit override, and vision flag.
func SelectModelProfile(cfg AgentRouterConfig, prompt, overrideProfile string, hasImage bool) ModelProfile {
	pick := func(name string) (ModelProfile, bool) {
		p, ok := cfg.Profiles[name]
		if ok && p.Name == "" {
			p.Name = name
		}
		return p, ok
	}

	if ov := strings.TrimSpace(overrideProfile); ov != "" {
		if p, ok := pick(ov); ok {
			return p
		}
	}

	if hasImage {
		if p, ok := pick("vision"); ok {
			return p
		}
	}

	lower := strings.ToLower(strings.TrimSpace(prompt))
	for _, kw := range cfg.DeepKeywords {
		kw = strings.ToLower(strings.TrimSpace(kw))
		if kw != "" && strings.Contains(lower, kw) {
			if p, ok := pick("deep"); ok {
				return p
			}
		}
	}

	if p, ok := pick(cfg.DefaultProfile); ok {
		return p
	}
	if p, ok := pick("fast"); ok {
		return p
	}
	return ModelProfile{Name: "fast", ReasoningEffort: "low", Temperature: 0.7, MaxTokens: 512}
}

// newClientForProfile creates an OpenAI-compatible client and resolved model ID for a ModelProfile.
func newClientForProfile(profile ModelProfile) (*openai.Client, string, error) {
	knowledge := vars.Config().Knowledge

	model := strings.TrimSpace(profile.Model)
	if model == "" {
		model = resolveAgentModel()
	}
	if model == "" {
		return nil, "", errors.New("no model configured for agent profile " + profile.Name)
	}

	endpoint := strings.TrimSpace(profile.Endpoint)
	apiKey := ""
	if profile.APIKeyEnv != "" {
		apiKey = strings.TrimSpace(os.Getenv(profile.APIKeyEnv))
	}

	if endpoint != "" {
		conf := openai.DefaultConfig(apiKey)
		conf.BaseURL = endpoint
		return openai.NewClientWithConfig(conf), model, nil
	}

	if apiKey != "" {
		conf := openai.DefaultConfig(apiKey)
		if knowledge.Provider == "custom" && knowledge.Endpoint != "" {
			conf.BaseURL = knowledge.Endpoint
		}
		return openai.NewClientWithConfig(conf), model, nil
	}

	cl, err := newLLMClient("meta-llama/Llama-3-70b-chat-hf")
	if err != nil {
		return nil, "", err
	}
	return cl, model, nil
}
