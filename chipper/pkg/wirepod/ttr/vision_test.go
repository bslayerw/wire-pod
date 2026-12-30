package wirepod_ttr

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/sashabaranov/go-openai"
)

func TestDescribeImageWithProfile(t *testing.T) {
	var sawImageURL bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatalf("decode req: %v", err)
		}
		raw, _ := json.Marshal(body)
		if strings.Contains(string(raw), "data:image/jpeg;base64,") {
			sawImageURL = true
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id":     "chatcmpl-vis-1",
			"object": "chat.completion",
			"choices": []map[string]any{
				{
					"index":         0,
					"finish_reason": "stop",
					"message": map[string]any{
						"role":    "assistant",
						"content": "I see a bright blue coffee mug sitting on a wooden desk.",
					},
				},
			},
		})
	}))
	defer srv.Close()

	cfg := openai.DefaultConfig("test")
	cfg.BaseURL = srv.URL + "/v1"
	cl := openai.NewClientWithConfig(cfg)

	fakeJPEG := []byte{0xFF, 0xD8, 0xFF, 0xE0, 0x00, 0x10, 'J', 'F', 'I', 'F', 0xFF, 0xD9}
	desc, _, err := DescribeImageWithProfile(context.Background(), cl, "qwen4-35b-a3b", ModelProfile{
		Name:            "vision",
		ReasoningEffort: "low",
		Temperature:     0.5,
		MaxTokens:       256,
	}, fakeJPEG, "What is on the desk?")
	if err != nil {
		t.Fatalf("DescribeImageWithProfile error: %v", err)
	}
	if !sawImageURL {
		t.Fatal("expected data:image/jpeg;base64 payload in multimodal request")
	}
	if !strings.Contains(desc, "coffee mug") {
		t.Fatalf("unexpected description: %q", desc)
	}
}
