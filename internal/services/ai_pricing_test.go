package services

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"code-base-golang/internal/constants"
)

func TestEstimateAIUsageCost(t *testing.T) {
	tests := []struct {
		name             string
		serviceType      string
		modelName        string
		promptTokens     int64
		completionTokens int64
		totalTokens      int64
		audioSeconds     float64
		usdToIDR         float64
		wantUSD          float64
		wantIDR          float64
	}{
		{
			name:             "gpt-4o-mini LLM summary",
			serviceType:      constants.AIServiceTypeLLMSummary.String(),
			modelName:        "gpt-4o-mini",
			promptTokens:     1_000_000,
			completionTokens: 500_000,
			totalTokens:      1_500_000,
			usdToIDR:         16000,
			wantUSD:          0.45,
			wantIDR:          7200,
		},
		{
			name:             "gpt-4o small request rounded to 6 decimals",
			serviceType:      constants.AIServiceTypeRecordingChat.String(),
			modelName:        "gpt-4o",
			promptTokens:     1000,
			completionTokens: 500,
			totalTokens:      1500,
			usdToIDR:         16000,
			wantUSD:          0.0075,
			wantIDR:          120,
		},
		{
			name:         "embedding with totalTokens only fallback",
			serviceType:  constants.AIServiceTypeEmbedding.String(),
			modelName:    "cf/@cf/baai/bge-m3",
			totalTokens:  1_000_000,
			usdToIDR:     16000,
			wantUSD:      0.01,
			wantIDR:      160,
		},
		{
			name:         "text-embedding-3-small",
			serviceType:  constants.AIServiceTypeEmbedding.String(),
			modelName:    "text-embedding-3-small",
			promptTokens: 500_000,
			totalTokens:  500_000,
			usdToIDR:     16000,
			wantUSD:      0.01,
			wantIDR:      160,
		},
		{
			name:         "deepgram/nova-3 STT 120 seconds",
			serviceType:  constants.AIServiceTypeSTT.String(),
			modelName:    "deepgram/nova-3",
			audioSeconds: 120,
			usdToIDR:     16000,
			wantUSD:      0.0086,
			wantIDR:      138,
		},
		{
			name:         "whisper diarization 60 seconds",
			serviceType:  constants.AIServiceTypeDiarization.String(),
			modelName:    "whisper-large-v3",
			audioSeconds: 60,
			usdToIDR:     16000,
			wantUSD:      0.006,
			wantIDR:      96,
		},
		{
			name:             "unknown LLM model falls back to default LLM pricing",
			serviceType:      constants.AIServiceTypeWorkspaceChat.String(),
			modelName:        "some-custom-model",
			promptTokens:     1_000_000,
			completionTokens: 1_000_000,
			totalTokens:      2_000_000,
			usdToIDR:         16000,
			wantUSD:          0.75,
			wantIDR:          12000,
		},
		{
			name:         "unknown STT model falls back to default STT pricing",
			serviceType:  constants.AIServiceTypeSTT.String(),
			modelName:    "unknown-asr",
			audioSeconds: 60,
			usdToIDR:     16000,
			wantUSD:      0.0043,
			wantIDR:      69,
		},
		{
			name:         "unknown embedding model falls back to default embedding pricing",
			serviceType:  constants.AIServiceTypeEmbedding.String(),
			modelName:    "unknown-embed",
			promptTokens: 1_000_000,
			usdToIDR:     16000,
			wantUSD:      0.02,
			wantIDR:      320,
		},
		{
			name:             "non-positive usdToIDR falls back to default 16000",
			serviceType:      constants.AIServiceTypeLLMSummary.String(),
			modelName:        "claude-3-5-sonnet",
			promptTokens:     1_000_000,
			completionTokens: 0,
			usdToIDR:         0,
			wantUSD:          3.0,
			wantIDR:          48000,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			usd, idr := EstimateAIUsageCost(
				tc.serviceType,
				tc.modelName,
				tc.promptTokens,
				tc.completionTokens,
				tc.totalTokens,
				tc.audioSeconds,
				tc.usdToIDR,
			)
			assert.Equal(t, tc.wantUSD, usd)
			assert.Equal(t, tc.wantIDR, idr)
		})
	}
}
