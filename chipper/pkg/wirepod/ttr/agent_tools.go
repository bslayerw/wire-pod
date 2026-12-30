package wirepod_ttr

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"strings"
	"time"

	"github.com/fforchino/vector-go-sdk/pkg/vector"
	"github.com/fforchino/vector-go-sdk/pkg/vectorpb"
	"github.com/kercre123/wire-pod/chipper/pkg/logger"
	"github.com/sashabaranov/go-openai"
)

// RobotStatusInfo summarizes live robot telemetry returned to the LLM.
type RobotStatusInfo struct {
	BatteryLevel      int32    `json:"battery_level_enum"`
	BatteryLevelLabel string   `json:"battery_status"`
	BatteryVolts      float32  `json:"battery_volts"`
	IsCharging        bool     `json:"is_charging"`
	OnCharger         bool     `json:"is_on_charger"`
	OSVersion         string   `json:"os_version,omitempty"`
	EnrolledFaces     []string `json:"enrolled_faces,omitempty"`
}

func batteryLevelLabel(level vectorpb.BatteryLevel) string {
	switch level {
	case vectorpb.BatteryLevel_BATTERY_LEVEL_FULL:
		return "full"
	case vectorpb.BatteryLevel_BATTERY_LEVEL_NOMINAL:
		return "normal"
	case vectorpb.BatteryLevel_BATTERY_LEVEL_LOW:
		return "low"
	default:
		return "unknown"
	}
}

// RobotController abstracts Vector SDK operations so embodied tools are unit-testable.
type RobotController interface {
	SerialNo() string
	UpdateSettings(ctx context.Context, settings map[string]any) error
	PlayAnimation(ctx context.Context, animName string) error
	SetHeadAngle(ctx context.Context, angleRad float32) error
	SetLiftHeight(ctx context.Context, heightMm float32) error
	DriveStraight(ctx context.Context, distMm float32, speedMmps float32) error
	TurnInPlace(ctx context.Context, angleRad float32, speedRadPerSec float32) error
	GetStatus(ctx context.Context) (RobotStatusInfo, error)
	CaptureImage(ctx context.Context) ([]byte, error)
	AppIntent(ctx context.Context, intent string) error
	SayText(ctx context.Context, text string) error
}

// VectorController is the live RobotController backed by a Vector gRPC/HTTPS connection.
type VectorController struct {
	Robot      *vector.Vector
	HTTPClient *http.Client
}

func NewVectorController(robot *vector.Vector) *VectorController {
	return &VectorController{
		Robot: robot,
		HTTPClient: &http.Client{
			Timeout: 8 * time.Second,
			Transport: &http.Transport{
				TLSClientConfig: &tls.Config{InsecureSkipVerify: true},
			},
		},
	}
}

func (v *VectorController) SerialNo() string {
	return v.Robot.Cfg.SerialNo
}

func (v *VectorController) UpdateSettings(ctx context.Context, settings map[string]any) error {
	body, err := json.Marshal(map[string]any{
		"update_settings": true,
		"settings":        settings,
	})
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://"+v.Robot.Cfg.Target+"/v1/update_settings", bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+v.Robot.Cfg.Token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := v.HTTPClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return fmt.Errorf("update_settings HTTP %d", resp.StatusCode)
	}
	return nil
}

func (v *VectorController) PlayAnimation(ctx context.Context, animName string) error {
	_, err := v.Robot.Conn.PlayAnimation(ctx, &vectorpb.PlayAnimationRequest{
		Animation: &vectorpb.Animation{Name: animName},
		Loops:     1,
	})
	return err
}

func (v *VectorController) SetHeadAngle(ctx context.Context, angleRad float32) error {
	_, err := v.Robot.Conn.SetHeadAngle(ctx, &vectorpb.SetHeadAngleRequest{
		AngleRad:          angleRad,
		MaxSpeedRadPerSec: 10.0,
		AccelRadPerSec2:   10.0,
		IdTag:             2001,
	})
	return err
}

func (v *VectorController) SetLiftHeight(ctx context.Context, heightMm float32) error {
	_, err := v.Robot.Conn.SetLiftHeight(ctx, &vectorpb.SetLiftHeightRequest{
		HeightMm:          heightMm,
		MaxSpeedRadPerSec: 10.0,
		AccelRadPerSec2:   10.0,
		IdTag:             2002,
	})
	return err
}

func (v *VectorController) DriveStraight(ctx context.Context, distMm float32, speedMmps float32) error {
	_, err := v.Robot.Conn.DriveStraight(ctx, &vectorpb.DriveStraightRequest{
		DistMm:              distMm,
		SpeedMmps:           speedMmps,
		ShouldPlayAnimation: true,
		IdTag:               2003,
	})
	return err
}

func (v *VectorController) TurnInPlace(ctx context.Context, angleRad float32, speedRadPerSec float32) error {
	_, err := v.Robot.Conn.TurnInPlace(ctx, &vectorpb.TurnInPlaceRequest{
		AngleRad:        angleRad,
		SpeedRadPerSec:  speedRadPerSec,
		AccelRadPerSec2: 5.0,
		IdTag:           2004,
	})
	return err
}

func (v *VectorController) GetStatus(ctx context.Context) (RobotStatusInfo, error) {
	bs, err := v.Robot.Conn.BatteryState(ctx, &vectorpb.BatteryStateRequest{})
	if err != nil {
		return RobotStatusInfo{}, err
	}
	info := RobotStatusInfo{
		BatteryLevel:      int32(bs.BatteryLevel),
		BatteryLevelLabel: batteryLevelLabel(bs.BatteryLevel),
		BatteryVolts:      bs.BatteryVolts,
		IsCharging:        bs.IsCharging,
		OnCharger:         bs.IsOnChargerPlatform,
	}
	if vs, err := v.Robot.Conn.VersionState(ctx, &vectorpb.VersionStateRequest{}); err == nil && vs != nil {
		info.OSVersion = vs.OsVersion
	}
	if faces, err := v.Robot.Conn.RequestEnrolledNames(ctx, &vectorpb.RequestEnrolledNamesRequest{}); err == nil && faces != nil {
		for _, f := range faces.Faces {
			if strings.TrimSpace(f.Name) != "" {
				info.EnrolledFaces = append(info.EnrolledFaces, f.Name)
			}
		}
	}
	return info, nil
}

func (v *VectorController) CaptureImage(ctx context.Context) ([]byte, error) {
	resp, err := v.Robot.Conn.CaptureSingleImage(ctx, &vectorpb.CaptureSingleImageRequest{
		EnableHighResolution: true,
	})
	if err != nil || resp == nil || len(resp.Data) == 0 {
		// Fallback to standard resolution if high-res fails
		resp2, err2 := v.Robot.Conn.CaptureSingleImage(ctx, &vectorpb.CaptureSingleImageRequest{
			EnableHighResolution: false,
		})
		if err2 != nil {
			if err != nil {
				return nil, err
			}
			return nil, err2
		}
		if resp2 == nil || len(resp2.Data) == 0 {
			return nil, fmt.Errorf("camera returned empty image")
		}
		return resp2.Data, nil
	}
	return resp.Data, nil
}

func (v *VectorController) AppIntent(ctx context.Context, intent string) error {
	_, err := v.Robot.Conn.AppIntent(ctx, &vectorpb.AppIntentRequest{
		Intent: intent,
	})
	return err
}

func (v *VectorController) SayText(ctx context.Context, text string) error {
	clean := strings.TrimSpace(removeSpecialCharacters(text))
	if clean == "" {
		return nil
	}
	return DoSayText(clean, v.Robot)
}

// AgentTool binds an OpenAI tool schema to a robot execution handler.
type AgentTool struct {
	Definition openai.Tool
	Execute    func(ctx context.Context, ctrl RobotController, rawArgs string) (any, error)
}

var eyeColorPresets = map[string]int{
	"teal":    0,
	"orange":  1,
	"yellow":  2,
	"lime":    3,
	"azure":   4,
	"blue":    4,
	"purple":  5,
	"green":   6,
	"rainbow": 7,
	"red":     8,
}

var agentAnimationMap = map[string]string{
	"happy":        "anim_onboarding_reacttoface_happy_01",
	"very_happy":   "anim_blackjack_victorwin_01",
	"sad":          "anim_feedback_meanwords_01",
	"angry":        "anim_rtpickup_loop_10",
	"frustrated":   "anim_feedback_shutup_01",
	"darting_eyes": "anim_observing_self_absorbed_01",
	"confused":     "anim_meetvictor_lookface_timeout_01",
	"thinking":     "anim_explorer_scan_short_04",
	"celebrate":    "anim_pounce_success_03",
	"love":         "anim_feedback_iloveyou_02",
	"fistbump":     "anim_fistbump_success_01",
	"dance":        "anim_dancebeat_eyecontact_01",
	"sleepy":       "anim_gotosleep_getin_01",
	"surprised":    "anim_reacttoobstacle_01",
}

var safeAppIntents = map[string]string{
	"explore":       "explore_start",
	"go_home":       "system_charger",
	"sleep":         "system_sleep",
	"fistbump":      "play_fistbump",
	"pop_a_wheelie": "play_popawheelie",
	"roll_cube":     "play_rollcube",
	"dance":         "imperative_dance",
	"take_photo":    "photo_take_extend",
}

func clampFloat(v, minV, maxV float64) float64 {
	if v < minV {
		return minV
	}
	if v > maxV {
		return maxV
	}
	return v
}

// DefaultAgentTools returns the embodied Vector tool registry.
func DefaultAgentTools() []AgentTool {
	return []AgentTool{
		{
			Definition: openai.Tool{
				Type: openai.ToolTypeFunction,
				Function: &openai.FunctionDefinition{
					Name:        "set_eye_color",
					Description: "Change Vector's eye color using a named preset (including WireOS rainbow and red) or custom hue/saturation.",
					Parameters: map[string]any{
						"type": "object",
						"properties": map[string]any{
							"color": map[string]any{
								"type":        "string",
								"enum":        []string{"teal", "orange", "yellow", "lime", "azure", "blue", "purple", "green", "rainbow", "red"},
								"description": "Named eye color preset.",
							},
							"hue": map[string]any{
								"type":        "number",
								"description": "Optional custom hue from 0.0 to 1.0 (overrides color when provided with saturation).",
							},
							"saturation": map[string]any{
								"type":        "number",
								"description": "Optional custom saturation from 0.0 to 1.0.",
							},
						},
					},
				},
			},
			Execute: func(ctx context.Context, ctrl RobotController, rawArgs string) (any, error) {
				var args struct {
					Color      string   `json:"color"`
					Hue        *float64 `json:"hue"`
					Saturation *float64 `json:"saturation"`
				}
				if err := json.Unmarshal([]byte(rawArgs), &args); err != nil {
					return nil, fmt.Errorf("invalid arguments: %w", err)
				}
				if args.Hue != nil && args.Saturation != nil {
					h := clampFloat(*args.Hue, 0, 1)
					s := clampFloat(*args.Saturation, 0, 1)
					err := ctrl.UpdateSettings(ctx, map[string]any{
						"custom_eye_color": map[string]any{
							"enabled":    true,
							"hue":        h,
							"saturation": s,
						},
					})
					if err != nil {
						return nil, err
					}
					return map[string]any{"status": "ok", "mode": "custom", "hue": h, "saturation": s}, nil
				}
				key := strings.ToLower(strings.TrimSpace(args.Color))
				code, ok := eyeColorPresets[key]
				if !ok {
					return nil, fmt.Errorf("unknown eye color %q", args.Color)
				}
				err := ctrl.UpdateSettings(ctx, map[string]any{
					"custom_eye_color": map[string]any{"enabled": false},
					"eye_color":        code,
				})
				if err != nil {
					return nil, err
				}
				return map[string]any{"status": "ok", "color": key, "eye_color_code": code}, nil
			},
		},
		{
			Definition: openai.Tool{
				Type: openai.ToolTypeFunction,
				Function: &openai.FunctionDefinition{
					Name:        "play_animation",
					Description: "Play an expressive animation on Vector to physically convey emotion or reaction.",
					Parameters: map[string]any{
						"type": "object",
						"properties": map[string]any{
							"emotion": map[string]any{
								"type": "string",
								"enum": []string{"happy", "very_happy", "sad", "angry", "frustrated", "darting_eyes", "confused", "thinking", "celebrate", "love", "fistbump", "dance", "sleepy", "surprised"},
							},
						},
						"required": []string{"emotion"},
					},
				},
			},
			Execute: func(ctx context.Context, ctrl RobotController, rawArgs string) (any, error) {
				var args struct {
					Emotion string `json:"emotion"`
				}
				if err := json.Unmarshal([]byte(rawArgs), &args); err != nil {
					return nil, fmt.Errorf("invalid arguments: %w", err)
				}
				key := strings.ToLower(strings.TrimSpace(args.Emotion))
				animName, ok := agentAnimationMap[key]
				if !ok {
					return nil, fmt.Errorf("unknown emotion %q", args.Emotion)
				}
				if err := ctrl.PlayAnimation(ctx, animName); err != nil {
					return nil, err
				}
				return map[string]any{"status": "ok", "emotion": key, "animation": animName}, nil
			},
		},
		{
			Definition: openai.Tool{
				Type: openai.ToolTypeFunction,
				Function: &openai.FunctionDefinition{
					Name:        "move_head",
					Description: "Tilt Vector's head to a specific angle in degrees (-22 looking down to +45 looking up).",
					Parameters: map[string]any{
						"type": "object",
						"properties": map[string]any{
							"angle_degrees": map[string]any{
								"type":        "number",
								"description": "Target head angle in degrees (-22 to 45).",
							},
						},
						"required": []string{"angle_degrees"},
					},
				},
			},
			Execute: func(ctx context.Context, ctrl RobotController, rawArgs string) (any, error) {
				var args struct {
					AngleDegrees float64 `json:"angle_degrees"`
				}
				if err := json.Unmarshal([]byte(rawArgs), &args); err != nil {
					return nil, fmt.Errorf("invalid arguments: %w", err)
				}
				deg := clampFloat(args.AngleDegrees, -22, 45)
				rad := float32(deg * math.Pi / 180.0)
				if err := ctrl.SetHeadAngle(ctx, rad); err != nil {
					return nil, err
				}
				return map[string]any{"status": "ok", "angle_degrees": deg}, nil
			},
		},
		{
			Definition: openai.Tool{
				Type: openai.ToolTypeFunction,
				Function: &openai.FunctionDefinition{
					Name:        "move_lift",
					Description: "Raise or lower Vector's forklift arms (0.0 = fully lowered, 1.0 = fully raised).",
					Parameters: map[string]any{
						"type": "object",
						"properties": map[string]any{
							"height": map[string]any{
								"type":        "number",
								"description": "Lift height from 0.0 (down) to 1.0 (up).",
							},
						},
						"required": []string{"height"},
					},
				},
			},
			Execute: func(ctx context.Context, ctrl RobotController, rawArgs string) (any, error) {
				var args struct {
					Height float64 `json:"height"`
				}
				if err := json.Unmarshal([]byte(rawArgs), &args); err != nil {
					return nil, fmt.Errorf("invalid arguments: %w", err)
				}
				h := clampFloat(args.Height, 0.0, 1.0)
				heightMm := float32(32.0 + h*(92.0-32.0))
				if err := ctrl.SetLiftHeight(ctx, heightMm); err != nil {
					return nil, err
				}
				return map[string]any{"status": "ok", "height": h, "height_mm": heightMm}, nil
			},
		},
		{
			Definition: openai.Tool{
				Type: openai.ToolTypeFunction,
				Function: &openai.FunctionDefinition{
					Name:        "drive_body",
					Description: "Safely drive Vector a short distance forward/backward (-150 to 150 mm) and/or turn in place (-180 to 180 degrees; positive turns left). Refuses if Vector is currently on his charger.",
					Parameters: map[string]any{
						"type": "object",
						"properties": map[string]any{
							"forward_mm": map[string]any{
								"type":        "number",
								"description": "Distance to drive in millimeters (-150 to 150).",
							},
							"turn_degrees": map[string]any{
								"type":        "number",
								"description": "Angle to turn in place in degrees (-180 to 180, positive = left).",
							},
						},
					},
				},
			},
			Execute: func(ctx context.Context, ctrl RobotController, rawArgs string) (any, error) {
				var args struct {
					ForwardMm   float64 `json:"forward_mm"`
					TurnDegrees float64 `json:"turn_degrees"`
				}
				if err := json.Unmarshal([]byte(rawArgs), &args); err != nil {
					return nil, fmt.Errorf("invalid arguments: %w", err)
				}
				status, err := ctrl.GetStatus(ctx)
				if err != nil {
					return nil, fmt.Errorf("cannot verify charger state before driving: %w", err)
				}
				if status.OnCharger {
					return map[string]any{
						"status": "refused",
						"reason": "Vector is currently on his charger platform; refusing wheel motion for safety.",
					}, nil
				}
				dist := clampFloat(args.ForwardMm, -150, 150)
				deg := clampFloat(args.TurnDegrees, -180, 180)
				if math.Abs(deg) >= 2.0 {
					rad := float32(deg * math.Pi / 180.0)
					if err := ctrl.TurnInPlace(ctx, rad, 1.5); err != nil {
						return nil, err
					}
				}
				if math.Abs(dist) >= 5.0 {
					if err := ctrl.DriveStraight(ctx, float32(dist), 100.0); err != nil {
						return nil, err
					}
				}
				return map[string]any{"status": "ok", "forward_mm": dist, "turn_degrees": deg}, nil
			},
		},
		{
			Definition: openai.Tool{
				Type: openai.ToolTypeFunction,
				Function: &openai.FunctionDefinition{
					Name:        "get_robot_status",
					Description: "Get Vector's live battery level, voltage, charging/charger state, OS version, and enrolled faces.",
					Parameters: map[string]any{
						"type":       "object",
						"properties": map[string]any{},
					},
				},
			},
			Execute: func(ctx context.Context, ctrl RobotController, rawArgs string) (any, error) {
				return ctrl.GetStatus(ctx)
			},
		},
		{
			Definition: openai.Tool{
				Type: openai.ToolTypeFunction,
				Function: &openai.FunctionDefinition{
					Name:        "set_volume",
					Description: "Set Vector's speaker volume from 1 (very quiet) to 5 (loud).",
					Parameters: map[string]any{
						"type": "object",
						"properties": map[string]any{
							"level": map[string]any{
								"type":        "integer",
								"description": "Volume level from 1 (low) to 5 (high).",
							},
						},
						"required": []string{"level"},
					},
				},
			},
			Execute: func(ctx context.Context, ctrl RobotController, rawArgs string) (any, error) {
				var args struct {
					Level int `json:"level"`
				}
				if err := json.Unmarshal([]byte(rawArgs), &args); err != nil {
					return nil, fmt.Errorf("invalid arguments: %w", err)
				}
				lvl := args.Level
				if lvl < 1 {
					lvl = 1
				}
				if lvl > 5 {
					lvl = 5
				}
				if err := ctrl.UpdateSettings(ctx, map[string]any{"master_volume": lvl}); err != nil {
					return nil, err
				}
				return map[string]any{"status": "ok", "volume_level": lvl}, nil
			},
		},
		{
			Definition: openai.Tool{
				Type: openai.ToolTypeFunction,
				Function: &openai.FunctionDefinition{
					Name:        "trigger_behavior",
					Description: "Trigger one of Vector's built-in autonomous behaviors.",
					Parameters: map[string]any{
						"type": "object",
						"properties": map[string]any{
							"behavior": map[string]any{
								"type": "string",
								"enum": []string{"explore", "go_home", "sleep", "fistbump", "pop_a_wheelie", "roll_cube", "dance", "take_photo"},
							},
						},
						"required": []string{"behavior"},
					},
				},
			},
			Execute: func(ctx context.Context, ctrl RobotController, rawArgs string) (any, error) {
				var args struct {
					Behavior string `json:"behavior"`
				}
				if err := json.Unmarshal([]byte(rawArgs), &args); err != nil {
					return nil, fmt.Errorf("invalid arguments: %w", err)
				}
				key := strings.ToLower(strings.TrimSpace(args.Behavior))
				intent, ok := safeAppIntents[key]
				if !ok {
					return nil, fmt.Errorf("unknown behavior %q", args.Behavior)
				}
				logger.Println("Agent triggering built-in behavior intent: " + intent)
				if err := ctrl.AppIntent(ctx, intent); err != nil {
					return nil, err
				}
				return map[string]any{"status": "ok", "behavior": key, "intent": intent}, nil
			},
		},
		{
			Definition: openai.Tool{
				Type: openai.ToolTypeFunction,
				Function: &openai.FunctionDefinition{
					Name:        "set_voice",
					Description: "Switch Vector's speaking voice between his native robot voice ('vector') and custom macOS voices ('macos' with voice like 'Samantha', 'Daniel' for British, 'Karen' for Australian, 'Fred', 'Zarvox') or 'openai'.",
					Parameters: map[string]any{
						"type": "object",
						"properties": map[string]any{
							"provider": map[string]any{
								"type": "string",
								"enum": []string{"vector", "macos", "openai"},
							},
							"voice": map[string]any{
								"type":        "string",
								"description": "Voice name when provider is 'macos' (e.g. Samantha, Daniel, Karen, Fred, Albert) or 'openai' (e.g. alloy, nova, echo).",
							},
							"rate": map[string]any{
								"type":        "integer",
								"description": "Optional speaking rate in WPM (80-400, default 185) for macOS voices.",
							},
						},
						"required": []string{"provider"},
					},
				},
			},
			Execute: func(ctx context.Context, ctrl RobotController, rawArgs string) (any, error) {
				var args struct {
					Provider string `json:"provider"`
					Voice    string `json:"voice"`
					Rate     int    `json:"rate"`
				}
				if err := json.Unmarshal([]byte(rawArgs), &args); err != nil {
					return nil, fmt.Errorf("invalid arguments: %w", err)
				}
				updated, err := SetTTSConfig(TTSConfig{
					Provider: args.Provider,
					Voice:    args.Voice,
					Rate:     args.Rate,
				})
				if err != nil {
					return nil, err
				}
				return map[string]any{
					"status":   "ok",
					"provider": updated.Provider,
					"voice":    updated.Voice,
					"rate":     updated.Rate,
				}, nil
			},
		},
		{
			Definition: openai.Tool{
				Type: openai.ToolTypeFunction,
				Function: &openai.FunctionDefinition{
					Name:        "remember_fact",
					Description: "Persistently remember a fact, name, or preference about your owner or environment across restarts.",
					Parameters: map[string]any{
						"type": "object",
						"properties": map[string]any{
							"key": map[string]any{
								"type":        "string",
								"description": "Short snake_case key (e.g. owner_name, favorite_color, dog_name).",
							},
							"value": map[string]any{
								"type":        "string",
								"description": "The value or fact to remember.",
							},
							"category": map[string]any{
								"type":        "string",
								"enum":        []string{"user", "preference", "fact", "note"},
								"description": "Category for organizing the memory.",
							},
						},
						"required": []string{"key", "value"},
					},
				},
			},
			Execute: func(ctx context.Context, ctrl RobotController, rawArgs string) (any, error) {
				var args struct {
					Key      string `json:"key"`
					Value    string `json:"value"`
					Category string `json:"category"`
				}
				if err := json.Unmarshal([]byte(rawArgs), &args); err != nil {
					return nil, fmt.Errorf("invalid arguments: %w", err)
				}
				fact, err := RememberMemoryFact(ctrl.SerialNo(), args.Key, args.Value, args.Category)
				if err != nil {
					return nil, err
				}
				return map[string]any{"status": "saved", "fact": fact}, nil
			},
		},
		{
			Definition: openai.Tool{
				Type: openai.ToolTypeFunction,
				Function: &openai.FunctionDefinition{
					Name:        "recall_memories",
					Description: "Search or list persistently remembered facts for this robot.",
					Parameters: map[string]any{
						"type": "object",
						"properties": map[string]any{
							"query": map[string]any{
								"type":        "string",
								"description": "Optional keyword filter; omit or leave empty to list all saved memories.",
							},
						},
					},
				},
			},
			Execute: func(ctx context.Context, ctrl RobotController, rawArgs string) (any, error) {
				var args struct {
					Query string `json:"query"`
				}
				if strings.TrimSpace(rawArgs) != "" {
					_ = json.Unmarshal([]byte(rawArgs), &args)
				}
				facts := ListMemoryFacts(ctrl.SerialNo(), args.Query)
				return map[string]any{"count": len(facts), "memories": facts}, nil
			},
		},
		{
			Definition: openai.Tool{
				Type: openai.ToolTypeFunction,
				Function: &openai.FunctionDefinition{
					Name:        "forget_fact",
					Description: "Delete a previously saved persistent memory by key.",
					Parameters: map[string]any{
						"type": "object",
						"properties": map[string]any{
							"key": map[string]any{
								"type":        "string",
								"description": "Memory key to forget (e.g. favorite_color).",
							},
						},
						"required": []string{"key"},
					},
				},
			},
			Execute: func(ctx context.Context, ctrl RobotController, rawArgs string) (any, error) {
				var args struct {
					Key string `json:"key"`
				}
				if err := json.Unmarshal([]byte(rawArgs), &args); err != nil {
					return nil, fmt.Errorf("invalid arguments: %w", err)
				}
				removed, err := ForgetMemoryFact(ctrl.SerialNo(), args.Key)
				if err != nil {
					return nil, err
				}
				return map[string]any{"status": "ok", "removed": removed, "key": normalizeMemoryKey(args.Key)}, nil
			},
		},
		{
			Definition: openai.Tool{
				Type: openai.ToolTypeFunction,
				Function: &openai.FunctionDefinition{
					Name:        "look_and_see",
					Description: "Capture a live photo from Vector's front camera right now and analyze what Vector is currently looking at using a vision model. ALWAYS call this tool whenever the user asks what you see, what you are looking at, who is in front of you, what color/object something is, or to describe your surroundings.",
					Parameters: map[string]any{
						"type": "object",
						"properties": map[string]any{
							"question": map[string]any{
								"type":        "string",
								"description": "What to look for or describe in the captured camera frame.",
							},
							"look_direction": map[string]any{
								"type":        "string",
								"enum":        []string{"current", "front", "up", "down"},
								"description": "Optional head tilt before capturing ('up' to look at a person above the desk, 'front' level, 'down' toward desk, 'current' to keep head where it is).",
							},
						},
						"required": []string{"question"},
					},
				},
			},
			Execute: func(ctx context.Context, ctrl RobotController, rawArgs string) (any, error) {
				var args struct {
					Question      string `json:"question"`
					LookDirection string `json:"look_direction"`
				}
				if err := json.Unmarshal([]byte(rawArgs), &args); err != nil {
					return nil, fmt.Errorf("invalid arguments: %w", err)
				}
				switch strings.ToLower(strings.TrimSpace(args.LookDirection)) {
				case "up":
					_ = ctrl.SetHeadAngle(ctx, float32(30.0*math.Pi/180.0))
					time.Sleep(250 * time.Millisecond)
				case "front":
					_ = ctrl.SetHeadAngle(ctx, float32(10.0*math.Pi/180.0))
					time.Sleep(250 * time.Millisecond)
				case "down":
					_ = ctrl.SetHeadAngle(ctx, float32(-10.0*math.Pi/180.0))
					time.Sleep(250 * time.Millisecond)
				}
				jpegBytes, err := ctrl.CaptureImage(ctx)
				if err != nil {
					return nil, fmt.Errorf("camera capture failed: %w", err)
				}
				savedPath := SaveLastVisionImage(jpegBytes)

				routerCfg := GetAgentRouterConfig()
				visProfile := SelectModelProfile(routerCfg, args.Question, "vision", true)
				visClient, visModel, err := newClientForProfile(visProfile)
				if err != nil {
					return nil, fmt.Errorf("vision client init failed: %w", err)
				}
				desc, visMs, err := DescribeImageWithProfile(ctx, visClient, visModel, visProfile, jpegBytes, args.Question)
				if err != nil {
					return nil, fmt.Errorf("vision analysis failed: %w", err)
				}
				return map[string]any{
					"status":       "ok",
					"image_bytes":  len(jpegBytes),
					"saved_path":   savedPath,
					"vision_model": visModel,
					"vision_ms":    visMs,
					"description":  desc,
				}, nil
			},
		},
		{
			Definition: openai.Tool{
				Type: openai.ToolTypeFunction,
				Function: &openai.FunctionDefinition{
					Name:        "set_face_overlay",
					Description: "Enable or disable WireOS face eye overlays (e.g. 'galaxy', 'frog', 'all', 'custom', or 'off') via Vector's :8889 consolevars.",
					Parameters: map[string]any{
						"type": "object",
						"properties": map[string]any{
							"overlay": map[string]any{
								"type":        "string",
								"enum":        []string{"off", "galaxy", "frog", "all", "custom"},
								"description": "Face overlay preset to apply, or 'off' to return to normal eyes.",
							},
						},
						"required": []string{"overlay"},
					},
				},
			},
			Execute: func(ctx context.Context, ctrl RobotController, rawArgs string) (any, error) {
				var args struct {
					Overlay string `json:"overlay"`
				}
				if err := json.Unmarshal([]byte(rawArgs), &args); err != nil {
					return nil, fmt.Errorf("invalid arguments: %w", err)
				}
				vc, ok := ctrl.(*VectorController)
				if !ok {
					return map[string]any{"status": "ok", "overlay": args.Overlay, "simulated": true}, nil
				}
				host := strings.Split(vc.Robot.Cfg.Target, ":")[0]
				call8889 := func(path string) error {
					req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+host+":8889"+path, nil)
					if err != nil {
						return err
					}
					resp, err := vc.HTTPClient.Do(req)
					if err != nil {
						return err
					}
					defer resp.Body.Close()
					if resp.StatusCode >= 300 {
						return fmt.Errorf("wireos :8889 HTTP %d", resp.StatusCode)
					}
					return nil
				}
				key := strings.ToLower(strings.TrimSpace(args.Overlay))
				if key == "off" {
					if err := call8889("/consolevarset?key=ProcFace_CustomEyes&value=0"); err != nil {
						return nil, err
					}
					return map[string]any{"status": "ok", "overlay": "off"}, nil
				}
				overlayEnum := map[string]int{
					"frog":   5,
					"all":    6,
					"galaxy": 7,
					"custom": 8,
				}
				idx, ok := overlayEnum[key]
				if !ok {
					return nil, fmt.Errorf("unknown face overlay %q", args.Overlay)
				}
				if err := call8889("/consolevarset?key=ProcFace_CustomEyes&value=1"); err != nil {
					return nil, err
				}
				if err := call8889(fmt.Sprintf("/consolevarset?key=ProcFace_FlavorOfGay&value=%d", idx)); err != nil {
					return nil, err
				}
				if err := call8889("/consolefunccall?func=LOOK_LoadFaceOverlay"); err != nil {
					return nil, err
				}
				return map[string]any{"status": "ok", "overlay": key, "enum_index": idx}, nil
			},
		},
		{
			Definition: openai.Tool{
				Type: openai.ToolTypeFunction,
				Function: &openai.FunctionDefinition{
					Name:        "run_custom_trigger",
					Description: "Trigger one of Vector's custom on-robot C++ BehaviorCustomTriggers routines directly on WireOS (:8888): 'party' (temporary rainbow celebration that restores eyes), 'desk_checkin' (look up, greet, speak), 'alert' (level 0=info, 1=attention, 2=urgent + spoken message), or 'stop'.",
					Parameters: map[string]any{
						"type": "object",
						"properties": map[string]any{
							"action": map[string]any{
								"type":        "string",
								"enum":        []string{"party", "desk_checkin", "alert", "stop"},
								"description": "Custom C++ trigger routine to run.",
							},
							"level": map[string]any{
								"type":        "integer",
								"description": "Alert level (0=info, 1=attention, 2=urgent) when action is 'alert'.",
							},
							"duration_sec": map[string]any{
								"type":        "integer",
								"description": "Party mode duration in seconds (3-30, default 8) when action is 'party'.",
							},
							"message": map[string]any{
								"type":        "string",
								"description": "Optional message for Vector to speak during the C++ routine.",
							},
						},
						"required": []string{"action"},
					},
				},
			},
			Execute: func(ctx context.Context, ctrl RobotController, rawArgs string) (any, error) {
				var args struct {
					Action      string `json:"action"`
					Level       int    `json:"level"`
					DurationSec int    `json:"duration_sec"`
					Message     string `json:"message"`
				}
				if err := json.Unmarshal([]byte(rawArgs), &args); err != nil {
					return nil, fmt.Errorf("invalid arguments: %w", err)
				}
				vc, ok := ctrl.(*VectorController)
				if !ok {
					return map[string]any{"status": "ok", "action": args.Action, "simulated": true}, nil
				}
				host := strings.Split(vc.Robot.Cfg.Target, ":")[0]
				cleanMsg := func(s, fallback string) string {
					s = strings.ReplaceAll(strings.ReplaceAll(strings.ReplaceAll(s, "\n", " "), `"`, ""), `+`, `\+`)
					fields := strings.Fields(s)
					if len(fields) == 0 {
						return fallback
					}
					return strings.Join(fields, "_")
				}
				var funcName, fnArgs string
				switch strings.ToLower(strings.TrimSpace(args.Action)) {
				case "party":
					dur := args.DurationSec
					if dur <= 0 {
						dur = 8
					}
					if dur > 30 {
						dur = 30
					}
					funcName = "TriggerPartyMode"
					fnArgs = fmt.Sprintf(`%d %s`, dur, cleanMsg(args.Message, "Party_time!"))
				case "desk_checkin":
					funcName = "TriggerDeskCheckIn"
					fnArgs = cleanMsg(args.Message, "Hey_there!_Just_checking_in.")
				case "alert":
					lvl := args.Level
					if lvl < 0 {
						lvl = 0
					}
					if lvl > 2 {
						lvl = 2
					}
					funcName = "TriggerAlert"
					fnArgs = fmt.Sprintf(`%d %s`, lvl, cleanMsg(args.Message, "Heads_up!_You_have_an_alert."))
				case "stop":
					funcName = "TriggerCustomBehaviorStop"
				default:
					return nil, fmt.Errorf("unknown custom trigger %q", args.Action)
				}
				body := "func=" + funcName
				if fnArgs != "" {
					body += "&args=" + fnArgs
				}
				req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://"+host+":8888/consolefunccall", strings.NewReader(body))
				if err != nil {
					return nil, err
				}
				req.Header.Set("Content-Type", "text/plain")
				resp, err := vc.HTTPClient.Do(req)
				if err != nil {
					return nil, err
				}
				defer resp.Body.Close()
				if resp.StatusCode >= 300 {
					return nil, fmt.Errorf("wireos :8888 HTTP %d", resp.StatusCode)
				}
				return map[string]any{"status": "queued", "action": args.Action, "func": funcName}, nil
			},
		},
		{
			Definition: openai.Tool{
				Type: openai.ToolTypeFunction,
				Function: &openai.FunctionDefinition{
					Name:        "ha_list_devices",
					Description: "List or search smart-home devices in Home Assistant (lights, switches, roller shades/covers, vacuums, TVs, scenes, sensors) along with their current state. Always call this before controlling a home device if you don't know its exact entity_id.",
					Parameters: map[string]any{
						"type": "object",
						"properties": map[string]any{
							"domain": map[string]any{
								"type":        "string",
								"description": "Optional HA domain filter: light, switch, cover, vacuum, media_player, climate, scene, sensor, or 'all'.",
							},
							"query": map[string]any{
								"type":        "string",
								"description": "Optional case-insensitive name/keyword filter (e.g. 'lamp', 'shade', 'roborock', 'tv').",
							},
						},
					},
				},
			},
			Execute: func(ctx context.Context, ctrl RobotController, rawArgs string) (any, error) {
				var args struct {
					Domain string `json:"domain"`
					Query  string `json:"query"`
				}
				if strings.TrimSpace(rawArgs) != "" {
					_ = json.Unmarshal([]byte(rawArgs), &args)
				}
				entities, err := HAListEntities(ctx, args.Domain, args.Query, 35)
				if err != nil {
					return nil, err
				}
				return map[string]any{"count": len(entities), "entities": entities}, nil
			},
		},
		{
			Definition: openai.Tool{
				Type: openai.ToolTypeFunction,
				Function: &openai.FunctionDefinition{
					Name:        "ha_get_state",
					Description: "Get the current state and key attributes (brightness, shade position, battery, temperature) of a specific Home Assistant entity_id.",
					Parameters: map[string]any{
						"type": "object",
						"properties": map[string]any{
							"entity_id": map[string]any{
								"type":        "string",
								"description": "Exact Home Assistant entity_id (e.g. 'light.rgbicww_floor_lamp_1a62' or 'cover.roller_shade_f9df').",
							},
						},
						"required": []string{"entity_id"},
					},
				},
			},
			Execute: func(ctx context.Context, ctrl RobotController, rawArgs string) (any, error) {
				var args struct {
					EntityID string `json:"entity_id"`
				}
				if err := json.Unmarshal([]byte(rawArgs), &args); err != nil {
					return nil, fmt.Errorf("invalid arguments: %w", err)
				}
				return HAGetState(ctx, args.EntityID)
			},
		},
		{
			Definition: openai.Tool{
				Type: openai.ToolTypeFunction,
				Function: &openai.FunctionDefinition{
					Name:        "ha_control_device",
					Description: "Control a smart-home device in Home Assistant: turn lights/switches/TV on/off/toggle, open/close/stop/set_position on roller shades/covers, start/pause/return_to_base on vacuums, or activate scenes.",
					Parameters: map[string]any{
						"type": "object",
						"properties": map[string]any{
							"entity_id": map[string]any{
								"type":        "string",
								"description": "Exact Home Assistant entity_id (call ha_list_devices first if unsure).",
							},
							"action": map[string]any{
								"type":        "string",
								"enum":        []string{"turn_on", "turn_off", "toggle", "open", "close", "stop", "set_position", "start", "pause", "return_to_base"},
								"description": "Action to perform on the device.",
							},
							"position": map[string]any{
								"type":        "integer",
								"description": "Optional cover/shade position percentage (0=closed, 100=open) when action is 'set_position'.",
							},
							"brightness_pct": map[string]any{
								"type":        "integer",
								"description": "Optional light brightness percentage (0-100) when turning on a light.",
							},
						},
						"required": []string{"entity_id", "action"},
					},
				},
			},
			Execute: func(ctx context.Context, ctrl RobotController, rawArgs string) (any, error) {
				var args struct {
					EntityID      string `json:"entity_id"`
					Action        string `json:"action"`
					Position      *int   `json:"position"`
					BrightnessPct *int   `json:"brightness_pct"`
				}
				if err := json.Unmarshal([]byte(rawArgs), &args); err != nil {
					return nil, fmt.Errorf("invalid arguments: %w", err)
				}
				dom, svc, data, err := ResolveHAAction(args.EntityID, args.Action, args.Position, args.BrightnessPct)
				if err != nil {
					return nil, err
				}
				return HACallService(ctx, dom, svc, args.EntityID, data)
			},
		},
	}
}
