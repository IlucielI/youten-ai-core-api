package constants

import "strings"

// DefaultAIUSDToIDRRate is the fallback USD-to-IDR exchange rate when AI_USD_TO_IDR_RATE is unset or invalid.
const DefaultAIUSDToIDRRate = 16000.0

// AIModelPricing defines per-unit pricing rates in USD for an AI model.
type AIModelPricing struct {
	PromptPer1MUSD     float64
	CompletionPer1MUSD float64
	AudioPerMinuteUSD  float64
}

type aiModelPricingEntry struct {
	Pattern string
	Pricing AIModelPricing
}

// Default fallback pricing by service category when a model name is not in the catalog.
var (
	DefaultLLMPricing = AIModelPricing{
		PromptPer1MUSD:     0.15,
		CompletionPer1MUSD: 0.60,
	}
	DefaultEmbeddingPricing = AIModelPricing{
		PromptPer1MUSD: 0.02,
	}
	DefaultSTTPricing = AIModelPricing{
		AudioPerMinuteUSD: 0.0043,
	}
)

// aiModelPricingCatalog maps normalized model patterns (ordered from most specific to least specific) to USD pricing.
var aiModelPricingCatalog = []aiModelPricingEntry{
	{Pattern: "text-embedding-3-small", Pricing: AIModelPricing{PromptPer1MUSD: 0.02}},
	{Pattern: "claude-3-7-sonnet", Pricing: AIModelPricing{PromptPer1MUSD: 3.00, CompletionPer1MUSD: 15.00}},
	{Pattern: "claude-3-5-sonnet", Pricing: AIModelPricing{PromptPer1MUSD: 3.00, CompletionPer1MUSD: 15.00}},
	{Pattern: "gemini-2.5-flash", Pricing: AIModelPricing{PromptPer1MUSD: 0.15, CompletionPer1MUSD: 0.60}},
	{Pattern: "gemini-2.0-flash", Pricing: AIModelPricing{PromptPer1MUSD: 0.10, CompletionPer1MUSD: 0.40}},
	{Pattern: "gemini-1.5-flash", Pricing: AIModelPricing{PromptPer1MUSD: 0.075, CompletionPer1MUSD: 0.30}},
	{Pattern: "gemini-2.5-pro", Pricing: AIModelPricing{PromptPer1MUSD: 1.25, CompletionPer1MUSD: 10.00}},
	{Pattern: "gemini-1.5-pro", Pricing: AIModelPricing{PromptPer1MUSD: 1.25, CompletionPer1MUSD: 5.00}},
	{Pattern: "deepgram/nova-3", Pricing: AIModelPricing{AudioPerMinuteUSD: 0.0043}},
	{Pattern: "gpt-4o-mini", Pricing: AIModelPricing{PromptPer1MUSD: 0.15, CompletionPer1MUSD: 0.60}},
	{Pattern: "gpt-4o", Pricing: AIModelPricing{PromptPer1MUSD: 2.50, CompletionPer1MUSD: 10.00}},
	{Pattern: "bge-m3", Pricing: AIModelPricing{PromptPer1MUSD: 0.01}},
	{Pattern: "nova-3", Pricing: AIModelPricing{AudioPerMinuteUSD: 0.0043}},
	{Pattern: "nova-2", Pricing: AIModelPricing{AudioPerMinuteUSD: 0.0043}},
	{Pattern: "whisper", Pricing: AIModelPricing{AudioPerMinuteUSD: 0.0060}},
}

// ResolveAIModelPricing returns the USD pricing for a given model name and service type,
// falling back to category defaults when the model is unknown.
func ResolveAIModelPricing(serviceType, modelName string) AIModelPricing {
	normalized := strings.ToLower(strings.TrimSpace(modelName))
	if normalized != "" {
		for _, entry := range aiModelPricingCatalog {
			if strings.Contains(normalized, entry.Pattern) {
				return entry.Pricing
			}
		}
	}

	switch AIServiceType(strings.ToLower(strings.TrimSpace(serviceType))) {
	case AIServiceTypeSTT, AIServiceTypeDiarization:
		return DefaultSTTPricing
	case AIServiceTypeEmbedding:
		return DefaultEmbeddingPricing
	default:
		return DefaultLLMPricing
	}
}
