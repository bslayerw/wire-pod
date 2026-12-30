package wirepod_ttr

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/sashabaranov/go-openai"
)

type mockRobotController struct {
	mu               sync.Mutex
	serial           string
	status           RobotStatusInfo
	settingsCalls    []map[string]any
	animationsPlayed []string
	headAnglesRad    []float32
	liftHeightsMm    []float32
	drivesMm         []float32
	turnsRad         []float32
	intents          []string
	spoken           []string
}

func (m *mockRobotController) SerialNo() string { return m.serial }
func (m *mockRobotController) UpdateSettings(_ context.Context, s map[string]any) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.settingsCalls = append(m.settingsCalls, s)
	return nil
}
func (m *mockRobotController) PlayAnimation(_ context.Context, anim string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.animationsPlayed = append(m.animationsPlayed, anim)
	return nil
}
func (m *mockRobotController) SetHeadAngle(_ context.Context, rad float32) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.headAnglesRad = append(m.headAnglesRad, rad)
	return nil
}
func (m *mockRobotController) SetLiftHeight(_ context.Context, mm float32) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.liftHeightsMm = append(m.liftHeightsMm, mm)
	return nil
}
func (m *mockRobotController) DriveStraight(_ context.Context, distMm, _ float32) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.drivesMm = append(m.drivesMm, distMm)
	return nil
}
func (m *mockRobotController) TurnInPlace(_ context.Context, rad, _ float32) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.turnsRad = append(m.turnsRad, rad)
	return nil
}
func (m *mockRobotController) GetStatus(_ context.Context) (RobotStatusInfo, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.status, nil
}
func (m *mockRobotController) CaptureImage(_ context.Context) ([]byte, error) {
	return []byte{0xFF, 0xD8, 0xFF, 0xE0, 0x00, 0x10, 'J', 'F', 'I', 'F', 0xFF, 0xD9}, nil
}
func (m *mockRobotController) AppIntent(_ context.Context, intent string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.intents = append(m.intents, intent)
	return nil
}
func (m *mockRobotController) SayText(_ context.Context, text string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.spoken = append(m.spoken, text)
	return nil
}

func TestRunEmbodiedAgentMultiToolLoop(t *testing.T) {
	turn := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		turn++
		w.Header().Set("Content-Type", "application/json")
		if turn == 1 {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id":     "chatcmpl-1",
				"object": "chat.completion",
				"choices": []map[string]any{
					{
						"index":         0,
						"finish_reason": "tool_calls",
						"message": map[string]any{
							"role":    "assistant",
							"content": "",
							"tool_calls": []map[string]any{
								{
									"id":   "call_1",
									"type": "function",
									"function": map[string]any{
										"name":      "set_eye_color",
										"arguments": `{"color":"rainbow"}`,
									},
								},
								{
									"id":   "call_2",
									"type": "function",
									"function": map[string]any{
										"name":      "get_robot_status",
										"arguments": `{}`,
									},
								},
							},
						},
					},
				},
			})
			return
		}
		// Verify tool results were fed back in turn 2
		var reqBody map[string]any
		_ = json.NewDecoder(r.Body).Decode(&reqBody)
		msgs, _ := reqBody["messages"].([]any)
		foundTool := false
		for _, m := range msgs {
			mm, _ := m.(map[string]any)
			if mm["role"] == "tool" && strings.Contains(mm["content"].(string), "3.0.2.36d") {
				foundTool = true
			}
		}
		if !foundTool {
			t.Errorf("expected tool result containing OS version 3.0.2.36d in turn 2 messages")
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id":     "chatcmpl-2",
			"object": "chat.completion",
			"choices": []map[string]any{
				{
					"index":         0,
					"finish_reason": "stop",
					"message": map[string]any{
						"role":    "assistant",
						"content": "My eyes are rainbow now and my battery is at 4.08 volts on WireOS.",
					},
				},
			},
		})
	}))
	defer srv.Close()

	cfg := openai.DefaultConfig("test-key")
	cfg.BaseURL = srv.URL + "/v1"
	client := openai.NewClientWithConfig(cfg)

	mockCtrl := &mockRobotController{
		serial: "008024c1",
		status: RobotStatusInfo{
			BatteryLevel: 3,
			BatteryVolts: 4.08,
			IsCharging:   true,
			OnCharger:    true,
			OSVersion:    "3.0.2.36d",
		},
	}

	res, err := RunEmbodiedAgent(context.Background(), client, "qwen4-35b-a3b", "", "Set rainbow eyes and check status", true, mockCtrl, DefaultAgentTools())
	if err != nil {
		t.Fatalf("RunEmbodiedAgent error: %v", err)
	}
	if res.Turns != 2 {
		t.Fatalf("expected 2 turns, got %d", res.Turns)
	}
	if len(res.ToolCalls) != 2 {
		t.Fatalf("expected 2 tool calls, got %d", len(res.ToolCalls))
	}
	if len(mockCtrl.settingsCalls) != 1 || mockCtrl.settingsCalls[0]["eye_color"] != 7 {
		t.Fatalf("expected rainbow eye_color=7, got %+v", mockCtrl.settingsCalls)
	}
	if !strings.Contains(res.ResponseText, "rainbow") {
		t.Fatalf("unexpected final response: %q", res.ResponseText)
	}
}

func TestDriveBodyRefusesOnCharger(t *testing.T) {
	mockCtrl := &mockRobotController{
		serial: "008024c1",
		status: RobotStatusInfo{OnCharger: true},
	}
	var driveTool *AgentTool
	for i := range DefaultAgentTools() {
		tools := DefaultAgentTools()
		if tools[i].Definition.Function.Name == "drive_body" {
			driveTool = &tools[i]
			break
		}
	}
	if driveTool == nil {
		t.Fatal("drive_body tool not found")
	}
	val, err := driveTool.Execute(context.Background(), mockCtrl, `{"forward_mm":100,"turn_degrees":90}`)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	m, ok := val.(map[string]any)
	if !ok || m["status"] != "refused" {
		t.Fatalf("expected refused status on charger, got %+v", val)
	}
	if len(mockCtrl.drivesMm) != 0 || len(mockCtrl.turnsRad) != 0 {
		t.Fatalf("expected zero motor calls while on charger")
	}
}

func TestMotionAndVolumeClamping(t *testing.T) {
	mockCtrl := &mockRobotController{
		serial: "008024c1",
		status: RobotStatusInfo{OnCharger: false},
	}
	toolMap := map[string]AgentTool{}
	for _, tool := range DefaultAgentTools() {
		toolMap[tool.Definition.Function.Name] = tool
	}

	if _, err := toolMap["move_head"].Execute(context.Background(), mockCtrl, `{"angle_degrees":999}`); err != nil {
		t.Fatalf("move_head error: %v", err)
	}
	if len(mockCtrl.headAnglesRad) != 1 || mockCtrl.headAnglesRad[0] > 0.79 {
		t.Fatalf("expected clamped head angle <= 45 deg, got %+v", mockCtrl.headAnglesRad)
	}

	if _, err := toolMap["move_lift"].Execute(context.Background(), mockCtrl, `{"height":5.0}`); err != nil {
		t.Fatalf("move_lift error: %v", err)
	}
	if len(mockCtrl.liftHeightsMm) != 1 || mockCtrl.liftHeightsMm[0] != 92.0 {
		t.Fatalf("expected clamped lift height 92mm, got %+v", mockCtrl.liftHeightsMm)
	}

	if _, err := toolMap["set_volume"].Execute(context.Background(), mockCtrl, `{"level":99}`); err != nil {
		t.Fatalf("set_volume error: %v", err)
	}
	if len(mockCtrl.settingsCalls) != 1 || mockCtrl.settingsCalls[0]["master_volume"] != 5 {
		t.Fatalf("expected clamped master_volume=5, got %+v", mockCtrl.settingsCalls)
	}
}

func TestContainsWordBounded(t *testing.T) {
	if containsWordBounded("make your eyes purple and check your battery", "yes") {
		t.Fatal("should not match 'yes' inside 'eyes'")
	}
	if !containsWordBounded("yes please", "yes") {
		t.Fatal("should match whole word 'yes'")
	}
	if !containsWordBounded("oh yes!", "yes") {
		t.Fatal("should match 'yes' before punctuation")
	}
	if containsWordBounded("i have nothing to say", "no") {
		t.Fatal("should not match 'no' inside 'nothing'")
	}
}
