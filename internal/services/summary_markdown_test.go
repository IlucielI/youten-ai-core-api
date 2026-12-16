package services_test

import (
	"strings"
	"testing"

	"code-base-golang/internal/services"
)

func TestAssembleStructuredMarkdown(t *testing.T) {
	t.Run("returns empty or raw fallback on empty map", func(t *testing.T) {
		res := services.AssembleStructuredMarkdown(nil, "fallback raw")
		if res != "fallback raw" {
			t.Errorf("expected 'fallback raw', got '%s'", res)
		}
	})

	t.Run("returns existing markdown_content if already present", func(t *testing.T) {
		data := map[string]interface{}{
			"markdown_content": "# Direct Markdown Content",
			"executive_summary": "Ignored because markdown_content exists",
		}
		res := services.AssembleStructuredMarkdown(data, "fallback")
		if res != "# Direct Markdown Content" {
			t.Errorf("expected direct markdown content, got '%s'", res)
		}
	})

	t.Run("assembles full markdown with topics, open points, and action items", func(t *testing.T) {
		data := map[string]interface{}{
			"meeting_title":     "Sprint Architecture Review",
			"meeting_goal":      "Finalize Q4 Database Architecture",
			"executive_summary": "Discussed migration to PostgreSQL and caching layer.",
			"discussion_topics": []interface{}{
				map[string]interface{}{
					"topic": "PostgreSQL Partitioning",
					"key_points": []interface{}{
						"Partition by recording date",
						"Add composite indexes",
					},
				},
				map[string]interface{}{
					"topic": "Redis Cache Invalidation",
					"key_points": []interface{}{
						"Use pub/sub channel for cross-node invalidation",
					},
				},
			},
			"open_points": []interface{}{
				"Need approval from DevOps for multi-region Redis cluster",
				"Pending benchmark results under 10k RPS",
			},
			"action_items": []interface{}{
				map[string]interface{}{
					"task":     "Draft migration script",
					"pic":      "Alice",
					"due_date": "2026-11-25",
					"priority": "P0",
				},
				map[string]interface{}{
					"task":     "Run load test",
					"pic":      "Bob",
					"due_date": "2026-11-28",
					"priority": "P1",
				},
			},
			"key_decisions": []interface{}{
				map[string]interface{}{
					"decision":    "Adopt PostgreSQL pgvector for semantic search",
					"approved_by": "Tech Lead",
				},
			},
			"key_takeaways": []interface{}{
				"All microservices must respect single-responsibility boundary",
			},
		}

		res := services.AssembleStructuredMarkdown(data, "fallback")

		if !strings.Contains(res, "# Sprint Architecture Review") {
			t.Errorf("expected title in markdown, got:\n%s", res)
		}
		if !strings.Contains(res, "**Tujuan Pertemuan:** Finalize Q4 Database Architecture") {
			t.Errorf("expected goal in markdown, got:\n%s", res)
		}
		if !strings.Contains(res, "## Sub Pembahasan & Poin Kunci") {
			t.Errorf("expected discussion topics heading, got:\n%s", res)
		}
		if !strings.Contains(res, "### 1. PostgreSQL Partitioning") || !strings.Contains(res, "- Partition by recording date") {
			t.Errorf("expected topic 1 and key points, got:\n%s", res)
		}
		if !strings.Contains(res, "## Isu Terbuka (Open Points)") || !strings.Contains(res, "- [ ] Need approval from DevOps") {
			t.Errorf("expected open points section, got:\n%s", res)
		}
		if !strings.Contains(res, "## Tindakan Lanjutan (Next Action)") {
			t.Errorf("expected action items heading, got:\n%s", res)
		}
		if !strings.Contains(res, "**Draft migration script** *(PIC: Alice, Target: 2026-11-25, Prioritas: P0)*") {
			t.Errorf("expected formatted action item with metadata, got:\n%s", res)
		}
		if !strings.Contains(res, "## Keputusan Kunci (Key Decisions)") || !strings.Contains(res, "Adopt PostgreSQL pgvector") {
			t.Errorf("expected key decisions section, got:\n%s", res)
		}
		if !strings.Contains(res, "## Poin Kunci (Key Takeaways)") {
			t.Errorf("expected key takeaways section, got:\n%s", res)
		}
	})

	t.Run("falls back to core_themes when discussion_topics is absent", func(t *testing.T) {
		data := map[string]interface{}{
			"executive_overview": "Overview of general meeting",
			"core_themes": []interface{}{
				map[string]interface{}{
					"theme": "Budget Allocation",
					"summary_points": []interface{}{
						"Allocated $50k for infrastructure",
					},
				},
			},
		}
		res := services.AssembleStructuredMarkdown(data, "fallback")
		if !strings.Contains(res, "## Sub Pembahasan") || !strings.Contains(res, "### 1. Budget Allocation") {
			t.Errorf("expected fallback core_themes rendering, got:\n%s", res)
		}
	})

	t.Run("renders default executive overview title when key_takeaways is the only section", func(t *testing.T) {
		data := map[string]interface{}{
			"executive_overview": "Short brief",
			"key_takeaways": []interface{}{
				"Key takeaway point 1",
			},
		}
		res := services.AssembleStructuredMarkdown(data, "fallback")
		if !strings.Contains(res, "# Ringkasan Eksekutif") {
			t.Errorf("expected # Ringkasan Eksekutif heading, got:\n%s", res)
		}
		if !strings.Contains(res, "## Poin Kunci (Key Takeaways)") {
			t.Errorf("expected key takeaways section, got:\n%s", res)
		}
	})

	t.Run("falls back to core_themes when discussion_topics contains only malformed elements", func(t *testing.T) {
		data := map[string]interface{}{
			"executive_overview": "Malformed topics fallback test",
			"discussion_topics": []interface{}{
				"invalid string instead of map",
				123,
			},
			"core_themes": []interface{}{
				map[string]interface{}{
					"theme": "Resilient Fallback",
					"summary_points": []interface{}{
						"Successfully fell back to core_themes",
					},
				},
			},
		}
		res := services.AssembleStructuredMarkdown(data, "fallback")
		if !strings.Contains(res, "## Sub Pembahasan") || !strings.Contains(res, "Resilient Fallback") {
			t.Errorf("expected fallback to core_themes on malformed discussion_topics, got:\n%s", res)
		}
	})

	t.Run("does not render action items header when items have no valid task", func(t *testing.T) {
		data := map[string]interface{}{
			"executive_overview": "Empty action items test",
			"action_items": []interface{}{
				map[string]interface{}{},
				map[string]interface{}{"invalid_key": "val"},
			},
		}
		res := services.AssembleStructuredMarkdown(data, "fallback")
		if strings.Contains(res, "## Tindakan Lanjutan") {
			t.Errorf("should not render action items header when all items are empty/invalid, got:\n%s", res)
		}
	})

	t.Run("falls back to core_themes when discussion_topics contains only empty maps", func(t *testing.T) {
		data := map[string]interface{}{
			"executive_overview": "Empty maps topics test",
			"discussion_topics": []interface{}{
				map[string]interface{}{},
			},
			"core_themes": []interface{}{
				map[string]interface{}{
					"theme": "Fallback From Empty Map",
					"summary_points": []interface{}{
						"Point 1",
					},
				},
			},
		}
		res := services.AssembleStructuredMarkdown(data, "fallback")
		if !strings.Contains(res, "## Sub Pembahasan") || !strings.Contains(res, "Fallback From Empty Map") {
			t.Errorf("expected fallback to core_themes on empty map discussion_topics, got:\n%s", res)
		}
	})

	t.Run("handles nil elements gracefully across sections without emitting <nil>", func(t *testing.T) {
		data := map[string]interface{}{
			"meeting_title": "Nil Filtering Test",
			"discussion_topics": []interface{}{
				nil,
				map[string]interface{}{
					"topic": "Clean Topic",
					"key_points": []interface{}{
						nil,
						"Valid point",
					},
				},
			},
			"open_points": []interface{}{
				nil,
				"Valid open point",
			},
			"action_items": []interface{}{
				nil,
				map[string]interface{}{
					"task": "Valid task",
				},
			},
			"key_decisions": []interface{}{
				nil,
				map[string]interface{}{
					"decision": "Valid decision",
				},
			},
			"key_takeaways": []interface{}{
				nil,
				"Valid takeaway",
			},
		}
		res := services.AssembleStructuredMarkdown(data, "fallback")
		if strings.Contains(res, "<nil>") {
			t.Errorf("expected no '<nil>' rendered in markdown, got:\n%s", res)
		}
		if !strings.Contains(res, "Clean Topic") || !strings.Contains(res, "Valid point") {
			t.Errorf("expected clean topic and valid point rendered, got:\n%s", res)
		}
	})

	t.Run("returns fallbackRaw when all structured sections contain only nil or empty maps", func(t *testing.T) {
		data := map[string]interface{}{
			"discussion_topics": []interface{}{nil, map[string]interface{}{}},
			"open_points":       []interface{}{nil, "   "},
			"key_takeaways":     []interface{}{nil, ""},
		}
		res := services.AssembleStructuredMarkdown(data, "expected fallback raw")
		if res != "expected fallback raw" {
			t.Errorf("expected fallback raw on unrenderable data, got:\n%s", res)
		}
	})

	t.Run("does not render key takeaways header when takeaways are all whitespace or nil", func(t *testing.T) {
		data := map[string]interface{}{
			"executive_overview": "Overview with empty takeaways",
			"key_takeaways": []interface{}{
				nil,
				"   ",
				"",
			},
		}
		res := services.AssembleStructuredMarkdown(data, "fallback")
		if strings.Contains(res, "## Poin Kunci (Key Takeaways)") {
			t.Errorf("expected no key takeaways header when all items are whitespace or nil, got:\n%s", res)
		}
	})

	t.Run("renders ambiguity_alerts, cross_team_dependencies, and stakeholder_translations when populated", func(t *testing.T) {
		data := map[string]interface{}{
			"meeting_title":     "Cross-Team Architecture Sync",
			"executive_summary": "Aligned on Q4 API rollout.",
			"ambiguity_alerts": []interface{}{
				map[string]interface{}{
					"quote_or_topic":          "Launch by end of month",
					"ambiguity_type":          "Vague Timeline",
					"impact_risk":             "QA and Infra may not be ready",
					"suggested_clarification": "Confirm exact cut-off date with PM",
					"severity":                "HIGH",
				},
			},
			"cross_team_dependencies": []interface{}{
				map[string]interface{}{
					"source_team":           "Backend",
					"target_team":           "Infra",
					"dependency_item":       "Provision pgvector cluster",
					"dependency_type":       "Blocking",
					"status":                "In Progress",
					"due_date_or_milestone": "2026-12-18",
				},
			},
			"stakeholder_translations": map[string]interface{}{
				"dev_to_pm": map[string]interface{}{
					"key_message":           "Schema migration requires 2-hour maintenance window",
					"business_impact":       "Temporary read-only mode during cutover",
					"risks_and_tradeoffs":   "Zero-downtime dual-write adds 2 weeks",
					"recommended_next_step": "Schedule off-peak window with support",
				},
				"pm_to_executive": map[string]interface{}{
					"key_message":           "Q4 launch remains on track",
					"business_impact":       "Unlocks enterprise search tier",
					"risks_and_tradeoffs":   "Minor maintenance window required",
					"recommended_next_step": "Approve customer comms",
				},
			},
		}

		res := services.AssembleStructuredMarkdown(data, "fallback")
		if !strings.Contains(res, "## Ambiguity Detector") {
			t.Errorf("expected Ambiguity Detector heading, got:\n%s", res)
		}
		if !strings.Contains(res, "**[HIGH] Launch by end of month** *(Vague Timeline)*") {
			t.Errorf("expected formatted ambiguity alert, got:\n%s", res)
		}
		if !strings.Contains(res, "## Cross-Team Dependency Mapper") {
			t.Errorf("expected Cross-Team Dependency Mapper heading, got:\n%s", res)
		}
		if !strings.Contains(res, "**Backend -> Infra**: Provision pgvector cluster *(Blocking, Status: In Progress, Due: 2026-12-18)*") {
			t.Errorf("expected formatted dependency item, got:\n%s", res)
		}
		if !strings.Contains(res, "## Stakeholder Communication Translator") {
			t.Errorf("expected Stakeholder Communication Translator heading, got:\n%s", res)
		}
		if !strings.Contains(res, "### Dev to PM") || !strings.Contains(res, "### PM to Executive") {
			t.Errorf("expected stakeholder translation subheadings, got:\n%s", res)
		}
	})

	t.Run("omits intelligence sections when empty, nil, or malformed", func(t *testing.T) {
		data := map[string]interface{}{
			"executive_overview": "Clean meeting with no ambiguities or dependencies.",
			"ambiguity_alerts":   []interface{}{},
			"cross_team_dependencies": []interface{}{
				nil,
				map[string]interface{}{},
			},
			"stakeholder_translations": map[string]interface{}{
				"dev_to_pm": map[string]interface{}{},
			},
		}

		res := services.AssembleStructuredMarkdown(data, "fallback")
		if strings.Contains(res, "## Ambiguity Detector") {
			t.Errorf("should not render Ambiguity Detector when empty, got:\n%s", res)
		}
		if strings.Contains(res, "## Cross-Team Dependency Mapper") {
			t.Errorf("should not render Cross-Team Dependency Mapper when empty/malformed, got:\n%s", res)
		}
		if strings.Contains(res, "## Stakeholder Communication Translator") {
			t.Errorf("should not render Stakeholder Communication Translator when empty, got:\n%s", res)
		}
	})

	t.Run("renders default heading when only stakeholder_translations is populated without title", func(t *testing.T) {
		data := map[string]interface{}{
			"stakeholder_translations": map[string]interface{}{
				"technical_to_business": map[string]interface{}{
					"key_message": "Latency reduced by 40%",
				},
			},
		}

		res := services.AssembleStructuredMarkdown(data, "fallback")
		if !strings.Contains(res, "# Ringkasan Eksekutif") {
			t.Errorf("expected # Ringkasan Eksekutif heading, got:\n%s", res)
		}
		if !strings.Contains(res, "## Stakeholder Communication Translator") {
			t.Errorf("expected Stakeholder Communication Translator heading, got:\n%s", res)
		}
	})

	t.Run("renders MOM_SIMPLE meeting_date, agenda, and numbered topics with Catatan and Next Actions", func(t *testing.T) {
		data := map[string]interface{}{
			"meeting_title": "Weekly Product Sync",
			"meeting_date":  "2026-12-16",
			"agenda":        "Review Q4 release readiness and blockers",
			"topics": []interface{}{
				map[string]interface{}{
					"topic_title": "Release Pipeline",
					"notes": []interface{}{
						"Staging deployment passed all smoke tests",
						"Feature flag rollout starts at 10%",
					},
					"next_actions": []interface{}{
						map[string]interface{}{
							"pic":    "Andi",
							"action": "Enable canary flag in production",
							"target": "2026-12-17",
						},
					},
				},
				map[string]interface{}{
					"topic_title": "Customer Feedback",
					"notes": []interface{}{
						"Enterprise users requested CSV export",
					},
					"next_actions": []interface{}{},
				},
			},
		}

		res := services.AssembleStructuredMarkdown(data, "fallback")

		expected := []string{
			"# Weekly Product Sync",
			"**Tanggal:** 2026-12-16",
			"**Agenda:** Review Q4 release readiness and blockers",
			"## 1. Release Pipeline",
			"### Catatan",
			"- Staging deployment passed all smoke tests",
			"- Feature flag rollout starts at 10%",
			"### Next Actions",
			"- **Andi** – Enable canary flag in production. Target: 2026-12-17",
			"## 2. Customer Feedback",
			"- Enterprise users requested CSV export",
		}
		for _, want := range expected {
			if !strings.Contains(res, want) {
				t.Errorf("expected %q in rendered MOM_SIMPLE markdown, got:\n%s", want, res)
			}
		}

		// Topic 2 has empty next_actions, so ### Next Actions should appear only once (for Topic 1)
		if count := strings.Count(res, "### Next Actions"); count != 1 {
			t.Errorf("expected ### Next Actions once, got %d in:\n%s", count, res)
		}
	})

	t.Run("handles MOM_SIMPLE edge cases: missing title, empty/malformed topics, partial next_actions", func(t *testing.T) {
		data := map[string]interface{}{
			"meeting_date": "16 Des 2026",
			"topics": []interface{}{
				nil,
				"invalid-string",
				map[string]interface{}{},
				map[string]interface{}{
					"topic_title": "",
					"notes":       []interface{}{"", nil, "Valid note without topic title"},
					"next_actions": []interface{}{
						nil,
						map[string]interface{}{},
						map[string]interface{}{
							"pic":    "Budi",
							"action": "Follow up vendor",
							"target": "",
						},
						map[string]interface{}{
							"pic":    "",
							"action": "Update documentation",
							"target": "Friday",
						},
					},
				},
			},
		}

		res := services.AssembleStructuredMarkdown(data, "fallback")

		if !strings.Contains(res, "# Ringkasan Eksekutif") {
			t.Errorf("expected default # Ringkasan Eksekutif heading when meeting_title is omitted, got:\n%s", res)
		}
		if !strings.Contains(res, "**Tanggal:** 16 Des 2026") {
			t.Errorf("expected Tanggal in markdown, got:\n%s", res)
		}
		if strings.Contains(res, "**Agenda:**") {
			t.Errorf("expected Agenda to be omitted when empty, got:\n%s", res)
		}
		if !strings.Contains(res, "## 1. Topik 1") {
			t.Errorf("expected fallback topic title '## 1. Topik 1', got:\n%s", res)
		}
		if !strings.Contains(res, "- Valid note without topic title") {
			t.Errorf("expected valid note, got:\n%s", res)
		}
		if !strings.Contains(res, "- **Budi** – Follow up vendor\n") {
			t.Errorf("expected action without target, got:\n%s", res)
		}
		if !strings.Contains(res, "- Update documentation. Target: Friday") {
			t.Errorf("expected action without pic, got:\n%s", res)
		}
	})
}

