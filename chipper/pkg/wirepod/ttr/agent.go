package wirepod_ttr

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/fforchino/vector-go-sdk/pkg/vectorpb"
	"github.com/kercre123/wire-pod/chipper/pkg/botconn"
	"github.com/kercre123/wire-pod/chipper/pkg/logger"
	"github.com/kercre123/wire-pod/chipper/pkg/vars"
	"github.com/sashabaranov/go-openai"
)

const (
	agentMaxToolTurns  = 4
	agentToolTimeout   = 25 * time.Second
	agentTotalTimeout  = 50 * time.Second
	defaultAgentPrompt = "You are Vector, a playful, expressive desk companion robot running WireOS. Keep spoken replies concise (1-3 short sentences), natural for text-to-speech, with no markdown, lists, emojis, or special symbols. When the user asks you to physically act, change your eyes/volume, or check your status, use the provided tools and then summarize naturally."
)

// ToolCallRecord logs each tool invocation performed by the embodied agent.
type ToolCallRecord struct {
	Name       string `json:"name"`
	Arguments  string `json:"arguments"`
	Result     string `json:"result,omitempty"`
	Error      string `json:"error,omitempty"`
	DurationMs int64  `json:"duration_ms"`
}

// AgentResult captures the outcome of a single embodied agent run.
type AgentResult struct {
	ResponseText    string           `json:"response_text"`
	ToolCalls       []ToolCallRecord `json:"tool_calls,omitempty"`
	Model           string           `json:"model"`
	Profile         string           `json:"profile,omitempty"`
	ReasoningEffort string           `json:"reasoning_effort,omitempty"`
	Turns           int              `json:"turns"`
	LatencyMs       int64            `json:"latency_ms"`
}

func resolveAgentModel() string {
	cfg := vars.Config().Knowledge
	if cfg.Provider == "openai" {
		if m := strings.TrimSpace(cfg.Model); m != "" {
			return m
		}
		return openai.GPT4oMini
	}
	return strings.TrimSpace(cfg.Model)
}

func buildAgentSystemPrompt(esn string, isKG bool) string {
	base := strings.TrimSpace(vars.Config().Knowledge.OpenAIPrompt)
	if base == "" {
		base = defaultAgentPrompt
	}
	var sb strings.Builder
	sb.WriteString(base)
	sb.WriteString("\n\n")
	sb.WriteString("You are embodied on an Anki Vector robot running WireOS. User input comes from speech-to-text, so reply in plain spoken English (1 to 3 concise sentences). Never use markdown, bullet lists, emojis, or special symbols like & ^ * # @. Use your function tools whenever the user asks you to change eyes, play animations, move your head/lift/body, adjust volume, switch voice, check battery/status, trigger a behavior, look at something through your camera (call look_and_see!), or remember/forget persistent facts. Do not fabricate sensor, battery, or visual observations; always call the corresponding tool first.")
	if isKG && vars.Config().Knowledge.SaveChat {
		sb.WriteString(" You are in conversation mode; keep replies warm and concise.")
	}
	if memBlock := FormatMemoriesForPrompt(esn); memBlock != "" {
		sb.WriteString(memBlock)
	}
	return sb.String()
}

// RunEmbodiedAgent executes a bounded OpenAI tool-calling loop using the default fast profile settings.
func RunEmbodiedAgent(
	ctx context.Context,
	client *openai.Client,
	model string,
	esn string,
	prompt string,
	isKG bool,
	ctrl RobotController,
	tools []AgentTool,
) (AgentResult, error) {
	return RunEmbodiedAgentWithProfile(ctx, client, model, ModelProfile{
		Name:            "fast",
		ReasoningEffort: "low",
		Temperature:     0,
		MaxTokens:       1024,
	}, esn, prompt, isKG, ctrl, tools)
}

// RunEmbodiedAgentWithProfile executes a bounded OpenAI tool-calling loop with explicit profile settings.
func RunEmbodiedAgentWithProfile(
	ctx context.Context,
	client *openai.Client,
	model string,
	profile ModelProfile,
	esn string,
	prompt string,
	isKG bool,
	ctrl RobotController,
	tools []AgentTool,
) (AgentResult, error) {
	started := time.Now()
	res := AgentResult{
		Model:           model,
		Profile:         profile.Name,
		ReasoningEffort: profile.ReasoningEffort,
	}

	if strings.TrimSpace(prompt) == "" {
		return res, errors.New("empty prompt")
	}

	toolIndex := make(map[string]AgentTool, len(tools))
	toolDefs := make([]openai.Tool, 0, len(tools))
	for _, t := range tools {
		if t.Definition.Function == nil {
			continue
		}
		toolIndex[t.Definition.Function.Name] = t
		toolDefs = append(toolDefs, t.Definition)
	}

	messages := []openai.ChatCompletionMessage{
		{
			Role:    openai.ChatMessageRoleSystem,
			Content: buildAgentSystemPrompt(esn, isKG),
		},
	}
	if vars.Config().Knowledge.SaveChat && esn != "" {
		rchat := vars.GetRememberedChat(esn)
		messages = append(messages, rchat.Chats...)
	}
	userMsg := openai.ChatCompletionMessage{
		Role:    openai.ChatMessageRoleUser,
		Content: prompt,
	}
	messages = append(messages, userMsg)

	maxTokens := profile.MaxTokens
	if maxTokens <= 0 {
		maxTokens = 1024
	}
	// Leave Temperature at 0 when unset so server-side sampling defaults (e.g. Splash --sampling-default) apply.
	temp := profile.Temperature
	if temp < 0 {
		temp = 0
	}
	effort := NormalizeReasoningEffort(profile.ReasoningEffort)
	res.ReasoningEffort = effort

	var finalText string
	for turn := 1; turn <= agentMaxToolTurns+1; turn++ {
		if ctx.Err() != nil {
			res.LatencyMs = time.Since(started).Milliseconds()
			return res, ctx.Err()
		}
		res.Turns = turn

		req := openai.ChatCompletionRequest{
			Model:               model,
			Messages:            messages,
			MaxCompletionTokens: maxTokens,
			Temperature:         temp,
			ReasoningEffort:     effort,
		}
		if turn <= agentMaxToolTurns && len(toolDefs) > 0 {
			req.Tools = toolDefs
			req.ToolChoice = "auto"
		}

		resp, err := client.CreateChatCompletion(ctx, req)
		if err != nil {
			res.LatencyMs = time.Since(started).Milliseconds()
			return res, err
		}
		if len(resp.Choices) == 0 {
			res.LatencyMs = time.Since(started).Milliseconds()
			return res, errors.New("llm returned no choices")
		}

		msg := resp.Choices[0].Message
		if len(msg.ToolCalls) == 0 || turn > agentMaxToolTurns {
			finalText = strings.TrimSpace(removeSpecialCharacters(msg.Content))
			break
		}

		// Record assistant message with requested tool calls
		messages = append(messages, msg)

		for _, tc := range msg.ToolCalls {
			toolStart := time.Now()
			rec := ToolCallRecord{
				Name:      tc.Function.Name,
				Arguments: tc.Function.Arguments,
			}

			var toolOutput string
			tool, ok := toolIndex[tc.Function.Name]
			if !ok {
				rec.Error = fmt.Sprintf("unknown tool %q", tc.Function.Name)
				toolOutput = fmt.Sprintf(`{"error":%q}`, rec.Error)
			} else {
				toolCtx, cancelTool := context.WithTimeout(ctx, agentToolTimeout)
				val, execErr := tool.Execute(toolCtx, ctrl, tc.Function.Arguments)
				cancelTool()
				if execErr != nil {
					rec.Error = execErr.Error()
					toolOutput = fmt.Sprintf(`{"error":%q}`, rec.Error)
					logger.Println("Agent tool error (" + tc.Function.Name + "): " + rec.Error)
				} else {
					b, marshalErr := json.Marshal(val)
					if marshalErr != nil {
						toolOutput = `{"status":"ok"}`
					} else {
						toolOutput = string(b)
					}
					rec.Result = toolOutput
					logger.Println("Agent tool ok (" + tc.Function.Name + "): " + toolOutput)
				}
			}
			rec.DurationMs = time.Since(toolStart).Milliseconds()
			res.ToolCalls = append(res.ToolCalls, rec)

			messages = append(messages, openai.ChatCompletionMessage{
				Role:       openai.ChatMessageRoleTool,
				ToolCallID: tc.ID,
				Name:       tc.Function.Name,
				Content:    toolOutput,
			})
		}
	}

	res.ResponseText = finalText
	res.LatencyMs = time.Since(started).Milliseconds()

	if vars.Config().Knowledge.SaveChat && esn != "" && finalText != "" {
		Remember(userMsg, openai.ChatCompletionMessage{
			Role:    openai.ChatMessageRoleAssistant,
			Content: finalText,
		}, esn)
	}
	return res, nil
}

// shouldUseEmbodiedAgent returns true when native OpenAI tool calling should handle KG/IG requests.
func shouldUseEmbodiedAgent() bool {
	k := vars.Config().Knowledge
	if !k.CommandsEnable {
		return false
	}
	return k.Provider == "custom" || k.Provider == "openai"
}

// RunAgentForRobot runs the embodied agent end-to-end against a live robot (used by both voice & HTTP API).
func RunAgentForRobot(parentCtx context.Context, req interface{}, esn, prompt string, isKG, speak bool) (AgentResult, error) {
	return RunAgentForRobotWithProfile(parentCtx, req, esn, prompt, "", isKG, speak)
}

// RunAgentForRobotWithProfile runs the embodied agent with an optional explicit routing profile override.
func RunAgentForRobotWithProfile(parentCtx context.Context, req interface{}, esn, prompt, profileOverride string, isKG, speak bool) (AgentResult, error) {
	ctx, cancel := context.WithTimeout(parentCtx, agentTotalTimeout)
	defer cancel()

	robot, err := botconn.Get(esn)
	if err != nil {
		return AgentResult{}, err
	}
	if _, err := robot.Conn.BatteryState(ctx, &vectorpb.BatteryStateRequest{}); err != nil {
		return AgentResult{}, err
	}

	routerCfg := GetAgentRouterConfig()
	profile := SelectModelProfile(routerCfg, prompt, profileOverride, false)
	client, model, err := newClientForProfile(profile)
	if err != nil {
		return AgentResult{}, err
	}
	ctrl := NewVectorController(robot)
	tools := DefaultAgentTools()

	// For IntentGraph voice requests, acknowledge the intent before assuming behavior control.
	if !isKG && req != nil {
		IntentPass(req, "intent_greeting_hello", prompt, map[string]string{}, false)
		time.Sleep(200 * time.Millisecond)
	}

	start := make(chan bool)
	stop := make(chan bool, 1)
	BControl(robot, ctx, start, stop)

	granted := false
	for range start {
		granted = true
		break
	}
	if !granted {
		return AgentResult{}, errors.New("failed to acquire robot behavior control")
	}
	defer func() {
		time.Sleep(100 * time.Millisecond)
		signalStop(stop)
	}()

	agentCtx, stopAgent := context.WithCancel(ctx)
	defer stopAgent()
	go func() {
		if InterruptKGSimWhenTouchedOrWaked(agentCtx, robot) {
			signalStop(stop)
			stopAgent()
		}
	}()

	result, err := RunEmbodiedAgentWithProfile(agentCtx, client, model, profile, esn, prompt, isKG, ctrl, tools)
	if err != nil {
		logger.Println("Embodied agent error: " + err.Error())
		if speak {
			_ = ctrl.SayText(context.Background(), "Sorry, I had trouble reaching my brain.")
		}
		return result, err
	}

	logger.LogUI(fmt.Sprintf("Agent [%s/%s] (%s, %dms, %d tools) for %s: %s", result.Profile, result.ReasoningEffort, result.Model, result.LatencyMs, len(result.ToolCalls), esn, result.ResponseText))

	if speak && strings.TrimSpace(result.ResponseText) != "" && agentCtx.Err() == nil {
		for _, sentence := range splitSpokenSentences(result.ResponseText) {
			if agentCtx.Err() != nil {
				break
			}
			_ = ctrl.SayText(agentCtx, sentence)
		}
	}

	return result, nil
}

func splitSpokenSentences(text string) []string {
	var out []string
	rest := strings.TrimSpace(text)
	for rest != "" {
		idx, sep := findSentenceEnd(rest)
		if idx == -1 {
			out = append(out, strings.TrimSpace(rest))
			break
		}
		s := strings.TrimSpace(rest[:idx+len(sep)])
		if s != "" {
			out = append(out, s)
		}
		rest = strings.TrimSpace(rest[idx+len(sep):])
	}
	return out
}
