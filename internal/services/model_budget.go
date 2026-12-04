package services

import (
	"context"

	"code-base-golang/internal/constants"
	"code-base-golang/internal/dtos"
)

const (
	summaryDirectBudgetCapChars   = 120000
	summaryCombinedBudgetCapRunes = 120000
	summaryMapChunkBudgetCapChars = 40000
	summaryAbsoluteMinChars       = 300

	chatFullTranscriptMinTokens = 500
	chatFullTranscriptMaxTokens = 40000

	diarizeDefaultMaxTextRunes = 8000
	diarizeAbsoluteMinRunes    = 500
	diarizeMaxTextRunes        = 20000
)

type summaryBudgetProfile struct {
	directMaxChars   int
	mapChunkMaxChars int
	combinedMaxRunes int
}

func (s *Service) resolveModelLimits(ctx context.Context) dtos.ModelLimits {
	if s == nil || s.llm == nil {
		return dtos.ModelLimits{}
	}
	provider, ok := s.llm.(ModelLimitsProvider)
	if !ok {
		return dtos.ModelLimits{}
	}
	return provider.GetModelLimits(ctx)
}

func (s *Service) resolveSummaryBudgets(ctx context.Context) summaryBudgetProfile {
	limits := s.resolveModelLimits(ctx)
	return computeSummaryBudgets(limits.MaxInputTokens)
}

func computeSummaryBudgets(maxInputTokens int) summaryBudgetProfile {
	if maxInputTokens <= 0 {
		return summaryBudgetProfile{
			directMaxChars:   maxDirectSummaryTranscriptChars,
			mapChunkMaxChars: summaryMapChunkMaxChars,
			combinedMaxRunes: maxCombinedDigestRunes,
		}
	}

	// Use ~50% of model's max_input_tokens converted at ~3 chars/token to leave room
	// for system prompt, JSON schema, visual cues, and completion output.
	// Guard against integer overflow when maxInputTokens is huge (caps are saturated at 80k+ tokens).
	if maxInputTokens >= summaryDirectBudgetCapChars {
		return summaryBudgetProfile{
			directMaxChars:   summaryDirectBudgetCapChars,
			mapChunkMaxChars: summaryMapChunkBudgetCapChars,
			combinedMaxRunes: summaryCombinedBudgetCapRunes,
		}
	}
	usableChars := (maxInputTokens / 2) * 3
	directChars := clampInt(usableChars, summaryAbsoluteMinChars, summaryDirectBudgetCapChars)
	combinedRunes := clampInt(usableChars, summaryAbsoluteMinChars, summaryCombinedBudgetCapRunes)
	mapChunkChars := clampInt(usableChars/3, summaryAbsoluteMinChars, summaryMapChunkBudgetCapChars)

	return summaryBudgetProfile{
		directMaxChars:   directChars,
		mapChunkMaxChars: mapChunkChars,
		combinedMaxRunes: combinedRunes,
	}
}

func (s *Service) resolveChatFullTranscriptBudgetTokens(ctx context.Context) int {
	limits := s.resolveModelLimits(ctx)
	return computeChatFullTranscriptBudgetTokens(limits.MaxInputTokens)
}

func computeChatFullTranscriptBudgetTokens(maxInputTokens int) int {
	if maxInputTokens <= 0 {
		return constants.FullTranscriptMaxBudgetTokens
	}
	return clampInt(maxInputTokens/2, chatFullTranscriptMinTokens, chatFullTranscriptMaxTokens)
}

func (s *Service) resolveDiarizeChunkTextBudget(ctx context.Context) int {
	limits := s.resolveModelLimits(ctx)
	return computeDiarizeChunkTextBudget(limits.MaxInputTokens)
}

func computeDiarizeChunkTextBudget(maxInputTokens int) int {
	if maxInputTokens <= 0 {
		return diarizeDefaultMaxTextRunes
	}
	// Guard against integer overflow when maxInputTokens is huge (cap saturates at ~26.7k tokens).
	if maxInputTokens >= diarizeMaxTextRunes*2 {
		return diarizeMaxTextRunes
	}
	// Reserve ~25% of input tokens (~3 chars/token) per diarization chunk so system prompt,
	// acoustic slice, and strict JSON output schema always fit comfortably.
	return clampInt((maxInputTokens/4)*3, diarizeAbsoluteMinRunes, diarizeMaxTextRunes)
}

func clampInt(val, minVal, maxVal int) int {
	if val < minVal {
		return minVal
	}
	if val > maxVal {
		return maxVal
	}
	return val
}

