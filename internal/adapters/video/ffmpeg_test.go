package video

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"

	"code-base-golang/internal/dtos"
)

func TestFFmpegVisualExtractor_LookPath(t *testing.T) {
	extractor := NewFFmpegVisualExtractor()
	if extractor == nil {
		t.Fatal("expected non-nil extractor")
	}
}

func TestFFmpegVisualExtractor_EmptyInput(t *testing.T) {
	extractor := &FFmpegVisualExtractor{binaryPath: "/bin/sh"}
	_, err := extractor.ExtractKeyframes(context.Background(), nil, "test.mp4", dtos.KeyframeExtractionOptions{})
	if !errors.Is(err, ErrEmptyInput) {
		t.Errorf("expected ErrEmptyInput, got %v", err)
	}
}

func TestFFmpegVisualExtractor_MissingBinary(t *testing.T) {
	extractor := &FFmpegVisualExtractor{binaryPath: ""}
	_, err := extractor.ExtractKeyframes(context.Background(), strings.NewReader("dummy"), "test.mp4", dtos.KeyframeExtractionOptions{})
	if !errors.Is(err, ErrFFmpegNotFound) {
		t.Errorf("expected ErrFFmpegNotFound, got %v", err)
	}
}

func TestParseShowinfoTimestamps(t *testing.T) {
	sampleOutput := `
[Parsed_showinfo_1 @ 0x55d7f0] n: 0 pts: -23 pts_time: -0.023000 pos: 512 fmt: yuv420p
[Parsed_showinfo_1 @ 0x55d7f0] n: 1 pts: 12000 pts_time: 12.500000 pos: 1024 fmt: yuv420p
[Parsed_showinfo_1 @ 0x55d7f0] n: 2 pts: 48000 pts_time: 50.000000 pos: 2048 fmt: yuv420p
[Parsed_showinfo_1 @ 0x55d7f0] n: 3 pts: 96000 pts_time: 100.25 pos: 4096 fmt: yuv420p
`
	ts := parseShowinfoTimestamps(sampleOutput)
	if len(ts) != 4 {
		t.Fatalf("expected 4 timestamps, got %d", len(ts))
	}
	if ts[0] != -0.023 || ts[1] != 12.5 || ts[2] != 50.0 || ts[3] != 100.25 {
		t.Errorf("unexpected parsed timestamps: %v", ts)
	}
}

func TestFFmpegVisualExtractor_ContextCanceled(t *testing.T) {
	extractor := &FFmpegVisualExtractor{binaryPath: "/bin/sleep"}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	_, err := extractor.ExtractKeyframes(ctx, strings.NewReader("dummy video content"), "test.mp4", dtos.KeyframeExtractionOptions{})
	if !errors.Is(err, context.Canceled) {
		t.Errorf("expected context.Canceled, got %v", err)
	}
}

func TestIsTimestampCovered(t *testing.T) {
	frames := []dtos.ExtractedKeyframe{
		{TimestampSeconds: 10.0},
		{TimestampSeconds: 30.0},
	}

	if !isTimestampCovered(frames, 12.0, 5.0) {
		t.Errorf("expected 12.0s to be covered by 10.0s frame with 5.0s window")
	}
	if isTimestampCovered(frames, 20.0, 5.0) {
		t.Errorf("expected 20.0s not to be covered with 5.0s window")
	}
}

func TestDownsampleKeyframes(t *testing.T) {
	var frames []dtos.ExtractedKeyframe
	for i := 0; i < 100; i++ {
		frames = append(frames, dtos.ExtractedKeyframe{
			TimestampSeconds: float64(i * 10),
			SequenceOrder:    i + 1,
		})
	}

	downsampled := downsampleKeyframes(frames, 10)
	if len(downsampled) != 10 {
		t.Fatalf("expected 10 frames, got %d", len(downsampled))
	}
	if downsampled[0].TimestampSeconds != 0 {
		t.Errorf("expected first frame at 0s, got %.1fs", downsampled[0].TimestampSeconds)
	}
	if downsampled[len(downsampled)-1].TimestampSeconds != 990 {
		t.Errorf("expected last frame at 990s, got %.1fs", downsampled[len(downsampled)-1].TimestampSeconds)
	}

	// Test downsampling to 1 frame (division by zero guardrail)
	single := downsampleKeyframes(frames, 1)
	if len(single) != 1 {
		t.Fatalf("expected 1 frame, got %d", len(single))
	}
	if single[0].TimestampSeconds != 0 {
		t.Errorf("expected frame at 0s, got %.1fs", single[0].TimestampSeconds)
	}

	// Test downsampling to 2 frames (first and last)
	pair := downsampleKeyframes(frames, 2)
	if len(pair) != 2 {
		t.Fatalf("expected 2 frames, got %d", len(pair))
	}
	if pair[0].TimestampSeconds != 0 || pair[1].TimestampSeconds != 990 {
		t.Errorf("expected [0s, 990s], got [%.1fs, %.1fs]", pair[0].TimestampSeconds, pair[1].TimestampSeconds)
	}
}

func TestDeduplicateKeyframes_SlidingWindowOscillation(t *testing.T) {
	// Distinct 64-bit hashes with large Hamming distances (> DefaultHammingThreshold=5)
	const (
		hashA uint64 = 0x0000000000000000
		hashB uint64 = 0xFFFFFFFFFFFFFFFF
		hashC uint64 = 0x0F0F0F0F0F0F0F0F
		// hashANear differs from hashA by 2 bits (within DefaultHammingThreshold=5)
		hashANear uint64 = 0x0000000000000003
	)

	candidates := []dtos.ExtractedKeyframe{
		{TimestampSeconds: 0, DHash: hashA},      // keep (A)
		{TimestampSeconds: 10, DHash: hashB},     // keep (B)
		{TimestampSeconds: 20, DHash: hashA},     // drop (oscillating A -> B -> A)
		{TimestampSeconds: 30, DHash: hashANear}, // drop (near-duplicate of A in window)
		{TimestampSeconds: 32, DHash: hashC},     // drop (violates minInterval=5.0s from 10s? No, last accepted is 10s -> 32-10=22s >= 5s, so let's test minInterval next)
	}

	// Test A -> B -> A -> ANear -> C with minInterval 5s
	res := deduplicateKeyframes(candidates, 5.0, 20)
	if len(res) != 3 {
		t.Fatalf("expected 3 deduplicated frames (A, B, C), got %d", len(res))
	}
	if res[0].TimestampSeconds != 0 || res[1].TimestampSeconds != 10 || res[2].TimestampSeconds != 32 {
		t.Errorf("unexpected timestamps kept: %v, %v, %v", res[0].TimestampSeconds, res[1].TimestampSeconds, res[2].TimestampSeconds)
	}
	if res[2].SequenceOrder != 3 {
		t.Errorf("expected SequenceOrder=3, got %d", res[2].SequenceOrder)
	}

	// Test sliding window eviction: windowSize=2, sequence A -> B -> C -> A should keep final A
	evictionCandidates := []dtos.ExtractedKeyframe{
		{TimestampSeconds: 0, DHash: hashA},
		{TimestampSeconds: 10, DHash: hashB},
		{TimestampSeconds: 20, DHash: hashC},
		{TimestampSeconds: 30, DHash: hashA},
	}
	evictedRes := deduplicateKeyframes(evictionCandidates, 5.0, 2)
	if len(evictedRes) != 4 {
		t.Fatalf("expected 4 frames after window eviction of A, got %d", len(evictedRes))
	}
}

func TestDownsampleKeyframes_ImportanceWeighted(t *testing.T) {
	// Create 10 frames where most have identical/low-change DHash (0x0),
	// except frame at index 3 (t=30s) and index 7 (t=70s) which have dramatic visual changes.
	const (
		baseHash      uint64 = 0x0000000000000000
		criticalSlide uint64 = 0xFFFFFFFFFFFFFFFF // 64-bit difference from neighbors
		codeDemo      uint64 = 0x00000000FFFFFFFF // 32-bit difference from neighbors
	)

	frames := make([]dtos.ExtractedKeyframe, 10)
	for i := 0; i < 10; i++ {
		frames[i] = dtos.ExtractedKeyframe{
			TimestampSeconds: float64(i * 10),
			DHash:            baseHash,
			SequenceOrder:    i + 1,
		}
	}
	frames[3].DHash = criticalSlide
	frames[7].DHash = codeDemo

	// Target 4 frames: must keep first (0s), last (90s), and the 2 highest-importance interior frames (30s, 70s).
	downsampled := downsampleKeyframes(frames, 4)
	if len(downsampled) != 4 {
		t.Fatalf("expected 4 frames, got %d", len(downsampled))
	}

	expectedTs := []float64{0, 30, 70, 90}
	for i, want := range expectedTs {
		if downsampled[i].TimestampSeconds != want {
			t.Errorf("frame[%d]: expected timestamp %.1fs, got %.1fs", i, want, downsampled[i].TimestampSeconds)
		}
	}
}

func TestMockVisualExtractor(t *testing.T) {
	mock := NewMockVisualExtractor()
	frames, err := mock.ExtractKeyframes(context.Background(), bytes.NewReader([]byte("test")), "video.mp4", dtos.KeyframeExtractionOptions{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(frames) != 2 {
		t.Fatalf("expected 2 keyframes, got %d", len(frames))
	}

	// Test nil reader
	_, err = mock.ExtractKeyframes(context.Background(), nil, "video.mp4", dtos.KeyframeExtractionOptions{})
	if !errors.Is(err, ErrEmptyInput) {
		t.Errorf("expected ErrEmptyInput, got %v", err)
	}
}

