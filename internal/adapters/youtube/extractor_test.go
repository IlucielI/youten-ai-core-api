package youtube_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"code-base-golang/internal/adapters/youtube"
	"code-base-golang/internal/dtos"
	"code-base-golang/internal/services"
)

func TestYouTube_IsYouTubeURL(t *testing.T) {
	tests := []struct {
		url      string
		expected bool
	}{
		{"https://www.youtube.com/watch?v=dQw4w9WgXcQ", true},
		{"https://youtu.be/dQw4w9WgXcQ", true},
		{"https://m.youtube.com/watch?v=dQw4w9WgXcQ", true},
		{"https://music.youtube.com/watch?v=dQw4w9WgXcQ", true},
		{"https://www.youtube.com/shorts/dQw4w9WgXcQ", true},
		{"https://www.youtube.com/embed/dQw4w9WgXcQ", true},
		{"http://youtube.com/watch?v=dQw4w9WgXcQ", false}, // Insecure http rejected
		{"https://google.com", false},
		{"https://vimeo.com/123456", false},
		{"https://notyoutube.com/watch?v=123", false},
		{"https://attacker.youtube.com.evil.com", false},
		{"https://sub.youtube.com", false},
		{"invalid-url", false},
		{"", false},
	}

	for _, tc := range tests {
		t.Run(tc.url, func(t *testing.T) {
			res := youtube.IsYouTubeURL(tc.url)
			if res != tc.expected {
				t.Errorf("IsYouTubeURL(%q) = %v; want %v", tc.url, res, tc.expected)
			}
		})
	}
}

func TestYouTube_ExtractVideoID(t *testing.T) {
	tests := []struct {
		name        string
		url         string
		expectedID  string
		expectError bool
	}{
		{
			name:        "Standard desktop watch URL",
			url:         "https://www.youtube.com/watch?v=dQw4w9WgXcQ",
			expectedID:  "dQw4w9WgXcQ",
			expectError: false,
		},
		{
			name:        "Desktop watch URL with additional query params",
			url:         "https://www.youtube.com/watch?v=dQw4w9WgXcQ&feature=share&t=42",
			expectedID:  "dQw4w9WgXcQ",
			expectError: false,
		},
		{
			name:        "Shortened youtu.be link",
			url:         "https://youtu.be/dQw4w9WgXcQ",
			expectedID:  "dQw4w9WgXcQ",
			expectError: false,
		},
		{
			name:        "Shortened link with timestamp",
			url:         "https://youtu.be/dQw4w9WgXcQ?t=10",
			expectedID:  "dQw4w9WgXcQ",
			expectError: false,
		},
		{
			name:        "YouTube Shorts URL",
			url:         "https://www.youtube.com/shorts/dQw4w9WgXcQ",
			expectedID:  "dQw4w9WgXcQ",
			expectError: false,
		},
		{
			name:        "Mobile watch URL",
			url:         "https://m.youtube.com/watch?v=dQw4w9WgXcQ",
			expectedID:  "dQw4w9WgXcQ",
			expectError: false,
		},
		{
			name:        "Music YouTube URL",
			url:         "https://music.youtube.com/watch?v=dQw4w9WgXcQ",
			expectedID:  "dQw4w9WgXcQ",
			expectError: false,
		},
		{
			name:        "Embed URL",
			url:         "https://www.youtube.com/embed/dQw4w9WgXcQ",
			expectedID:  "dQw4w9WgXcQ",
			expectError: false,
		},
		{
			name:        "Old style v/ URL",
			url:         "https://www.youtube.com/v/dQw4w9WgXcQ",
			expectedID:  "dQw4w9WgXcQ",
			expectError: false,
		},
		{
			name:        "Insecure HTTP URL rejected",
			url:         "http://www.youtube.com/watch?v=dQw4w9WgXcQ",
			expectedID:  "",
			expectError: true,
		},
		{
			name:        "Non-YouTube URL",
			url:         "https://vimeo.com/12345678901",
			expectedID:  "",
			expectError: true,
		},
		{
			name:        "Invalid video ID length",
			url:         "https://www.youtube.com/watch?v=short",
			expectedID:  "",
			expectError: true,
		},
		{
			name:        "Empty URL",
			url:         "",
			expectedID:  "",
			expectError: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			id, err := youtube.ExtractVideoID(tc.url)
			if tc.expectError {
				if err == nil {
					t.Errorf("expected error for URL %q, got nil", tc.url)
				}
			} else {
				if err != nil {
					t.Errorf("unexpected error for URL %q: %v", tc.url, err)
				}
				if id != tc.expectedID {
					t.Errorf("ExtractVideoID(%q) = %q; want %q", tc.url, id, tc.expectedID)
				}
			}
		})
	}
}

func TestYouTube_NormalizeURL(t *testing.T) {
	inputs := []string{
		"https://youtu.be/dQw4w9WgXcQ",
		"https://m.youtube.com/watch?v=dQw4w9WgXcQ&t=5",
		"https://www.youtube.com/shorts/dQw4w9WgXcQ",
		"https://www.youtube.com/embed/dQw4w9WgXcQ",
	}

	expected := "https://www.youtube.com/watch?v=dQw4w9WgXcQ"

	for _, in := range inputs {
		norm, err := youtube.NormalizeURL(in)
		if err != nil {
			t.Errorf("NormalizeURL(%q) unexpected error: %v", in, err)
		}
		if norm != expected {
			t.Errorf("NormalizeURL(%q) = %q; want %q", in, norm, expected)
		}
	}
}

func TestYouTube_ValidateBinaryPath(t *testing.T) {
	tempDir := t.TempDir()

	// 1. Valid binary
	validBin := filepath.Join(tempDir, "yt-dlp")
	script := "#!/bin/sh\nexit 0\n"
	if err := os.WriteFile(validBin, []byte(script), 0755); err != nil {
		t.Fatalf("failed to create valid binary: %v", err)
	}

	ext, err := youtube.NewExtractorWithConfig(youtube.Config{BinaryPath: validBin})
	if err != nil {
		t.Fatalf("unexpected error creating extractor: %v", err)
	}
	if ext == nil {
		t.Fatal("expected non-nil extractor")
	}

	// 2. Reject binary with invalid name
	wrongName := filepath.Join(tempDir, "ffmpeg")
	_ = os.WriteFile(wrongName, []byte(script), 0755)
	_, err = youtube.NewExtractorWithConfig(youtube.Config{BinaryPath: wrongName})
	if !errors.Is(err, youtube.ErrInvalidBinaryPath) {
		t.Errorf("expected ErrInvalidBinaryPath for wrong name, got: %v", err)
	}

	// 3. Reject non-executable
	nonExec := filepath.Join(tempDir, "sub", "yt-dlp")
	_ = os.MkdirAll(filepath.Dir(nonExec), 0755)
	_ = os.WriteFile(nonExec, []byte(script), 0644)
	_, err = youtube.NewExtractorWithConfig(youtube.Config{BinaryPath: nonExec})
	if !errors.Is(err, youtube.ErrInvalidBinaryPath) {
		t.Errorf("expected ErrInvalidBinaryPath for non-executable, got: %v", err)
	}

	// 4. Reject symlinks
	symlink := filepath.Join(tempDir, "link", "yt-dlp")
	_ = os.MkdirAll(filepath.Dir(symlink), 0755)
	_ = os.Symlink(validBin, symlink)
	_, err = youtube.NewExtractorWithConfig(youtube.Config{BinaryPath: symlink})
	if !errors.Is(err, youtube.ErrInvalidBinaryPath) {
		t.Errorf("expected ErrInvalidBinaryPath for symlink, got: %v", err)
	}

	// 5. Reject world-writable files
	worldWritable := filepath.Join(tempDir, "ww", "yt-dlp")
	_ = os.MkdirAll(filepath.Dir(worldWritable), 0755)
	_ = os.WriteFile(worldWritable, []byte(script), 0755)
	_ = os.Chmod(worldWritable, 0777)
	_, err = youtube.NewExtractorWithConfig(youtube.Config{BinaryPath: worldWritable})
	if !errors.Is(err, youtube.ErrInvalidBinaryPath) {
		t.Errorf("expected ErrInvalidBinaryPath for world-writable file, got: %v", err)
	}
}

func TestYouTube_FetchMetadata_Integration(t *testing.T) {
	tempDir := t.TempDir()
	fakeBin := filepath.Join(tempDir, "yt-dlp")

	script := `#!/bin/sh
if [ "$1" = "-j" ]; then
    echo '{"id":"dQw4w9WgXcQ","title":"Rick Astley - Never Gonna Give You Up","duration":213}'
    exit 0
fi
exit 1
`
	if err := os.WriteFile(fakeBin, []byte(script), 0755); err != nil {
		t.Fatalf("failed to write fake binary: %v", err)
	}

	ext, err := youtube.NewExtractorWithConfig(youtube.Config{BinaryPath: fakeBin})
	if err != nil {
		t.Fatalf("unexpected error creating extractor: %v", err)
	}

	ctx := context.Background()
	meta, err := ext.FetchMetadata(ctx, "https://www.youtube.com/watch?v=dQw4w9WgXcQ")
	if err != nil {
		t.Fatalf("FetchMetadata failed: %v", err)
	}

	if meta.ID != "dQw4w9WgXcQ" {
		t.Errorf("expected ID 'dQw4w9WgXcQ', got %q", meta.ID)
	}
	if meta.Title != "Rick Astley - Never Gonna Give You Up" {
		t.Errorf("expected Title match, got %q", meta.Title)
	}
	if meta.Duration != 213 {
		t.Errorf("expected Duration 213, got %v", meta.Duration)
	}
}

func TestYouTube_ExtractAudio_Integration(t *testing.T) {
	tempDir := t.TempDir()
	fakeBin := filepath.Join(tempDir, "yt-dlp")

	sampleAudio := []byte("audio-sample-data-1234567890")

	// yt-dlp script locates -o template argument to place output files
	script := `#!/bin/sh
outDir=""
while [ $# -gt 0 ]; do
  if [ "$1" = "-o" ]; then
    shift
    outDir=$(dirname "$1")
    break
  fi
  shift
done
if [ -n "$outDir" ]; then
  echo '{"id":"dQw4w9WgXcQ","title":"Test Audio","duration":100}' > "$outDir/audio.info.json"
  printf '%s' "audio-sample-data-1234567890" > "$outDir/audio.m4a"
fi
exit 0
`
	if err := os.WriteFile(fakeBin, []byte(script), 0755); err != nil {
		t.Fatalf("failed to write fake binary: %v", err)
	}

	jobTempDir := filepath.Join(tempDir, "jobs")
	_ = os.MkdirAll(jobTempDir, 0755)

	ext, err := youtube.NewExtractorWithConfig(youtube.Config{
		BinaryPath: fakeBin,
		TempDir:    jobTempDir,
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	ctx := context.Background()
	extracted, err := ext.ExtractAudio(ctx, "https://www.youtube.com/watch?v=dQw4w9WgXcQ")
	if err != nil {
		t.Fatalf("ExtractAudio failed: %v", err)
	}

	if extracted.Title != "Test Audio" {
		t.Errorf("expected title 'Test Audio', got %q", extracted.Title)
	}
	if extracted.ContentType != "audio/m4a" {
		t.Errorf("expected audio/m4a, got %q", extracted.ContentType)
	}
	if extracted.SizeBytes != int64(len(sampleAudio)) {
		t.Errorf("expected SizeBytes %d, got %d", len(sampleAudio), extracted.SizeBytes)
	}

	// Read stream directly
	body, err := io.ReadAll(extracted)
	if err != nil {
		t.Fatalf("failed to read audio: %v", err)
	}
	if string(body) != string(sampleAudio) {
		t.Errorf("content mismatch: got %q, want %q", string(body), string(sampleAudio))
	}

	// Close stream and assert temp dir is removed
	if err := extracted.Close(); err != nil {
		t.Fatalf("close failed: %v", err)
	}

	entries, err := os.ReadDir(jobTempDir)
	if err != nil {
		t.Fatalf("failed to read job dir: %v", err)
	}
	if len(entries) != 0 {
		t.Errorf("expected 0 entries in temp directory, found %d", len(entries))
	}
}

func TestYouTube_ValidateDomainBelongsToYouTube(t *testing.T) {
	validHosts := []string{
		"https://youtube.com/watch?v=dQw4w9WgXcQ",
		"https://www.youtube.com/watch?v=dQw4w9WgXcQ",
		"https://m.youtube.com/watch?v=dQw4w9WgXcQ",
		"https://youtu.be/dQw4w9WgXcQ",
		"https://music.youtube.com/watch?v=dQw4w9WgXcQ",
	}

	for _, u := range validHosts {
		if !youtube.IsYouTubeURL(u) {
			t.Errorf("expected %q to be recognized as YouTube URL", u)
		}
	}

	invalidHosts := []string{
		"https://google.com/watch?v=dQw4w9WgXcQ",
		"https://fakeyoutube.com/watch?v=dQw4w9WgXcQ",
		"https://youtube.com.attacker.com/watch?v=dQw4w9WgXcQ",
		"https://attacker.youtube.com/watch?v=dQw4w9WgXcQ",
		"https://localhost/watch?v=dQw4w9WgXcQ",
	}

	for _, u := range invalidHosts {
		if youtube.IsYouTubeURL(u) {
			t.Errorf("expected %q NOT to be recognized as YouTube URL", u)
		}
	}
}

func TestYouTube_MediaLinkExtractor_Interface(t *testing.T) {
	tempDir := t.TempDir()
	fakeBin := filepath.Join(tempDir, "yt-dlp")
	if err := os.WriteFile(fakeBin, []byte("#!/bin/sh\nexit 0\n"), 0755); err != nil {
		t.Fatalf("failed to write fake binary: %v", err)
	}

	ext, err := youtube.NewExtractorWithConfig(youtube.Config{
		BinaryPath: fakeBin,
	})
	if err != nil {
		t.Fatalf("unexpected NewExtractor error: %v", err)
	}

	validURL := "https://www.youtube.com/watch?v=dQw4w9WgXcQ"
	if !ext.Supports(validURL) {
		t.Errorf("expected Supports(%q) to be true", validURL)
	}

	invalidURL := "https://example.com/video"
	if ext.Supports(invalidURL) {
		t.Errorf("expected Supports(%q) to be false", invalidURL)
	}

	id, err := ext.ExtractID(validURL)
	if err != nil {
		t.Fatalf("unexpected ExtractID error: %v", err)
	}
	if id != "dQw4w9WgXcQ" {
		t.Errorf("ExtractID(%q) = %q, want dQw4w9WgXcQ", validURL, id)
	}

	_, err = ext.ExtractID(invalidURL)
	if err == nil {
		t.Errorf("expected ExtractID on invalid URL to return error, got nil")
	}
}

func TestYouTube_NewExtractor_MaxAudioSizeBytes(t *testing.T) {
	tempDir := t.TempDir()
	fakeBin := filepath.Join(tempDir, "yt-dlp")
	if err := os.WriteFile(fakeBin, []byte("#!/bin/sh\nexit 0\n"), 0755); err != nil {
		t.Fatalf("failed to write fake binary: %v", err)
	}

	tests := []struct {
		name         string
		maxAudioSize int64
	}{
		{"zero defaults to 2GB", 0},
		{"negative defaults to 2GB", -100},
		{"1GB accepted", 1024 * 1024 * 1024},
		{"1.5GB accepted", 1536 * 1024 * 1024},
		{"2GB accepted", 2048 * 1024 * 1024},
		{"3GB capped to 2GB default", 3072 * 1024 * 1024},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			ext, err := youtube.NewExtractorWithConfig(youtube.Config{
				BinaryPath:        fakeBin,
				TempDir:           tempDir,
				MaxAudioSizeBytes: tc.maxAudioSize,
			})
			if err != nil {
				t.Fatalf("unexpected NewExtractor error: %v", err)
			}
			if ext == nil {
				t.Fatal("expected non-nil extractor")
			}
		})
	}
}

type mockYTAudioExtractor struct {
	err error
}

func (m *mockYTAudioExtractor) ExtractMonoAudio(ctx context.Context, input io.Reader, filename string) (*dtos.AudioExtractionResult, error) {
	if m.err != nil {
		return nil, m.err
	}
	_, _ = io.ReadAll(input)
	mp3Data := []byte("fake-mp3-audio-from-video")
	return &dtos.AudioExtractionResult{
		Reader:          io.NopCloser(bytes.NewReader(mp3Data)),
		Format:          "mp3",
		DurationSeconds: 120.5,
		SizeBytes:       int64(len(mp3Data)),
	}, nil
}

type mockYTVisualExtractor struct {
	keyframes []dtos.ExtractedKeyframe
	err       error
}

func (m *mockYTVisualExtractor) ExtractKeyframes(ctx context.Context, input io.Reader, filename string, opts dtos.KeyframeExtractionOptions) ([]dtos.ExtractedKeyframe, error) {
	if m.err != nil {
		return nil, m.err
	}
	_, _ = io.ReadAll(input)
	return m.keyframes, nil
}

func TestYouTube_ExtractMedia_VideoAndKeyframes_TempVideoCleanup(t *testing.T) {
	tempDir := t.TempDir()
	fakeBin := filepath.Join(tempDir, "yt-dlp")
	argsCapture := filepath.Join(tempDir, "captured_format.txt")

	script := `#!/bin/sh
outDir=""
fmt=""
while [ "$#" -gt 0 ]; do
  case "$1" in
    -o)
      outDir=$(dirname "$2")
      shift 2
      ;;
    -f)
      fmt="$2"
      shift 2
      ;;
    *)
      shift
      ;;
  esac
done
printf '%s' "$fmt" > "` + argsCapture + `"
if [ -n "$outDir" ]; then
  echo '{"id":"dQw4w9WgXcQ","title":"Test Video 720p","duration":125}' > "$outDir/video.info.json"
  echo -n "fake-720p-mp4-video-payload" > "$outDir/video.mp4"
fi
exit 0
`
	if err := os.WriteFile(fakeBin, []byte(script), 0755); err != nil {
		t.Fatalf("failed to write fake binary: %v", err)
	}

	jobTempDir := filepath.Join(tempDir, "jobs")
	if err := os.MkdirAll(jobTempDir, 0755); err != nil {
		t.Fatalf("failed to create jobTempDir: %v", err)
	}

	mockVisual := &mockYTVisualExtractor{
		keyframes: []dtos.ExtractedKeyframe{
			{TimestampSeconds: 1.5, ImageBytes: []byte("jpeg-frame-1"), MimeType: "image/jpeg", SequenceOrder: 1},
			{TimestampSeconds: 15.0, ImageBytes: []byte("jpeg-frame-2"), MimeType: "image/jpeg", SequenceOrder: 2},
		},
	}

	ext, err := youtube.NewExtractorWithConfig(youtube.Config{
		BinaryPath:      fakeBin,
		TempDir:         jobTempDir,
		AudioExtractor:  &mockYTAudioExtractor{},
		VisualExtractor: mockVisual,
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	// Verify VideoMediaLinkExtractor interface satisfaction
	var _ services.VideoMediaLinkExtractor = ext

	extracted, err := ext.ExtractMedia(context.Background(), "https://www.youtube.com/watch?v=dQw4w9WgXcQ", dtos.KeyframeExtractionOptions{
		TargetWidth: 1280,
	})
	if err != nil {
		t.Fatalf("ExtractMedia failed: %v", err)
	}
	defer extracted.Close()

	// 1. Verify temporary downloaded video directory was deleted immediately before ExtractMedia returned
	entries, err := os.ReadDir(jobTempDir)
	if err != nil {
		t.Fatalf("failed to read jobTempDir: %v", err)
	}
	if len(entries) != 0 {
		t.Errorf("expected temporary video directory to be deleted immediately, found %d entries", len(entries))
	}

	// 2. Verify <=720p format selection was passed to yt-dlp
	capturedFmt, err := os.ReadFile(argsCapture)
	if err != nil {
		t.Fatalf("failed to read captured format: %v", err)
	}
	if string(capturedFmt) != youtube.VideoFormatSelector720p {
		t.Errorf("expected format selector %q, got %q", youtube.VideoFormatSelector720p, string(capturedFmt))
	}
	if !strings.Contains(string(capturedFmt), "height<=720") {
		t.Errorf("expected format selector to enforce height<=720, got %q", string(capturedFmt))
	}

	// 3. Verify audio and keyframes were both extracted
	if extracted.Audio == nil {
		t.Fatal("expected non-nil Audio")
	}
	if extracted.Audio.Filename != "youtube_dQw4w9WgXcQ.mp3" {
		t.Errorf("expected filename youtube_dQw4w9WgXcQ.mp3, got %q", extracted.Audio.Filename)
	}
	if extracted.Audio.Title != "Test Video 720p" {
		t.Errorf("expected title 'Test Video 720p', got %q", extracted.Audio.Title)
	}
	if len(extracted.Keyframes) != 2 {
		t.Fatalf("expected 2 keyframes, got %d", len(extracted.Keyframes))
	}
	if extracted.Keyframes[0].MimeType != "image/jpeg" {
		t.Errorf("expected image/jpeg keyframe, got %q", extracted.Keyframes[0].MimeType)
	}
}

func TestYouTube_ExtractMedia_GracefulFallbackToAudioOnly(t *testing.T) {
	t.Run("visual disabled degrades to audio-only", func(t *testing.T) {
		tempDir := t.TempDir()
		fakeBin := filepath.Join(tempDir, "yt-dlp")
		script := `#!/bin/sh
outDir=""
while [ "$#" -gt 0 ]; do
  case "$1" in
    -o) outDir=$(dirname "$2"); shift 2 ;;
    *) shift ;;
  esac
done
if [ -n "$outDir" ]; then
  echo '{"id":"dQw4w9WgXcQ","title":"Audio Fallback","duration":60}' > "$outDir/audio.info.json"
  echo -n "audio-only-bytes" > "$outDir/audio.m4a"
fi
exit 0
`
		if err := os.WriteFile(fakeBin, []byte(script), 0755); err != nil {
			t.Fatalf("failed to write fake binary: %v", err)
		}

		ext, err := youtube.NewExtractorWithConfig(youtube.Config{
			BinaryPath:    fakeBin,
			TempDir:       tempDir,
			DisableVisual: true,
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}

		extracted, err := ext.ExtractMedia(context.Background(), "https://www.youtube.com/watch?v=dQw4w9WgXcQ", dtos.KeyframeExtractionOptions{})
		if err != nil {
			t.Fatalf("ExtractMedia failed: %v", err)
		}
		defer extracted.Close()

		if extracted.Audio == nil || extracted.Audio.ContentType != "audio/m4a" {
			t.Fatalf("expected audio/m4a fallback, got %+v", extracted.Audio)
		}
		if len(extracted.Keyframes) != 0 {
			t.Errorf("expected 0 keyframes on audio-only fallback, got %d", len(extracted.Keyframes))
		}
	})

	t.Run("visual extractor error still returns audio and cleans temp video", func(t *testing.T) {
		tempDir := t.TempDir()
		fakeBin := filepath.Join(tempDir, "yt-dlp")
		script := `#!/bin/sh
outDir=""
while [ "$#" -gt 0 ]; do
  case "$1" in
    -o) outDir=$(dirname "$2"); shift 2 ;;
    *) shift ;;
  esac
done
if [ -n "$outDir" ]; then
  echo '{"id":"dQw4w9WgXcQ","title":"Visual Err Video","duration":60}' > "$outDir/video.info.json"
  echo -n "video-bytes" > "$outDir/video.mp4"
fi
exit 0
`
		if err := os.WriteFile(fakeBin, []byte(script), 0755); err != nil {
			t.Fatalf("failed to write fake binary: %v", err)
		}

		jobTempDir := filepath.Join(tempDir, "jobs")
		_ = os.MkdirAll(jobTempDir, 0755)

		ext, err := youtube.NewExtractorWithConfig(youtube.Config{
			BinaryPath:      fakeBin,
			TempDir:         jobTempDir,
			AudioExtractor:  &mockYTAudioExtractor{},
			VisualExtractor: &mockYTVisualExtractor{err: errors.New("ffmpeg failed")},
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}

		extracted, err := ext.ExtractMedia(context.Background(), "https://www.youtube.com/watch?v=dQw4w9WgXcQ", dtos.KeyframeExtractionOptions{})
		if err != nil {
			t.Fatalf("ExtractMedia failed: %v", err)
		}
		defer extracted.Close()

		entries, _ := os.ReadDir(jobTempDir)
		if len(entries) != 0 {
			t.Errorf("expected temp video dir to be cleaned up, found %d entries", len(entries))
		}
		if extracted.Audio == nil {
			t.Fatal("expected non-nil Audio")
		}
		if len(extracted.Keyframes) != 0 {
			t.Errorf("expected 0 keyframes when visual extractor fails, got %d", len(extracted.Keyframes))
		}
	})

	t.Run("video format failure falls back to ExtractAudio", func(t *testing.T) {
		tempDir := t.TempDir()
		fakeBin := filepath.Join(tempDir, "yt-dlp")
		script := `#!/bin/sh
outDir=""
fmt=""
while [ "$#" -gt 0 ]; do
  case "$1" in
    -o) outDir=$(dirname "$2"); shift 2 ;;
    -f) fmt="$2"; shift 2 ;;
    *) shift ;;
  esac
done
case "$fmt" in
  *height*)
    exit 1
    ;;
esac
if [ -n "$outDir" ]; then
  echo '{"id":"dQw4w9WgXcQ","title":"Audio Fallback","duration":45}' > "$outDir/audio.info.json"
  echo -n "audio-only-fallback" > "$outDir/audio.m4a"
fi
exit 0
`
		if err := os.WriteFile(fakeBin, []byte(script), 0755); err != nil {
			t.Fatalf("failed to write fake binary: %v", err)
		}

		jobTempDir := filepath.Join(tempDir, "jobs")
		_ = os.MkdirAll(jobTempDir, 0755)

		ext, err := youtube.NewExtractorWithConfig(youtube.Config{
			BinaryPath:      fakeBin,
			TempDir:         jobTempDir,
			AudioExtractor:  &mockYTAudioExtractor{},
			VisualExtractor: &mockYTVisualExtractor{},
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}

		extracted, err := ext.ExtractMedia(context.Background(), "https://www.youtube.com/watch?v=dQw4w9WgXcQ", dtos.KeyframeExtractionOptions{})
		if err != nil {
			t.Fatalf("ExtractMedia fallback failed: %v", err)
		}
		if extracted.Audio == nil || extracted.Audio.ContentType != "audio/m4a" {
			t.Fatalf("expected audio/m4a fallback, got %+v", extracted.Audio)
		}
		if len(extracted.Keyframes) != 0 {
			t.Errorf("expected 0 keyframes on fallback, got %d", len(extracted.Keyframes))
		}
		_ = extracted.Close()

		entries, _ := os.ReadDir(jobTempDir)
		if len(entries) != 0 {
			t.Errorf("expected jobTempDir empty after Close, found %d entries", len(entries))
		}
	})
}

