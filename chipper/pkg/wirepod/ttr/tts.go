package wirepod_ttr

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/fforchino/vector-go-sdk/pkg/vector"
	"github.com/fforchino/vector-go-sdk/pkg/vectorpb"
	"github.com/kercre123/wire-pod/chipper/pkg/logger"
	"github.com/kercre123/wire-pod/chipper/pkg/vars"
)

const ttsConfigFilename = "./ttsConfig.json"

// TTSConfig controls how Vector speaks agent/KG responses.
type TTSConfig struct {
	Provider string `json:"provider"` // "vector" (default), "macos", "openai"
	Voice    string `json:"voice"`    // e.g. "Samantha", "Daniel", "Fred", "alloy", "nova"
	Rate     int    `json:"rate"`     // macOS say WPM (default 185)
	Volume   int    `json:"volume"`   // 1..100 for ExternalAudioStreamPlayback (default 85)
	Endpoint string `json:"endpoint"` // OpenAI-compatible base URL (optional)
	Model    string `json:"model"`    // OpenAI TTS model (default "tts-1")
	APIKey   string `json:"api_key,omitempty"`
}

var (
	ttsMu     sync.RWMutex
	ttsLoaded bool
	ttsCfg    = TTSConfig{
		Provider: "vector",
		Voice:    "Samantha",
		Rate:     185,
		Volume:   85,
		Model:    "tts-1",
	}
)

func loadTTSConfigLocked() {
	if ttsLoaded {
		return
	}
	ttsLoaded = true
	if raw, err := os.ReadFile(ttsConfigFilename); err == nil {
		var disk TTSConfig
		if json.Unmarshal(raw, &disk) == nil {
			mergeTTSConfig(&ttsCfg, disk)
		}
	}
	if p := strings.TrimSpace(os.Getenv("TTS_PROVIDER")); p != "" {
		ttsCfg.Provider = strings.ToLower(p)
	}
	if v := strings.TrimSpace(os.Getenv("TTS_VOICE")); v != "" {
		ttsCfg.Voice = v
	}
	if ep := strings.TrimSpace(os.Getenv("TTS_ENDPOINT")); ep != "" {
		ttsCfg.Endpoint = ep
	}
}

func mergeTTSConfig(dst *TTSConfig, src TTSConfig) {
	if p := strings.ToLower(strings.TrimSpace(src.Provider)); p != "" {
		dst.Provider = p
	}
	if v := strings.TrimSpace(src.Voice); v != "" {
		dst.Voice = v
	}
	if src.Rate >= 80 && src.Rate <= 400 {
		dst.Rate = src.Rate
	}
	if src.Volume >= 1 && src.Volume <= 100 {
		dst.Volume = src.Volume
	}
	if ep := strings.TrimSpace(src.Endpoint); ep != "" {
		dst.Endpoint = ep
	}
	if m := strings.TrimSpace(src.Model); m != "" {
		dst.Model = m
	}
	if k := strings.TrimSpace(src.APIKey); k != "" {
		dst.APIKey = k
	}
}

// GetTTSConfig returns a copy of the active TTS configuration.
func GetTTSConfig() TTSConfig {
	ttsMu.Lock()
	defer ttsMu.Unlock()
	loadTTSConfigLocked()
	return ttsCfg
}

// SetTTSConfig updates and persists the TTS configuration.
func SetTTSConfig(update TTSConfig) (TTSConfig, error) {
	ttsMu.Lock()
	defer ttsMu.Unlock()
	loadTTSConfigLocked()

	next := ttsCfg
	mergeTTSConfig(&next, update)
	switch next.Provider {
	case "vector", "macos", "openai":
	default:
		return ttsCfg, fmt.Errorf("unsupported tts provider %q (expected vector, macos, or openai)", next.Provider)
	}
	ttsCfg = next
	if raw, err := json.MarshalIndent(ttsCfg, "", "  "); err == nil {
		_ = vars.WriteFileAtomic(ttsConfigFilename, raw, 0600)
	}
	return ttsCfg, nil
}

// synthesizeMacOSPCM uses macOS `say` + `ffmpeg` to produce clean 16kHz mono s16le PCM.
func synthesizeMacOSPCM(ctx context.Context, text, voice string, rate int) ([]byte, error) {
	if voice == "" {
		voice = "Samantha"
	}
	if rate < 80 || rate > 400 {
		rate = 185
	}
	tmpDir, err := os.MkdirTemp("", "wirepod-tts-*")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(tmpDir)

	aiffPath := filepath.Join(tmpDir, "speech.aiff")
	sayCmd := exec.CommandContext(ctx, "/usr/bin/say", "-v", voice, "-r", fmt.Sprint(rate), "-o", aiffPath, "--", text)
	if out, err := sayCmd.CombinedOutput(); err != nil {
		return nil, fmt.Errorf("macOS say failed: %w (%s)", err, strings.TrimSpace(string(out)))
	}

	ffmpegBin := "/opt/homebrew/bin/ffmpeg"
	if _, err := os.Stat(ffmpegBin); err != nil {
		ffmpegBin = "ffmpeg"
	}
	ffCmd := exec.CommandContext(ctx, ffmpegBin,
		"-hide_banner", "-loglevel", "error",
		"-i", aiffPath,
		"-ar", "16000",
		"-ac", "1",
		"-af", "highpass=f=120,lowpass=f=6500,volume=1.8,alimiter=limit=0.92",
		"-f", "s16le",
		"pipe:1",
	)
	var stdout, stderr bytes.Buffer
	ffCmd.Stdout = &stdout
	ffCmd.Stderr = &stderr
	if err := ffCmd.Run(); err != nil {
		return nil, fmt.Errorf("ffmpeg convert failed: %w (%s)", err, strings.TrimSpace(stderr.String()))
	}
	if stdout.Len() == 0 {
		return nil, errors.New("ffmpeg produced empty PCM")
	}
	return stdout.Bytes(), nil
}

// synthesizeOpenAIPCM calls an OpenAI-compatible /v1/audio/speech endpoint returning 24kHz PCM,
// then downsamples to 16kHz mono s16le PCM.
func synthesizeOpenAIPCM(ctx context.Context, cfg TTSConfig, text string) ([]byte, error) {
	base := strings.TrimRight(cfg.Endpoint, "/")
	if base == "" {
		base = "https://api.openai.com/v1"
	}
	apiKey := cfg.APIKey
	if apiKey == "" {
		apiKey = vars.Config().Knowledge.Key
	}
	model := cfg.Model
	if model == "" {
		model = "tts-1"
	}
	voice := cfg.Voice
	if voice == "" {
		voice = "alloy"
	}
	payload, err := json.Marshal(map[string]any{
		"model":           model,
		"input":           text,
		"voice":           voice,
		"response_format": "pcm",
	})
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/audio/speech", bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	if apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+apiKey)
	}
	client := &http.Client{Timeout: 20 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		body, _ := io.ReadAll(resp.Body)
		return nil, fmt.Errorf("TTS HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	raw24k, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	if len(raw24k) == 0 {
		return nil, errors.New("empty PCM from TTS endpoint")
	}
	pcm16k := downsample24kTo16kLinear(raw24k)
	return lowPassFilter(pcm16k, 4000, 16000), nil
}

// chunkPCM16 splits 16kHz s16le PCM into padded 1024-byte frames for Vector ExternalAudioStreamPlayback.
func chunkPCM16(pcm []byte) [][]byte {
	const frameSize = 1024
	if len(pcm) == 0 {
		return nil
	}
	chunks := make([][]byte, 0, (len(pcm)+frameSize-1)/frameSize)
	for off := 0; off < len(pcm); off += frameSize {
		end := off + frameSize
		if end > len(pcm) {
			frame := make([]byte, frameSize)
			copy(frame, pcm[off:])
			chunks = append(chunks, frame)
		} else {
			chunks = append(chunks, pcm[off:end])
		}
	}
	return chunks
}

// streamPCMToVector plays 16kHz mono s16le PCM over Vector's speaker via ExternalAudioStreamPlayback.
func streamPCMToVector(ctx context.Context, robot *vector.Vector, pcm []byte, volume int) error {
	if len(pcm) == 0 {
		return nil
	}
	if volume < 1 {
		volume = 85
	}
	if volume > 100 {
		volume = 100
	}
	stream, err := robot.Conn.ExternalAudioStreamPlayback(ctx)
	if err != nil {
		return err
	}
	if err := stream.Send(&vectorpb.ExternalAudioStreamRequest{
		AudioRequestType: &vectorpb.ExternalAudioStreamRequest_AudioStreamPrepare{
			AudioStreamPrepare: &vectorpb.ExternalAudioStreamPrepare{
				AudioFrameRate: 16000,
				AudioVolume:    uint32(volume),
			},
		},
	}); err != nil {
		return err
	}

	chunks := chunkPCM16(pcm)
	for _, chunk := range chunks {
		if ctx.Err() != nil {
			_ = stream.Send(&vectorpb.ExternalAudioStreamRequest{
				AudioRequestType: &vectorpb.ExternalAudioStreamRequest_AudioStreamCancel{
					AudioStreamCancel: &vectorpb.ExternalAudioStreamCancel{},
				},
			})
			return ctx.Err()
		}
		if err := stream.Send(&vectorpb.ExternalAudioStreamRequest{
			AudioRequestType: &vectorpb.ExternalAudioStreamRequest_AudioStreamChunk{
				AudioStreamChunk: &vectorpb.ExternalAudioStreamChunk{
					AudioChunkSizeBytes: uint32(len(chunk)),
					AudioChunkSamples:   chunk,
				},
			},
		}); err != nil {
			return err
		}
		// 1024 bytes @ 16kHz s16le = 32ms of audio; pace slightly under realtime to keep buffer smooth.
		time.Sleep(28 * time.Millisecond)
	}
	_ = stream.Send(&vectorpb.ExternalAudioStreamRequest{
		AudioRequestType: &vectorpb.ExternalAudioStreamRequest_AudioStreamComplete{
			AudioStreamComplete: &vectorpb.ExternalAudioStreamComplete{},
		},
	})
	// Allow final buffered audio tail to finish playing cleanly.
	time.Sleep(250 * time.Millisecond)
	return nil
}

// SpeakWithConfiguredTTS speaks text using the configured TTS provider, falling back to Vector's native voice on error.
func SpeakWithConfiguredTTS(ctx context.Context, robot *vector.Vector, text string) error {
	clean := strings.TrimSpace(removeSpecialCharacters(text))
	if clean == "" {
		return nil
	}
	cfg := GetTTSConfig()

	switch cfg.Provider {
	case "macos":
		started := time.Now()
		pcm, err := synthesizeMacOSPCM(ctx, clean, cfg.Voice, cfg.Rate)
		if err != nil {
			logger.Println("macOS TTS error, falling back to Vector voice: " + err.Error())
		} else {
			logger.Println(fmt.Sprintf("macOS TTS (%s) synthesized %d bytes in %dms", cfg.Voice, len(pcm), time.Since(started).Milliseconds()))
			if err := streamPCMToVector(ctx, robot, pcm, cfg.Volume); err == nil {
				return nil
			} else {
				logger.Println("ExternalAudioStreamPlayback error, falling back to Vector voice: " + err.Error())
			}
		}
	case "openai":
		started := time.Now()
		pcm, err := synthesizeOpenAIPCM(ctx, cfg, clean)
		if err != nil {
			logger.Println("OpenAI TTS error, falling back to Vector voice: " + err.Error())
		} else {
			logger.Println(fmt.Sprintf("OpenAI TTS (%s) synthesized %d bytes in %dms", cfg.Voice, len(pcm), time.Since(started).Milliseconds()))
			if err := streamPCMToVector(ctx, robot, pcm, cfg.Volume); err == nil {
				return nil
			} else {
				logger.Println("ExternalAudioStreamPlayback error, falling back to Vector voice: " + err.Error())
			}
		}
	}

	_, err := robot.Conn.SayText(ctx, &vectorpb.SayTextRequest{
		Text:           clean,
		UseVectorVoice: true,
		DurationScalar: 0.95,
	})
	return err
}
