package wirepod_ttr

import (
	"context"
	"runtime"
	"testing"
)

func TestChunkPCM16Padding(t *testing.T) {
	chunks := chunkPCM16(make([]byte, 2500))
	if len(chunks) != 3 {
		t.Fatalf("expected 3 chunks, got %d", len(chunks))
	}
	for i, c := range chunks {
		if len(c) != 1024 {
			t.Fatalf("chunk %d length = %d, want 1024", i, len(c))
		}
	}
}

func TestSynthesizeMacOSPCM(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("macOS only")
	}
	pcm, err := synthesizeMacOSPCM(context.Background(), "Hello Vector", "Samantha", 185)
	if err != nil {
		t.Fatalf("synthesizeMacOSPCM failed: %v", err)
	}
	if len(pcm) < 4000 {
		t.Fatalf("expected substantial PCM output, got %d bytes", len(pcm))
	}
	if len(pcm)%2 != 0 {
		t.Fatalf("PCM length %d is not 16-bit aligned", len(pcm))
	}
}
