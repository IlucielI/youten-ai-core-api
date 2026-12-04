package services

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"

	"code-base-golang/internal/constants"
	"code-base-golang/internal/dtos"
)

type mockModelLimitsLLM struct {
	limits dtos.ModelLimits
}

func (m *mockModelLimitsLLM) GenerateStructured(context.Context, string, string, map[string]interface{}) (*dtos.StructuredResponse, error) {
	return nil, nil
}

func (m *mockModelLimitsLLM) GenerateChatResponse(context.Context, string, []dtos.ChatMessageInput, dtos.ChatOptions) (*dtos.ChatResponse, error) {
	return nil, nil
}

func (m *mockModelLimitsLLM) StreamChatResponse(context.Context, string, []dtos.ChatMessageInput, dtos.ChatOptions) (<-chan dtos.StreamChunk, error) {
	return nil, nil
}

func (m *mockModelLimitsLLM) GetModelLimits(context.Context) dtos.ModelLimits {
	return m.limits
}

func TestComputeModelBudgets_ScalesAndClamps(t *testing.T) {
	defSummary := computeSummaryBudgets(0)
	if defSummary.directMaxChars != maxDirectSummaryTranscriptChars ||
		defSummary.mapChunkMaxChars != summaryMapChunkMaxChars ||
		defSummary.combinedMaxRunes != maxCombinedDigestRunes {
		t.Fatalf("unexpected fallback summary budgets: %+v", defSummary)
	}
	if got := computeChatFullTranscriptBudgetTokens(0); got != constants.FullTranscriptMaxBudgetTokens {
		t.Fatalf("expected default chat budget %d, got %d", constants.FullTranscriptMaxBudgetTokens, got)
	}
	if got := computeDiarizeChunkTextBudget(0); got != diarizeDefaultMaxTextRunes {
		t.Fatalf("expected default diarize budget %d, got %d", diarizeDefaultMaxTextRunes, got)
	}

	// Tiny 1k model must not be forced above its own usableChars
	tinySummary := computeSummaryBudgets(1000)
	if tinySummary.directMaxChars != 1500 || tinySummary.mapChunkMaxChars != 500 || tinySummary.combinedMaxRunes != 1500 {
		t.Fatalf("unexpected 1k summary budgets: %+v", tinySummary)
	}
	if got := computeChatFullTranscriptBudgetTokens(1000); got != 500 {
		t.Fatalf("expected 1k chat budget 500, got %d", got)
	}
	if got := computeDiarizeChunkTextBudget(1000); got != 750 {
		t.Fatalf("expected 1k diarize budget 750, got %d", got)
	}

	// Small 8k model scales down safely
	smallSummary := computeSummaryBudgets(8192)
	if smallSummary.directMaxChars != 12288 || smallSummary.mapChunkMaxChars != 4096 {
		t.Fatalf("unexpected 8k summary budgets: %+v", smallSummary)
	}
	if got := computeChatFullTranscriptBudgetTokens(8192); got != 4096 {
		t.Fatalf("expected 8k chat budget 4096, got %d", got)
	}

	// Large 1M model caps cleanly at safety limits
	largeSummary := computeSummaryBudgets(1000000)
	if largeSummary.directMaxChars != summaryDirectBudgetCapChars ||
		largeSummary.mapChunkMaxChars != summaryMapChunkBudgetCapChars ||
		largeSummary.combinedMaxRunes != summaryCombinedBudgetCapRunes {
		t.Fatalf("unexpected 1M summary budgets: %+v", largeSummary)
	}
	if got := computeChatFullTranscriptBudgetTokens(1000000); got != chatFullTranscriptMaxTokens {
		t.Fatalf("expected 1M chat budget %d, got %d", chatFullTranscriptMaxTokens, got)
	}
	if got := computeDiarizeChunkTextBudget(1000000); got != diarizeMaxTextRunes {
		t.Fatalf("expected 1M diarize budget %d, got %d", diarizeMaxTextRunes, got)
	}

	// Service wiring reads from ModelLimitsProvider
	svc := &Service{llm: &mockModelLimitsLLM{limits: dtos.ModelLimits{MaxInputTokens: 200000}}}
	if got := svc.resolveChatFullTranscriptBudgetTokens(context.Background()); got != chatFullTranscriptMaxTokens {
		t.Fatalf("expected service chat budget %d, got %d", chatFullTranscriptMaxTokens, got)
	}
}

func TestBuildDiarizeChunkJobs_RespectsRuneBudgetAndSegmentCap(t *testing.T) {
	var longSegments []dtos.SegmentResult
	for i := 0; i < 12; i++ {
		longSegments = append(longSegments, dtos.SegmentResult{
			ID:    i,
			Start: float64(i * 10),
			End:   float64((i + 1) * 10),
			Text:  fmt.Sprintf("Segmen %d %s", i, strings.Repeat("kata ", 200)), // ~1050 runes each
		})
	}

	// With maxSegmentsPerChunk=25 but maxRunesPerChunk=3500, each chunk should hold ~3 segments => 4 jobs
	jobs := buildDiarizeChunkJobs(longSegments, nil, "", 120.0, 25, 3500)
	if len(jobs) < 4 {
		t.Fatalf("expected at least 4 rune-bounded diarize jobs, got %d", len(jobs))
	}
	for i, j := range jobs {
		if j.endIdx <= j.startIdx {
			t.Errorf("job %d has invalid range [%d:%d]", i, j.startIdx, j.endIdx)
		}
		if j.endIdx-j.startIdx > 25 {
			t.Errorf("job %d exceeded maxSegmentsPerChunk 25: got %d", i, j.endIdx-j.startIdx)
		}
		runes := 0
		for idx := j.startIdx; idx < j.endIdx; idx++ {
			runes += utf8.RuneCountInString(longSegments[idx].Text) + 40
		}
		if runes > 3500 {
			t.Errorf("job %d exceeded maxRunesPerChunk 3500: got %d", i, runes)
		}
	}

	// Short segments exceeding maxSegmentsPerChunk=10 must split by segment cap
	var shortSegments []dtos.SegmentResult
	for i := 0; i < 25; i++ {
		shortSegments = append(shortSegments, dtos.SegmentResult{
			ID:    i,
			Start: float64(i),
			End:   float64(i + 1),
			Text:  fmt.Sprintf("Short %d", i),
		})
	}
	capJobs := buildDiarizeChunkJobs(shortSegments, nil, "", 25.0, 10, 20000)
	if len(capJobs) != 3 {
		t.Fatalf("expected 3 segment-capped jobs (10+10+5), got %d", len(capJobs))
	}
	for i, j := range capJobs {
		if j.endIdx-j.startIdx > 10 {
			t.Errorf("capJob %d exceeded maxSegmentsPerChunk 10: got %d", i, j.endIdx-j.startIdx)
		}
	}
}

