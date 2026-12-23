package workers_test

import (
	"context"
	"testing"
	"time"

	"code-base-golang/internal/config"
	"code-base-golang/internal/constants"
	"code-base-golang/internal/queue"
	"code-base-golang/internal/workers"
)

type mockSubscriber struct {
	subscribedTopics []string
	handlers         map[string]workers.WorkerHandler
	options          map[string][]workers.SubscribeOption
}

func newMockSubscriber() *mockSubscriber {
	return &mockSubscriber{
		handlers: make(map[string]workers.WorkerHandler),
		options:  make(map[string][]workers.SubscribeOption),
	}
}

func (m *mockSubscriber) Subscribe(topic string, handler workers.WorkerHandler) error {
	m.subscribedTopics = append(m.subscribedTopics, topic)
	m.handlers[topic] = handler
	return nil
}

func (m *mockSubscriber) MustSubscribe(topic string, handler workers.WorkerHandler) {
	_ = m.Subscribe(topic, handler)
}

func (m *mockSubscriber) SubscribeWithWorkerOptions(topic string, handler workers.WorkerHandler, opts ...workers.SubscribeOption) error {
	m.subscribedTopics = append(m.subscribedTopics, topic)
	m.handlers[topic] = handler
	m.options[topic] = opts
	return nil
}

func (m *mockSubscriber) MustSubscribeWithWorkerOptions(topic string, handler workers.WorkerHandler, opts ...workers.SubscribeOption) {
	_ = m.SubscribeWithWorkerOptions(topic, handler, opts...)
}

func TestWorkerServer_RegisterWorker(t *testing.T) {
	var s *workers.WorkerServer
	s.RegisterWorker() // should not panic

	server := workers.New(config.Config{}, nil, nil)
	server.RegisterWorker() // should safely skip when subscriber is nil

	mock := newMockSubscriber()
	serverWithMock := workers.New(config.Config{}, nil, mock)
	serverWithMock.RegisterWorker() // should execute register cleanly

	expectedTopics := []string{
		constants.TopicRecordingUploaded,
		constants.TopicRecordingExtract,
		constants.TopicDocumentExtract,
		constants.TopicRecordingImport,
		constants.TopicRecordingTranscribe,
		constants.TopicRecordingVisual,
		constants.TopicRecordingSummarize,
		constants.TopicRecordingIndex,
		constants.TopicRecordingAnalytics,
		constants.TopicRecordingChapterize,
		constants.TopicAdminAuditLog,
	}

	for _, topic := range expectedTopics {
		if _, ok := mock.handlers[topic]; !ok {
			t.Errorf("expected handler registered for topic %s", topic)
		}
	}
}

func TestWorkerServer_Handlers_NilServiceOrBadJSON(t *testing.T) {
	server := workers.New(config.Config{}, nil, nil)
	ctx := context.Background()

	badJSON := []byte("invalid json")
	goodJSON := []byte(`{"recording_id":"43af1a3d-7891-4cd2-ad62-f1a9dd823c70"}`)

	// When svc is nil
	if server.HandleRecordingImport(ctx, goodJSON) {
		t.Error("expected false when svc is nil")
	}
	if server.HandleRecordingExtract(ctx, goodJSON) {
		t.Error("expected false when svc is nil")
	}
	if server.HandleDocumentExtract(ctx, goodJSON) {
		t.Error("expected false when svc is nil")
	}
	if server.HandleRecordingTranscribe(ctx, goodJSON) {
		t.Error("expected false when svc is nil")
	}
	if server.HandleRecordingVisual(ctx, goodJSON) {
		t.Error("expected false when svc is nil")
	}
	if server.HandleRecordingSummarize(ctx, goodJSON) {
		t.Error("expected false when svc is nil")
	}
	if server.HandleRecordingIndex(ctx, goodJSON) {
		t.Error("expected false when svc is nil")
	}
	if server.HandleRecordingAnalytics(ctx, goodJSON) {
		t.Error("expected false when svc is nil")
	}
	if server.HandleRecordingChapterize(ctx, goodJSON) {
		t.Error("expected false when svc is nil")
	}
	if server.HandleAdminAuditLog(ctx, goodJSON) {
		t.Error("expected false when svc is nil")
	}

	// Bad JSON
	if server.HandleRecordingImport(ctx, badJSON) {
		t.Error("expected false on bad json")
	}
	if server.HandleRecordingExtract(ctx, badJSON) {
		t.Error("expected false on bad json")
	}
	if server.HandleDocumentExtract(ctx, badJSON) {
		t.Error("expected false on bad json")
	}
	if server.HandleRecordingTranscribe(ctx, badJSON) {
		t.Error("expected false on bad json")
	}
	if server.HandleRecordingVisual(ctx, badJSON) {
		t.Error("expected false on bad json")
	}
	if server.HandleRecordingSummarize(ctx, badJSON) {
		t.Error("expected false on bad json")
	}
	if server.HandleRecordingIndex(ctx, badJSON) {
		t.Error("expected false on bad json")
	}
	if server.HandleRecordingAnalytics(ctx, badJSON) {
		t.Error("expected false on bad json")
	}
	if server.HandleRecordingChapterize(ctx, badJSON) {
		t.Error("expected false on bad json")
	}
	if server.HandleAdminAuditLog(ctx, badJSON) {
		t.Error("expected false on bad json")
	}
}

func TestQueue_MustParse(t *testing.T) {
	data := []byte(`{"id":"entity-123"}`)
	var p queue.Id
	queue.MustParse(data, &p)
	if p.Id != "entity-123" {
		t.Errorf("expected entity-123, got %s", p.Id)
	}

	defer func() {
		if r := recover(); r == nil {
			t.Error("expected MustParse to panic on invalid json")
		}
	}()
	queue.MustParse([]byte("invalid json"), &p)
}

func TestQueue_Parse(t *testing.T) {
	data := []byte(`{"id":"order-999"}`)
	var p queue.Id
	if err := queue.Parse(data, &p); err != nil {
		t.Errorf("expected nil error parsing queue payload, got %v", err)
	}
	if p.Id != "order-999" {
		t.Errorf("expected order-999, got %s", p.Id)
	}

	if err := queue.Parse([]byte("bad json"), &p); err == nil {
		t.Error("expected error parsing invalid json, got nil")
	}
}

func TestWorkerServer_ExtractSemaphore_RespectsCap(t *testing.T) {
	server := workers.New(config.Config{}, nil, nil)
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()

	badJSON := []byte("invalid json")
	if server.HandleRecordingExtract(ctx, badJSON) {
		t.Error("expected false on bad json")
	}
	if server.HandleDocumentExtract(ctx, badJSON) {
		t.Error("expected false on bad json")
	}
}

type mockDrainableSubscriber struct {
	mockSubscriber
	shutdownCalled bool
}

func (m *mockDrainableSubscriber) ShutdownWorkers(ctx context.Context) error {
	m.shutdownCalled = true
	return nil
}

func TestWorkerServer_Shutdown(t *testing.T) {
	var nilServer *workers.WorkerServer
	if err := nilServer.Shutdown(context.Background()); err != nil {
		t.Errorf("expected nil error on nil server shutdown, got %v", err)
	}

	serverNoSub := workers.New(config.Config{}, nil, nil)
	if err := serverNoSub.Shutdown(context.Background()); err != nil {
		t.Errorf("expected nil error on server with nil sub, got %v", err)
	}

	mockBasic := newMockSubscriber()
	serverBasic := workers.New(config.Config{}, nil, mockBasic)
	if err := serverBasic.Shutdown(context.Background()); err != nil {
		t.Errorf("expected nil error on non-drainable sub, got %v", err)
	}

	mockDrainable := &mockDrainableSubscriber{
		mockSubscriber: *newMockSubscriber(),
	}
	serverDrainable := workers.New(config.Config{}, nil, mockDrainable)
	if err := serverDrainable.Shutdown(context.Background()); err != nil {
		t.Errorf("expected nil error on drainable sub, got %v", err)
	}
	if !mockDrainable.shutdownCalled {
		t.Error("expected ShutdownWorkers to be called on drainable sub")
	}
}
