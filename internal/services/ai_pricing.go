package services

import (
	"math"

	"code-base-golang/internal/constants"
)

// EstimateAIUsageCost computes the estimated USD and IDR costs for an AI operation.
// USD is rounded to 6 decimal places and IDR is rounded to the nearest integer.
func EstimateAIUsageCost(
	serviceType string,
	modelName string,
	promptTokens int64,
	completionTokens int64,
	totalTokens int64,
	audioSeconds float64,
	usdToIDR float64,
) (float64, float64) {
	if usdToIDR <= 0 {
		usdToIDR = constants.DefaultAIUSDToIDRRate
	}
	if promptTokens == 0 && completionTokens == 0 && totalTokens > 0 {
		promptTokens = totalTokens
	}
	if promptTokens < 0 {
		promptTokens = 0
	}
	if completionTokens < 0 {
		completionTokens = 0
	}
	if audioSeconds < 0 {
		audioSeconds = 0
	}

	pricing := constants.ResolveAIModelPricing(serviceType, modelName)
	tokenCostUSD := (float64(promptTokens)/1_000_000.0)*pricing.PromptPer1MUSD +
		(float64(completionTokens)/1_000_000.0)*pricing.CompletionPer1MUSD
	audioCostUSD := (audioSeconds / 60.0) * pricing.AudioPerMinuteUSD

	usd := math.Round((tokenCostUSD+audioCostUSD)*1e6) / 1e6
	idr := math.Round(usd * usdToIDR)
	return usd, idr
}
