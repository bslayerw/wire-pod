package wirepod_ttr

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/kercre123/wire-pod/chipper/pkg/logger"
	"github.com/sashabaranov/go-openai"
)

// LastVisionImagePath returns the path where the most recent vision frame is saved for inspection.
func LastVisionImagePath() string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return "/tmp/vector-last-vision.jpg"
	}
	return filepath.Join(home, "Library", "Logs", "vector-last-vision.jpg")
}

// SaveLastVisionImage writes the JPEG frame atomically for debugging / /api-sdk/last_vision_image.
func SaveLastVisionImage(jpegBytes []byte) string {
	p := LastVisionImagePath()
	_ = os.MkdirAll(filepath.Dir(p), 0755)
	if err := os.WriteFile(p, jpegBytes, 0644); err != nil {
		logger.Println("Vision: could not save debug frame: " + err.Error())
		return ""
	}
	return p
}

// DescribeImageWithProfile sends a JPEG image and question to the vision routing profile.
func DescribeImageWithProfile(
	ctx context.Context,
	client *openai.Client,
	model string,
	profile ModelProfile,
	jpegBytes []byte,
	question string,
) (string, int64, error) {
	if len(jpegBytes) == 0 {
		return "", 0, errors.New("empty image bytes")
	}
	if strings.TrimSpace(question) == "" {
		question = "Briefly describe what is directly in front of the robot in 1-2 short spoken sentences."
	}
	started := time.Now()
	b64 := base64.StdEncoding.EncodeToString(jpegBytes)

	maxTokens := profile.MaxTokens
	if maxTokens <= 0 {
		maxTokens = 512
	}
	// Leave Temperature at 0 when unset so server-side sampling defaults apply.
	temp := profile.Temperature
	if temp < 0 {
		temp = 0
	}
	effort := NormalizeReasoningEffort(profile.ReasoningEffort)

	req := openai.ChatCompletionRequest{
		Model:               model,
		MaxCompletionTokens: maxTokens,
		Temperature:         temp,
		ReasoningEffort:     effort,
		Messages: []openai.ChatCompletionMessage{
			{
				Role:    openai.ChatMessageRoleSystem,
				Content: "You are the vision system for Vector, a small desk robot looking through his front camera. Describe only what is clearly visible in the image accurately and concisely (1-2 short plain sentences, no markdown or emojis). Note dominant colors, people, or objects if visible.",
			},
			{
				Role: openai.ChatMessageRoleUser,
				MultiContent: []openai.ChatMessagePart{
					{
						Type: openai.ChatMessagePartTypeText,
						Text: question,
					},
					{
						Type: openai.ChatMessagePartTypeImageURL,
						ImageURL: &openai.ChatMessageImageURL{
							URL:    fmt.Sprintf("data:image/jpeg;base64,%s", b64),
							Detail: openai.ImageURLDetailAuto,
						},
					},
				},
			},
		},
	}

	resp, err := client.CreateChatCompletion(ctx, req)
	durMs := time.Since(started).Milliseconds()
	if err != nil {
		return "", durMs, err
	}
	if len(resp.Choices) == 0 {
		return "", durMs, errors.New("vision model returned no choices")
	}
	return strings.TrimSpace(removeSpecialCharacters(resp.Choices[0].Message.Content)), durMs, nil
}
