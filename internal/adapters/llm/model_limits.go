package llm

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"code-base-golang/internal/dtos"
)

const (
	defaultModelDetectTimeout = 5 * time.Second
	lazyModelDetectTimeout    = 3 * time.Second
	limitRetryCooldown        = 30 * time.Second
)

type omniRouteModelMetadata struct {
	ID              string `json:"id"`
	ContextLength   int    `json:"context_length"`
	MaxInputTokens  int    `json:"max_input_tokens"`
	MaxOutputTokens int    `json:"max_output_tokens"`
}

type omniRouteModelsListResponse struct {
	Data []omniRouteModelMetadata `json:"data"`
}

// ModelLimitCheckResult captures the boot-time or on-demand limit detection outcome for a single model.
type ModelLimitCheckResult struct {
	Model  string
	Limits dtos.ModelLimits
	Err    error
}

// DetectModelLimits queries the OpenAI-compatible /models/{model} endpoint (with /models fallback)
// to discover the active model's context_length, max_input_tokens, and max_output_tokens.
func (o *OmniRouteLLM) DetectModelLimits(ctx context.Context) (dtos.ModelLimits, error) {
	if o == nil {
		return dtos.ModelLimits{}, fmt.Errorf("nil OmniRouteLLM adapter")
	}

	limits, err := o.DetectModelLimitsFor(ctx, o.model)
	if err != nil {
		return dtos.ModelLimits{}, err
	}

	o.limitsMu.Lock()
	o.limits = limits
	o.limitsMu.Unlock()
	o.limitsLoaded.Store(true)

	return limits, nil
}

// DetectModelLimitsFor queries /models/{model} (with /models fallback) for a specific model ID.
func (o *OmniRouteLLM) DetectModelLimitsFor(ctx context.Context, model string) (dtos.ModelLimits, error) {
	if o == nil {
		return dtos.ModelLimits{}, fmt.Errorf("nil OmniRouteLLM adapter")
	}
	target := strings.TrimSpace(model)
	if target == "" {
		return dtos.ModelLimits{}, fmt.Errorf("empty model name")
	}

	reqCtx := ctx
	var cancel context.CancelFunc
	if _, hasDeadline := ctx.Deadline(); !hasDeadline {
		reqCtx, cancel = context.WithTimeout(ctx, defaultModelDetectTimeout)
		defer cancel()
	}

	meta, err := o.fetchSingleModelMetadata(reqCtx, target)
	if err != nil {
		meta, err = o.fetchModelFromCatalog(reqCtx, target)
		if err != nil {
			return dtos.ModelLimits{}, err
		}
	}

	limits := normalizeModelLimits(target, meta)
	if limits.MaxInputTokens <= 0 {
		return dtos.ModelLimits{}, fmt.Errorf("model %q returned no context_length or max_input_tokens", target)
	}
	return limits, nil
}

// DetectAllModelLimits checks the primary model and all configured fallback models (text & vision)
// in order, caching the primary model's limits when detected.
func (o *OmniRouteLLM) DetectAllModelLimits(ctx context.Context) []ModelLimitCheckResult {
	if o == nil {
		return nil
	}

	candidates := []string{o.model}
	candidates = append(candidates, o.fallbackModels...)
	if o.visionModel != "" {
		candidates = append(candidates, o.visionModel)
	}
	candidates = append(candidates, o.visionFallbackModels...)

	seen := make(map[string]bool, len(candidates))
	var results []ModelLimitCheckResult
	for _, candidate := range candidates {
		trimmed := strings.TrimSpace(candidate)
		if trimmed == "" || seen[trimmed] {
			continue
		}
		seen[trimmed] = true

		var limits dtos.ModelLimits
		var err error
		if trimmed == o.model {
			limits, err = o.DetectModelLimits(ctx)
		} else {
			limits, err = o.DetectModelLimitsFor(ctx, trimmed)
		}
		results = append(results, ModelLimitCheckResult{
			Model:  trimmed,
			Limits: limits,
			Err:    err,
		})
	}
	return results
}

// GetModelLimits returns cached model limits, lazily attempting detection if boot detection failed.
func (o *OmniRouteLLM) GetModelLimits(ctx context.Context) dtos.ModelLimits {
	if o == nil {
		return dtos.ModelLimits{}
	}
	if o.limitsLoaded.Load() {
		o.limitsMu.RLock()
		defer o.limitsMu.RUnlock()
		return o.limits
	}

	o.detectMu.Lock()
	defer o.detectMu.Unlock()

	if o.limitsLoaded.Load() {
		o.limitsMu.RLock()
		defer o.limitsMu.RUnlock()
		return o.limits
	}

	if ctx == nil || ctx.Err() != nil {
		return dtos.ModelLimits{Model: o.model}
	}

	if !o.lastLimitAttempt.IsZero() && time.Since(o.lastLimitAttempt) < limitRetryCooldown {
		return dtos.ModelLimits{Model: o.model}
	}
	o.lastLimitAttempt = time.Now()

	detectCtx, cancel := context.WithTimeout(ctx, lazyModelDetectTimeout)
	defer cancel()
	if limits, err := o.DetectModelLimits(detectCtx); err == nil {
		return limits
	}
	return dtos.ModelLimits{Model: o.model}
}

func (o *OmniRouteLLM) fetchSingleModelMetadata(ctx context.Context, model string) (omniRouteModelMetadata, error) {
	endpoint := fmt.Sprintf("%s/models/%s", o.baseURL, strings.TrimLeft(model, "/"))
	body, err := o.doModelMetadataRequest(ctx, endpoint)
	if err != nil {
		return omniRouteModelMetadata{}, err
	}

	var meta omniRouteModelMetadata
	if err := json.Unmarshal(body, &meta); err != nil {
		return omniRouteModelMetadata{}, fmt.Errorf("decode /models/%s response: %w", model, err)
	}
	if meta.ContextLength <= 0 && meta.MaxInputTokens <= 0 {
		return omniRouteModelMetadata{}, fmt.Errorf("model %q metadata missing token limits", model)
	}
	return meta, nil
}

func (o *OmniRouteLLM) fetchModelFromCatalog(ctx context.Context, model string) (omniRouteModelMetadata, error) {
	endpoint := fmt.Sprintf("%s/models", o.baseURL)
	body, err := o.doModelMetadataRequest(ctx, endpoint)
	if err != nil {
		return omniRouteModelMetadata{}, err
	}

	var list omniRouteModelsListResponse
	if err := json.Unmarshal(body, &list); err != nil {
		return omniRouteModelMetadata{}, fmt.Errorf("decode /models response: %w", err)
	}
	for _, item := range list.Data {
		if strings.EqualFold(strings.TrimSpace(item.ID), strings.TrimSpace(model)) {
			return item, nil
		}
	}
	return omniRouteModelMetadata{}, fmt.Errorf("model %q not found in /models catalog", model)
}

func (o *OmniRouteLLM) doModelMetadataRequest(ctx context.Context, endpoint string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	if o.apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+o.apiKey)
	}
	req.Header.Set("Accept", "application/json")

	resp, err := o.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("GET %s returned status %d", endpoint, resp.StatusCode)
	}
	return body, nil
}

func normalizeModelLimits(model string, meta omniRouteModelMetadata) dtos.ModelLimits {
	maxIn := meta.MaxInputTokens
	ctxLen := meta.ContextLength
	if maxIn <= 0 && ctxLen > 0 {
		maxIn = ctxLen
	}
	if ctxLen <= 0 && maxIn > 0 {
		ctxLen = maxIn
	}
	resolvedID := strings.TrimSpace(meta.ID)
	if resolvedID == "" {
		resolvedID = model
	}
	return dtos.ModelLimits{
		Model:           resolvedID,
		ContextLength:   ctxLen,
		MaxInputTokens:  maxIn,
		MaxOutputTokens: meta.MaxOutputTokens,
	}
}

