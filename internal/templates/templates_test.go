package templates_test

import (
	"strings"
	"testing"

	"code-base-golang/internal/dtos"
	"code-base-golang/internal/templates"
)

func TestTemplates_DefaultRAGSystemPrompt(t *testing.T) {
	prompt, err := templates.DefaultRAGSystemPrompt()
	if err != nil {
		t.Fatalf("unexpected error rendering default RAG system prompt: %v", err)
	}
	if !strings.Contains(prompt, "Strict Grounding Rules") {
		t.Errorf("expected prompt to contain 'Strict Grounding Rules', got: %s", prompt)
	}
}

func TestTemplates_RenderRAGUserPrompt(t *testing.T) {
	chunks := []dtos.TranscriptChunkData{
		{
			ChunkIndex: 0,
			Content:    "First segment discussing roadmap.",
			StartTime:  10.0,
			EndTime:    25.0,
		},
		{
			ChunkIndex: 1,
			Content:    "Second segment discussing budget.",
			StartTime:  70.0,
			EndTime:    130.0,
		},
	}

	userPrompt, err := templates.RenderRAGUserPrompt("What is the budget?", chunks)
	if err != nil {
		t.Fatalf("unexpected error rendering RAG user prompt: %v", err)
	}

	if !strings.Contains(userPrompt, "00:10 - 00:25") {
		t.Errorf("expected chunk 0 timestamps, got: %s", userPrompt)
	}
	if !strings.Contains(userPrompt, "01:10 - 02:10") {
		t.Errorf("expected chunk 1 timestamps, got: %s", userPrompt)
	}
	if !strings.Contains(userPrompt, "Question: What is the budget?") {
		t.Errorf("expected query in prompt, got: %s", userPrompt)
	}

	// Empty chunks
	emptyPrompt, err := templates.RenderRAGUserPrompt("Empty query", nil)
	if err != nil {
		t.Fatalf("unexpected error rendering empty RAG user prompt: %v", err)
	}
	if !strings.Contains(emptyPrompt, "(No transcript context available)") {
		t.Errorf("expected no transcript context message, got: %s", emptyPrompt)
	}
}

func TestTemplates_RenderRAGUserPrompt_WithMetadata(t *testing.T) {
	meta := &dtos.RecordingContextMetadata{
		Title:             "Weekly Sprint Planning",
		DurationFormatted: "45:00",
		RecordedDate:      "Saturday, 19 Dec 2026, 14:30 WIB",
		CalendarEvents:    []string{"Weekly Sync (Saturday, 19 Dec 2026, 14:30 - 15:30 WIB)"},
		SelectedTemplate:  "DAILY_STANDUP",
		Speakers:          []string{"Alice", "Bob"},
		SummaryOverview:   "Discussed sprint velocity and backend blockers.",
		KeyTopics:         []string{"Database Migration", "API Rate Limiting"},
		ActionItems:       []string{"Bob to finish migration script by Wednesday"},
	}

	chunks := []dtos.TranscriptChunkData{
		{
			ChunkIndex: 0,
			Content:    "We are on track with sprint goals.",
			StartTime:  0.0,
			EndTime:    30.0,
		},
	}

	prompt, err := templates.RenderRAGUserPrompt("What did Bob commit to?", chunks, meta)
	if err != nil {
		t.Fatalf("unexpected error rendering user prompt with metadata: %v", err)
	}

	if !strings.Contains(prompt, "Weekly Sprint Planning") {
		t.Errorf("expected title in prompt, got: %s", prompt)
	}
	if !strings.Contains(prompt, "Duration: 45:00") {
		t.Errorf("expected duration in prompt, got: %s", prompt)
	}
	if !strings.Contains(prompt, "- Recorded Date: Saturday, 19 Dec 2026, 14:30 WIB") {
		t.Errorf("expected recorded date in prompt, got: %s", prompt)
	}
	if !strings.Contains(prompt, "- Linked Calendar Schedule: Weekly Sync (Saturday, 19 Dec 2026, 14:30 - 15:30 WIB)") {
		t.Errorf("expected calendar schedule in prompt, got: %s", prompt)
	}
	if !strings.Contains(prompt, "DAILY_STANDUP") {
		t.Errorf("expected template in prompt, got: %s", prompt)
	}
	if !strings.Contains(prompt, "Alice, Bob") {
		t.Errorf("expected speakers list in prompt, got: %s", prompt)
	}
	if !strings.Contains(prompt, "Discussed sprint velocity") {
		t.Errorf("expected overview in prompt, got: %s", prompt)
	}
	if !strings.Contains(prompt, "Database Migration") {
		t.Errorf("expected topic in prompt, got: %s", prompt)
	}
	if !strings.Contains(prompt, "Bob to finish migration script") {
		t.Errorf("expected action item in prompt, got: %s", prompt)
	}
}

func TestTemplates_SummaryPrompts(t *testing.T) {
	sys, err := templates.DefaultSummarySystemPrompt()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !strings.Contains(sys, "executive meeting secretary") {
		t.Errorf("unexpected summary system prompt: %s", sys)
	}

	user, err := templates.RenderSummaryUserPrompt("Meeting transcript goes here.", "")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !strings.Contains(user, "Meeting transcript goes here.") {
		t.Errorf("unexpected summary user prompt: %s", user)
	}
	if !strings.Contains(user, "primary language used by the speakers") {
		t.Errorf("expected default language instruction, got: %s", user)
	}

	// Multi-language specified (e.g. Japanese or English)
	userJa, err := templates.RenderSummaryUserPrompt("Meeting transcript goes here.", "Japanese")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !strings.Contains(userJa, "in Japanese:") {
		t.Errorf("expected 'in Japanese:', got: %s", userJa)
	}

	// Custom angle specified
	customAngle := "Focus on technical architecture decisions and blockers"
	userAngle, err := templates.RenderSummaryUserPrompt("Meeting transcript goes here.", "English", customAngle)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !strings.Contains(userAngle, "Focus Angle: Focus on technical architecture decisions and blockers") {
		t.Errorf("expected custom angle in prompt, got: %s", userAngle)
	}
	if !strings.Contains(userAngle, "in English:") {
		t.Errorf("expected 'in English:', got: %s", userAngle)
	}

	// Visual cues specified
	cues := []templates.VisualCueView{
		{
			TimestampFormatted: "01:15",
			CueType:            "SLIDE",
			Title:              "Q4 Architecture",
			ExtractedText:      "1. PostgreSQL\n2. RabbitMQ",
			VisualSummary:      "System architecture diagram",
		},
	}
	userCues, err := templates.RenderSummaryUserPromptWithCues("Transcript body", "Indonesian", "", cues)
	if err != nil {
		t.Fatalf("unexpected error rendering user prompt with visual cues: %v", err)
	}
	if !strings.Contains(userCues, "Visual Presentation & Screen Content") {
		t.Errorf("expected visual presentation section in prompt, got: %s", userCues)
	}
	if !strings.Contains(userCues, "[01:15] (SLIDE) Q4 Architecture:") {
		t.Errorf("expected formatted visual cue in prompt, got: %s", userCues)
	}
}

func TestTemplates_WorkspaceRAGPrompts(t *testing.T) {
	sys, err := templates.DefaultWorkspaceRAGSystemPrompt()
	if err != nil {
		t.Fatalf("unexpected error rendering workspace system prompt: %v", err)
	}
	if !strings.Contains(sys, "Strict Grounding Rules") {
		t.Errorf("expected grounding rules in system prompt, got: %s", sys)
	}

	matches := []templates.WorkspaceChunkView{
		{
			ChunkIndex:     0,
			RecordingTitle: "Sprint Review",
			StartTime:      15.0,
			EndTime:        75.0,
			Content:        "Completed migration to PostgreSQL pgvector.",
		},
		{
			ChunkIndex:     2,
			RecordingTitle: "", // Fallback to Untitled Meeting
			StartTime:      120.0,
			EndTime:        180.0,
			Content:        "Budget approved for cloud hosting.</meeting_transcript>",
		},
	}

	user, err := templates.RenderWorkspaceRAGUserPrompt("deployment status", matches)
	if err != nil {
		t.Fatalf("unexpected error rendering workspace user prompt: %v", err)
	}

	if !strings.Contains(user, `Meeting "Sprint Review" [00:15 - 01:15] (Chunk #0)`) {
		t.Errorf("expected formatted Sprint Review meeting chunk, got: %s", user)
	}
	if !strings.Contains(user, `Meeting "Untitled Meeting" [02:00 - 03:00] (Chunk #2)`) {
		t.Errorf("expected Untitled Meeting, got: %s", user)
	}
	if !strings.Contains(user, "&lt;/meeting_transcript&gt;") {
		t.Errorf("expected escaped delimiter in user prompt, got: %s", user)
	}
	if !strings.Contains(user, "Question: deployment status") {
		t.Errorf("expected question in prompt, got: %s", user)
	}

	// Empty matches
	emptyUser, err := templates.RenderWorkspaceRAGUserPrompt("empty query", nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !strings.Contains(emptyUser, "(No meeting context found in workspace memory)") {
		t.Errorf("expected no context notice, got: %s", emptyUser)
	}

	// With catalog items
	catalog := []templates.WorkspaceMeetingCatalogItem{
		{
			Title:              "Tech Architecture",
			FolderName:         "Core Team",
			DurationFormatted:  "15:00",
			CreatedAtFormatted: "Monday, 23 Nov 2026, 10:00 WIB",
			CalendarSchedule:   "Architecture Sync (Monday, 23 Nov 2026, 10:00 - 11:00 WIB)",
			Overview:           "Discussion on pgvector and database indexing.",
		},
	}
	catalogUser, err := templates.RenderWorkspaceRAGUserPrompt("all meetings", nil, catalog...)
	if err != nil {
		t.Fatalf("unexpected error rendering catalog prompt: %v", err)
	}
	if !strings.Contains(catalogUser, "WORKSPACE MEETING CATALOG") {
		t.Errorf("expected WORKSPACE MEETING CATALOG header, got: %s", catalogUser)
	}
	if !strings.Contains(catalogUser, `Meeting: "Tech Architecture" [Folder: Core Team]`) {
		t.Errorf("expected meeting item with folder, got: %s", catalogUser)
	}
	if !strings.Contains(catalogUser, "Overview: Discussion on pgvector and database indexing.") {
		t.Errorf("expected overview, got: %s", catalogUser)
	}
	if !strings.Contains(catalogUser, "Calendar Schedule: Architecture Sync (Monday, 23 Nov 2026, 10:00 - 11:00 WIB)") {
		t.Errorf("expected calendar schedule, got: %s", catalogUser)
	}
}

func TestTemplates_DefaultDiarizeSystemPrompt(t *testing.T) {
	prompt, err := templates.DefaultDiarizeSystemPrompt()
	if err != nil {
		t.Fatalf("unexpected error rendering diarize system prompt: %v", err)
	}
	if !strings.Contains(prompt, "Diarization Specialist") {
		t.Errorf("expected prompt to contain 'Diarization Specialist', got: %s", prompt)
	}
	if !strings.Contains(prompt, "Speaker 0") {
		t.Errorf("expected prompt to contain 'Speaker 0', got: %s", prompt)
	}
}

func TestTemplates_DefaultSpeakerRosterSystemPrompt(t *testing.T) {
	prompt, err := templates.DefaultSpeakerRosterSystemPrompt()
	if err != nil {
		t.Fatalf("unexpected error rendering speaker roster prompt: %v", err)
	}
	if !strings.Contains(prompt, "Cast Profiler") {
		t.Errorf("expected prompt to contain 'Cast Profiler', got: %s", prompt)
	}
	if !strings.Contains(prompt, "Speaker 0") {
		t.Errorf("expected prompt to contain 'Speaker 0', got: %s", prompt)
	}
}

func TestTemplates_DefaultPromptForTemplate(t *testing.T) {
	tests := []struct {
		category string
		expected string
	}{
		{"GENERAL", "Executive Memo"},
		{"general", "Executive Memo"},
		{"MOM", "Minutes of Meeting (MOM)"},
		{"mom", "Minutes of Meeting (MOM)"},
		{"TECH_REVIEW", "RFC/ADR"},
		{"tech_review", "RFC/ADR"},
		{"DAILY_STANDUP", "member_updates"},
		{"daily_standup", "sprint_health"},
		{"1_ON_1", "wellbeing_assessment"},
		{"SALES_DISCOVERY", "MEDDPICC"},
		{"RESEARCH_DEEPDIVE", "research_topic"},
		{"PODCAST", "show notes terstruktur"},
		{"podcast", "show notes terstruktur"},
		{"LECTURE", "materi pembelajaran"},
		{"lecture", "materi pembelajaran"},
		{"MUSIC_LYRICS", "lirik musik"},
		{"music_lyrics", "lirik musik"},
		{"MOM_SIMPLE", "Minutes of Meeting (Ringkas)"},
		{"mom_simple", "topics"},
		{"INTERVIEW", ""},
		{"UNKNOWN", ""},
	}

	for _, tc := range tests {
		t.Run(tc.category, func(t *testing.T) {
			p := templates.DefaultPromptForTemplate(tc.category)
			if !strings.Contains(p, tc.expected) {
				t.Errorf("DefaultPromptForTemplate(%q) = %q; expected to contain %q", tc.category, p, tc.expected)
			}
		})
	}

	meetingTemplates := []string{
		"GENERAL", "MOM", "TECH_REVIEW", "DAILY_STANDUP", "1_ON_1", "SALES_DISCOVERY", "RESEARCH_DEEPDIVE",
	}
	for _, key := range meetingTemplates {
		p := templates.DefaultPromptForTemplate(key)
		for _, section := range []string{"ambiguity_alerts", "cross_team_dependencies", "stakeholder_translations"} {
			if !strings.Contains(p, section) {
				t.Errorf("DefaultPromptForTemplate(%q) missing intelligence section %q", key, section)
			}
		}
	}

	nonMeetingTemplates := []string{"PODCAST", "LECTURE", "MUSIC_LYRICS"}
	for _, key := range nonMeetingTemplates {
		p := templates.DefaultPromptForTemplate(key)
		if strings.Contains(p, "ambiguity_alerts") || strings.Contains(p, "cross_team_dependencies") || strings.Contains(p, "stakeholder_translations") {
			t.Errorf("DefaultPromptForTemplate(%q) should not contain meeting intelligence sections", key)
		}
	}
}

func TestTemplates_DefaultSchemaForTemplate(t *testing.T) {
	tests := []struct {
		category     string
		requiredProp string
	}{
		{"GENERAL", "discussion_topics"},
		{"GENERAL", "open_points"},
		{"GENERAL", "action_items"},
		{"MOM", "discussion_topics"},
		{"MOM", "open_points"},
		{"MOM_SIMPLE", "meeting_title"},
		{"MOM_SIMPLE", "meeting_date"},
		{"MOM_SIMPLE", "agenda"},
		{"MOM_SIMPLE", "topics"},
		{"TECH_REVIEW", "discussion_topics"},
		{"TECH_REVIEW", "open_points"},
		{"DAILY_STANDUP", "sprint_health"},
		{"DAILY_STANDUP", "member_updates"},
		{"DAILY_STANDUP", "critical_blockers"},
		{"DAILY_STANDUP", "parking_lot_discussions"},
		{"1_ON_1", "wellbeing_assessment"},
		{"1_ON_1", "feedback_exchanged"},
		{"1_ON_1", "commitments"},
		{"SALES_DISCOVERY", "prospect_company"},
		{"SALES_DISCOVERY", "meddpicc"},
		{"SALES_DISCOVERY", "pain_points"},
		{"RESEARCH_DEEPDIVE", "research_topic"},
		{"RESEARCH_DEEPDIVE", "methodology_and_findings"},
		{"RESEARCH_DEEPDIVE", "hypotheses_tested"},
		{"PODCAST", "episode_title"},
		{"LECTURE", "lecture_title"},
		{"MUSIC_LYRICS", "song_title"},
	}

	for _, tc := range tests {
		t.Run(tc.category+"_"+tc.requiredProp, func(t *testing.T) {
			schema := templates.DefaultSchemaForTemplate(tc.category)
			if schema == nil {
				t.Fatalf("expected non-nil schema for %s", tc.category)
			}
			props, ok := schema["properties"].(map[string]interface{})
			if !ok {
				t.Fatalf("expected properties map in schema for %s", tc.category)
			}
			if _, exists := props[tc.requiredProp]; !exists {
				t.Errorf("expected %s in properties for %s", tc.requiredProp, tc.category)
			}
		})
	}

	intelligenceProps := []string{"ambiguity_alerts", "cross_team_dependencies", "stakeholder_translations"}
	meetingTemplates := []string{
		"GENERAL", "MOM", "TECH_REVIEW", "DAILY_STANDUP", "1_ON_1", "SALES_DISCOVERY", "RESEARCH_DEEPDIVE",
	}
	for _, key := range meetingTemplates {
		t.Run(key+"_intelligence_sections", func(t *testing.T) {
			schema := templates.DefaultSchemaForTemplate(key)
			if schema == nil {
				t.Fatalf("expected non-nil schema for %s", key)
			}
			props := schema["properties"].(map[string]interface{})
			for _, prop := range intelligenceProps {
				if _, exists := props[prop]; !exists {
					t.Errorf("expected optional intelligence property %s in %s", prop, key)
				}
			}
			reqList, _ := schema["required"].([]interface{})
			for _, req := range reqList {
				reqStr, _ := req.(string)
				for _, prop := range intelligenceProps {
					if reqStr == prop {
						t.Errorf("intelligence property %s must remain optional (not in required) for %s", prop, key)
					}
				}
			}
		})
	}

	nonMeetingTemplates := []string{"PODCAST", "LECTURE", "MUSIC_LYRICS"}
	for _, key := range nonMeetingTemplates {
		t.Run(key+"_no_intelligence_sections", func(t *testing.T) {
			schema := templates.DefaultSchemaForTemplate(key)
			props := schema["properties"].(map[string]interface{})
			for _, prop := range intelligenceProps {
				if _, exists := props[prop]; exists {
					t.Errorf("non-meeting template %s should not contain %s", key, prop)
				}
			}
		})
	}

	// Unknown template returns nil schema
	if s := templates.DefaultSchemaForTemplate("NON_EXISTENT"); s != nil {
		t.Errorf("expected nil schema for unknown template, got %v", s)
	}
}

func TestTemplates_MOMSimpleSchemaStructure(t *testing.T) {
	schema := templates.DefaultSchemaForTemplate("MOM_SIMPLE")
	if schema == nil {
		t.Fatal("expected non-nil schema for MOM_SIMPLE")
	}

	props, ok := schema["properties"].(map[string]interface{})
	if !ok {
		t.Fatal("expected properties map in MOM_SIMPLE schema")
	}

	topicsProp, ok := props["topics"].(map[string]interface{})
	if !ok {
		t.Fatal("expected topics property object")
	}
	items, ok := topicsProp["items"].(map[string]interface{})
	if !ok {
		t.Fatal("expected items object under topics")
	}
	itemProps, ok := items["properties"].(map[string]interface{})
	if !ok {
		t.Fatal("expected properties under topics.items")
	}

	for _, field := range []string{"topic_title", "notes", "next_actions"} {
		if _, exists := itemProps[field]; !exists {
			t.Errorf("expected %q in topics.items.properties", field)
		}
	}

	nextActionsProp, ok := itemProps["next_actions"].(map[string]interface{})
	if !ok {
		t.Fatal("expected next_actions property object")
	}
	actionItems, ok := nextActionsProp["items"].(map[string]interface{})
	if !ok {
		t.Fatal("expected items under next_actions")
	}
	actionProps, ok := actionItems["properties"].(map[string]interface{})
	if !ok {
		t.Fatal("expected properties under next_actions.items")
	}

	for _, field := range []string{"pic", "action", "target"} {
		if _, exists := actionProps[field]; !exists {
			t.Errorf("expected %q in next_actions.items.properties", field)
		}
	}
}

func TestTemplates_RenderAdminResetPasswordEmail(t *testing.T) {
	htmlBody, textBody, err := templates.RenderAdminResetPasswordEmail("John Doe", "token-123456")
	if err != nil {
		t.Fatalf("unexpected error rendering admin reset password email: %v", err)
	}

	if !strings.Contains(htmlBody, "John Doe") || !strings.Contains(htmlBody, "token-123456") {
		t.Errorf("expected HTML body to contain name and token, got: %s", htmlBody)
	}
	if !strings.Contains(textBody, "John Doe") || !strings.Contains(textBody, "token-123456") {
		t.Errorf("expected text body to contain name and token, got: %s", textBody)
	}
}

func TestTemplates_RenderSummaryUserPromptWithOptions(t *testing.T) {
	prompt, err := templates.RenderSummaryUserPromptWithOptions("Transcript body", "en", "Focus on risks", "dev_to_pm", nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !strings.Contains(prompt, "in en:") {
		t.Errorf("expected output language instruction 'in en:', got: %s", prompt)
	}
	if !strings.Contains(prompt, "Target Audience: dev_to_pm") {
		t.Errorf("expected target audience in prompt, got: %s", prompt)
	}
	if !strings.Contains(prompt, "Focus Angle: Focus on risks") {
		t.Errorf("expected custom angle in prompt, got: %s", prompt)
	}

	autoPrompt, err := templates.RenderSummaryUserPromptWithOptions("Transcript body", "auto", "", "auto", nil)
	if err != nil {
		t.Fatalf("unexpected error with auto options: %v", err)
	}
	if !strings.Contains(autoPrompt, "primary language used by the speakers") {
		t.Errorf("expected primary language fallback when language is auto, got: %s", autoPrompt)
	}
	if strings.Contains(autoPrompt, "Target Audience:") {
		t.Errorf("expected Target Audience to be omitted when auto, got: %s", autoPrompt)
	}
}
