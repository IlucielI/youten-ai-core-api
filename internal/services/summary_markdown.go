package services

import (
	"fmt"
	"strings"
)

// AssembleStructuredMarkdown converts a structured summary JSON map into a rich,
// formatted Markdown document (Executive Overview, Discussion Topics, Open Points, Next Actions).
// If markdown_content is already present in structMap, it is returned directly.
func AssembleStructuredMarkdown(structMap map[string]interface{}, fallbackRaw string) string {
	if len(structMap) == 0 {
		return strings.TrimSpace(fallbackRaw)
	}

	if md, ok := structMap["markdown_content"].(string); ok && strings.TrimSpace(md) != "" {
		return strings.TrimSpace(md)
	}

	hasSections := hasStructuredSections(structMap)

	var sb strings.Builder

	renderTitleAndOverview(&sb, structMap, hasSections)
	renderSimpleTopics(&sb, structMap)
	renderDiscussionTopics(&sb, structMap)
	renderKeyDecisions(&sb, structMap)
	renderOpenPoints(&sb, structMap)
	renderActionItems(&sb, structMap)
	renderKeyTakeaways(&sb, structMap)
	renderAmbiguityAlerts(&sb, structMap)
	renderCrossTeamDependencies(&sb, structMap)
	renderStakeholderTranslations(&sb, structMap)

	res := strings.TrimSpace(sb.String())
	if res == "" {
		return strings.TrimSpace(fallbackRaw)
	}
	return res
}

func hasRenderableItems(raw []interface{}) bool {
	for _, item := range raw {
		if item == nil {
			continue
		}
		if m, ok := item.(map[string]interface{}); ok && len(m) == 0 {
			continue
		}
		if str, ok := item.(string); ok && strings.TrimSpace(str) == "" {
			continue
		}
		return true
	}
	return false
}

func hasStructuredSections(structMap map[string]interface{}) bool {
	keys := []string{
		"topics",
		"discussion_topics",
		"core_themes",
		"key_decisions",
		"decisions_adopted",
		"open_points",
		"open_issues",
		"action_items",
		"next_steps",
		"key_takeaways",
		"ambiguity_alerts",
		"cross_team_dependencies",
	}
	for _, k := range keys {
		if raw, ok := structMap[k].([]interface{}); ok && hasRenderableItems(raw) {
			return true
		}
	}
	return hasRenderableStakeholderTranslations(structMap)
}

func renderTitleAndOverview(sb *strings.Builder, structMap map[string]interface{}, hasSections bool) {
	title := extractFirstString(structMap, "meeting_title", "title", "episode_title", "lecture_title", "song_title")
	if title != "" {
		sb.WriteString(fmt.Sprintf("# %s\n\n", title))
	} else if hasSections {
		sb.WriteString("# Ringkasan Eksekutif\n\n")
	}

	if date := extractFirstString(structMap, "meeting_date"); date != "" {
		sb.WriteString(fmt.Sprintf("**Tanggal:** %s\n\n", date))
	}

	if agenda := extractFirstString(structMap, "agenda"); agenda != "" {
		sb.WriteString(fmt.Sprintf("**Agenda:** %s\n\n", agenda))
	}

	if goal, ok := structMap["meeting_goal"].(string); ok && strings.TrimSpace(goal) != "" {
		sb.WriteString(fmt.Sprintf("**Tujuan Pertemuan:** %s\n\n", strings.TrimSpace(goal)))
	}

	overview := extractFirstString(structMap, "executive_summary", "executive_overview", "show_notes", "course_summary", "context", "abstract_or_summary", "core_message")
	if overview != "" {
		sb.WriteString(fmt.Sprintf("%s\n\n", overview))
	}
}

func renderDiscussionTopics(sb *strings.Builder, structMap map[string]interface{}) {
	if rawTopics, ok := structMap["discussion_topics"].([]interface{}); ok && len(rawTopics) > 0 {
		var topicBuilder strings.Builder
		processedCount := 0
		for _, raw := range rawTopics {
			if raw == nil {
				continue
			}
			topicMap, ok := raw.(map[string]interface{})
			if !ok {
				continue
			}
			topicName := extractFirstString(topicMap, "topic", "title", "name")
			var validPoints []string
			if rawPoints, ok := topicMap["key_points"].([]interface{}); ok {
				for _, p := range rawPoints {
					if p == nil {
						continue
					}
					if str := strings.TrimSpace(fmt.Sprintf("%v", p)); str != "" {
						validPoints = append(validPoints, str)
					}
				}
			}
			if topicName == "" && len(validPoints) == 0 {
				continue
			}
			processedCount++
			if topicName == "" {
				topicName = fmt.Sprintf("Topik %d", processedCount)
			}
			topicBuilder.WriteString(fmt.Sprintf("### %d. %s\n", processedCount, topicName))
			for _, pt := range validPoints {
				topicBuilder.WriteString(fmt.Sprintf("- %s\n", pt))
			}
			topicBuilder.WriteString("\n")
		}

		if processedCount > 0 {
			sb.WriteString("## Sub Pembahasan & Poin Kunci\n\n")
			sb.WriteString(topicBuilder.String())
			return
		}
	}

	// Fallback to core_themes if discussion_topics is not present or had no valid objects
	if rawThemes, ok := structMap["core_themes"].([]interface{}); ok && len(rawThemes) > 0 {
		var themeBuilder strings.Builder
		processedCount := 0
		for _, raw := range rawThemes {
			if raw == nil {
				continue
			}
			themeMap, ok := raw.(map[string]interface{})
			if !ok {
				continue
			}
			themeName := extractFirstString(themeMap, "theme", "title", "name")
			var validPoints []string
			if rawPoints, ok := themeMap["summary_points"].([]interface{}); ok {
				for _, p := range rawPoints {
					if p == nil {
						continue
					}
					if str := strings.TrimSpace(fmt.Sprintf("%v", p)); str != "" {
						validPoints = append(validPoints, str)
					}
				}
			}
			if themeName == "" && len(validPoints) == 0 {
				continue
			}
			processedCount++
			if themeName == "" {
				themeName = fmt.Sprintf("Topik %d", processedCount)
			}
			themeBuilder.WriteString(fmt.Sprintf("### %d. %s\n", processedCount, themeName))
			for _, pt := range validPoints {
				themeBuilder.WriteString(fmt.Sprintf("- %s\n", pt))
			}
			themeBuilder.WriteString("\n")
		}

		if processedCount > 0 {
			sb.WriteString("## Sub Pembahasan\n\n")
			sb.WriteString(themeBuilder.String())
		}
	}
}

func renderKeyDecisions(sb *strings.Builder, structMap map[string]interface{}) {
	if rawDecisions, ok := structMap["key_decisions"].([]interface{}); ok && len(rawDecisions) > 0 {
		var decBuilder strings.Builder
		for _, raw := range rawDecisions {
			if raw == nil {
				continue
			}
			if decMap, ok := raw.(map[string]interface{}); ok {
				dec := extractFirstString(decMap, "decision", "text")
				if dec == "" {
					continue
				}
				app := extractFirstString(decMap, "approved_by")
				if app != "" {
					decBuilder.WriteString(fmt.Sprintf("- %s *(Disetujui oleh: %s)*\n", dec, app))
				} else {
					decBuilder.WriteString(fmt.Sprintf("- %s\n", dec))
				}
			} else {
				if str := strings.TrimSpace(fmt.Sprintf("%v", raw)); str != "" {
					decBuilder.WriteString(fmt.Sprintf("- %s\n", str))
				}
			}
		}
		if decBuilder.Len() > 0 {
			sb.WriteString("## Keputusan Kunci (Key Decisions)\n\n")
			sb.WriteString(decBuilder.String())
			sb.WriteString("\n")
			return
		}
	}

	if rawAdopted, ok := structMap["decisions_adopted"].([]interface{}); ok && len(rawAdopted) > 0 {
		var adoptedBuilder strings.Builder
		for _, raw := range rawAdopted {
			if raw == nil {
				continue
			}
			if decMap, ok := raw.(map[string]interface{}); ok {
				dec := extractFirstString(decMap, "decision", "text")
				if dec == "" {
					continue
				}
				just := extractFirstString(decMap, "technical_justification", "justification")
				if just != "" {
					adoptedBuilder.WriteString(fmt.Sprintf("- **%s**: %s\n", dec, just))
				} else {
					adoptedBuilder.WriteString(fmt.Sprintf("- %s\n", dec))
				}
			}
		}
		if adoptedBuilder.Len() > 0 {
			sb.WriteString("## Keputusan Diadopsi\n\n")
			sb.WriteString(adoptedBuilder.String())
			sb.WriteString("\n")
		}
	}
}

func renderOpenPoints(sb *strings.Builder, structMap map[string]interface{}) {
	var points []string

	addPoints := func(key string) {
		rawList, ok := structMap[key].([]interface{})
		if !ok || len(rawList) == 0 {
			return
		}
		for _, raw := range rawList {
			if raw == nil {
				continue
			}
			str := strings.TrimSpace(fmt.Sprintf("%v", raw))
			if str == "" {
				continue
			}
			if !sliceContains(points, str) {
				points = append(points, str)
			}
		}
	}

	addPoints("open_points")
	addPoints("open_issues")

	if len(points) == 0 {
		return
	}

	sb.WriteString("## Isu Terbuka (Open Points)\n\n")
	for _, p := range points {
		sb.WriteString(fmt.Sprintf("- [ ] %s\n", p))
	}
	sb.WriteString("\n")
}

func renderActionItems(sb *strings.Builder, structMap map[string]interface{}) {
	rawItems, ok := structMap["action_items"].([]interface{})
	if !ok || len(rawItems) == 0 {
		rawItems, ok = structMap["next_steps"].([]interface{})
	}
	if !ok || len(rawItems) == 0 {
		return
	}

	var renderedItems strings.Builder
	for _, raw := range rawItems {
		if raw == nil {
			continue
		}
		itemMap, ok := raw.(map[string]interface{})
		if !ok {
			if str := strings.TrimSpace(fmt.Sprintf("%v", raw)); str != "" {
				renderedItems.WriteString(fmt.Sprintf("- [ ] %s\n", str))
			}
			continue
		}

		task := extractFirstString(itemMap, "task", "action", "text")
		if task == "" {
			continue
		}

		pic := extractFirstString(itemMap, "pic", "assignee", "owner")
		due := extractFirstString(itemMap, "due_date", "target_date", "target_sprint", "timeline")
		priority := extractFirstString(itemMap, "priority")

		var meta []string
		if pic != "" {
			meta = append(meta, fmt.Sprintf("PIC: %s", pic))
		}
		if due != "" {
			meta = append(meta, fmt.Sprintf("Target: %s", due))
		}
		if priority != "" {
			meta = append(meta, fmt.Sprintf("Prioritas: %s", priority))
		}

		if len(meta) > 0 {
			renderedItems.WriteString(fmt.Sprintf("- [ ] **%s** *(%s)*\n", task, strings.Join(meta, ", ")))
		} else {
			renderedItems.WriteString(fmt.Sprintf("- [ ] %s\n", task))
		}
	}

	if renderedItems.Len() == 0 {
		return
	}

	sb.WriteString("## Tindakan Lanjutan (Next Action)\n\n")
	sb.WriteString(renderedItems.String())
	sb.WriteString("\n")
}

func renderKeyTakeaways(sb *strings.Builder, structMap map[string]interface{}) {
	rawTakeaways, ok := structMap["key_takeaways"].([]interface{})
	if !ok || len(rawTakeaways) == 0 {
		return
	}

	var takeawaysBuilder strings.Builder
	for _, raw := range rawTakeaways {
		if raw == nil {
			continue
		}
		if str := strings.TrimSpace(fmt.Sprintf("%v", raw)); str != "" {
			takeawaysBuilder.WriteString(fmt.Sprintf("- %s\n", str))
		}
	}

	if takeawaysBuilder.Len() == 0 {
		return
	}

	sb.WriteString("## Poin Kunci (Key Takeaways)\n\n")
	sb.WriteString(takeawaysBuilder.String())
	sb.WriteString("\n")
}

func extractFirstString(m map[string]interface{}, keys ...string) string {
	for _, k := range keys {
		if val, ok := m[k].(string); ok && strings.TrimSpace(val) != "" {
			return strings.TrimSpace(val)
		}
	}
	return ""
}

func sliceContains(slice []string, val string) bool {
	for _, item := range slice {
		if item == val {
			return true
		}
	}
	return false
}

var stakeholderTranslationRoles = []struct {
	key   string
	label string
}{
	{key: "dev_to_pm", label: "Dev to PM"},
	{key: "pm_to_executive", label: "PM to Executive"},
	{key: "technical_to_business", label: "Technical to Business"},
	{key: "custom_translation", label: "Custom Translation"},
}

func hasRenderableStakeholderTranslations(structMap map[string]interface{}) bool {
	rawTrans, ok := structMap["stakeholder_translations"].(map[string]interface{})
	if !ok || len(rawTrans) == 0 {
		return false
	}
	for _, role := range stakeholderTranslationRoles {
		subMap, ok := rawTrans[role.key].(map[string]interface{})
		if ok && hasNonEmptyTranslation(subMap) {
			return true
		}
	}
	return false
}

func hasNonEmptyTranslation(subMap map[string]interface{}) bool {
	return extractFirstString(subMap, "key_message", "business_impact", "risks_and_tradeoffs", "recommended_next_step") != ""
}

func renderAmbiguityAlerts(sb *strings.Builder, structMap map[string]interface{}) {
	rawAlerts, ok := structMap["ambiguity_alerts"].([]interface{})
	if !ok || len(rawAlerts) == 0 {
		return
	}

	var buf strings.Builder
	for _, raw := range rawAlerts {
		alertMap, ok := raw.(map[string]interface{})
		if !ok || len(alertMap) == 0 {
			continue
		}
		quoteOrTopic := extractFirstString(alertMap, "quote_or_topic")
		if quoteOrTopic == "" {
			continue
		}
		writeAmbiguityAlertItem(&buf, quoteOrTopic, alertMap)
	}

	if buf.Len() == 0 {
		return
	}

	sb.WriteString("## Ambiguity Detector\n\n")
	sb.WriteString(buf.String())
	sb.WriteString("\n")
}

func writeAmbiguityAlertItem(buf *strings.Builder, quoteOrTopic string, alertMap map[string]interface{}) {
	severity := extractFirstString(alertMap, "severity")
	ambiguityType := extractFirstString(alertMap, "ambiguity_type")
	impactRisk := extractFirstString(alertMap, "impact_risk")
	clarification := extractFirstString(alertMap, "suggested_clarification")

	header := quoteOrTopic
	if severity != "" {
		header = fmt.Sprintf("[%s] %s", severity, quoteOrTopic)
	}
	if ambiguityType != "" {
		buf.WriteString(fmt.Sprintf("- **%s** *(%s)*\n", header, ambiguityType))
	} else {
		buf.WriteString(fmt.Sprintf("- **%s**\n", header))
	}
	if impactRisk != "" {
		buf.WriteString(fmt.Sprintf("  - Impact / Risk: %s\n", impactRisk))
	}
	if clarification != "" {
		buf.WriteString(fmt.Sprintf("  - Suggested Clarification: %s\n", clarification))
	}
}

func renderCrossTeamDependencies(sb *strings.Builder, structMap map[string]interface{}) {
	rawDeps, ok := structMap["cross_team_dependencies"].([]interface{})
	if !ok || len(rawDeps) == 0 {
		return
	}

	var buf strings.Builder
	for _, raw := range rawDeps {
		depMap, ok := raw.(map[string]interface{})
		if !ok || len(depMap) == 0 {
			continue
		}
		depItem := extractFirstString(depMap, "dependency_item")
		if depItem == "" {
			continue
		}
		writeCrossTeamDependencyItem(&buf, depItem, depMap)
	}

	if buf.Len() == 0 {
		return
	}

	sb.WriteString("## Cross-Team Dependency Mapper\n\n")
	sb.WriteString(buf.String())
	sb.WriteString("\n")
}

func writeCrossTeamDependencyItem(buf *strings.Builder, depItem string, depMap map[string]interface{}) {
	sourceTeam := extractFirstString(depMap, "source_team")
	targetTeam := extractFirstString(depMap, "target_team")
	depType := extractFirstString(depMap, "dependency_type")
	status := extractFirstString(depMap, "status")
	due := extractFirstString(depMap, "due_date_or_milestone")

	var meta []string
	if depType != "" {
		meta = append(meta, depType)
	}
	if status != "" {
		meta = append(meta, fmt.Sprintf("Status: %s", status))
	}
	if due != "" {
		meta = append(meta, fmt.Sprintf("Due: %s", due))
	}

	prefix := ""
	if sourceTeam != "" || targetTeam != "" {
		prefix = fmt.Sprintf("**%s -> %s**: ", sourceTeam, targetTeam)
	}

	if len(meta) > 0 {
		buf.WriteString(fmt.Sprintf("- %s%s *(%s)*\n", prefix, depItem, strings.Join(meta, ", ")))
		return
	}
	buf.WriteString(fmt.Sprintf("- %s%s\n", prefix, depItem))
}

func renderStakeholderTranslations(sb *strings.Builder, structMap map[string]interface{}) {
	rawTrans, ok := structMap["stakeholder_translations"].(map[string]interface{})
	if !ok || len(rawTrans) == 0 {
		return
	}

	var buf strings.Builder
	for _, role := range stakeholderTranslationRoles {
		subMap, ok := rawTrans[role.key].(map[string]interface{})
		if !ok || !hasNonEmptyTranslation(subMap) {
			continue
		}
		writeStakeholderTranslationBlock(&buf, role.label, subMap)
	}

	if buf.Len() == 0 {
		return
	}

	sb.WriteString("## Stakeholder Communication Translator\n\n")
	sb.WriteString(buf.String())
}

func writeStakeholderTranslationBlock(buf *strings.Builder, label string, subMap map[string]interface{}) {
	buf.WriteString(fmt.Sprintf("### %s\n", label))
	if msg := extractFirstString(subMap, "key_message"); msg != "" {
		buf.WriteString(fmt.Sprintf("- **Key Message**: %s\n", msg))
	}
	if impact := extractFirstString(subMap, "business_impact"); impact != "" {
		buf.WriteString(fmt.Sprintf("- **Business Impact**: %s\n", impact))
	}
	if risks := extractFirstString(subMap, "risks_and_tradeoffs"); risks != "" {
		buf.WriteString(fmt.Sprintf("- **Risks & Tradeoffs**: %s\n", risks))
	}
	if next := extractFirstString(subMap, "recommended_next_step"); next != "" {
		buf.WriteString(fmt.Sprintf("- **Recommended Next Step**: %s\n", next))
	}
	buf.WriteString("\n")
}

func renderSimpleTopics(sb *strings.Builder, structMap map[string]interface{}) {
	rawTopics, ok := structMap["topics"].([]interface{})
	if !ok || len(rawTopics) == 0 {
		return
	}

	var buf strings.Builder
	processedCount := 0
	for _, raw := range rawTopics {
		topicMap, ok := raw.(map[string]interface{})
		if !ok || len(topicMap) == 0 {
			continue
		}
		if renderSingleSimpleTopic(&buf, processedCount+1, topicMap) {
			processedCount++
		}
	}

	if processedCount == 0 {
		return
	}
	sb.WriteString(buf.String())
}

func renderSingleSimpleTopic(buf *strings.Builder, index int, topicMap map[string]interface{}) bool {
	topicTitle := extractFirstString(topicMap, "topic_title", "topic", "title")
	notes := extractStringSlice(topicMap, "notes")
	rawActions, _ := topicMap["next_actions"].([]interface{})
	actions := formatSimpleNextActions(rawActions)

	if topicTitle == "" && len(notes) == 0 && len(actions) == 0 {
		return false
	}

	if topicTitle == "" {
		topicTitle = fmt.Sprintf("Topik %d", index)
	}

	buf.WriteString(fmt.Sprintf("## %d. %s\n\n", index, topicTitle))

	if len(notes) > 0 {
		buf.WriteString("### Catatan\n")
		for _, note := range notes {
			buf.WriteString(fmt.Sprintf("- %s\n", note))
		}
		buf.WriteString("\n")
	}

	if len(actions) > 0 {
		buf.WriteString("### Next Actions\n")
		for _, act := range actions {
			buf.WriteString(fmt.Sprintf("%s\n", act))
		}
		buf.WriteString("\n")
	}

	return true
}

func extractStringSlice(m map[string]interface{}, key string) []string {
	rawList, ok := m[key].([]interface{})
	if !ok || len(rawList) == 0 {
		return nil
	}

	var result []string
	for _, raw := range rawList {
		if raw == nil {
			continue
		}
		if str := strings.TrimSpace(fmt.Sprintf("%v", raw)); str != "" {
			result = append(result, str)
		}
	}
	return result
}

func formatSimpleNextActions(rawActions []interface{}) []string {
	if len(rawActions) == 0 {
		return nil
	}

	var lines []string
	for _, raw := range rawActions {
		actionMap, ok := raw.(map[string]interface{})
		if !ok || len(actionMap) == 0 {
			continue
		}
		if line := formatSingleSimpleNextAction(actionMap); line != "" {
			lines = append(lines, line)
		}
	}
	return lines
}

func formatSingleSimpleNextAction(actionMap map[string]interface{}) string {
	pic := extractFirstString(actionMap, "pic", "assignee", "owner")
	action := extractFirstString(actionMap, "action", "task", "text")
	target := extractFirstString(actionMap, "target", "due_date", "timeline")

	if pic == "" && action == "" && target == "" {
		return ""
	}

	var line string
	switch {
	case pic != "" && action != "":
		line = fmt.Sprintf("- **%s** – %s", pic, action)
	case pic != "":
		line = fmt.Sprintf("- **%s**", pic)
	case action != "":
		line = fmt.Sprintf("- %s", action)
	}

	if target == "" {
		return line
	}
	if line == "" {
		return fmt.Sprintf("- Target: %s", target)
	}
	if strings.HasSuffix(line, ".") {
		return fmt.Sprintf("%s Target: %s", line, target)
	}
	return fmt.Sprintf("%s. Target: %s", line, target)
}
