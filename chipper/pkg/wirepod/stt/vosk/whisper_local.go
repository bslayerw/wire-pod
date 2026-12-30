package wirepod_vosk

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/kercre123/wire-pod/chipper/pkg/logger"
	"github.com/kercre123/wire-pod/chipper/pkg/vars"
	sr "github.com/kercre123/wire-pod/chipper/pkg/wirepod/speechrequest"
)

const defaultWhisperServerURL = "http://127.0.0.1:8178/inference"

var (
	whisperBracketRe = regexp.MustCompile(`\[[^\]]*\]|\([^)]*\)`)
	whisperSpaceRe   = regexp.MustCompile(`\s+`)
	whisperHTTP      = &http.Client{Timeout: 8 * time.Second}
)

func whisperServerURL() string {
	v := strings.TrimSpace(os.Getenv("WHISPER_SERVER_URL"))
	if strings.EqualFold(v, "off") || strings.EqualFold(v, "disabled") || strings.EqualFold(v, "none") {
		return ""
	}
	if v != "" {
		return v
	}
	return defaultWhisperServerURL
}

// buildPCM16Wav wraps raw 16kHz 16-bit mono PCM into a standard 44-byte RIFF WAV header.
func buildPCM16Wav(pcm []byte, sampleRate uint32) []byte {
	const (
		numChannels   uint16 = 1
		bitsPerSample uint16 = 16
	)
	byteRate := sampleRate * uint32(numChannels) * uint32(bitsPerSample) / 8
	blockAlign := numChannels * bitsPerSample / 8
	dataSize := uint32(len(pcm))
	chunkSize := 36 + dataSize

	var buf bytes.Buffer
	buf.Grow(44 + len(pcm))
	buf.WriteString("RIFF")
	_ = binary.Write(&buf, binary.LittleEndian, chunkSize)
	buf.WriteString("WAVE")
	buf.WriteString("fmt ")
	_ = binary.Write(&buf, binary.LittleEndian, uint32(16))
	_ = binary.Write(&buf, binary.LittleEndian, uint16(1)) // PCM
	_ = binary.Write(&buf, binary.LittleEndian, numChannels)
	_ = binary.Write(&buf, binary.LittleEndian, sampleRate)
	_ = binary.Write(&buf, binary.LittleEndian, byteRate)
	_ = binary.Write(&buf, binary.LittleEndian, blockAlign)
	_ = binary.Write(&buf, binary.LittleEndian, bitsPerSample)
	buf.WriteString("data")
	_ = binary.Write(&buf, binary.LittleEndian, dataSize)
	buf.Write(pcm)
	return buf.Bytes()
}

// cleanWhisperTranscript strips Whisper non-speech tags like [BLANK_AUDIO] and normalizes
// whitespace/trailing punctuation so WirePod intent matching works cleanly.
func cleanWhisperTranscript(raw string) string {
	s := whisperBracketRe.ReplaceAllString(raw, " ")
	s = strings.TrimSpace(s)
	s = whisperSpaceRe.ReplaceAllString(s, " ")
	s = strings.TrimRight(s, ".?!,;: ")
	return strings.ToLower(strings.TrimSpace(s))
}

func transcribeWithWhisperServer(endpoint string, pcm []byte, lang string) (string, time.Duration, error) {
	started := time.Now()
	wavBytes := buildPCM16Wav(pcm, 16000)

	var body bytes.Buffer
	w := multipart.NewWriter(&body)
	part, err := w.CreateFormFile("file", "audio.wav")
	if err != nil {
		return "", 0, err
	}
	if _, err := part.Write(wavBytes); err != nil {
		return "", 0, err
	}
	_ = w.WriteField("response_format", "json")
	_ = w.WriteField("temperature", "0.0")
	if lang != "" {
		_ = w.WriteField("language", lang)
	}
	_ = w.Close()

	req, err := http.NewRequest(http.MethodPost, endpoint, &body)
	if err != nil {
		return "", 0, err
	}
	req.Header.Set("Content-Type", w.FormDataContentType())

	resp, err := whisperHTTP.Do(req)
	if err != nil {
		return "", time.Since(started), err
	}
	defer resp.Body.Close()

	respBytes, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", time.Since(started), err
	}
	if resp.StatusCode >= 300 {
		return "", time.Since(started), fmt.Errorf("whisper-server HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(respBytes)))
	}

	var parsed struct {
		Text string `json:"text"`
	}
	if err := json.Unmarshal(respBytes, &parsed); err != nil {
		return "", time.Since(started), err
	}
	return cleanWhisperTranscript(parsed.Text), time.Since(started), nil
}

func transcribePCMWithVoskFallback(pcm []byte, withGrm bool) (string, error) {
	arec, err := getRec(withGrm)
	if err != nil {
		return "", err
	}
	defer releaseRec(arec)
	rec := arec.Rec
	rec.SetWords(1)
	for _, sample := range sr.SplitVAD(pcm) {
		rec.AcceptWaveform(sample)
	}
	return finalText(rec), nil
}

func sttWithLocalWhisper(req sr.SpeechRequest, endpoint string) (string, error) {
	logger.Println("(Bot " + req.Device + ", Whisper Metal) Listening...")
	req.DetectEndOfSpeech()
	for {
		_, err := req.GetNextStreamChunk()
		if err != nil {
			return "", err
		}
		speechIsDone, _ := req.DetectEndOfSpeech()
		if speechIsDone {
			break
		}
	}

	lang := "en"
	if l := strings.TrimSpace(vars.Config().STT.Language); l != "" {
		lang = strings.Split(l, "-")[0]
	}

	text, dur, err := transcribeWithWhisperServer(endpoint, req.DecodedMicData, lang)
	if err == nil {
		logger.Println(fmt.Sprintf("Bot %s Transcribed text (Whisper Metal, %dms): %s", req.Device, dur.Milliseconds(), text))
		return text, nil
	}

	logger.Println("Whisper Metal error (" + err.Error() + "), falling back to Vosk")
	withGrm := !(vars.Config().Knowledge.IntentGraph || req.IsKG) && GrammerEnable
	fallbackText, fbErr := transcribePCMWithVoskFallback(req.DecodedMicData, withGrm)
	if fbErr != nil {
		return "", err
	}
	logger.Println("Bot " + req.Device + " Transcribed text (Vosk fallback): " + fallbackText)
	return fallbackText, nil
}
