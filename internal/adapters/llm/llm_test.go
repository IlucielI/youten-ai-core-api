package llm_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"code-base-golang/internal/adapters/llm"
	"code-base-golang/internal/config"
	"code-base-golang/internal/constants"
	"code-base-golang/internal/dtos"
)

func TestOmniRouteLLM_GenerateStructured(t *testing.T) {
	mockResponse := `{
		"id": "chatcmpl-test",
		"choices": [
			{
				"index": 0,
				"message": {
					"role": "assistant",
					"content": "{\"summary\": \"Great discussion about roadmap.\"}"
				},
				"finish_reason": "stop"
			}
		],
		"usage": {
			"prompt_tokens": 100,
			"completion_tokens": 30,
			"total_tokens": 130
		}
	}`

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Errorf("expected POST, got %s", r.Method)
		}
		if r.URL.Path != "/chat/completions" {
			t.Errorf("expected /chat/completions, got %s", r.URL.Path)
		}
		if auth := r.Header.Get("Authorization"); auth != "Bearer test-key" {
			t.Errorf("expected Bearer test-key, got %s", auth)
		}

		var reqBody map[string]interface{}
		_ = json.NewDecoder(r.Body).Decode(&reqBody)
		if reqBody["model"] != "gpt-4o-mini" {
			t.Errorf("expected model gpt-4o-mini, got %v", reqBody["model"])
		}

		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(mockResponse))
	}))
	defer server.Close()

	cfg := config.Config{
		LLMBaseURL: server.URL,
		LLMAPIKey:  "test-key",
		LLMModel:   "gpt-4o-mini",
	}

	adapter := llm.NewOmniRoute(cfg)
	schema := map[string]interface{}{
		"type": "object",
		"properties": map[string]interface{}{
			"summary": map[string]interface{}{"type": "string"},
		},
	}

	resp, err := adapter.GenerateStructured(context.Background(), "System prompt", "User prompt", schema)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if !strings.Contains(resp.RawJSON, "Great discussion about roadmap.") {
		t.Errorf("unexpected raw JSON: %s", resp.RawJSON)
	}
	if resp.Usage.TotalTokens != 130 {
		t.Errorf("expected 130 total tokens, got %d", resp.Usage.TotalTokens)
	}
}

func TestOmniRouteLLM_GenerateChatResponse(t *testing.T) {
	mockResponse := `{
		"id": "chatcmpl-chat",
		"choices": [
			{
				"index": 0,
				"message": {
					"role": "assistant",
					"content": "Here is the answer to your question."
				},
				"finish_reason": "stop"
			}
		],
		"usage": {
			"prompt_tokens": 40,
			"completion_tokens": 15,
			"total_tokens": 55
		}
	}`

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(mockResponse))
	}))
	defer server.Close()

	cfg := config.Config{LLMBaseURL: server.URL}
	adapter := llm.NewOmniRoute(cfg)

	temp := 0.7
	maxTok := 256
	resp, err := adapter.GenerateChatResponse(context.Background(), "System", []dtos.ChatMessageInput{
		{Role: "user", Content: "Hello"},
	}, dtos.ChatOptions{
		Temperature: &temp,
		MaxTokens:   &maxTok,
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if resp.Content != "Here is the answer to your question." {
		t.Errorf("unexpected content: %s", resp.Content)
	}
	if resp.FinishReason != "stop" {
		t.Errorf("expected finish_reason stop, got %s", resp.FinishReason)
	}
}

func TestOmniRouteLLM_StreamChatResponse(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		flusher, ok := w.(http.Flusher)
		if !ok {
			http.Error(w, "Streaming unsupported!", http.StatusInternalServerError)
			return
		}

		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)

		events := []string{
			`data: {"choices":[{"delta":{"content":"Hello"},"finish_reason":""}]}` + "\n\n",
			`data: {"choices":[{"delta":{"content":" world"},"finish_reason":""}]}` + "\n\n",
			`data: {"choices":[{"delta":{"content":""},"finish_reason":"stop"}]}` + "\n\n",
			"data: [DONE]\n\n",
		}

		for _, ev := range events {
			_, _ = w.Write([]byte(ev))
			flusher.Flush()
		}
	}))
	defer server.Close()

	cfg := config.Config{LLMBaseURL: server.URL}
	adapter := llm.NewOmniRoute(cfg)

	ch, err := adapter.StreamChatResponse(context.Background(), "System", []dtos.ChatMessageInput{
		{Role: "user", Content: "Stream please"},
	}, dtos.ChatOptions{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	var sb strings.Builder
	var lastFinish string
	for chunk := range ch {
		if chunk.Err != nil {
			t.Fatalf("stream chunk error: %v", chunk.Err)
		}
		sb.WriteString(chunk.Content)
		if chunk.FinishReason != "" {
			lastFinish = chunk.FinishReason
		}
	}

	if sb.String() != "Hello world" {
		t.Errorf("expected accumulated 'Hello world', got %q", sb.String())
	}
	if lastFinish != "stop" {
		t.Errorf("expected finish_reason stop, got %q", lastFinish)
	}
}

func TestOmniRouteLLM_APIError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte(`{"error": "model_overloaded"}`))
	}))
	defer server.Close()

	cfg := config.Config{LLMBaseURL: server.URL}
	adapter := llm.NewOmniRoute(cfg)

	_, err := adapter.GenerateStructured(context.Background(), "", "Hello", nil)
	if err == nil {
		t.Fatal("expected error, got nil")
	}
	if !strings.Contains(err.Error(), "status 500") {
		t.Errorf("expected status 500 in error, got %v", err)
	}
}

func TestMockLLM(t *testing.T) {
	mock := llm.NewMock()

	// Default structured
	sRes, err := mock.GenerateStructured(context.Background(), "", "", nil)
	if err != nil || !strings.Contains(sRes.RawJSON, "Sprint Planning Recap") {
		t.Errorf("unexpected default structured response: %v, %v", sRes, err)
	}

	// Default chat
	cRes, err := mock.GenerateChatResponse(context.Background(), "", nil, dtos.ChatOptions{})
	if err != nil || !strings.Contains(cRes.Content, "sprint planning") {
		t.Errorf("unexpected default chat response: %v, %v", cRes, err)
	}

	// Default stream
	stream, err := mock.StreamChatResponse(context.Background(), "", nil, dtos.ChatOptions{})
	if err != nil {
		t.Fatalf("unexpected stream error: %v", err)
	}
	var streamed string
	for chunk := range stream {
		streamed += chunk.Content
	}
	if streamed != "Hello from mock stream!" {
		t.Errorf("unexpected streamed text: %q", streamed)
	}

	// Custom hook
	mock.GenerateChatResponseFunc = func(ctx context.Context, systemPrompt string, messages []dtos.ChatMessageInput, opts dtos.ChatOptions) (*dtos.ChatResponse, error) {
		return nil, fmt.Errorf("custom hook error")
	}
	_, err = mock.GenerateChatResponse(context.Background(), "", nil, dtos.ChatOptions{})
	if err == nil || err.Error() != "custom hook error" {
		t.Errorf("expected custom hook error, got %v", err)
	}
}

func TestOmniRouteLLM_StreamContextCancel(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		flusher, ok := w.(http.Flusher)
		if !ok {
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("data: {\"choices\":[{\"delta\":{\"content\":\"first\"}}]}\n\n"))
		flusher.Flush()
		<-r.Context().Done()
	}))
	defer server.Close()

	ctx, cancel := context.WithCancel(context.Background())

	cfg := config.Config{LLMBaseURL: server.URL}
	adapter := llm.NewOmniRoute(cfg)

	ch, err := adapter.StreamChatResponse(ctx, "", nil, dtos.ChatOptions{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	chunk := <-ch
	if chunk.Content != "first" {
		t.Errorf("expected 'first', got %q", chunk.Content)
	}

	cancel()

	for {
		select {
		case _, ok := <-ch:
			if !ok {
				return
			}
		case <-time.After(1 * time.Second):
			t.Fatal("stream channel did not close within timeout after cancellation")
		}
	}
}

func TestOmniRouteLLM_GenerateStructured_SSEStreamResponse(t *testing.T) {
	ssePayload := strings.Join([]string{
		`data: {"id":"chatcmpl-sse","object":"chat.completion.chunk","choices":[{"index":0,"delta":{"role":"assistant"},"finish_reason":null}]}`,
		`data: {"id":"chatcmpl-sse","object":"chat.completion.chunk","choices":[{"index":0,"delta":{"content":"{\"summary\":\"Roadmap agreed\",\"action_items\":[]}"},"finish_reason":null}]}`,
		`data: {"id":"chatcmpl-sse","object":"chat.completion.chunk","choices":[{"index":0,"delta":{},"finish_reason":"stop"}],"usage":{"prompt_tokens":150,"completion_tokens":25,"total_tokens":175}}`,
		`: x-omniroute-comment`,
		`data: [DONE]`,
	}, "\n")

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(ssePayload))
	}))
	defer server.Close()

	cfg := config.Config{LLMBaseURL: server.URL}
	adapter := llm.NewOmniRoute(cfg)

	schema := map[string]interface{}{
		"type": "object",
		"properties": map[string]interface{}{
			"summary": map[string]interface{}{"type": "string"},
		},
	}

	resp, err := adapter.GenerateStructured(context.Background(), "System prompt", "User prompt", schema)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	expectedJSON := `{"summary":"Roadmap agreed","action_items":[]}`
	if resp.RawJSON != expectedJSON {
		t.Errorf("expected %q, got %q", expectedJSON, resp.RawJSON)
	}
	if resp.Usage.TotalTokens != 175 {
		t.Errorf("expected 175 total tokens, got %d", resp.Usage.TotalTokens)
	}
}

func TestOmniRouteLLM_StreamRetryOnEmptyResponse(t *testing.T) {
	var attempt int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		attempt++
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)

		if attempt == 1 {
			// First attempt returns empty stream
			_, _ = w.Write([]byte("data: [DONE]\n\n"))
			return
		}

		// Second attempt succeeds
		_, _ = w.Write([]byte("data: {\"choices\":[{\"delta\":{\"content\":\"Recovered tokens!\"}}]}\n\n"))
		_, _ = w.Write([]byte("data: [DONE]\n\n"))
	}))
	defer server.Close()

	cfg := config.Config{LLMBaseURL: server.URL}
	adapter := llm.NewOmniRoute(cfg)

	ch, err := adapter.StreamChatResponse(context.Background(), "System", []dtos.ChatMessageInput{
		{Role: "user", Content: "Hello"},
	}, dtos.ChatOptions{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	var sb strings.Builder
	for chunk := range ch {
		if chunk.Err != nil {
			t.Fatalf("unexpected chunk error: %v", chunk.Err)
		}
		sb.WriteString(chunk.Content)
	}

	if sb.String() != "Recovered tokens!" {
		t.Errorf("expected 'Recovered tokens!', got %q", sb.String())
	}
	if attempt != 2 {
		t.Errorf("expected exactly 2 attempts, got %d", attempt)
	}
}

func TestOmniRouteLLM_StreamExhaustedEmptyResponse(t *testing.T) {
	var attempt int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		attempt++
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("data: [DONE]\n\n"))
	}))
	defer server.Close()

	cfg := config.Config{LLMBaseURL: server.URL}
	adapter := llm.NewOmniRoute(cfg)

	ch, err := adapter.StreamChatResponse(context.Background(), "System", []dtos.ChatMessageInput{
		{Role: "user", Content: "Hello"},
	}, dtos.ChatOptions{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	var hasErr bool
	for chunk := range ch {
		if chunk.Err != nil {
			hasErr = true
		}
	}

	if !hasErr {
		t.Error("expected error chunk after exhausted empty responses, got none")
	}
	if attempt != 3 {
		t.Errorf("expected 3 attempts before failure, got %d", attempt)
	}
}

func TestOmniRouteLLM_AnalyzeKeyframe(t *testing.T) {
	mockResponse := `{
		"id": "chatcmpl-vision",
		"choices": [
			{
				"index": 0,
				"message": {
					"role": "assistant",
					"content": "{\"cue_type\": \"ACTIVE_SPEAKER\", \"title\": \"System Architecture\", \"extracted_text\": \"Backend in Go\", \"visual_summary\": \"Overview diagram\", \"meeting_platform\": \"google_meet\", \"visible_speakers\": [\"Alice\"], \"active_speaker\": \"Alice\", \"confidence\": 0.95}"
				},
				"finish_reason": "stop"
			}
		],
		"usage": {
			"prompt_tokens": 150,
			"completion_tokens": 40,
			"total_tokens": 190
		}
	}`

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(mockResponse))
	}))
	defer server.Close()

	cfg := config.Config{LLMBaseURL: server.URL}
	adapter := llm.NewOmniRoute(cfg)

	result, err := adapter.AnalyzeKeyframe(context.Background(), []byte("fake-jpeg"), "image/jpeg", "Analyze frame")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result.CueType != "ACTIVE_SPEAKER" {
		t.Errorf("expected cue_type ACTIVE_SPEAKER, got %s", result.CueType)
	}
	if result.MeetingPlatform != "google_meet" {
		t.Errorf("expected meeting_platform google_meet, got %s", result.MeetingPlatform)
	}
	if result.ActiveSpeaker != "Alice" {
		t.Errorf("expected active_speaker Alice, got %s", result.ActiveSpeaker)
	}
	if result.Title != "System Architecture" {
		t.Errorf("expected title 'System Architecture', got %s", result.Title)
	}
	if len(result.VisibleSpeakers) != 1 || result.VisibleSpeakers[0] != "Alice" {
		t.Errorf("expected speaker Alice, got %v", result.VisibleSpeakers)
	}

	// Empty bytes error
	_, err = adapter.AnalyzeKeyframe(context.Background(), nil, "image/jpeg", "")
	if err == nil {
		t.Error("expected error on nil bytes, got nil")
	}

	// Batch test
	batchResults, err := adapter.AnalyzeKeyframesBatch(context.Background(), []dtos.KeyframeBatchInput{
		{TimestampSeconds: 15.0, ImageBytes: []byte("frame1"), SequenceOrder: 1},
	})
	if err != nil {
		t.Fatalf("unexpected batch error: %v", err)
	}
	if len(batchResults) != 1 {
		t.Fatalf("expected 1 result, got %d", len(batchResults))
	}
	if batchResults[0].SequenceOrder != 1 || batchResults[0].TimestampSeconds != 15.0 {
		t.Errorf("unexpected batch result metadata: %+v", batchResults[0])
	}

	// Context cancellation check
	cancelCtx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err = adapter.AnalyzeKeyframesBatch(cancelCtx, []dtos.KeyframeBatchInput{
		{TimestampSeconds: 20.0, ImageBytes: []byte("frame2"), SequenceOrder: 2},
	})
	if !errors.Is(err, context.Canceled) {
		t.Errorf("expected context.Canceled error, got: %v", err)
	}
}

func TestOmniRouteLLM_NoRetryOnMessageTooLong502(t *testing.T) {
	var attempts int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		attempts++
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadGateway)
		_, _ = w.Write([]byte(`{"error":{"message":"[chatgpt-web/gpt-5.6-thinking] [502]: The message you submitted was too long, please edit it and resubmit."}}`))
	}))
	defer server.Close()

	cfg := config.Config{LLMBaseURL: server.URL}
	adapter := llm.NewOmniRoute(cfg)

	_, err := adapter.GenerateStructured(context.Background(), "System", "Oversized prompt", nil)
	if err == nil {
		t.Fatal("expected error for oversized prompt, got nil")
	}
	if attempts != 1 {
		t.Errorf("expected exactly 1 attempt without futile retry on oversized 502 error, got %d", attempts)
	}
}

func TestOmniRouteLLM_VisionModelAndAdaptivePrompts(t *testing.T) {
	type capturedRequest struct {
		Model    string `json:"model"`
		Messages []struct {
			Role    string          `json:"role"`
			Content json.RawMessage `json:"content"`
		} `json:"messages"`
	}

	var lastReq capturedRequest
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := json.NewDecoder(r.Body).Decode(&lastReq); err != nil {
			t.Fatalf("failed to decode request body: %v", err)
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{
			"id": "chatcmpl-vision-adaptive",
			"choices": [{
				"index": 0,
				"message": {
					"role": "assistant",
					"content": "{\"cue_type\": \"SCREEN_SHARE\", \"title\": \"Architecture\", \"extracted_text\": \"API\", \"visual_summary\": \"Diagram\", \"meeting_platform\": \"none\", \"visible_speakers\": [], \"active_speaker\": \"\", \"confidence\": 0.92}"
				},
				"finish_reason": "stop"
			}]
		}`))
	}))
	defer server.Close()

	cfg := config.Config{
		LLMBaseURL: server.URL,
		LLMModel:   "text-model-default",
	}

	// 1. Verify dedicated vision model override via WithVisionModel
	adapter := llm.NewOmniRoute(cfg).WithVisionModel("vision-pro-model")
	_, err := adapter.AnalyzeKeyframe(context.Background(), []byte("img"), "image/jpeg", constants.TemplateKeyTechReview)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if lastReq.Model != "vision-pro-model" {
		t.Errorf("expected dedicated vision model 'vision-pro-model', got %q", lastReq.Model)
	}
	if len(lastReq.Messages) != 2 {
		t.Fatalf("expected 2 messages, got %d", len(lastReq.Messages))
	}
	sysPrompt := string(lastReq.Messages[0].Content)
	if !strings.Contains(sysPrompt, "Tech Review") || !strings.Contains(sysPrompt, "active_speaker") {
		t.Errorf("expected Tech Review focus and active_speaker schema in system prompt, got: %s", sysPrompt)
	}

	// 2. Verify fallback to default LLMModel when WithVisionModel is cleared
	adapter.WithVisionModel("")
	_, err = adapter.AnalyzeKeyframe(context.Background(), []byte("img"), "image/jpeg", constants.VisionContextMeetingUI)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if lastReq.Model != "text-model-default" {
		t.Errorf("expected fallback to 'text-model-default', got %q", lastReq.Model)
	}
	sysPrompt = string(lastReq.Messages[0].Content)
	if !strings.Contains(sysPrompt, "Meeting UI") {
		t.Errorf("expected Meeting UI focus in system prompt, got: %s", sysPrompt)
	}

	// 3. Verify custom prompt is preserved in user message while keeping adaptive schema
	customPrompt := "Inspect the pricing chart and product dashboard"
	_, err = adapter.AnalyzeKeyframe(context.Background(), []byte("img"), "image/jpeg", customPrompt)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	userContent := string(lastReq.Messages[1].Content)
	if !strings.Contains(userContent, customPrompt) {
		t.Errorf("expected custom prompt %q in user content, got: %s", customPrompt, userContent)
	}
}

func TestOmniRouteLLM_FallbackChain_NoRetryPerModel(t *testing.T) {
	var requestedModels []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var reqBody map[string]interface{}
		_ = json.NewDecoder(r.Body).Decode(&reqBody)
		model, _ := reqBody["model"].(string)
		requestedModels = append(requestedModels, model)

		switch model {
		case "primary-model":
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = w.Write([]byte(`{"error": "rate_limit_exceeded"}`))
		case "kr/glm-5":
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":"{\"ok\":true}"},"finish_reason":"stop"}],"usage":{"prompt_tokens":10,"completion_tokens":5,"total_tokens":15}}`))
		default:
			w.WriteHeader(http.StatusInternalServerError)
		}
	}))
	defer server.Close()

	adapter := llm.NewOmniRoute(config.Config{
		LLMBaseURL:        server.URL,
		LLMModel:          "primary-model",
		LLMFallbackModels: []string{"kr/glm-5", "kr/auto"},
	})

	res, err := adapter.GenerateStructured(context.Background(), "sys", "usr", nil)
	if err != nil {
		t.Fatalf("expected fallback to succeed, got error: %v", err)
	}
	if res.Model != "kr/glm-5" {
		t.Errorf("expected actual model 'kr/glm-5', got %q", res.Model)
	}
	if len(requestedModels) != 2 || requestedModels[0] != "primary-model" || requestedModels[1] != "kr/glm-5" {
		t.Fatalf("expected 1 attempt per model [primary-model, kr/glm-5], got %v", requestedModels)
	}
}

func TestOmniRouteLLM_FallbackChain_NoFallbackOnPayloadTooLarge(t *testing.T) {
	var requestedModels []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var reqBody map[string]interface{}
		_ = json.NewDecoder(r.Body).Decode(&reqBody)
		model, _ := reqBody["model"].(string)
		requestedModels = append(requestedModels, model)

		w.WriteHeader(http.StatusBadGateway)
		_, _ = w.Write([]byte(`{"error":"context_length_exceeded"}`))
	}))
	defer server.Close()

	adapter := llm.NewOmniRoute(config.Config{
		LLMBaseURL:        server.URL,
		LLMModel:          "primary-model",
		LLMFallbackModels: []string{"kr/glm-5"},
	})

	_, err := adapter.GenerateChatResponse(context.Background(), "sys", []dtos.ChatMessageInput{{Role: "user", Content: "hi"}}, dtos.ChatOptions{})
	if err == nil {
		t.Fatal("expected error for payload too large")
	}
	if len(requestedModels) != 1 || requestedModels[0] != "primary-model" {
		t.Fatalf("expected no fallback on payload too large, got %v", requestedModels)
	}
}

func TestOmniRouteLLM_VisionFallbackSeparation(t *testing.T) {
	var requestedModels []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var reqBody map[string]interface{}
		_ = json.NewDecoder(r.Body).Decode(&reqBody)
		model, _ := reqBody["model"].(string)
		requestedModels = append(requestedModels, model)

		if model == "vision-primary" {
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write([]byte(`{"error":"unavailable"}`))
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":"{\"cue_type\":\"SLIDE\",\"title\":\"Deck\",\"extracted_text\":\"Hi\",\"visual_summary\":\"Slide\",\"confidence\":0.9}"},"finish_reason":"stop"}]}`))
	}))
	defer server.Close()

	adapter := llm.NewOmniRoute(config.Config{
		LLMBaseURL:              server.URL,
		LLMModel:                "text-primary",
		LLMFallbackModels:       []string{"kr/glm-5"},
		LLMVisionModel:          "vision-primary",
		LLMVisionFallbackModels: []string{"kr/claude-sonnet-4.5"},
	})

	res, err := adapter.AnalyzeKeyframe(context.Background(), []byte("img"), "image/jpeg", "slide")
	if err != nil {
		t.Fatalf("expected vision fallback to succeed, got %v", err)
	}
	if res.Model != "kr/claude-sonnet-4.5" {
		t.Errorf("expected vision fallback model 'kr/claude-sonnet-4.5', got %q", res.Model)
	}
	if len(requestedModels) != 2 || requestedModels[0] != "vision-primary" || requestedModels[1] != "kr/claude-sonnet-4.5" {
		t.Fatalf("expected vision chain [vision-primary, kr/claude-sonnet-4.5], got %v", requestedModels)
	}
}

func TestOmniRouteLLM_StreamChatResponse_FallbackChain(t *testing.T) {
	var requestedModels []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var reqBody map[string]interface{}
		_ = json.NewDecoder(r.Body).Decode(&reqBody)
		model, _ := reqBody["model"].(string)
		requestedModels = append(requestedModels, model)

		if model == "primary-model" {
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = w.Write([]byte(`{"error":"rate_limit"}`))
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("data: {\"choices\":[{\"delta\":{\"content\":\"Hello\"},\"finish_reason\":\"\"}]}\n\n"))
		_, _ = w.Write([]byte("data: {\"choices\":[{\"delta\":{\"content\":\"\"},\"finish_reason\":\"stop\"}]}\n\n"))
		_, _ = w.Write([]byte("data: [DONE]\n\n"))
	}))
	defer server.Close()

	adapter := llm.NewOmniRoute(config.Config{
		LLMBaseURL:        server.URL,
		LLMModel:          "primary-model",
		LLMFallbackModels: []string{"kr/glm-5"},
	})

	ch, err := adapter.StreamChatResponse(context.Background(), "sys", []dtos.ChatMessageInput{{Role: "user", Content: "hi"}}, dtos.ChatOptions{})
	if err != nil {
		t.Fatalf("unexpected error starting stream: %v", err)
	}

	var gotContent string
	var gotModel string
	for chunk := range ch {
		if chunk.Err != nil {
			t.Fatalf("unexpected stream error: %v", chunk.Err)
		}
		gotContent += chunk.Content
		if chunk.Model != "" {
			gotModel = chunk.Model
		}
	}
	if gotContent != "Hello" {
		t.Errorf("expected 'Hello', got %q", gotContent)
	}
	if gotModel != "kr/glm-5" {
		t.Errorf("expected chunk model 'kr/glm-5', got %q", gotModel)
	}
	if len(requestedModels) != 2 || requestedModels[0] != "primary-model" || requestedModels[1] != "kr/glm-5" {
		t.Fatalf("expected stream fallback chain [primary-model, kr/glm-5], got %v", requestedModels)
	}
}




