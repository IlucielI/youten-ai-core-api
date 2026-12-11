package llm_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"

	"code-base-golang/internal/adapters/llm"
	"code-base-golang/internal/config"
)

func TestOmniRouteLLM_DetectModelLimits_SingleModelEndpoint(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/models/kr/auto" {
			http.NotFound(w, r)
			return
		}
		if r.Header.Get("Authorization") != "Bearer test-key" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"kr/auto","context_length":1000000,"max_input_tokens":1000000,"max_output_tokens":128000}`))
	}))
	defer srv.Close()

	adapter := llm.NewOmniRoute(config.Config{
		LLMBaseURL: srv.URL + "/v1",
		LLMAPIKey:  "test-key",
		LLMModel:   "kr/auto",
	}, srv.Client())

	limits, err := adapter.DetectModelLimits(context.Background())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if limits.Model != "kr/auto" || limits.ContextLength != 1000000 || limits.MaxInputTokens != 1000000 || limits.MaxOutputTokens != 128000 {
		t.Fatalf("unexpected limits: %+v", limits)
	}
}

func TestOmniRouteLLM_DetectModelLimits_CatalogFallback(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/models" {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"object":"list","data":[{"id":"other","context_length":8192},{"id":"gpt-4o-mini","context_length":128000}]}`))
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()

	adapter := llm.NewOmniRoute(config.Config{
		LLMBaseURL: srv.URL + "/v1",
		LLMModel:   "gpt-4o-mini",
	}, srv.Client())

	limits, err := adapter.DetectModelLimits(context.Background())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if limits.MaxInputTokens != 128000 || limits.ContextLength != 128000 {
		t.Fatalf("expected normalized 128000 limits, got %+v", limits)
	}
}

func TestOmniRouteLLM_GetModelLimits_LazyDetectionAndCaching(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"kr/claude-sonnet-4.5","context_length":200000,"max_input_tokens":200000,"max_output_tokens":64000}`))
	}))
	defer srv.Close()

	adapter := llm.NewOmniRoute(config.Config{
		LLMBaseURL: srv.URL + "/v1",
		LLMModel:   "kr/claude-sonnet-4.5",
	}, srv.Client())

	first := adapter.GetModelLimits(context.Background())
	second := adapter.GetModelLimits(context.Background())

	if first.MaxInputTokens != 200000 || second.MaxInputTokens != 200000 {
		t.Fatalf("expected cached 200000 limits, got first=%+v second=%+v", first, second)
	}
	if hits.Load() != 1 {
		t.Fatalf("expected 1 HTTP hit due to caching, got %d", hits.Load())
	}
}

func TestOmniRouteLLM_GetModelLimits_CooldownAndConcurrency(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer srv.Close()

	adapter := llm.NewOmniRoute(config.Config{
		LLMBaseURL: srv.URL + "/v1",
		LLMModel:   "kr/auto",
	}, srv.Client())

	// Cancelled context must not trigger cooldown or hit HTTP
	cancelledCtx, cancel := context.WithCancel(context.Background())
	cancel()
	_ = adapter.GetModelLimits(cancelledCtx)
	if hits.Load() != 0 {
		t.Fatalf("expected 0 HTTP hits for cancelled context, got %d", hits.Load())
	}

	// Concurrent calls with synchronization barrier when server fails should hit once (single-model + catalog fallback = 2 requests) then enter 30s cooldown
	const workers = 6
	var ready sync.WaitGroup
	var wg sync.WaitGroup
	start := make(chan struct{})
	ready.Add(workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ready.Done()
			<-start
			got := adapter.GetModelLimits(context.Background())
			if got.MaxInputTokens != 0 {
				t.Errorf("expected 0 MaxInputTokens on failure, got %d", got.MaxInputTokens)
			}
		}()
	}
	ready.Wait()
	close(start)
	wg.Wait()

	if hits.Load() != 2 {
		t.Fatalf("expected 2 HTTP hits (single + catalog) before cooldown suppressed retries, got %d", hits.Load())
	}
}

func TestOmniRouteLLM_DetectAllModelLimits(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/models/cbai/deepseek-v4.1-flash":
			_, _ = w.Write([]byte(`{"id":"cbai/deepseek-v4.1-flash","context_length":128000,"max_output_tokens":8192}`))
		case "/v1/models/kr/glm-5":
			_, _ = w.Write([]byte(`{"id":"kr/glm-5","context_length":200000,"max_output_tokens":16384}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	adapter := llm.NewOmniRoute(config.Config{
		LLMBaseURL:              srv.URL + "/v1",
		LLMModel:                "cbai/deepseek-v4.1-flash",
		LLMFallbackModels:       []string{"kr/glm-5", "kr/glm-5"},
		LLMVisionModel:          "kr/claude-sonnet-4.5",
		LLMVisionFallbackModels: nil,
	}, srv.Client())

	results := adapter.DetectAllModelLimits(context.Background())
	if len(results) != 3 {
		t.Fatalf("expected 3 deduplicated model checks, got %d", len(results))
	}
	if results[0].Model != "cbai/deepseek-v4.1-flash" || results[0].Err != nil || results[0].Limits.ContextLength != 128000 {
		t.Fatalf("unexpected primary result: %+v", results[0])
	}
	if results[1].Model != "kr/glm-5" || results[1].Err != nil || results[1].Limits.ContextLength != 200000 {
		t.Fatalf("unexpected fallback result: %+v", results[1])
	}
	if results[2].Model != "kr/claude-sonnet-4.5" || results[2].Err == nil {
		t.Fatalf("expected non-fatal error for missing vision model, got: %+v", results[2])
	}
	// Primary limits should also be cached on the adapter
	cached := adapter.GetModelLimits(context.Background())
	if cached.ContextLength != 128000 {
		t.Fatalf("expected cached primary ContextLength 128000, got %d", cached.ContextLength)
	}
}

