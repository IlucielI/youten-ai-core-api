// recording_summary_service.go — transcript speaker edits and summary version use-cases.
package services

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"code-base-golang/internal/constants"
	"code-base-golang/internal/dtos"
	"code-base-golang/internal/models"
	"code-base-golang/internal/pkg/apperror"
	"code-base-golang/internal/pkg/jsonutil"
	"code-base-golang/internal/pkg/sttalign"
	"code-base-golang/internal/queue"
	"code-base-golang/internal/templates"
)

// UpdateTranscriptSpeakers verifies recording ownership and batch-updates speaker names
// across matching transcript segments.
func (s *Service) UpdateTranscriptSpeakers(ctx context.Context, id uuid.UUID, ownershipToken string, req dtos.UpdateSpeakersRequest) (*dtos.UpdateSpeakersResponse, error) {
	rec, err := s.repo.FindRecordingByID(ctx, id)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, constants.ErrRecordingNotFound
		}
		return nil, fmt.Errorf("failed to lookup recording: %w", err)
	}

	// Ownership verification (owner or ownership token).
	if !s.authorizeRecordingAccess(ctx, rec, ownershipToken, dtos.RecordingAccessPolicy{}) {
		return nil, constants.ErrForbidden
	}

	cleanedSpeakers := make(map[string]string, len(req.Speakers))
	for label, name := range req.Speakers {
		cleanedSpeakers[strings.TrimSpace(label)] = strings.TrimSpace(name)
	}

	updatedCount, err := s.repo.UpdateTranscriptSpeakerNames(ctx, rec.ID, cleanedSpeakers)
	if err != nil {
		return nil, fmt.Errorf("failed to update transcript speaker names: %w", err)
	}

	return &dtos.UpdateSpeakersResponse{
		UpdatedCount: int(updatedCount),
		Speakers:     cleanedSpeakers,
	}, nil
}

// UpdateTranscriptSegment updates the text and/or speaker of a single transcript segment and dispatches async chunk re-indexing.
func (s *Service) UpdateTranscriptSegment(ctx context.Context, id uuid.UUID, segmentID uuid.UUID, ownershipToken string, req dtos.UpdateTranscriptSegmentRequest) (*dtos.TranscriptSegmentDTO, error) {
	rec, err := s.repo.FindRecordingByID(ctx, id)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, constants.ErrRecordingNotFound
		}
		return nil, fmt.Errorf("failed to lookup recording: %w", err)
	}

	// Ownership verification (owner or ownership token).
	if !s.authorizeRecordingAccess(ctx, rec, ownershipToken, dtos.RecordingAccessPolicy{}) {
		return nil, constants.ErrForbidden
	}

	cleanedText := strings.TrimSpace(req.Text)
	updatedSeg, err := s.repo.UpdateTranscriptSegmentText(ctx, rec.ID, segmentID, cleanedText)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, constants.ErrTranscriptSegmentNotFound
		}
		return nil, fmt.Errorf("failed to update transcript segment: %w", err)
	}

	if req.SpeakerLabel != nil || req.SpeakerName != nil {
		updates := make(map[string]any)
		if req.SpeakerLabel != nil && strings.TrimSpace(*req.SpeakerLabel) != "" {
			normSpk := sttalign.NormalizeSpeakerLabel(*req.SpeakerLabel)
			updates["speaker_label"] = normSpk
		}
		if req.SpeakerName != nil && strings.TrimSpace(*req.SpeakerName) != "" {
			name := strings.TrimSpace(*req.SpeakerName)
			updates["speaker_name"] = name
		}
		if len(updates) > 0 && s.repo.DB() != nil {
			if err := s.repo.DB().WithContext(ctx).Model(&models.TranscriptSegment{}).Where("id = ? AND recording_id = ?", segmentID, rec.ID).Updates(updates).Error; err != nil {
				return nil, fmt.Errorf("failed to update transcript segment speaker: %w", err)
			}
			if spk, ok := updates["speaker_label"].(string); ok {
				updatedSeg.SpeakerLabel = spk
			}
			if name, ok := updates["speaker_name"].(string); ok {
				updatedSeg.SpeakerName = name
			}
		}
	}

	// Trigger async re-indexing so RAG chunk embeddings stay in sync
	_ = s.publishEvent(ctx, constants.TopicRecordingIndex, queue.RecordingPipelinePayload{
		RecordingID: rec.ID,
	})

	return &dtos.TranscriptSegmentDTO{
		ID:            updatedSeg.ID.String(),
		SpeakerLabel:  updatedSeg.SpeakerLabel,
		SpeakerName:   updatedSeg.SpeakerName,
		StartTime:     updatedSeg.StartTime,
		EndTime:       updatedSeg.EndTime,
		Text:          updatedSeg.Text,
		WordsData:     updatedSeg.WordsData,
		SequenceOrder: updatedSeg.SequenceOrder,
	}, nil
}

// RegenerateSummary generates a new structured summary version for a recording with optional template category and custom angle.
func (s *Service) RegenerateSummary(ctx context.Context, id uuid.UUID, ownershipToken string, req dtos.RegenerateSummaryRequest) (*dtos.SummaryVersionResponse, error) {
	rec, err := s.repo.FindRecordingByID(ctx, id)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, constants.ErrRecordingNotFound
		}
		return nil, fmt.Errorf("failed to lookup recording: %w", err)
	}
	return s.regenerateSummaryWithRecord(ctx, rec, ownershipToken, req)
}

func (s *Service) regenerateSummaryWithRecord(ctx context.Context, rec *models.Recording, ownershipToken string, req dtos.RegenerateSummaryRequest) (*dtos.SummaryVersionResponse, error) {

	// Verify ownership (owner or ownership token).
	if !s.authorizeRecordingAccess(ctx, rec, ownershipToken, dtos.RecordingAccessPolicy{}) {
		return nil, constants.ErrForbidden
	}

	// Conflict protection: check if currently actively processing
	if isRecordingActivelyProcessing(rec.Status) {
		return nil, constants.ErrConflictProcessing
	}

	// Enforce version cap: If total summary versions >= 5, return 409 SUMMARY_VERSION_LIMIT
	count, err := s.repo.CountSummaryVersions(ctx, rec.ID)
	if err != nil {
		return nil, fmt.Errorf("failed to count summary versions: %w", err)
	}
	if count >= 5 {
		return nil, constants.ErrSummaryVersionLimit
	}

	// Retrieve transcript segments
	segments, err := s.repo.ListTranscriptSegmentsByRecordingID(ctx, rec.ID)
	if err != nil {
		return nil, fmt.Errorf("failed to list transcript segments: %w", err)
	}
	if len(segments) == 0 {
		return nil, apperror.New(http.StatusBadRequest, "NO_TRANSCRIPT", "cannot regenerate summary without transcript")
	}

	// Build transcript text
	var sb strings.Builder
	for _, seg := range segments {
		startStr := templates.FormatTimestamp(seg.StartTime)
		endStr := templates.FormatTimestamp(seg.EndTime)
		sb.WriteString(fmt.Sprintf("[%s - %s] %s: %s\n", startStr, endStr, seg.SpeakerName, seg.Text))
	}
	transcriptBody := sb.String()

	// Determine template
	templateKey := strings.ToUpper(strings.TrimSpace(req.TemplateCategory))
	if templateKey == "" {
		templateKey = strings.ToUpper(strings.TrimSpace(rec.SelectedTemplate))
	}
	if templateKey == "" {
		templateKey = constants.TemplateKeyGeneral
	}

	template, err := s.repo.FindTemplateByCategoryKey(ctx, templateKey)
	if err != nil || template == nil {
		template, _ = s.repo.FindTemplateByCategoryKey(ctx, constants.TemplateKeyGeneral)
	}

	systemPrompt, err := templates.DefaultSummarySystemPrompt()
	if err != nil {
		systemPrompt = "You are a professional executive meeting secretary and structured summarizer."
	}
	if template != nil && template.Prompt != "" {
		systemPrompt = template.Prompt
	} else if defPrompt := templates.DefaultPromptForTemplate(templateKey); defPrompt != "" {
		systemPrompt = defPrompt
	}

	targetLang := resolveRegenerateOutputLanguage(req.OutputLanguage, req.Language, rec.OutputLanguage, rec.DetectedLanguage)
	targetAudience := strings.TrimSpace(req.TargetAudience)

	var customAngle string
	if req.CustomAngle != nil {
		customAngle = strings.TrimSpace(*req.CustomAngle)
	}

	var visualCueViews []templates.VisualCueView
	if keyframes, err := s.repo.ListVideoKeyframesByRecordingID(ctx, rec.ID); err == nil && len(keyframes) > 0 {
		for _, kf := range keyframes {
			visualCueViews = append(visualCueViews, templates.VisualCueView{
				TimestampFormatted: templates.FormatTimestamp(kf.TimestampSeconds),
				CueType:            kf.CueType,
				Title:              kf.Title,
				ExtractedText:      kf.ExtractedText,
				VisualSummary:      kf.VisualSummary,
			})
		}
	}

	var schema map[string]interface{}
	if template != nil && len(template.OutputSchema) > 0 {
		schema = map[string]interface{}(template.OutputSchema)
	} else {
		schema = templates.DefaultSchemaForTemplate(templateKey)
	}

	structuredRes, lastErr := s.generateStructuredSummary(
		ctx,
		uuid.Nil,
		systemPrompt,
		transcriptBody,
		targetLang,
		customAngle,
		targetAudience,
		visualCueViews,
		schema,
	)
	if lastErr != nil {
		if errors.Is(lastErr, context.Canceled) || errors.Is(lastErr, context.DeadlineExceeded) {
			return nil, lastErr
		}
		return nil, fmt.Errorf("llm generation failed: %w", lastErr)
	}
	if structuredRes == nil {
		return nil, errors.New("llm returned nil structured response")
	}

	summaryModel := strings.TrimSpace(structuredRes.Model)
	if summaryModel == "" {
		summaryModel = s.cfg.LLMModel
	}

	// Record AI token usage for summary regeneration
	s.RecordAIUsageAsync(dtos.AIUsageRecordInput{
		UserID:           rec.UserID,
		WorkspaceID:      rec.WorkspaceID,
		RecordingID:      &rec.ID,
		ServiceType:      constants.AIServiceTypeLLMSummary.String(),
		Provider:         s.cfg.LLMProvider,
		ModelName:        summaryModel,
		PromptTokens:     structuredRes.Usage.PromptTokens,
		CompletionTokens: structuredRes.Usage.CompletionTokens,
		TotalTokens:      structuredRes.Usage.TotalTokens,
	})

	structMap, cleanedJSON, err := jsonutil.UnmarshalMapLenient(structuredRes.RawJSON)
	if err != nil {
		return nil, fmt.Errorf("invalid structured response JSON: %w", err)
	}

	markdownContent := AssembleStructuredMarkdown(structMap, cleanedJSON)

	var customAnglePtr *string
	if req.CustomAngle != nil && strings.TrimSpace(*req.CustomAngle) != "" {
		trimmed := strings.TrimSpace(*req.CustomAngle)
		customAnglePtr = &trimmed
	}

	newSummary := models.Summary{
		ID:               uuid.New(),
		RecordingID:      rec.ID,
		TemplateCategory: templateKey,
		CustomAngle:      customAnglePtr,
		StructuredData:   models.JSONMap(structMap),
		MarkdownContent:  markdownContent,
	}

	// If recording was previously in FAILED status, restore it to COMPLETED before saving new summary
	if rec.Status == models.RecordingStatusFailed {
		if err := s.repo.UpdateRecordingStatus(ctx, rec.ID, models.RecordingStatusCompleted, nil, nil); err != nil {
			return nil, fmt.Errorf("failed to restore recording status to completed: %w", err)
		}
	}

	if err := s.repo.SaveNewSummaryVersion(ctx, &newSummary); err != nil {
		return nil, fmt.Errorf("failed to save summary version: %w", err)
	}

	resp := toSummaryVersionResponse(newSummary)
	return &resp, nil
}

// ListSummaryVersions retrieves all summary versions for a recording ordered by version ASC.
func (s *Service) ListSummaryVersions(ctx context.Context, id uuid.UUID, ownershipToken string) ([]dtos.SummaryVersionResponse, error) {
	rec, err := s.repo.FindRecordingByID(ctx, id)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, constants.ErrRecordingNotFound
		}
		return nil, fmt.Errorf("failed to lookup recording: %w", err)
	}

	// Verify ownership (owner or ownership token).
	if !s.authorizeRecordingAccess(ctx, rec, ownershipToken, dtos.RecordingAccessPolicy{}) {
		return nil, constants.ErrForbidden
	}

	summaries, err := s.repo.ListSummaryVersions(ctx, rec.ID)
	if err != nil {
		return nil, fmt.Errorf("failed to list summary versions: %w", err)
	}

	result := make([]dtos.SummaryVersionResponse, 0, len(summaries))
	for _, sum := range summaries {
		result = append(result, toSummaryVersionResponse(sum))
	}

	return result, nil
}

// ActivateSummaryVersion activates a specific historical summary version for a recording.
func (s *Service) ActivateSummaryVersion(ctx context.Context, id uuid.UUID, versionID string, ownershipToken string) (*dtos.SummaryVersionResponse, error) {
	rec, err := s.repo.FindRecordingByID(ctx, id)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, constants.ErrRecordingNotFound
		}
		return nil, fmt.Errorf("failed to lookup recording: %w", err)
	}

	// Verify ownership (owner or ownership token).
	if !s.authorizeRecordingAccess(ctx, rec, ownershipToken, dtos.RecordingAccessPolicy{}) {
		return nil, constants.ErrForbidden
	}

	activated, err := s.repo.ActivateSummaryVersion(ctx, rec.ID, versionID)
	if err != nil {
		return nil, err
	}

	resp := toSummaryVersionResponse(*activated)
	return &resp, nil
}

// UpdateSummary updates a summary version's structured_data and markdown_content in-place.
func (s *Service) UpdateSummary(ctx context.Context, id uuid.UUID, versionID string, ownershipToken string, req dtos.UpdateSummaryRequest) (*dtos.SummaryVersionResponse, error) {
	rec, err := s.repo.FindRecordingByID(ctx, id)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, constants.ErrRecordingNotFound
		}
		return nil, fmt.Errorf("failed to lookup recording: %w", err)
	}

	if !s.authorizeRecordingAccess(ctx, rec, ownershipToken, dtos.RecordingAccessPolicy{}) {
		return nil, constants.ErrForbidden
	}

	if isRecordingActivelyProcessing(rec.Status) {
		return nil, constants.ErrConflictProcessing
	}

	var markdownContent string
	if req.MarkdownContent != nil && strings.TrimSpace(*req.MarkdownContent) != "" {
		markdownContent = *req.MarkdownContent
	} else {
		markdownContent = AssembleStructuredMarkdown(req.StructuredData, "")
	}

	updated, err := s.repo.UpdateSummaryVersion(ctx, rec.ID, versionID, models.JSONMap(req.StructuredData), markdownContent)
	if err != nil {
		return nil, err
	}

	resp := toSummaryVersionResponse(*updated)
	return &resp, nil
}

func isRecordingActivelyProcessing(status string) bool {
	switch strings.ToUpper(strings.TrimSpace(status)) {
	case models.RecordingStatusPending,
		models.RecordingStatusQueued,
		models.RecordingStatusValidating,
		models.RecordingStatusExtracting,
		models.RecordingStatusTranscribing,
		models.RecordingStatusSummarizing,
		models.RecordingStatusIndexing:
		return true
	default:
		return false
	}
}

const (
	maxDirectSummaryTranscriptChars = 20000
	summaryMapChunkMaxChars         = 14000
	summaryChunkOverlapRunes        = 600
	maxSummaryCondenseWorkers       = 4
	minCondensedChunkChars          = 1500
	maxCondensedChunkChars          = 8000
	maxCombinedDigestRunes          = 22000
	maxHierarchicalReduceDepth      = 2
)

type summaryChunkJob struct {
	index       int
	overlapText string
	text        string
}

func resolveRegenerateOutputLanguage(reqOutputLang, reqLegacyLang, recOutputLang string, recDetectedLang *string) string {
	requested := strings.TrimSpace(reqOutputLang)
	if requested == "" {
		requested = strings.TrimSpace(reqLegacyLang)
	}
	if requested != "" {
		if !strings.EqualFold(requested, constants.LanguageAuto) {
			return requested
		}
		return resolveSummaryOutputLanguage(constants.LanguageAuto, recDetectedLang, "")
	}
	return resolveSummaryOutputLanguage(recOutputLang, recDetectedLang, "")
}

func (s *Service) generateStructuredSummary(
	ctx context.Context,
	recordingID uuid.UUID,
	systemPrompt string,
	transcriptBody string,
	targetLang string,
	customAngle string,
	targetAudience string,
	visualCueViews []templates.VisualCueView,
	schema map[string]interface{},
) (*dtos.StructuredResponse, error) {
	effectiveTranscript := s.condenseTranscriptForSummary(ctx, recordingID, transcriptBody, targetLang)

	var structuredRes *dtos.StructuredResponse
	var lastErr error
	for attempt := 1; attempt <= 3; attempt++ {
		userPrompt := renderSummaryPromptOrFallback(effectiveTranscript, targetLang, customAngle, targetAudience, visualCueViews)
		startTime := time.Now()
		structuredRes, lastErr = s.llm.GenerateStructured(ctx, systemPrompt, userPrompt, schema)
		if lastErr == nil && structuredRes != nil {
			if recordingID != uuid.Nil {
				summaryModel := strings.TrimSpace(structuredRes.Model)
				if summaryModel == "" {
					summaryModel = s.cfg.LLMModel
				}
				s.RecordAIUsageAsync(dtos.AIUsageRecordInput{
					RecordingID:      &recordingID,
					ServiceType:      constants.AIServiceTypeLLMSummary.String(),
					Provider:         s.cfg.LLMProvider,
					ModelName:        summaryModel,
					PromptTokens:     structuredRes.Usage.PromptTokens,
					CompletionTokens: structuredRes.Usage.CompletionTokens,
					TotalTokens:      structuredRes.Usage.TotalTokens,
					LatencyMs:        int(time.Since(startTime).Milliseconds()),
				})
			}
			return structuredRes, nil
		}
		if lastErr == nil {
			lastErr = errors.New("empty structured response from llm")
		}
		log.Printf("[SUMMARY WARN] recording %s: summarization attempt %d failed: %v", recordingID.String(), attempt, lastErr)
		if isPromptTooLongError(lastErr) {
			transcriptRunes := utf8.RuneCountInString(effectiveTranscript)
			shrunkTarget := transcriptRunes * 70 / 100
			if shrunkTarget < 1200 && transcriptRunes >= 1200 {
				shrunkTarget = 1200
			}
			effectiveTranscript = uniformLineSampleCondense(effectiveTranscript, shrunkTarget)
		}
		if attempt < 3 {
			if waitErr := waitSummaryRetry(ctx, attempt); waitErr != nil {
				return nil, waitErr
			}
		}
	}
	return nil, lastErr
}

func renderSummaryPromptOrFallback(transcriptBody string, targetLang string, customAngle string, targetAudience string, visualCueViews []templates.VisualCueView) string {
	userPrompt, err := templates.RenderSummaryUserPromptWithOptions(transcriptBody, targetLang, customAngle, targetAudience, visualCueViews)
	if err != nil {
		return fmt.Sprintf("Please summarize the following meeting transcript:\n\n%s", transcriptBody)
	}
	return userPrompt
}

func waitSummaryRetry(ctx context.Context, attempt int) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(time.Duration(attempt) * time.Second):
		return nil
	}
}

func isPromptTooLongError(err error) bool {
	if err == nil {
		return false
	}
	lower := strings.ToLower(err.Error())
	return strings.Contains(lower, "too long") ||
		strings.Contains(lower, "context_length") ||
		strings.Contains(lower, "maximum context") ||
		strings.Contains(lower, "request too large") ||
		strings.Contains(lower, "string_above_max_length") ||
		strings.Contains(lower, "max_tokens") ||
		strings.Contains(lower, "prompt_tokens") ||
		strings.Contains(lower, "exceeds") ||
		strings.Contains(lower, "413")
}

func (s *Service) condenseTranscriptForSummary(ctx context.Context, recordingID uuid.UUID, transcriptBody string, targetLang string) string {
	budgets := s.resolveSummaryBudgets(ctx)
	trimmed := strings.TrimSpace(transcriptBody)
	if utf8.RuneCountInString(trimmed) <= budgets.directMaxChars {
		return trimmed
	}

	combined := s.runMapReduceCondensePass(ctx, recordingID, trimmed, targetLang, 1, budgets)
	for depth := 1; depth <= maxHierarchicalReduceDepth; depth++ {
		if utf8.RuneCountInString(combined) <= budgets.combinedMaxRunes {
			return combined
		}
		if ctx.Err() != nil || s.llm == nil {
			break
		}
		log.Printf("[SUMMARY HIERARCHICAL REDUCE] recording %s: pass %d/%d (input_runes=%d > budget=%d)",
			recordingID.String(), depth, maxHierarchicalReduceDepth, utf8.RuneCountInString(combined), budgets.combinedMaxRunes)
		combined = s.runMapReduceCondensePass(ctx, recordingID, combined, targetLang, depth+1, budgets)
	}

	if utf8.RuneCountInString(combined) > budgets.combinedMaxRunes {
		log.Printf("[SUMMARY WARN] recording %s: combined digest (%d runes) still exceeds budget (%d) after hierarchical reduce; applying uniform line sampling",
			recordingID.String(), utf8.RuneCountInString(combined), budgets.combinedMaxRunes)
		return uniformLineSampleCondense(combined, budgets.combinedMaxRunes)
	}
	return combined
}

func (s *Service) runMapReduceCondensePass(ctx context.Context, recordingID uuid.UUID, inputText string, targetLang string, passNum int, budgets summaryBudgetProfile) string {
	chunks := splitTranscriptIntoChunksWithOverlap(inputText, budgets.mapChunkMaxChars, summaryChunkOverlapRunes)
	if len(chunks) <= 1 {
		if utf8.RuneCountInString(inputText) <= budgets.combinedMaxRunes {
			return inputText
		}
		return uniformLineSampleCondense(inputText, budgets.combinedMaxRunes)
	}

	headerOverhead := len(chunks) * 50
	usableBudget := budgets.combinedMaxRunes - headerOverhead
	perChunkTarget := usableBudget / len(chunks)
	if perChunkTarget < minCondensedChunkChars {
		perChunkTarget = minCondensedChunkChars
	}
	if perChunkTarget > maxCondensedChunkChars {
		perChunkTarget = maxCondensedChunkChars
	}

	start := time.Now()
	maxWorkers := s.cfg.MaxSummaryWorkers
	if maxWorkers <= 0 {
		maxWorkers = maxSummaryCondenseWorkers
	}
	numWorkers := len(chunks)
	if numWorkers > maxWorkers {
		numWorkers = maxWorkers
	}

	log.Printf("[SUMMARY MAP-REDUCE START] recording %s: pass=%d condensing (%d runes, %d chunks, %d workers, target_per_chunk=%d, target_lang=%s)",
		recordingID.String(), passNum, utf8.RuneCountInString(inputText), len(chunks), numWorkers, perChunkTarget, targetLang)

	jobChan := make(chan summaryChunkJob, len(chunks))
	for _, c := range chunks {
		jobChan <- c
	}
	close(jobChan)

	results := make([]string, len(chunks))
	var (
		wg        sync.WaitGroup
		completed int64
		total     = int64(len(chunks))
	)

	for w := 0; w < numWorkers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for job := range jobChan {
				results[job.index] = s.condenseSingleSummaryChunk(ctx, recordingID, passNum, job.index, len(chunks), job.overlapText, job.text, targetLang, perChunkTarget)
				done := atomic.AddInt64(&completed, 1)
				s.touchSummarizingHeartbeat(ctx, recordingID, done, total)
			}
		}()
	}
	wg.Wait()

	var sb strings.Builder
	for i, digest := range results {
		sb.WriteString(fmt.Sprintf("--- [Part %d/%d] ---\n%s\n\n", i+1, len(results), strings.TrimSpace(digest)))
	}
	combined := strings.TrimSpace(sb.String())
	log.Printf("[SUMMARY MAP-REDUCE DONE] recording %s: pass=%d condensed into %d runes in %s",
		recordingID.String(), passNum, utf8.RuneCountInString(combined), time.Since(start).Round(time.Millisecond))
	return combined
}

func (s *Service) touchSummarizingHeartbeat(ctx context.Context, recordingID uuid.UUID, done int64, total int64) {
	if recordingID == uuid.Nil || total <= 0 {
		return
	}
	prog := 60 + int((float64(done)/float64(total))*20.0)
	s.publishCustomProgress(recordingID, models.RecordingStatusSummarizing, "SUMMARIZING", prog)
	if s.repo != nil {
		_ = s.repo.UpdateRecordingStatus(ctx, recordingID, models.RecordingStatusSummarizing, nil, nil)
	}
}

func (s *Service) condenseSingleSummaryChunk(
	ctx context.Context,
	recordingID uuid.UUID,
	passNum int,
	chunkIdx int,
	totalChunks int,
	overlapText string,
	chunkText string,
	targetLang string,
	maxDigestChars int,
) string {
	inputRunes := utf8.RuneCountInString(chunkText)
	overlapRunes := utf8.RuneCountInString(overlapText)

	if ctx.Err() != nil || s.llm == nil {
		fallback := uniformLineSampleCondense(chunkText, maxDigestChars)
		log.Printf("[SUMMARY CHUNK] recording %s: pass=%d chunk=%d/%d input_runes=%d overlap_runes=%d output_runes=%d fallback=true",
			recordingID.String(), passNum, chunkIdx+1, totalChunks, inputRunes, overlapRunes, utf8.RuneCountInString(fallback))
		return fallback
	}

	langHint := strings.TrimSpace(targetLang)
	if langHint == "" {
		langHint = "the primary language used by the speakers"
	}

	sysPrompt := "You are an executive meeting analyst and senior intelligence secretary. " +
		"Your objective is zero-loss factual condensation of this chronological meeting transcript slice into a high-density, timestamped digest. " +
		"Preserve: (1) All [start - end] timestamps and speaker names, " +
		"(2) All discussion topics and arguments, " +
		"(3) All key decisions, resolutions, and consensus points verbatim, " +
		"(4) All action items with task description, PIC/assignee, due date, and deliverable, " +
		"(5) All quantitative metrics, numbers, percentages, dates, system names, error codes, and technical details, " +
		"(6) All open points, pending questions, blockers, and risks. " +
		"Do NOT generalize, omit, or speculate. Do NOT drop concrete facts."

	var usrPrompt string
	if strings.TrimSpace(overlapText) != "" {
		usrPrompt = fmt.Sprintf(
			"[PREVIOUS DISCUSSION CONTEXT - FOR CONTINUITY REFERENCE ONLY]:\n%s\n\n"+
				"[ACTIVE TRANSCRIPT TO CONDENSE - Part %d of %d in %s (target ~%d characters)]:\n%s\n\n"+
				"Synthesize the active transcript into a high-density, timestamped chronological digest. Retain [start - end] Speaker: format for every significant statement, decision, and action item.",
			strings.TrimSpace(overlapText),
			chunkIdx+1,
			totalChunks,
			langHint,
			maxDigestChars,
			chunkText,
		)
	} else {
		usrPrompt = fmt.Sprintf(
			"Condense Part %d of %d of the meeting transcript in %s into a high-density chronological digest (target ~%d characters). Retain [start - end] Speaker: format for key statements, decisions, and action items:\n\n%s",
			chunkIdx+1,
			totalChunks,
			langHint,
			maxDigestChars,
			chunkText,
		)
	}

	temp := 0.1
	var res *dtos.ChatResponse
	var err error

	// 1 retry with fast backoff for resilience against transient proxy blips
	for attempt := 1; attempt <= 2; attempt++ {
		if ctx.Err() != nil {
			break
		}
		res, err = s.llm.GenerateChatResponse(ctx, sysPrompt, []dtos.ChatMessageInput{
			{Role: "user", Content: usrPrompt},
		}, dtos.ChatOptions{Temperature: &temp})
		if err == nil && res != nil && strings.TrimSpace(res.Content) != "" {
			break
		}
		if attempt < 2 {
			select {
			case <-ctx.Done():
				fallback := uniformLineSampleCondense(chunkText, maxDigestChars)
				log.Printf("[SUMMARY CHUNK] recording %s: pass=%d chunk=%d/%d input_runes=%d overlap_runes=%d output_runes=%d fallback=true",
					recordingID.String(), passNum, chunkIdx+1, totalChunks, inputRunes, overlapRunes, utf8.RuneCountInString(fallback))
				return fallback
			case <-time.After(500 * time.Millisecond):
			}
		}
	}

	if err != nil || res == nil || strings.TrimSpace(res.Content) == "" {
		log.Printf("[SUMMARY WARN] map-reduce chunk %d/%d condensation fallback: %v", chunkIdx+1, totalChunks, err)
		fallback := uniformLineSampleCondense(chunkText, maxDigestChars)
		log.Printf("[SUMMARY CHUNK] recording %s: pass=%d chunk=%d/%d input_runes=%d overlap_runes=%d output_runes=%d fallback=true",
			recordingID.String(), passNum, chunkIdx+1, totalChunks, inputRunes, overlapRunes, utf8.RuneCountInString(fallback))
		return fallback
	}

	digest := strings.TrimSpace(res.Content)
	log.Printf("[SUMMARY CHUNK] recording %s: pass=%d chunk=%d/%d input_runes=%d overlap_runes=%d output_runes=%d fallback=false",
		recordingID.String(), passNum, chunkIdx+1, totalChunks, inputRunes, overlapRunes, utf8.RuneCountInString(digest))
	return digest
}

func splitTranscriptIntoChunksWithOverlap(transcriptBody string, maxChunkChars int, overlapChars int) []summaryChunkJob {
	trimmedBody := strings.TrimSpace(transcriptBody)
	if maxChunkChars <= 0 || utf8.RuneCountInString(trimmedBody) <= maxChunkChars {
		return []summaryChunkJob{{index: 0, text: trimmedBody}}
	}

	rawChunks := splitTranscriptIntoChunks(trimmedBody, maxChunkChars)
	if len(rawChunks) <= 1 {
		return []summaryChunkJob{{index: 0, text: trimmedBody}}
	}

	result := make([]summaryChunkJob, len(rawChunks))
	for i, c := range rawChunks {
		overlap := extractTrailingOverlap(rawChunks, i, overlapChars)
		result[i] = summaryChunkJob{
			index:       i,
			overlapText: overlap,
			text:        c,
		}
	}
	return result
}

func extractTrailingOverlap(rawChunks []string, idx int, overlapChars int) string {
	if idx <= 0 || overlapChars <= 0 {
		return ""
	}
	prevLines := strings.Split(rawChunks[idx-1], "\n")
	var selectedPrev []string
	accum := 0
	for j := len(prevLines) - 1; j >= 0; j-- {
		line := strings.TrimSpace(prevLines[j])
		if line == "" {
			continue
		}
		lineRunes := utf8.RuneCountInString(line)
		if accum == 0 && lineRunes > overlapChars {
			r := []rune(line)
			return string(r[len(r)-overlapChars:])
		}
		if accum > 0 && accum+lineRunes+1 > overlapChars {
			break
		}
		selectedPrev = append([]string{line}, selectedPrev...)
		accum += lineRunes + 1
	}
	return strings.Join(selectedPrev, "\n")
}

func normalizeLinesForChunking(transcriptBody string, maxChunkChars int) ([]string, int) {
	rawLines := strings.Split(transcriptBody, "\n")
	var lines []string
	totalRunes := 0
	for _, raw := range rawLines {
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" {
			continue
		}
		for utf8.RuneCountInString(trimmed) > maxChunkChars {
			runes := []rune(trimmed)
			part := strings.TrimSpace(string(runes[:maxChunkChars]))
			if part != "" {
				lines = append(lines, part)
				totalRunes += utf8.RuneCountInString(part) + 1
			}
			trimmed = strings.TrimSpace(string(runes[maxChunkChars:]))
		}
		if trimmed != "" {
			lines = append(lines, trimmed)
			totalRunes += utf8.RuneCountInString(trimmed) + 1
		}
	}
	return lines, totalRunes
}

func splitTranscriptIntoChunks(transcriptBody string, maxChunkChars int) []string {
	trimmedBody := strings.TrimSpace(transcriptBody)
	if maxChunkChars <= 0 || utf8.RuneCountInString(trimmedBody) <= maxChunkChars {
		return []string{trimmedBody}
	}

	lines, totalRunes := normalizeLinesForChunking(trimmedBody, maxChunkChars)
	if len(lines) == 0 {
		return []string{trimmedBody}
	}

	numChunks := (totalRunes + maxChunkChars - 1) / maxChunkChars
	if numChunks < 1 {
		numChunks = 1
	}

	var chunks []string
	var current strings.Builder
	currentRunes := 0
	remainingRunes := totalRunes

	computeTarget := func(remRunes int, chunkCount int) (int, int) {
		remChunks := numChunks - chunkCount
		if remChunks < 1 {
			remChunks = 1
		}
		target := (remRunes + remChunks - 1) / remChunks
		if target > maxChunkChars {
			target = maxChunkChars
		}
		return target, remChunks
	}

	dynamicTarget, remainingChunks := computeTarget(remainingRunes, 0)

	for _, line := range lines {
		lineRunes := utf8.RuneCountInString(line)
		lineCost := lineRunes
		if currentRunes > 0 {
			lineCost++
		}

		if shouldFlushBalancedChunk(currentRunes, lineCost, dynamicTarget, maxChunkChars, remainingChunks) {
			chunks = append(chunks, strings.TrimSpace(current.String()))
			current.Reset()
			currentRunes = 0
			lineCost = lineRunes
			dynamicTarget, remainingChunks = computeTarget(remainingRunes, len(chunks))
		}

		if current.Len() > 0 {
			current.WriteByte('\n')
		}
		current.WriteString(line)
		currentRunes += lineCost
		remainingRunes -= lineRunes + 1
	}
	if current.Len() > 0 {
		chunks = append(chunks, strings.TrimSpace(current.String()))
	}
	return chunks
}

func shouldFlushBalancedChunk(currentRunes, lineCost, dynamicTarget, maxChunkChars, remainingChunks int) bool {
	if currentRunes == 0 {
		return false
	}
	if currentRunes+lineCost > maxChunkChars {
		return true
	}
	if remainingChunks <= 1 || currentRunes+lineCost <= dynamicTarget {
		return false
	}
	// Include the line if doing so brings the chunk closer to dynamicTarget than flushing now.
	overshoot := (currentRunes + lineCost) - dynamicTarget
	undershoot := dynamicTarget - currentRunes
	return overshoot >= undershoot
}

func truncateRunes(s string, maxRunes int) string {
	if maxRunes <= 0 {
		return ""
	}
	r := []rune(s)
	if len(r) <= maxRunes {
		return s
	}
	return string(r[:maxRunes])
}

func deterministicCondenseChunk(text string, maxChars int) string {
	return uniformLineSampleCondense(text, maxChars)
}

func uniformLineSampleCondense(text string, maxChars int) string {
	trimmed := strings.TrimSpace(text)
	if maxChars <= 0 {
		return ""
	}
	if utf8.RuneCountInString(trimmed) <= maxChars {
		return trimmed
	}

	rawLines := strings.Split(trimmed, "\n")
	if len(rawLines) <= 1 {
		return truncateRunes(trimmed, maxChars)
	}

	type lineItem struct {
		text  string
		runes int
	}
	var items []lineItem
	totalRunes := 0
	for _, l := range rawLines {
		clean := strings.TrimSpace(l)
		if clean == "" {
			continue
		}
		rc := utf8.RuneCountInString(clean)
		items = append(items, lineItem{text: clean, runes: rc})
		totalRunes += rc
	}
	if len(items) == 0 {
		return truncateRunes(trimmed, maxChars)
	}

	avgRunes := totalRunes / len(items)
	if avgRunes < 1 {
		avgRunes = 1
	}
	targetCount := maxChars / (avgRunes + 1)
	if targetCount < 1 {
		targetCount = 1
	}
	if targetCount > len(items) {
		targetCount = len(items)
	}

	var resultLines []string
	used := 0
	lastPicked := -1
	for i := 0; i < targetCount; i++ {
		idx := (i * len(items)) / targetCount
		if idx <= lastPicked {
			continue
		}
		item := items[idx]
		cost := item.runes
		if len(resultLines) > 0 {
			cost++
		}
		if used+cost > maxChars {
			continue
		}
		resultLines = append(resultLines, item.text)
		used += cost
		lastPicked = idx
	}

	if len(resultLines) == 0 {
		return truncateRunes(trimmed, maxChars)
	}
	return strings.Join(resultLines, "\n")
}
