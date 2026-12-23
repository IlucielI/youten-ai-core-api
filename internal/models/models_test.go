package models

import (
	"testing"
)

func TestTableNames(t *testing.T) {
	testCases := []struct {
		model    interface{ TableName() string }
		expected string
	}{
		{model: User{}, expected: "users"},
		{model: AuthToken{}, expected: "auth_tokens"},
		{model: AdminRole{}, expected: "admin_roles"},
		{model: AdminUser{}, expected: "admin_users"},
		{model: AdminAuthToken{}, expected: "admin_auth_tokens"},
		{model: AdminAuditLog{}, expected: "admin_audit_logs"},
		{model: AuditLog{}, expected: "audit_logs"},
		{model: Template{}, expected: "templates"},
		{model: Recording{}, expected: "recordings"},
		{model: RecordingAttachment{}, expected: "recording_attachments"},
		{model: TranscriptSegment{}, expected: "transcript_segments"},
		{model: TranscriptChunk{}, expected: "transcript_chunks"},
		{model: Summary{}, expected: "summaries"},
		{model: Chapter{}, expected: "chapters"},
		{model: Highlight{}, expected: "highlights"},
		{model: InlineComment{}, expected: "inline_comments"},
		{model: ChatMessage{}, expected: "chat_messages"},
		{model: Notification{}, expected: "notifications"},
		{model: Report{}, expected: "reports"},
		{model: BotWaitlist{}, expected: "bot_waitlists"},
		{model: ClientApp{}, expected: "client_apps"},
		{model: UserRole{}, expected: "user_roles"},
		{model: BotSession{}, expected: "bot_sessions"},
		{model: Feedback{}, expected: "feedbacks"},
		{model: Workspace{}, expected: "workspaces"},
		{model: WorkspaceMember{}, expected: "workspace_members"},
		{model: UserGoogleCalendarConnection{}, expected: "user_google_calendar_connections"},
		{model: ScheduledCalendarEvent{}, expected: "scheduled_calendar_events"},
		{model: AIUsageLog{}, expected: "ai_usage_logs"},
	}

	for _, tc := range testCases {
		if tc.model.TableName() != tc.expected {
			t.Errorf("expected table name %q, got %q", tc.expected, tc.model.TableName())
		}
	}
}

func TestJSONMap_ValueAndScan(t *testing.T) {
	m := JSONMap{"key": "value", "count": float64(42)}

	// Test Value
	val, err := m.Value()
	if err != nil {
		t.Fatalf("unexpected error on Value(): %v", err)
	}

	// Test Scan with []byte
	var scanned JSONMap
	if err := scanned.Scan(val); err != nil {
		t.Fatalf("unexpected error on Scan([]byte): %v", err)
	}
	if scanned["key"] != "value" || scanned["count"] != float64(42) {
		t.Fatalf("scanned data mismatch: %+v", scanned)
	}

	// Test Scan with string
	var scannedStr JSONMap
	if err := scannedStr.Scan(`{"foo":"bar"}`); err != nil {
		t.Fatalf("unexpected error on Scan(string): %v", err)
	}
	if scannedStr["foo"] != "bar" {
		t.Fatalf("scanned data mismatch for string: %+v", scannedStr)
	}

	// Test Scan with nil
	var scannedNil JSONMap
	if err := scannedNil.Scan(nil); err != nil {
		t.Fatalf("unexpected error on Scan(nil): %v", err)
	}
	if len(scannedNil) != 0 {
		t.Fatalf("expected empty map for Scan(nil), got %+v", scannedNil)
	}

	// Test Scan with empty bytes
	var scannedEmpty JSONMap
	if err := scannedEmpty.Scan([]byte{}); err != nil {
		t.Fatalf("unexpected error on Scan([]byte{}): %v", err)
	}
	if len(scannedEmpty) != 0 {
		t.Fatalf("expected empty map for Scan([]byte{}), got %+v", scannedEmpty)
	}

	// Test Value for nil map
	var nilMap JSONMap
	nilVal, err := nilMap.Value()
	if err != nil {
		t.Fatalf("unexpected error on nil Value(): %v", err)
	}
	if nilVal != "{}" {
		t.Fatalf("expected '{}' for nil map Value(), got %v", nilVal)
	}

	// Test Scan with invalid type
	var invalidMap JSONMap
	if err := invalidMap.Scan(12345); err == nil {
		t.Fatal("expected error on Scan with unsupported type, got nil")
	}
}

func TestVector_ValueAndScan(t *testing.T) {
	v := Vector{0.123, -0.456, 7.89}

	// Test Value
	val, err := v.Value()
	if err != nil {
		t.Fatalf("unexpected error on Vector.Value(): %v", err)
	}

	// Test Scan with string
	var scanned Vector
	if err := scanned.Scan(val); err != nil {
		t.Fatalf("unexpected error on Vector.Scan(string): %v", err)
	}
	if len(scanned) != len(v) {
		t.Fatalf("expected len %d, got %d", len(v), len(scanned))
	}
	for i := range v {
		if scanned[i] != v[i] {
			t.Errorf("at index %d: expected %f, got %f", i, v[i], scanned[i])
		}
	}

	// Test Scan with []byte
	var scannedBytes Vector
	if err := scannedBytes.Scan([]byte("[1.5, -2.5]")); err != nil {
		t.Fatalf("unexpected error on Vector.Scan([]byte): %v", err)
	}
	if len(scannedBytes) != 2 || scannedBytes[0] != 1.5 || scannedBytes[1] != -2.5 {
		t.Fatalf("scannedBytes mismatch: %+v", scannedBytes)
	}

	// Test Scan with nil
	var scannedNil Vector
	if err := scannedNil.Scan(nil); err != nil {
		t.Fatalf("unexpected error on Vector.Scan(nil): %v", err)
	}
	if scannedNil != nil {
		t.Fatalf("expected nil for Scan(nil), got %+v", scannedNil)
	}

	// Test Scan with empty
	var scannedEmpty Vector
	if err := scannedEmpty.Scan("[]"); err != nil {
		t.Fatalf("unexpected error on Vector.Scan('[]'): %v", err)
	}
	if len(scannedEmpty) != 0 {
		t.Fatalf("expected empty for Scan('[]'), got %+v", scannedEmpty)
	}

	// Test Value for nil Vector
	var nilVec Vector
	nilVal, err := nilVec.Value()
	if err != nil {
		t.Fatalf("unexpected error on nil Vector.Value(): %v", err)
	}
	if nilVal != nil {
		t.Fatalf("expected nil for nil Vector Value(), got %v", nilVal)
	}

	// Test Scan with invalid string
	var invalidVec Vector
	if err := invalidVec.Scan("[abc, def]"); err == nil {
		t.Fatal("expected error on Vector.Scan with invalid floats, got nil")
	}

	// Test Scan with unsupported type
	if err := invalidVec.Scan(12345); err == nil {
		t.Fatal("expected error on Vector.Scan with unsupported type, got nil")
	}
}

func TestClientApp_ScopesList(t *testing.T) {
	// Nil receiver
	var nilApp *ClientApp
	if nilApp.ScopesList() != nil {
		t.Error("expected nil for nil receiver")
	}

	// Empty scopes
	app := &ClientApp{}
	if app.ScopesList() != nil {
		t.Error("expected nil for empty scopes")
	}

	// Valid scopes
	app.AllowedScopes = []byte(`["recordings:create", "recordings:read", "auth:claim"]`)
	scopes := app.ScopesList()
	if len(scopes) != 3 {
		t.Fatalf("expected 3 scopes, got %d", len(scopes))
	}
	if scopes[0] != "recordings:create" || scopes[1] != "recordings:read" || scopes[2] != "auth:claim" {
		t.Errorf("unexpected scopes: %+v", scopes)
	}

	// Malformed JSON
	app.AllowedScopes = []byte(`not-json`)
	if app.ScopesList() != nil {
		t.Error("expected nil for malformed scopes JSON")
	}
}

func TestUserRole_PermissionsList(t *testing.T) {
	// Nil receiver
	var nilRole *UserRole
	if nilRole.PermissionsList() != nil {
		t.Error("expected nil for nil receiver")
	}

	// Empty permissions
	role := &UserRole{}
	if role.PermissionsList() != nil {
		t.Error("expected nil for empty permissions")
	}

	// Valid permissions
	role.Permissions = []byte(`["recordings:create", "export:pdf", "workspace:memory"]`)
	perms := role.PermissionsList()
	if len(perms) != 3 {
		t.Fatalf("expected 3 permissions, got %d", len(perms))
	}
	if perms[0] != "recordings:create" || perms[1] != "export:pdf" || perms[2] != "workspace:memory" {
		t.Errorf("unexpected permissions: %+v", perms)
	}

	// Malformed JSON
	role.Permissions = []byte(`invalid-json`)
	if role.PermissionsList() != nil {
		t.Error("expected nil for malformed permissions JSON")
	}
}

func TestFeedbackAttachments_ValueAndScan(t *testing.T) {
	// 1. Nil value serialization
	var nilAttachments FeedbackAttachments
	val, err := nilAttachments.Value()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if val != "[]" {
		t.Errorf("expected '[]', got %v", val)
	}

	// 2. Value serialization with items
	attachments := FeedbackAttachments{
		{
			URL:           "https://s3.example.com/feedbacks/img1.png",
			Filename:      "screenshot1.png",
			ContentType:   "image/png",
			FileSizeBytes: 10240,
		},
	}
	val, err = attachments.Value()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	valStr, ok := val.(string)
	if !ok || valStr == "" {
		t.Fatalf("expected non-empty string, got %v", val)
	}

	// 3. Scan nil
	var scanned FeedbackAttachments
	if err := scanned.Scan(nil); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(scanned) != 0 {
		t.Errorf("expected 0 attachments, got %d", len(scanned))
	}

	// 4. Scan valid bytes
	if err := scanned.Scan([]byte(valStr)); err != nil {
		t.Fatalf("unexpected error scanning bytes: %v", err)
	}
	if len(scanned) != 1 {
		t.Fatalf("expected 1 attachment, got %d", len(scanned))
	}
	if scanned[0].Filename != "screenshot1.png" || scanned[0].ContentType != "image/png" {
		t.Errorf("unexpected attachment content: %+v", scanned[0])
	}

	// 5. Scan valid string
	var scannedStr FeedbackAttachments
	if err := scannedStr.Scan(valStr); err != nil {
		t.Fatalf("unexpected error scanning string: %v", err)
	}
	if len(scannedStr) != 1 || scannedStr[0].FileSizeBytes != 10240 {
		t.Errorf("unexpected scanned string: %+v", scannedStr)
	}

	// 6. Scan invalid type
	if err := scanned.Scan(12345); err == nil {
		t.Error("expected error scanning invalid type, got nil")
	}

	// 7. Scan malformed json
	if err := scanned.Scan([]byte(`not-json`)); err == nil {
		t.Error("expected error scanning malformed JSON, got nil")
	}
}


