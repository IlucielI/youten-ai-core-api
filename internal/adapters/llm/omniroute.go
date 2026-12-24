package llm

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"code-base-golang/internal/config"
	"code-base-golang/internal/constants"
	"code-base-golang/internal/dtos"
	"code-base-golang/internal/pkg/ctxmeta"
	"code-base-golang/internal/pkg/jsonutil"
	"code-base-golang/internal/services"
)

// OmniRouteLLM implements services.LLMProvider using an OpenAI-compatible /chat/completions endpoint.
type OmniRouteLLM struct {
	baseURL              string
	apiKey               string
	model                string
	fallbackModels       []string
	visionModel          string
	visionFallbackModels []string
	httpClient           *http.Client
	limitsMu             sync.RWMutex
	detectMu             sync.Mutex
	limits               dtos.ModelLimits
	limitsLoaded         atomic.Bool
	lastLimitAttempt     time.Time
}

// NewOmniRoute creates a new OmniRoute OpenAI-compatible LLM adapter.
func NewOmniRoute(cfg config.Config, customClient ...*http.Client) *OmniRouteLLM {
	baseURL := strings.TrimRight(strings.TrimSpace(cfg.LLMBaseURL), "/")
	if baseURL == "" {
		baseURL = "http://localhost:20128/v1"
	}

	model := strings.TrimSpace(cfg.LLMModel)
	if model == "" {
		model = "gpt-4o-mini"
	}

	timeout := cfg.LLMTimeout
	if timeout <= 0 {
		timeout = 5 * time.Minute
	}

	client := &http.Client{Timeout: timeout}
	if len(customClient) > 0 && customClient[0] != nil {
		client = customClient[0]
	}

	visionModel := strings.TrimSpace(cfg.LLMVisionModel)
	resolvedVision := visionModel
	if resolvedVision == "" {
		resolvedVision = model
	}

	return &OmniRouteLLM{
		baseURL:              baseURL,
		apiKey:               strings.TrimSpace(cfg.LLMAPIKey),
		model:                model,
		fallbackModels:       sanitizeModelList(model, cfg.LLMFallbackModels),
		visionModel:          visionModel,
		visionFallbackModels: sanitizeModelList(resolvedVision, cfg.LLMVisionFallbackModels),
		httpClient:           client,
	}
}

// WithVisionModel configures a dedicated model for multimodal vision analysis,
// falling back to the default text model when empty.
func (o *OmniRouteLLM) WithVisionModel(model string) *OmniRouteLLM {
	o.visionModel = strings.TrimSpace(model)
	return o
}

// WithFallbackModels configures ordered fallback text models when the primary model fails.
func (o *OmniRouteLLM) WithFallbackModels(models []string) *OmniRouteLLM {
	o.fallbackModels = sanitizeModelList(o.model, models)
	return o
}

// WithVisionFallbackModels configures ordered fallback vision models when the primary vision model fails.
func (o *OmniRouteLLM) WithVisionFallbackModels(models []string) *OmniRouteLLM {
	o.visionFallbackModels = sanitizeModelList(o.resolveVisionModel(), models)
	return o
}

func sanitizeModelList(primary string, raw []string) []string {
	if len(raw) == 0 {
		return nil
	}
	seen := map[string]bool{strings.TrimSpace(primary): true}
	var out []string
	for _, item := range raw {
		trimmed := strings.TrimSpace(item)
		if trimmed == "" || seen[trimmed] {
			continue
		}
		seen[trimmed] = true
		out = append(out, trimmed)
	}
	return out
}

func buildModelChain(primary string, fallbacks []string) []string {
	chain := []string{strings.TrimSpace(primary)}
	return append(chain, sanitizeModelList(primary, fallbacks)...)
}

// resolveVisionModel returns the dedicated vision model if configured, otherwise the default model.
func (o *OmniRouteLLM) resolveVisionModel() string {
	if o.visionModel != "" {
		return o.visionModel
	}
	return o.model
}

type openAIChatMessage struct {
	Role    string      `json:"role"`
	Content interface{} `json:"content"`
}

type openAIMessageContentPart struct {
	Type     string          `json:"type"`
	Text     string          `json:"text,omitempty"`
	ImageURL *openAIImageURL `json:"image_url,omitempty"`
}

type openAIImageURL struct {
	URL string `json:"url"`
}

type openAIResponseFormat struct {
	Type       string                 `json:"type"`
	JSONSchema *openAIJSONSchemaField `json:"json_schema,omitempty"`
}

type openAIJSONSchemaField struct {
	Name   string                 `json:"name"`
	Strict bool                   `json:"strict"`
	Schema map[string]interface{} `json:"schema"`
}

type openAIChatRequest struct {
	Model          string                `json:"model"`
	Messages       []openAIChatMessage   `json:"messages"`
	Temperature    *float64              `json:"temperature,omitempty"`
	MaxTokens      *int                  `json:"max_tokens,omitempty"`
	TopP           *float64              `json:"top_p,omitempty"`
	ResponseFormat *openAIResponseFormat `json:"response_format,omitempty"`
	Stream         bool                  `json:"stream,omitempty"`
}

type openAIChatResponse struct {
	ID      string `json:"id"`
	Model   string `json:"model,omitempty"`
	Choices []struct {
		Index   int `json:"index"`
		Message struct {
			Role    string `json:"role"`
			Content string `json:"content"`
		} `json:"message"`
		FinishReason string `json:"finish_reason"`
	} `json:"choices"`
	Usage struct {
		PromptTokens     int `json:"prompt_tokens"`
		CompletionTokens int `json:"completion_tokens"`
		TotalTokens      int `json:"total_tokens"`
	} `json:"usage"`
}

type openAIStreamChunk struct {
	Choices []struct {
		Index int `json:"index"`
		Delta struct {
			Role    string `json:"role,omitempty"`
			Content string `json:"content,omitempty"`
		} `json:"delta"`
		FinishReason string `json:"finish_reason,omitempty"`
	} `json:"choices"`
}

// GenerateStructured requests the LLM to populate a structured output guaranteed to match the given JSON schema.
func (o *OmniRouteLLM) GenerateStructured(ctx context.Context, systemPrompt string, userPrompt string, schema map[string]interface{}) (*dtos.StructuredResponse, error) {
	if schema != nil {
		schemaBytes, _ := json.Marshal(schema)
		schemaInstruction := fmt.Sprintf("\n\nCRITICAL REQUIREMENT: You MUST respond with ONLY a valid raw JSON object strictly conforming to the following JSON schema:\n%s\nDo NOT include any explanation or markdown formatting outside the JSON object.", string(schemaBytes))
		systemPrompt += schemaInstruction
	}

	var messages []openAIChatMessage
	if systemPrompt != "" {
		messages = append(messages, openAIChatMessage{
			Role:    "system",
			Content: systemPrompt,
		})
	}
	messages = append(messages, openAIChatMessage{
		Role:    "user",
		Content: userPrompt,
	})

	respFormat := &openAIResponseFormat{
		Type: "json_object",
	}

	temp := 0.1
	reqPayload := openAIChatRequest{
		Model:          o.model,
		Messages:       messages,
		Temperature:    &temp,
		ResponseFormat: respFormat,
	}

	rawResp, err := o.executeChatRequest(ctx, reqPayload, o.fallbackModels)
	if err != nil {
		return nil, err
	}

	if len(rawResp.Choices) == 0 {
		return nil, fmt.Errorf("llm returned no choices")
	}

	cleanedJSON := jsonutil.CleanMarkdownJSON(rawResp.Choices[0].Message.Content)

	return &dtos.StructuredResponse{
		RawJSON: cleanedJSON,
		Model:   rawResp.Model,
		Usage: dtos.LLMUsage{
			PromptTokens:     rawResp.Usage.PromptTokens,
			CompletionTokens: rawResp.Usage.CompletionTokens,
			TotalTokens:      rawResp.Usage.TotalTokens,
		},
	}, nil
}

// GenerateChatResponse conducts a standard non-streaming multi-turn chat interaction.
func (o *OmniRouteLLM) GenerateChatResponse(ctx context.Context, systemPrompt string, messages []dtos.ChatMessageInput, opts dtos.ChatOptions) (*dtos.ChatResponse, error) {
	var chatMessages []openAIChatMessage
	if systemPrompt != "" {
		chatMessages = append(chatMessages, openAIChatMessage{
			Role:    "system",
			Content: systemPrompt,
		})
	}
	for _, m := range messages {
		chatMessages = append(chatMessages, openAIChatMessage{
			Role:    m.Role,
			Content: m.Content,
		})
	}

	reqPayload := openAIChatRequest{
		Model:       o.model,
		Messages:    chatMessages,
		Temperature: opts.Temperature,
		MaxTokens:   opts.MaxTokens,
		TopP:        opts.TopP,
	}

	rawResp, err := o.executeChatRequest(ctx, reqPayload, o.fallbackModels)
	if err != nil {
		return nil, err
	}

	if len(rawResp.Choices) == 0 {
		return nil, fmt.Errorf("llm returned no choices")
	}

	choice := rawResp.Choices[0]
	return &dtos.ChatResponse{
		Content:      choice.Message.Content,
		Role:         choice.Message.Role,
		FinishReason: choice.FinishReason,
		Model:        rawResp.Model,
		Usage: dtos.LLMUsage{
			PromptTokens:     rawResp.Usage.PromptTokens,
			CompletionTokens: rawResp.Usage.CompletionTokens,
			TotalTokens:      rawResp.Usage.TotalTokens,
		},
	}, nil
}

// StreamChatResponse streams completion chunks using Server-Sent Events (SSE).
// When fallback models are configured, it tries each model once in order if 0 tokens were emitted.
// Otherwise, it retries up to 3 times on the primary model before returning an error.
func (o *OmniRouteLLM) StreamChatResponse(ctx context.Context, systemPrompt string, messages []dtos.ChatMessageInput, opts dtos.ChatOptions) (<-chan dtos.StreamChunk, error) {
	var chatMessages []openAIChatMessage
	if systemPrompt != "" {
		chatMessages = append(chatMessages, openAIChatMessage{
			Role:    "system",
			Content: systemPrompt,
		})
	}
	for _, m := range messages {
		chatMessages = append(chatMessages, openAIChatMessage{
			Role:    m.Role,
			Content: m.Content,
		})
	}

	basePayload := openAIChatRequest{
		Model:       o.model,
		Messages:    chatMessages,
		Temperature: opts.Temperature,
		MaxTokens:   opts.MaxTokens,
		TopP:        opts.TopP,
		Stream:      true,
	}

	chain := buildModelChain(o.model, o.fallbackModels)
	if len(chain) == 1 {
		if _, err := json.Marshal(basePayload); err != nil {
			return nil, fmt.Errorf("failed to marshal streaming request: %w", err)
		}
	}

	outChan := make(chan dtos.StreamChunk, 20)

	go func() {
		defer close(outChan)
		if len(chain) > 1 {
			o.streamWithFallbackChain(ctx, basePayload, chain, outChan)
			return
		}
		o.streamWithSingleModelRetry(ctx, basePayload, outChan)
	}()

	return outChan, nil
}

func (o *OmniRouteLLM) streamWithSingleModelRetry(ctx context.Context, payload openAIChatRequest, outChan chan<- dtos.StreamChunk) {
	bodyBytes, err := json.Marshal(payload)
	if err != nil {
		outChan <- dtos.StreamChunk{Err: fmt.Errorf("failed to marshal streaming request: %w", err)}
		return
	}

	const maxAttempts = 3
	var lastErr error

	for attempt := 1; attempt <= maxAttempts; attempt++ {
		if ctx.Err() != nil {
			outChan <- dtos.StreamChunk{Err: ctx.Err()}
			return
		}

		tokensEmitted, streamErr := o.streamAttempt(ctx, bodyBytes, payload.Model, outChan)
		if streamErr == nil && tokensEmitted > 0 {
			return
		}
		if tokensEmitted > 0 {
			if streamErr != nil {
				outChan <- dtos.StreamChunk{Err: streamErr}
			}
			return
		}

		lastErr = streamErr
		if lastErr == nil {
			lastErr = errors.New("empty response from upstream AI model")
		}

		if attempt < maxAttempts {
			if waitErr := waitStreamBackoff(ctx, attempt); waitErr != nil {
				outChan <- dtos.StreamChunk{Err: waitErr}
				return
			}
			continue
		}

		outChan <- dtos.StreamChunk{Err: fmt.Errorf("llm stream failed after %d attempts: %w", maxAttempts, lastErr)}
		return
	}
}

func (o *OmniRouteLLM) streamWithFallbackChain(ctx context.Context, basePayload openAIChatRequest, chain []string, outChan chan<- dtos.StreamChunk) {
	reqID := ctxmeta.GetRequestID(ctx)
	var lastErr error

	for i, modelName := range chain {
		if ctx.Err() != nil {
			outChan <- dtos.StreamChunk{Err: ctx.Err()}
			return
		}

		payload := basePayload
		payload.Model = modelName
		bodyBytes, err := json.Marshal(payload)
		if err != nil {
			outChan <- dtos.StreamChunk{Err: fmt.Errorf("failed to marshal streaming request: %w", err)}
			return
		}

		tokensEmitted, streamErr := o.streamAttempt(ctx, bodyBytes, modelName, outChan)
		if streamErr == nil && tokensEmitted > 0 {
			return
		}
		if tokensEmitted > 0 {
			if streamErr != nil {
				outChan <- dtos.StreamChunk{Err: streamErr}
			}
			return
		}

		lastErr = streamErr
		if lastErr == nil {
			lastErr = errors.New("empty response from upstream AI model")
		}
		if isPayloadTooLargeError(lastErr.Error()) {
			outChan <- dtos.StreamChunk{Err: lastErr}
			return
		}
		if i < len(chain)-1 {
			log.Printf("[LLM FALLBACK] [req_id=%s] stream model=%s failed (%v), switching to fallback=%s",
				reqID, modelName, lastErr, chain[i+1])
			continue
		}
	}

	outChan <- dtos.StreamChunk{Err: fmt.Errorf("llm stream failed across %d models: %w", len(chain), lastErr)}
}

func (o *OmniRouteLLM) streamAttempt(ctx context.Context, bodyBytes []byte, modelName string, outChan chan<- dtos.StreamChunk) (int, error) {
	url := fmt.Sprintf("%s/chat/completions", o.baseURL)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(bodyBytes))
	if err != nil {
		return 0, fmt.Errorf("failed to create http request: %w", err)
	}

	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "text/event-stream")
	if o.apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+o.apiKey)
	}

	resp, err := o.httpClient.Do(req)
	if err != nil {
		return 0, fmt.Errorf("llm stream request error: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		errBytes, _ := io.ReadAll(resp.Body)
		return 0, fmt.Errorf("llm stream returned status %d: %s", resp.StatusCode, string(errBytes))
	}

	reader := bufio.NewReader(resp.Body)
	tokensEmitted := 0

	for {
		select {
		case <-ctx.Done():
			return tokensEmitted, ctx.Err()
		default:
		}

		line, err := reader.ReadString('\n')
		if err != nil {
			if err != io.EOF {
				return tokensEmitted, fmt.Errorf("error reading stream line: %w", err)
			}
			return tokensEmitted, nil
		}

		trimmed := strings.TrimSpace(line)
		if trimmed == "" || !strings.HasPrefix(trimmed, "data: ") {
			continue
		}

		payload := strings.TrimPrefix(trimmed, "data: ")
		if payload == "[DONE]" {
			return tokensEmitted, nil
		}

		var chunk openAIStreamChunk
		if err := json.Unmarshal([]byte(payload), &chunk); err != nil {
			return tokensEmitted, fmt.Errorf("failed to parse stream chunk json: %w", err)
		}

		if len(chunk.Choices) > 0 {
			delta := chunk.Choices[0].Delta
			finishReason := chunk.Choices[0].FinishReason
			if delta.Content != "" || finishReason != "" {
				if delta.Content != "" {
					tokensEmitted++
				}
				select {
				case <-ctx.Done():
					return tokensEmitted, ctx.Err()
				case outChan <- dtos.StreamChunk{
					Content:      delta.Content,
					FinishReason: finishReason,
					Model:        modelName,
				}:
				}
			}
		}
	}
}

func waitStreamBackoff(ctx context.Context, attempt int) error {
	select {
	case <-time.After(time.Duration(attempt*300) * time.Millisecond):
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (o *OmniRouteLLM) executeChatRequest(ctx context.Context, payload openAIChatRequest, fallbacks []string) (*openAIChatResponse, error) {
	chain := buildModelChain(payload.Model, fallbacks)
	if len(chain) > 1 {
		return o.executeChatWithFallbackChain(ctx, payload, chain)
	}
	return o.executeChatWithSingleModelRetry(ctx, payload)
}

func (o *OmniRouteLLM) executeChatWithSingleModelRetry(ctx context.Context, payload openAIChatRequest) (*openAIChatResponse, error) {
	url := fmt.Sprintf("%s/chat/completions", o.baseURL)
	const maxRetries = 3
	var lastErr error

	for attempt := 1; attempt <= maxRetries; attempt++ {
		chatResp, retryable, err := o.executeSingleChatAttempt(ctx, url, payload, attempt, maxRetries)
		if err == nil {
			return chatResp, nil
		}
		lastErr = err
		if !retryable || attempt >= maxRetries || ctx.Err() != nil {
			return nil, lastErr
		}
		if waitErr := waitBackoff(ctx, attempt); waitErr != nil {
			return nil, waitErr
		}
	}
	return nil, lastErr
}

func (o *OmniRouteLLM) executeChatWithFallbackChain(ctx context.Context, basePayload openAIChatRequest, chain []string) (*openAIChatResponse, error) {
	url := fmt.Sprintf("%s/chat/completions", o.baseURL)
	reqID := ctxmeta.GetRequestID(ctx)
	var lastErr error

	for i, modelName := range chain {
		payload := basePayload
		payload.Model = modelName

		chatResp, _, err := o.executeSingleChatAttempt(ctx, url, payload, i+1, len(chain))
		if err == nil {
			return chatResp, nil
		}
		lastErr = err
		if ctx.Err() != nil || isPayloadTooLargeError(err.Error()) {
			return nil, err
		}
		if i < len(chain)-1 {
			log.Printf("[LLM FALLBACK] [req_id=%s] model=%s failed (%v), switching to fallback=%s",
				reqID, modelName, err, chain[i+1])
		}
	}
	return nil, lastErr
}

func (o *OmniRouteLLM) executeSingleChatAttempt(ctx context.Context, url string, payload openAIChatRequest, attempt int, maxAttempts int) (*openAIChatResponse, bool, error) {
	bodyBytes, err := json.Marshal(payload)
	if err != nil {
		return nil, false, fmt.Errorf("failed to marshal request payload: %w", err)
	}

	reqID := ctxmeta.GetRequestID(ctx)
	attemptStart := time.Now()
	log.Printf("[LLM REQ] [req_id=%s] [model=%s] starting chat request (attempt %d/%d, messages=%d, payload_bytes=%d)",
		reqID, payload.Model, attempt, maxAttempts, len(payload.Messages), len(bodyBytes))

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(bodyBytes))
	if err != nil {
		return nil, false, fmt.Errorf("failed to create http request: %w", err)
	}

	req.Header.Set("Content-Type", "application/json")
	if o.apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+o.apiKey)
	}

	resp, err := o.httpClient.Do(req)
	if err != nil {
		wrapped := fmt.Errorf("llm request failed: %w", err)
		log.Printf("[LLM WARN] [req_id=%s] [model=%s] attempt %d/%d failed in %s: %v",
			reqID, payload.Model, attempt, maxAttempts, time.Since(attemptStart).Round(time.Millisecond), wrapped)
		return nil, true, wrapped
	}

	respBytes, err := io.ReadAll(resp.Body)
	if closeErr := resp.Body.Close(); closeErr != nil && err == nil {
		err = closeErr
	}
	if err != nil {
		wrapped := fmt.Errorf("failed to read response body: %w", err)
		log.Printf("[LLM WARN] [req_id=%s] [model=%s] attempt %d/%d read body failed in %s: %v",
			reqID, payload.Model, attempt, maxAttempts, time.Since(attemptStart).Round(time.Millisecond), wrapped)
		return nil, true, wrapped
	}

	if resp.StatusCode != http.StatusOK {
		respStr := string(respBytes)
		wrapped := fmt.Errorf("llm api returned status %d: %s", resp.StatusCode, respStr)
		log.Printf("[LLM WARN] [req_id=%s] [model=%s] attempt %d/%d returned status %d in %s",
			reqID, payload.Model, attempt, maxAttempts, resp.StatusCode, time.Since(attemptStart).Round(time.Millisecond))
		retryable := resp.StatusCode >= 500 && !isPayloadTooLargeError(respStr)
		return nil, retryable, wrapped
	}

	trimmed := bytes.TrimSpace(respBytes)
	if bytes.HasPrefix(trimmed, []byte("data:")) {
		chatResp, sseErr := parseSSEChatResponse(trimmed)
		if sseErr != nil {
			log.Printf("[LLM WARN] [req_id=%s] [model=%s] attempt %d/%d failed parsing SSE response: %v",
				reqID, payload.Model, attempt, maxAttempts, sseErr)
			return nil, true, sseErr
		}
		chatResp.Model = payload.Model
		log.Printf("[LLM SUCCESS] [req_id=%s] [model=%s] completed in %s (attempt=%d, prompt_tokens=%d, completion_tokens=%d, total_tokens=%d)",
			reqID, payload.Model, time.Since(attemptStart).Round(time.Millisecond), attempt, chatResp.Usage.PromptTokens, chatResp.Usage.CompletionTokens, chatResp.Usage.TotalTokens)
		return chatResp, false, nil
	}

	var chatResp openAIChatResponse
	if err := json.Unmarshal(respBytes, &chatResp); err != nil {
		if sseResp, sseErr := parseSSEChatResponse(trimmed); sseErr == nil && len(sseResp.Choices) > 0 && sseResp.Choices[0].Message.Content != "" {
			sseResp.Model = payload.Model
			log.Printf("[LLM SUCCESS] [req_id=%s] [model=%s] completed via SSE fallback in %s (attempt=%d)",
				reqID, payload.Model, time.Since(attemptStart).Round(time.Millisecond), attempt)
			return sseResp, false, nil
		}
		wrapped := fmt.Errorf("failed to unmarshal chat response: %w", err)
		log.Printf("[LLM WARN] [req_id=%s] [model=%s] attempt %d/%d failed to unmarshal: %v",
			reqID, payload.Model, attempt, maxAttempts, wrapped)
		return nil, true, wrapped
	}

	chatResp.Model = payload.Model
	log.Printf("[LLM SUCCESS] [req_id=%s] [model=%s] completed in %s (attempt=%d, prompt_tokens=%d, completion_tokens=%d, total_tokens=%d)",
		reqID, payload.Model, time.Since(attemptStart).Round(time.Millisecond), attempt, chatResp.Usage.PromptTokens, chatResp.Usage.CompletionTokens, chatResp.Usage.TotalTokens)
	return &chatResp, false, nil
}

func waitBackoff(ctx context.Context, attempt int) error {
	select {
	case <-time.After(time.Duration(attempt) * time.Second):
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func isPayloadTooLargeError(body string) bool {
	lower := strings.ToLower(body)
	return strings.Contains(lower, "message you submitted was too long") ||
		strings.Contains(lower, "context_length_exceeded") ||
		strings.Contains(lower, "maximum context length") ||
		strings.Contains(lower, "prompt is too long") ||
		strings.Contains(lower, "request too large") ||
		strings.Contains(lower, "string_above_max_length")
}

type sseUsage struct {
	PromptTokens     int `json:"prompt_tokens"`
	CompletionTokens int `json:"completion_tokens"`
	TotalTokens      int `json:"total_tokens"`
}

type sseStreamChunk struct {
	ID    string `json:"id"`
	Error *struct {
		Message string      `json:"message"`
		Type    string      `json:"type"`
		Code    interface{} `json:"code"`
	} `json:"error"`
	Choices []struct {
		Index int `json:"index"`
		Delta struct {
			Role             string `json:"role,omitempty"`
			Content          string `json:"content,omitempty"`
			ReasoningContent string `json:"reasoning_content,omitempty"`
			Thought          string `json:"thought,omitempty"`
		} `json:"delta"`
		Message struct {
			Role             string `json:"role,omitempty"`
			Content          string `json:"content,omitempty"`
			ReasoningContent string `json:"reasoning_content,omitempty"`
			Thought          string `json:"thought,omitempty"`
		} `json:"message"`
		FinishReason string `json:"finish_reason,omitempty"`
	} `json:"choices"`
	Usage sseUsage `json:"usage"`
}

func applySSEPayload(
	payload string,
	contentBuilder *strings.Builder,
	reasoningBuilder *strings.Builder,
	usage *sseUsage,
	finishReason *string,
	lastStreamError *string,
) {
	var chunk sseStreamChunk
	if err := json.Unmarshal([]byte(payload), &chunk); err != nil {
		return
	}
	if chunk.Error != nil && chunk.Error.Message != "" {
		*lastStreamError = chunk.Error.Message
	}
	if chunk.Usage.TotalTokens > 0 {
		*usage = chunk.Usage
	}
	if len(chunk.Choices) == 0 {
		return
	}

	choice := chunk.Choices[0]
	if choice.Delta.Content != "" {
		contentBuilder.WriteString(choice.Delta.Content)
	} else if choice.Message.Content != "" {
		contentBuilder.WriteString(choice.Message.Content)
	}

	// Collect reasoning/thought tokens if present (for thinking models)
	if choice.Delta.ReasoningContent != "" {
		reasoningBuilder.WriteString(choice.Delta.ReasoningContent)
	} else if choice.Delta.Thought != "" {
		reasoningBuilder.WriteString(choice.Delta.Thought)
	} else if choice.Message.ReasoningContent != "" {
		reasoningBuilder.WriteString(choice.Message.ReasoningContent)
	} else if choice.Message.Thought != "" {
		reasoningBuilder.WriteString(choice.Message.Thought)
	}

	if choice.FinishReason != "" {
		*finishReason = choice.FinishReason
	}
}

// parseSSEChatResponse reconstructs a full chat completion response from an SSE event stream payload.
func parseSSEChatResponse(respBytes []byte) (*openAIChatResponse, error) {
	reader := bufio.NewReader(bytes.NewReader(respBytes))
	var contentBuilder strings.Builder
	var reasoningBuilder strings.Builder
	var finishReason string
	var lastStreamError string
	var usage sseUsage

	for {
		line, err := reader.ReadString('\n')
		if err != nil && err != io.EOF {
			return nil, fmt.Errorf("failed reading sse stream: %w", err)
		}

		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "data:") {
			payload := strings.TrimSpace(strings.TrimPrefix(trimmed, "data:"))
			if payload == "[DONE]" {
				break
			}
			applySSEPayload(payload, &contentBuilder, &reasoningBuilder, &usage, &finishReason, &lastStreamError)
		}

		if err == io.EOF {
			break
		}
	}

	content := contentBuilder.String()
	if content == "" && reasoningBuilder.Len() > 0 {
		cleanedReasoning := jsonutil.CleanMarkdownJSON(reasoningBuilder.String())
		if cleanedReasoning != "" && (strings.HasPrefix(cleanedReasoning, "{") || strings.HasPrefix(cleanedReasoning, "[")) {
			content = cleanedReasoning
		}
	}

	if content == "" {
		if lastStreamError != "" {
			return nil, fmt.Errorf("upstream sse error: %s", lastStreamError)
		}
		return nil, fmt.Errorf("empty content in sse stream response")
	}

	if finishReason == "" {
		finishReason = "stop"
	}

	chatResp := &openAIChatResponse{
		Choices: []struct {
			Index   int `json:"index"`
			Message struct {
				Role    string `json:"role"`
				Content string `json:"content"`
			} `json:"message"`
			FinishReason string `json:"finish_reason"`
		}{
			{
				Index: 0,
				Message: struct {
					Role    string `json:"role"`
					Content string `json:"content"`
				}{
					Role:    "assistant",
					Content: content,
				},
				FinishReason: finishReason,
			},
		},
	}
	chatResp.Usage.PromptTokens = usage.PromptTokens
	chatResp.Usage.CompletionTokens = usage.CompletionTokens
	chatResp.Usage.TotalTokens = usage.TotalTokens

	return chatResp, nil
}

// AnalyzeKeyframe extracts structured visual information from a keyframe image.
func (o *OmniRouteLLM) AnalyzeKeyframe(ctx context.Context, imgBytes []byte, mimeType string, prompt string) (*dtos.KeyframeAnalysisResult, error) {
	if len(imgBytes) == 0 {
		return nil, errors.New("empty image bytes for keyframe analysis")
	}
	if mimeType == "" {
		mimeType = "image/jpeg"
	}
	dataURI := fmt.Sprintf("data:%s;base64,%s", mimeType, base64.StdEncoding.EncodeToString(imgBytes))

	systemPrompt, userPrompt := buildVisionPrompts(prompt)

	parts := []openAIMessageContentPart{
		{Type: "text", Text: userPrompt},
		{Type: "image_url", ImageURL: &openAIImageURL{URL: dataURI}},
	}

	messages := []openAIChatMessage{
		{Role: "system", Content: systemPrompt},
		{Role: "user", Content: parts},
	}

	temp := 0.1
	reqPayload := openAIChatRequest{
		Model:          o.resolveVisionModel(),
		Messages:       messages,
		Temperature:    &temp,
		ResponseFormat: &openAIResponseFormat{Type: "json_object"},
	}

	rawResp, err := o.executeChatRequest(ctx, reqPayload, o.visionFallbackModels)
	if err != nil {
		return nil, fmt.Errorf("vision analysis request failed: %w", err)
	}

	if len(rawResp.Choices) == 0 {
		return nil, fmt.Errorf("llm returned no choices for vision analysis")
	}

	cleanedJSON := jsonutil.CleanMarkdownJSON(rawResp.Choices[0].Message.Content)
	var result dtos.KeyframeAnalysisResult
	if err := json.Unmarshal([]byte(cleanedJSON), &result); err != nil {
		return nil, fmt.Errorf("failed to parse vision analysis JSON: %w", err)
	}
	result.Model = rawResp.Model

	if result.CueType == "" {
		result.CueType = constants.VisualCueTypeSlide
	}
	if result.Confidence <= 0 {
		result.Confidence = 0.85
	}

	return &result, nil
}

// buildVisionPrompts constructs an adaptive system prompt and user prompt from a caller prompt or context hint.
func buildVisionPrompts(prompt string) (string, string) {
	focusInstruction, userPrompt := resolveVisionContextHint(prompt)

	systemPrompt := fmt.Sprintf(`You are an expert multimodal visual intelligence assistant.
Analyze the provided video keyframe image carefully.
%s

Extract:
1. cue_type: Exactly one of %q, %q, %q, %q.
2. title: The title, heading, or topic shown on the screen (or empty string if none).
3. extracted_text: Full text, bullet points, code, formulas, or metrics legible on the slide/screen.
4. visual_summary: A concise 1-2 sentence description of diagrams, charts, app UI actions, products, or layout.
5. meeting_platform: Exactly one of %q, %q, %q, %q, or %q. Identify whether this image displays a video conferencing UI.
6. visible_speakers: Any person/speaker names visible on screen (e.g. from Zoom/Teams/Meet video tiles).
7. active_speaker: The exact display name of the participant who currently has an active speaker indicator (e.g. green border in Zoom, blue ring/dots waveform in Google Meet, purple outline in MS Teams). If screen sharing dominates and participant tiles are too small, blurry, or lack a clear active indicator, leave as empty string "" (strict visual confirmation only).
8. confidence: A float between 0.0 and 1.0 indicating clarity and confidence.

Respond ONLY with valid JSON strictly conforming to this schema:
{
  "cue_type": %q,
  "title": "Title here",
  "extracted_text": "Text here",
  "visual_summary": "Summary here",
  "meeting_platform": %q,
  "visible_speakers": [],
  "active_speaker": "",
  "confidence": 0.95
}`,
		focusInstruction,
		constants.VisualCueTypeSlide,
		constants.VisualCueTypeScreenShare,
		constants.VisualCueTypeActiveSpeaker,
		constants.VisualCueTypeDemoAction,
		constants.MeetingPlatformGoogleMeet,
		constants.MeetingPlatformZoom,
		constants.MeetingPlatformMSTeams,
		constants.MeetingPlatformOther,
		constants.MeetingPlatformNone,
		constants.VisualCueTypeSlide,
		constants.MeetingPlatformNone,
	)

	return systemPrompt, userPrompt
}

// resolveVisionContextHint maps template/content hints or custom prompts to tailored analysis focus instructions.
func resolveVisionContextHint(prompt string) (string, string) {
	trimmed := strings.TrimSpace(prompt)
	upper := strings.ToUpper(trimmed)

	switch upper {
	case constants.VisionContextMeetingUI,
		constants.TemplateKeyMOM,
		constants.TemplateKeyOneOnOne,
		constants.TemplateKeyInterview,
		constants.TemplateKeyDailyStandup,
		constants.TemplateKeySalesDiscovery:
		return "Focus Hint (Meeting UI): Prioritize detecting video conferencing layouts, participant tile names, active speaker visual indicators, and any shared presentation or document content.",
			"Analyze this meeting video keyframe. Identify the conferencing platform, active speaker indicator, visible participant names, and any shared slide or screen text."

	case constants.VisionContextTechReview, constants.TemplateKeyResearchDeepdive:
		return "Focus Hint (Tech Review): Prioritize extracting system architecture diagrams, data flows, code snippets, terminal/IDE output, API schemas, benchmarks, and technical charts while preserving meeting UI speaker detection if present.",
			"Analyze this technical review keyframe. Extract legible code, architecture diagrams, terminal output, charts, and technical UI details, plus any meeting speaker indicators if visible."

	case constants.VisionContextLecture:
		return "Focus Hint (Lecture): Prioritize extracting slide headings, definitions, mathematical formulas, bullet points, charts/graphs, and whiteboard annotations while preserving speaker detection if present.",
			"Analyze this lecture or presentation keyframe. Extract slide titles, key definitions, formulas, bullet points, and chart/diagram insights."

	case constants.VisionContextTutorial:
		return "Focus Hint (Tutorial / Demo): Prioritize identifying step-by-step application UI actions, clicked menus/buttons, CLI commands, configuration fields, and product walkthrough elements.",
			"Analyze this tutorial or product demo keyframe. Describe the application UI state, highlighted controls/actions, commands, and visible product features."

	case "", constants.VisionContextGeneral:
		return "Focus Hint (General Adaptive): Inspect for presentation slides, diagrams, code, app UI, charts, or products, as well as video conferencing UI and active speaker indicators.",
			"Analyze this keyframe image extracted from a video. Identify if it is a presentation slide, screen sharing demo, app/product view, or camera shot. Extract all visible text, titles, diagrams, and speaker names if visible."

	default:
		return "Focus Hint (Custom): Follow the user's specific analysis instructions while accurately capturing diagrams, code, app UI, charts, products, and any meeting UI active-speaker indicators.",
			trimmed
	}
}

// AnalyzeKeyframesBatch processes multiple keyframes sequentially or concurrently.
func (o *OmniRouteLLM) AnalyzeKeyframesBatch(ctx context.Context, frames []dtos.KeyframeBatchInput) ([]dtos.KeyframeAnalysisResult, error) {
	if len(frames) == 0 {
		return nil, nil
	}

	results := make([]dtos.KeyframeAnalysisResult, 0, len(frames))
	for _, f := range frames {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		res, err := o.AnalyzeKeyframe(ctx, f.ImageBytes, f.MimeType, "")
		if err != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			// Non-blocking error per frame: return low confidence placeholder rather than failing whole batch
			results = append(results, dtos.KeyframeAnalysisResult{
				SequenceOrder:    f.SequenceOrder,
				TimestampSeconds: f.TimestampSeconds,
				CueType:          constants.VisualCueTypeSlide,
				Title:            "",
				ExtractedText:    "",
				VisualSummary:    "Visual frame analysis unavailable",
				Confidence:       0.10,
			})
			continue
		}
		res.SequenceOrder = f.SequenceOrder
		res.TimestampSeconds = f.TimestampSeconds
		results = append(results, *res)
	}

	return results, nil
}

// Ensure OmniRouteLLM satisfies services.LLMProvider and services.VisionAnalyzer at compile time.
var (
	_ services.LLMProvider    = (*OmniRouteLLM)(nil)
	_ services.VisionAnalyzer = (*OmniRouteLLM)(nil)
)
