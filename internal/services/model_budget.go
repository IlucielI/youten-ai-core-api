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
	summaryMinDirectChars         = 4000
	summaryMinMapChunkChars       = 3000

	chatFullTranscriptMinTokens = 4000
	chatFullTranscriptMaxTokens = 40000

	diarizeDefaultMaxTextRunes = 8000
	diarizeMinTextRunes        = 3000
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
	usableChars := (maxInputTokens / 2) * 3
	directChars := clampInt(usableChars, summaryMinDirectChars, summaryDirectBudgetCapChars)
	combinedRunes := clampInt(usableChars, summaryMinDirectChars, summaryCombinedBudgetCapRunes)
	mapChunkChars := clampInt(usableChars/3, summaryMinMapChunkChars, summaryMapChunkBudgetCapChars)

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
	// Reserve ~25% of input tokens (~3 chars/token) per diarization chunk so system prompt,
	// acoustic slice, and strict JSON output schema always fit comfortably.
	return clampInt((maxInputTokens/4)*3, diarizeMinTextRunes, diarizeMaxTextRunes)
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

