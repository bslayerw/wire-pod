package wirepod_vosk

import (
	"encoding/binary"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestBuildPCM16Wav(t *testing.T) {
	pcm := make([]byte, 3200)
	wav := buildPCM16Wav(pcm, 16000)
	if len(wav) != 44+len(pcm) {
		t.Fatalf("expected length %d, got %d", 44+len(pcm), len(wav))
	}
	if string(wav[0:4]) != "RIFF" || string(wav[8:12]) != "WAVE" {
		t.Fatalf("invalid RIFF/WAVE header")
	}
	sr := binary.LittleEndian.Uint32(wav[24:28])
	if sr != 16000 {
		t.Fatalf("expected 16000Hz, got %d", sr)
	}
}

func TestCleanWhisperTranscript(t *testing.T) {
	cases := map[string]string{
		" How are you?\n":                             "how are you",
		"[BLANK_AUDIO]":                               "",
		"Make your eyes purple, and check battery!":   "make your eyes purple, and check battery",
		" (music)  Turn   on   rainbow eyes... ":      "turn on rainbow eyes",
	}
	for in, want := range cases {
		if got := cleanWhisperTranscript(in); got != want {
			t.Errorf("cleanWhisperTranscript(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestTranscribeWithWhisperServer(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseMultipartForm(4 << 20); err != nil {
			t.Fatalf("ParseMultipartForm: %v", err)
		}
		if _, _, err := r.FormFile("file"); err != nil {
			t.Fatalf("expected file upload: %v", err)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"text":" Make your eyes purple! \n"}`))
	}))
	defer srv.Close()

	text, _, err := transcribeWithWhisperServer(srv.URL, make([]byte, 3200), "en")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if text != "make your eyes purple" {
		t.Fatalf("got %q, want %q", text, "make your eyes purple")
	}
}
