package services

import (
	"context"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"unicode/utf8"

	"code-base-golang/internal/config"
	"code-base-golang/internal/dtos"

	"github.com/google/uuid"
)

func TestSplitTranscriptIntoChunks_LongLinesWithoutNewlines(t *testing.T) {
	// A single continuous line of 5,000 characters without newlines
	longLine := strings.Repeat("Kata-kata-panjang-tanpa-newline ", 160)
	maxChunk := 1000
	chunks := splitTranscriptIntoChunks(longLine, maxChunk)

	if len(chunks) < 4 {
		t.Errorf("expected at least 4 chunks, got %d", len(chunks))
	}
	totalChars := 0
	for _, c := range chunks {
		if utf8.RuneCountInString(c) > maxChunk {
			t.Errorf("chunk exceeds maxChunk (%d runes): %d", maxChunk, utf8.RuneCountInString(c))
		}
		totalChars += utf8.RuneCountInString(c)
	}
	// Verify content wasn't silently dropped
	if totalChars < utf8.RuneCountInString(strings.TrimSpace(longLine))-50 {
		t.Errorf("expected near full retention, totalChars=%d, original=%d", totalChars, utf8.RuneCountInString(longLine))
	}
}

func TestDeterministicCondenseChunk_RuneSafeMultibyte(t *testing.T) {
	// Japanese / multibyte characters where each rune is 3 bytes
	multibyteText := "こんにちは世界。これは長いテキストです。\n第二行です。\n第三行です。\n第四行です。\n第五行です。"
	condensed := deterministicCondenseChunk(multibyteText, 15)

	if !utf8.ValidString(condensed) {
		t.Errorf("condensed text is not valid UTF-8: %s", condensed)
	}
	if utf8.RuneCountInString(condensed) > 15 {
		t.Errorf("expected at most 15 runes, got %d runes", utf8.RuneCountInString(condensed))
	}
}

func TestSplitTranscriptIntoChunksWithOverlap_BoundaryContext(t *testing.T) {
	lines := []string{
		"[00:01:00] Alice: Pembahasan pertama mengenai migrasi database.",
		"[00:02:00] Bob: Kami mengusulkan PostgreSQL 16.",
		"[00:03:00] Charlie: Apakah latency replikasi akan berkurang?",
		"[00:04:00] Bob: Ya, replikasi streaming WAL jauh lebih cepat.",
		"[00:05:00] Alice: Baik, kita sepakati migrasi ke PG 16.",
		"[00:06:00] David: Topik kedua adalah refactoring worker pool RabbitMQ.",
		"[00:07:00] Eve: Worker saat ini menggunakan prefetch count 10.",
		"[00:08:00] David: Kita naikkan prefetch menjadi 50 untuk throughput tinggi.",
		"[00:09:00] Alice: Tindakan: David update konfigurasi deployment sebelum Jumat.",
	}
	body := strings.Join(lines, "\n")
	// Chunk size small enough to force 2 or 3 chunks
	maxChunk := 250
	overlap := 150

	chunks := splitTranscriptIntoChunksWithOverlap(body, maxChunk, overlap)
	if len(chunks) < 2 {
		t.Fatalf("expected at least 2 chunks, got %d", len(chunks))
	}

	// First chunk must not have overlap
	if chunks[0].overlapText != "" {
		t.Errorf("chunk 0 should have empty overlapText, got: %s", chunks[0].overlapText)
	}

	// Subsequent chunks must have non-empty overlap containing trailing lines from prior chunk
	for i := 1; i < len(chunks); i++ {
		if chunks[i].overlapText == "" {
			t.Errorf("chunk %d should have non-empty overlapText", i)
		}
		// Overlap should be found in prior chunk text
		priorLines := strings.Split(chunks[i-1].text, "\n")
		lastPriorLine := strings.TrimSpace(priorLines[len(priorLines)-1])
		if !strings.Contains(chunks[i].overlapText, lastPriorLine) {
			t.Errorf("chunk %d overlapText %q should contain last prior line %q", i, chunks[i].overlapText, lastPriorLine)
		}
	}
}

func TestUniformLineSampleCondense_ChronologicalCoverage(t *testing.T) {
	var lines []string
	for i := 0; i < 20; i++ {
		lines = append(lines, fmt.Sprintf("[00:%02d:00] Speaker: Statement number %02d with consistent meeting content.", i, i))
	}
	text := strings.Join(lines, "\n")

	maxChars := 320
	condensed := uniformLineSampleCondense(text, maxChars)

	if utf8.RuneCountInString(condensed) > maxChars {
		t.Errorf("expected <= %d runes, got %d", maxChars, utf8.RuneCountInString(condensed))
	}
	if !strings.Contains(condensed, "Statement number 00") {
		t.Errorf("expected first line to be preserved in chronological sampling: %s", condensed)
	}
	// Verify no mid-line truncation occurred
	for _, line := range strings.Split(condensed, "\n") {
		if !strings.HasSuffix(line, "consistent meeting content.") {
			t.Errorf("expected full line without mid-line truncation, got: %q", line)
		}
	}
}

func TestSplitTranscriptIntoChunks_BalancedDistribution(t *testing.T) {
	var lines []string
	for i := 0; i < 280; i++ {
		lines = append(lines, fmt.Sprintf("[%02d:%02d] Speaker: %s", i/60, i%60, strings.Repeat("x", 84)))
	}
	body := strings.Join(lines, "\n")
	totalRunes := utf8.RuneCountInString(body)
	if totalRunes < 28000 || totalRunes > 29000 {
		t.Fatalf("unexpected test body size: %d", totalRunes)
	}

	maxChunk := 14000
	chunks := splitTranscriptIntoChunks(body, maxChunk)
	if len(chunks) != 3 {
		t.Fatalf("expected 3 balanced chunks for ~28.5k runes with max 14k, got %d", len(chunks))
	}

	minLen := utf8.RuneCountInString(chunks[0])
	maxLen := minLen
	for i, c := range chunks {
		rc := utf8.RuneCountInString(c)
		if rc > maxChunk {
			t.Errorf("chunk %d exceeded maxChunk (%d): %d", i, maxChunk, rc)
		}
		if rc < 8000 {
			t.Errorf("chunk %d is too small (%d runes), expected balanced distribution (~9500)", i, rc)
		}
		if rc < minLen {
			minLen = rc
		}
		if rc > maxLen {
			maxLen = rc
		}
	}
	if maxLen-minLen > 1500 {
		t.Errorf("chunks are unbalanced: min=%d, max=%d", minLen, maxLen)
	}
}

func TestSplitTranscriptIntoChunksWithOverlap_FullBudgetWithout3LineCap(t *testing.T) {
	var lines []string
	for i := 0; i < 20; i++ {
		lines = append(lines, fmt.Sprintf("[00:%02d] S: Short line %02d.", i, i))
	}
	body := strings.Join(lines, "\n")

	chunks := splitTranscriptIntoChunksWithOverlap(body, 260, 200)
	if len(chunks) < 2 {
		t.Fatalf("expected at least 2 chunks, got %d", len(chunks))
	}
	overlapLines := strings.Split(chunks[1].overlapText, "\n")
	if len(overlapLines) <= 3 {
		t.Errorf("expected > 3 short lines in overlap when budget allows 200 runes, got %d (%q)", len(overlapLines), chunks[1].overlapText)
	}
	for i := 1; i < len(chunks); i++ {
		if rc := utf8.RuneCountInString(chunks[i].overlapText); rc > 200 {
			t.Errorf("chunk %d overlapText exceeded 200 rune budget: got %d", i, rc)
		}
	}
}

type mockHierarchicalReduceLLM struct {
	calls atomic.Int32
}

func (m *mockHierarchicalReduceLLM) GenerateStructured(context.Context, string, string, map[string]interface{}) (*dtos.StructuredResponse, error) {
	return nil, nil
}

func (m *mockHierarchicalReduceLLM) GenerateChatResponse(_ context.Context, _ string, messages []dtos.ChatMessageInput, _ dtos.ChatOptions) (*dtos.ChatResponse, error) {
	callIdx := m.calls.Add(1)
	// First pass (3 chunks of ~14k) returns 9k each => combined ~27k (> 22k budget), triggering hierarchical reduce pass 2.
	// Pass 2 (2 chunks of ~13.5k) returns 5k each => combined ~10k (<= 22k budget).
	userMsg := ""
	if len(messages) > 0 {
		userMsg = messages[0].Content
	}
	if strings.Contains(userMsg, "--- [Part") {
		return &dtos.ChatResponse{Content: fmt.Sprintf("[Reduced %d] %s", callIdx, strings.Repeat("summary ", 600))}, nil
	}
	return &dtos.ChatResponse{Content: fmt.Sprintf("[Pass1 %d] %s", callIdx, strings.Repeat("detail ", 1280))}, nil
}

func (m *mockHierarchicalReduceLLM) StreamChatResponse(context.Context, string, []dtos.ChatMessageInput, dtos.ChatOptions) (<-chan dtos.StreamChunk, error) {
	return nil, nil
}

func TestCondenseTranscriptForSummary_HierarchicalReduce(t *testing.T) {
	mockLLM := &mockHierarchicalReduceLLM{}
	svc := &Service{
		cfg: config.Config{MaxSummaryWorkers: 2},
		llm: mockLLM,
	}

	var lines []string
	for i := 0; i < 360; i++ {
		lines = append(lines, fmt.Sprintf("[00:%02d:%02d] Speaker: %s", i/60, i%60, strings.Repeat("a", 85)))
	}
	transcript := strings.Join(lines, "\n")

	result := svc.condenseTranscriptForSummary(context.Background(), uuid.New(), transcript, "Indonesian")
	if utf8.RuneCountInString(result) > maxCombinedDigestRunes {
		t.Errorf("expected result <= %d runes, got %d", maxCombinedDigestRunes, utf8.RuneCountInString(result))
	}
	if !strings.Contains(result, "[Reduced") {
		t.Errorf("expected hierarchical reduce pass to run when pass 1 exceeded budget, got: %.120s", result)
	}
	if mockLLM.calls.Load() < 4 {
		t.Errorf("expected at least 4 LLM calls (map + hierarchical reduce), got %d", mockLLM.calls.Load())
	}
}
