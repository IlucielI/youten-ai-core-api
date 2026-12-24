package services

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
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
	"code-base-golang/internal/pkg/ctxmeta"
	"code-base-golang/internal/pkg/jsonutil"
	"code-base-golang/internal/pkg/ssrf"
	"code-base-golang/internal/pkg/strutil"
	"code-base-golang/internal/pkg/sttalign"
	"code-base-golang/internal/queue"
	"code-base-golang/internal/sse"
	"code-base-golang/internal/templates"
)

// publishEvent dispatches a pipeline domain event, wrapping any broker failure with
// the topic for context. A nil publisher is a no-op so the pipeline can run without a
// broker (e.g. in tests).
func (s *Service) publishEvent(ctx context.Context, topic string, payload any) error {
	if s.publisher == nil {
		return nil
	}
	if p, ok := payload.(queue.RecordingPipelinePayload); ok {
		if p.RequestID == "" {
			p.RequestID = ctxmeta.GetRequestID(ctx)
		}
		payload = p
	}
	if err := s.publisher.Publish(ctx, topic, payload); err != nil {
		return fmt.Errorf("failed to publish %s event: %w", topic, err)
	}
	return nil
}

// failAndLog marks a recording as failed and logs if the failure update encounters an error.
func (s *Service) failAndLog(ctx context.Context, recordingID uuid.UUID, errCode, errMsg string) {
	if failErr := s.FailRecording(ctx, recordingID, errCode, errMsg); failErr != nil {
		log.Printf("[PIPELINE WARN] recording %s: FailRecording failed: %v", recordingID.String(), failErr)
	}
}

// ProcessImport handles asynchronous downloading and extracting of remote media streams (e.g. YouTube).
func (s *Service) ProcessImport(ctx context.Context, p queue.RecordingPipelinePayload) error {
	recording, err := s.repo.FindRecordingByID(ctx, p.RecordingID)
	if err != nil {
		return fmt.Errorf("failed to find recording: %w", err)
	}

	// Update status to EXTRACTING and emit progress
	if err := s.repo.UpdateRecordingStatus(ctx, recording.ID, models.RecordingStatusExtracting, nil, nil); err != nil {
		return fmt.Errorf("failed to update recording status: %w", err)
	}
	s.publishProgress(recording.ID, models.RecordingStatusExtracting, nil, nil)

	targetURL := strings.TrimSpace(p.URL)
	if targetURL == "" {
		targetURL = resolveSourceURL(recording)
	}
	if targetURL == "" {
		errMsg := "no remote media URL provided for import"
		s.failAndLog(ctx, recording.ID, models.ErrCodeImportFetchFailed, errMsg)
		return errors.New(errMsg)
	}

	if _, err := ssrf.ValidateURL(ctx, targetURL); err != nil {
		errMsg := fmt.Sprintf("remote media URL failed security validation: %v", err)
		s.failAndLog(ctx, recording.ID, models.ErrCodeImportFetchFailed, errMsg)
		return errors.New(errMsg)
	}

	if s.mediaLinkExtractor == nil {
		errMsg := "media link extractor is not configured"
		s.failAndLog(ctx, recording.ID, models.ErrCodeImportFetchFailed, errMsg)
		return errors.New(errMsg)
	}

	fallbackLinkMB := s.cfg.DefaultMaxLinkImportSizeMB
	if fallbackLinkMB <= 0 {
		fallbackLinkMB = constants.DefaultMaxLinkImportSizeMB
	}
	effectiveMaxBytes := int64(fallbackLinkMB) * 1024 * 1024

	importCtx, cancel := context.WithTimeout(ctx, 15*time.Minute)
	defer cancel()
	importCtx = WithMaxAudioSizeBytes(importCtx, effectiveMaxBytes)

	var (
		extracted      *dtos.ExtractedAudio
		localKeyframes []dtos.ExtractedKeyframe
	)
	if videoExt, ok := s.mediaLinkExtractor.(VideoMediaLinkExtractor); ok {
		extractOpts := dtos.KeyframeExtractionOptions{
			SceneThreshold:     0.25,
			MinIntervalSeconds: 5.0,
			MaxFramesPerHour:   60,
			TargetWidth:        1280,
		}
		media, mErr := videoExt.ExtractMedia(importCtx, targetURL, extractOpts)
		if mErr != nil {
			err = mErr
		} else if media != nil {
			extracted = media.Audio
			localKeyframes = media.Keyframes
		}
	} else {
		extracted, err = s.mediaLinkExtractor.ExtractAudio(importCtx, targetURL)
	}
	if err == nil && extracted == nil {
		err = ErrExtractionFailed
	}
	if err != nil {
		errCode := models.ErrCodeImportFetchFailed
		var errMsg string
		if errors.Is(err, ErrMediaAccessDenied) || strings.Contains(strings.ToLower(err.Error()), "access denied") || strings.Contains(strings.ToLower(err.Error()), "permission") || strings.Contains(strings.ToLower(err.Error()), "private") {
			errCode = models.ErrCodeGDriveAccessDenied
			errMsg = "Google Drive file is private or requires access permission. Please set link sharing to 'Anyone with the link' and retry."
		} else if errors.Is(err, ErrUnsupportedMedia) || strings.Contains(strings.ToLower(err.Error()), "unsupported media") || strings.Contains(strings.ToLower(err.Error()), "audio extractor is not configured") {
			errCode = models.ErrCodeUnsupportedMediaType
			errMsg = "The provided media link points to an unsupported or invalid media format."
		} else {
			errMsg = fmt.Sprintf("media import failed: %v", err)
		}
		s.failAndLog(ctx, recording.ID, errCode, errMsg)
		return fmt.Errorf("media import failed: %w", err)
	}
	defer extracted.Close()

	if extracted.SizeBytes > effectiveMaxBytes {
		errMsg := fmt.Sprintf("extracted audio exceeds maximum allowed size (%d bytes)", effectiveMaxBytes)
		s.failAndLog(ctx, recording.ID, models.ErrCodeImportFetchFailed, errMsg)
		return errors.New(errMsg)
	}

	bucket := s.cfg.S3BucketName
	destAudioKey := fmt.Sprintf("%s/%s/audio.mp3", constants.StoragePrefixRecordings, recording.ID.String())
	uploadErr := s.storage.Upload(importCtx, bucket, destAudioKey, extracted.Stream, extracted.SizeBytes, "audio/mpeg")
	if uploadErr != nil {
		s.failAndLog(ctx, recording.ID, models.ErrCodeImportFetchFailed, fmt.Sprintf("failed to upload extracted audio: %v", uploadErr))
		return fmt.Errorf("failed to upload extracted audio: %w", uploadErr)
	}

	if err := s.repo.UpdateRecordingAudioURL(ctx, recording.ID, destAudioKey, extracted.DurationSeconds, extracted.SizeBytes); err != nil {
		s.failAndLog(ctx, recording.ID, models.ErrCodeImportFetchFailed, fmt.Sprintf("failed to update audio url: %v", err))
		return fmt.Errorf("failed to update audio url: %w", err)
	}

	// Update title with extracted title if default
	if extracted.Title != "" && (recording.Title == "" || strings.HasPrefix(recording.Title, "Media Import") || strings.HasPrefix(recording.Title, "YouTube (") || strings.HasPrefix(recording.Title, "YouTube Video") || strings.HasPrefix(recording.Title, "Google Drive (")) {
		recording.Title = extracted.Title
		_ = s.repo.UpdateRecording(ctx, recording)
	}

	// Upload any pre-extracted local keyframes (e.g. from temporary 720p YouTube/GDrive video)
	var keyframePaths []string
	for idx, kf := range localKeyframes {
		if len(kf.ImageBytes) == 0 {
			continue
		}
		seqOrder := kf.SequenceOrder
		if seqOrder <= 0 {
			seqOrder = idx + 1
		}
		mimeType := kf.MimeType
		if mimeType == "" {
			mimeType = "image/jpeg"
		}
		destKey := fmt.Sprintf("%s/%s/keyframes/%04d_%.2f.jpg", constants.StoragePrefixRecordings, recording.ID.String(), seqOrder, kf.TimestampSeconds)
		if upErr := s.storage.Upload(importCtx, bucket, destKey, bytes.NewReader(kf.ImageBytes), int64(len(kf.ImageBytes)), mimeType); upErr != nil {
			log.Printf("[PIPELINE WARN] recording %s: failed to upload pre-extracted keyframe %d: %v", recording.ID.String(), seqOrder, upErr)
			continue
		}
		keyframePaths = append(keyframePaths, destKey)
	}

	// Dispatch next stage: TRANSCRIBE
	nextPayload := p
	nextPayload.AudioPath = destAudioKey
	nextPayload.KeyframePaths = keyframePaths
	nextPayload.Stage = models.RecordingStatusTranscribing
	return s.publishEvent(ctx, constants.TopicRecordingTranscribe, nextPayload)
}

// ProcessExtraction handles the audio extraction stage of the recording pipeline.
func (s *Service) ProcessExtraction(ctx context.Context, p queue.RecordingPipelinePayload) error {
	recording, err := s.repo.FindRecordingByID(ctx, p.RecordingID)
	if err != nil {
		return fmt.Errorf("failed to find recording: %w", err)
	}

	// Update status to EXTRACTING
	if err := s.repo.UpdateRecordingStatus(ctx, recording.ID, models.RecordingStatusExtracting, nil, nil); err != nil {
		return fmt.Errorf("failed to update recording status: %w", err)
	}
	s.publishProgress(recording.ID, models.RecordingStatusExtracting, nil, nil)

	bucket := s.cfg.S3BucketName

	sourceKey := p.SourcePath
	if sourceKey == "" && recording.AudioURL != nil {
		sourceKey = *recording.AudioURL
	}
	if sourceKey == "" {
		errMsg := "no source file path available for extraction"
		s.failAndLog(ctx, recording.ID, models.ErrCodeExtractionFailed, errMsg)
		return errors.New(errMsg)
	}

	reader, err := s.storage.Download(ctx, bucket, sourceKey)
	if err != nil {
		s.failAndLog(ctx, recording.ID, models.ErrCodeExtractionFailed, fmt.Sprintf("failed to download source media: %v", err))
		return fmt.Errorf("failed to download source media: %w", err)
	}
	defer reader.Close()

	if s.audioExtractor == nil {
		errMsg := "audio extractor is not configured"
		s.failAndLog(ctx, recording.ID, models.ErrCodeExtractionFailed, errMsg)
		return errors.New(errMsg)
	}

	extracted, err := s.audioExtractor.ExtractMonoAudio(ctx, reader, recording.OriginalFilename)
	if err != nil {
		s.failAndLog(ctx, recording.ID, models.ErrCodeExtractionFailed, fmt.Sprintf("audio extraction failed: %v", err))
		return fmt.Errorf("audio extraction failed: %w", err)
	}
	defer extracted.Reader.Close()

	destAudioKey := fmt.Sprintf("%s/%s/audio.mp3", constants.StoragePrefixRecordings, recording.ID.String())
	if err := s.storage.Upload(ctx, bucket, destAudioKey, extracted.Reader, extracted.SizeBytes, "audio/mpeg"); err != nil {
		s.failAndLog(ctx, recording.ID, models.ErrCodeExtractionFailed, fmt.Sprintf("failed to upload extracted audio: %v", err))
		return fmt.Errorf("failed to upload extracted audio: %w", err)
	}

	sizeToUpdate := recording.FileSizeBytes
	if sizeToUpdate <= 0 {
		sizeToUpdate = extracted.SizeBytes
	}
	if err := s.repo.UpdateRecordingAudioURL(ctx, recording.ID, destAudioKey, extracted.DurationSeconds, sizeToUpdate); err != nil {
		s.failAndLog(ctx, recording.ID, models.ErrCodeExtractionFailed, fmt.Sprintf("failed to update audio url: %v", err))
		return fmt.Errorf("failed to update audio url: %w", err)
	}

	// Dispatch next stage: TRANSCRIBE
	nextPayload := p
	nextPayload.AudioPath = destAudioKey
	nextPayload.Stage = models.RecordingStatusTranscribing
	// Dispatching the next stage gates pipeline progression; surface a failure so the
	// worker nacks and retries extraction (which is local/cheap and idempotent).
	return s.publishEvent(ctx, constants.TopicRecordingTranscribe, nextPayload)
}

const maxAttachedDocumentContextRunes = 12000

// ProcessDocumentExtraction downloads an uploaded document from storage, extracts clean text
// (with OCR/Vision fallback for scanned PDFs on authenticated uploads), persists TranscriptSegment
// rows, and dispatches summarization and vector indexing.
func (s *Service) ProcessDocumentExtraction(ctx context.Context, p queue.RecordingPipelinePayload) error {
	recording, err := s.repo.FindRecordingByID(ctx, p.RecordingID)
	if err != nil {
		return fmt.Errorf("failed to find recording: %w", err)
	}

	if err := s.repo.UpdateRecordingStatus(ctx, recording.ID, models.RecordingStatusExtracting, nil, nil); err != nil {
		return fmt.Errorf("failed to update recording status: %w", err)
	}
	s.publishProgress(recording.ID, models.RecordingStatusExtracting, nil, nil)

	sourceKey := resolveDocumentSourceKey(p, recording)
	if sourceKey == "" {
		errMsg := "no source document path available for extraction"
		s.failAndLog(ctx, recording.ID, constants.ErrCodeDocumentExtractionFail, errMsg)
		return errors.New(errMsg)
	}

	if s.storage == nil {
		errMsg := "storage provider is not configured"
		s.failAndLog(ctx, recording.ID, constants.ErrCodeDocumentExtractionFail, errMsg)
		return errors.New(errMsg)
	}

	tmpDir, err := os.MkdirTemp("", "doc-extract-*")
	if err != nil {
		s.failAndLog(ctx, recording.ID, constants.ErrCodeDocumentExtractionFail, fmt.Sprintf("failed to prepare temp dir: %v", err))
		return fmt.Errorf("failed to prepare temp dir: %w", err)
	}
	defer os.RemoveAll(tmpDir)

	localPath, err := s.downloadDocumentToTempDir(ctx, sourceKey, recording.OriginalFilename, tmpDir)
	if err != nil {
		s.failAndLog(ctx, recording.ID, constants.ErrCodeDocumentExtractionFail, fmt.Sprintf("failed to download source document: %v", err))
		return fmt.Errorf("failed to download source document: %w", err)
	}

	mimeType := resolveDocumentMimeType(p, recording)
	isGuest := p.IsGuest || recording.IsGuest

	extracted, err := s.ExtractDocument(ctx, localPath, recording.OriginalFilename, mimeType, isGuest)
	if err != nil {
		errCode, errMsg := classifyDocumentExtractionError(err)
		s.failAndLog(ctx, recording.ID, errCode, errMsg)
		return err
	}

	if extracted != nil && extracted.VisionPagesAnalyzed > 0 {
		visionModel := extracted.VisionModel
		if visionModel == "" {
			visionModel = strings.TrimSpace(s.cfg.LLMVisionModel)
		}
		if visionModel == "" {
			visionModel = s.cfg.LLMModel
		}
		s.RecordAIUsageAsync(dtos.AIUsageRecordInput{
			UserID:      recording.UserID,
			WorkspaceID: recording.WorkspaceID,
			RecordingID: &recording.ID,
			ServiceType: constants.AIServiceTypeVision.String(),
			ModelName:   visionModel,
			Metadata: map[string]interface{}{
				"document_pages_analyzed": extracted.VisionPagesAnalyzed,
			},
		})
	}

	if extracted == nil || len(extracted.Sections) == 0 {
		errMsg := "document contains no extractable text"
		s.failAndLog(ctx, recording.ID, constants.ErrCodeDocumentExtractionFail, errMsg)
		return errors.New(errMsg)
	}

	if err := s.repo.DeleteTranscriptSegmentsByRecordingID(ctx, recording.ID); err != nil {
		errMsg := fmt.Sprintf("failed to clean up document segments: %v", err)
		s.failAndLog(ctx, recording.ID, constants.ErrCodeDocumentExtractionFail, errMsg)
		return fmt.Errorf("failed to clean up document segments: %w", err)
	}

	segments := make([]models.TranscriptSegment, 0, len(extracted.Sections))
	for i, sec := range extracted.Sections {
		label := strings.TrimSpace(sec.Label)
		if label == "" {
			label = "Document"
		}
		segments = append(segments, models.TranscriptSegment{
			RecordingID:   recording.ID,
			SpeakerLabel:  label,
			SpeakerName:   label,
			StartTime:     0,
			EndTime:       0,
			Text:          sec.Text,
			WordsData:     json.RawMessage("[]"),
			SequenceOrder: i + 1,
		})
	}

	if err := s.repo.SaveTranscriptSegments(ctx, segments); err != nil {
		errMsg := fmt.Sprintf("failed to save extracted document segments: %v", err)
		s.failAndLog(ctx, recording.ID, constants.ErrCodeDocumentExtractionFail, errMsg)
		return fmt.Errorf("failed to save extracted document segments: %w", err)
	}

	if err := s.repo.UpdateRecordingStatus(ctx, recording.ID, models.RecordingStatusSummarizing, nil, nil); err != nil {
		return fmt.Errorf("failed to update recording status to summarizing: %w", err)
	}
	s.publishProgress(recording.ID, models.RecordingStatusSummarizing, nil, nil)

	nextPayload := p
	nextPayload.ItemType = constants.RecordingItemTypeDocument
	nextPayload.Stage = models.RecordingStatusSummarizing
	for _, topic := range []string{
		constants.TopicRecordingSummarize,
		constants.TopicRecordingIndex,
	} {
		if pubErr := s.publishEvent(ctx, topic, nextPayload); pubErr != nil {
			return pubErr
		}
	}
	return nil
}

func resolveDocumentSourceKey(p queue.RecordingPipelinePayload, recording *models.Recording) string {
	if strings.TrimSpace(p.SourcePath) != "" {
		return strings.TrimSpace(p.SourcePath)
	}
	if recording != nil && recording.SourceMediaURL != nil && strings.TrimSpace(*recording.SourceMediaURL) != "" {
		return strings.TrimSpace(*recording.SourceMediaURL)
	}
	if recording != nil && recording.AudioURL != nil && strings.TrimSpace(*recording.AudioURL) != "" {
		return strings.TrimSpace(*recording.AudioURL)
	}
	return ""
}

func resolveDocumentMimeType(p queue.RecordingPipelinePayload, recording *models.Recording) string {
	if strings.TrimSpace(p.MimeType) != "" {
		return strings.TrimSpace(p.MimeType)
	}
	if recording != nil && recording.MimeType != nil {
		return strings.TrimSpace(*recording.MimeType)
	}
	return ""
}

func classifyDocumentExtractionError(err error) (string, string) {
	if errors.Is(err, constants.ErrPDFScannedNotSupported) {
		return constants.ErrCodePDFScannedNotSupported, constants.ErrPDFScannedNotSupported.Message
	}
	if errors.Is(err, constants.ErrUnsupportedDocumentType) {
		return constants.ErrCodeUnsupportedDocumentType, constants.ErrUnsupportedDocumentType.Message
	}
	return constants.ErrCodeDocumentExtractionFail, fmt.Sprintf("document extraction failed: %v", err)
}

func (s *Service) downloadDocumentToTempDir(ctx context.Context, sourceKey, originalFilename, tmpDir string) (string, error) {
	reader, err := s.storage.Download(ctx, s.cfg.S3BucketName, sourceKey)
	if err != nil {
		return "", err
	}
	defer reader.Close()

	ext := strings.ToLower(filepath.Ext(originalFilename))
	if ext == "" {
		ext = strings.ToLower(filepath.Ext(sourceKey))
	}
	localPath := filepath.Join(tmpDir, "source"+ext)
	outFile, err := os.Create(localPath)
	if err != nil {
		return "", err
	}
	if _, err := io.Copy(outFile, reader); err != nil {
		_ = outFile.Close()
		return "", err
	}
	if err := outFile.Close(); err != nil {
		return "", err
	}
	return localPath, nil
}

// defaultASRPromptVocabularyID provides a curated technical, corporate, and software engineering lexicon in Indonesian
// to prime the speech recognition engine's beam-search, preventing phonetic drifts and hallucinations.
const defaultASRPromptVocabularyID = "Rapat kerja teknologi, software engineering, product development, data pipeline, sprint checkpoint, deployment. " +
	"Istilah: S3, AWS, MinIO, ClickHouse, Parquet, Kafka, PostgreSQL, Redis, RabbitMQ, Docker, Kubernetes, ArgoCD, CronJob, GitLab, GitHub, " +
	"PR, MR, Merge Request, Pull Request, SDK, API, endpoint, front-end, back-end, iOS, Android, GA4, Google Analytics, Firebase, BigQuery, " +
	"JSON, HTTP, Notion, Jira, Slack, CI/CD, staging, production, Telkomsel, NBS, bug, issue, blocker, PIC."

// defaultASRPromptVocabularyEN provides a matching English technical lexicon for English speech contexts.
const defaultASRPromptVocabularyEN = "Technology meeting, software engineering, product development, data pipeline, sprint checkpoint, deployment. " +
	"Terms: S3, AWS, MinIO, ClickHouse, Parquet, Kafka, PostgreSQL, Redis, RabbitMQ, Docker, Kubernetes, ArgoCD, CronJob, GitLab, GitHub, " +
	"PR, MR, Merge Request, Pull Request, SDK, API, endpoint, front-end, back-end, iOS, Android, GA4, Google Analytics, Firebase, BigQuery, " +
	"JSON, HTTP, Notion, Jira, Slack, CI/CD, staging, production, Telkomsel, NBS, bug, issue, blocker, PIC."

func resolveSTTSourceLanguage(p queue.RecordingPipelinePayload, recording *models.Recording) string {
	src := strings.TrimSpace(p.SourceLanguage)
	if src != "" && !strings.EqualFold(src, constants.LanguageAuto) {
		return src
	}
	if recording != nil && recording.DetectedLanguage != nil {
		detected := strings.TrimSpace(*recording.DetectedLanguage)
		if detected != "" && !strings.EqualFold(detected, constants.LanguageAuto) {
			return detected
		}
	}
	return ""
}

func resolveSummaryOutputLanguage(outputLang string, detectedLang *string, fallbackLang string) string {
	trimmed := strings.TrimSpace(outputLang)
	if trimmed != "" && !strings.EqualFold(trimmed, constants.LanguageAuto) {
		return trimmed
	}
	if detectedLang != nil {
		detected := strings.TrimSpace(*detectedLang)
		if detected != "" && !strings.EqualFold(detected, constants.LanguageAuto) {
			return detected
		}
	}
	fb := strings.TrimSpace(fallbackLang)
	if fb != "" && !strings.EqualFold(fb, constants.LanguageAuto) {
		return fb
	}
	return constants.DefaultOutputLanguage
}

func buildContextualSTTPrompt(title string, lang string) string {
	var sb strings.Builder
	cleanTitle := strings.TrimSpace(title)
	isEnglish := strings.HasPrefix(strings.ToLower(strings.TrimSpace(lang)), "en")

	if cleanTitle != "" {
		if isEnglish {
			sb.WriteString("Topic: ")
		} else {
			sb.WriteString("Topik: ")
		}
		sb.WriteString(cleanTitle)
		sb.WriteString(". ")
	}

	if isEnglish {
		sb.WriteString(defaultASRPromptVocabularyEN)
	} else {
		sb.WriteString(defaultASRPromptVocabularyID)
	}
	return sb.String()
}

// ProcessTranscription handles the speech-to-text diarization stage.
func (s *Service) ProcessTranscription(ctx context.Context, p queue.RecordingPipelinePayload) error {
	recording, err := s.repo.FindRecordingByID(ctx, p.RecordingID)
	if err != nil {
		return fmt.Errorf("failed to find recording: %w", err)
	}

	if err := s.repo.UpdateRecordingStatus(ctx, recording.ID, models.RecordingStatusTranscribing, nil, nil); err != nil {
		return fmt.Errorf("failed to update recording status: %w", err)
	}
	s.publishProgress(recording.ID, models.RecordingStatusTranscribing, nil, nil)

	bucket := s.cfg.S3BucketName

	audioKey := p.AudioPath
	if audioKey == "" && recording.AudioURL != nil {
		audioKey = *recording.AudioURL
	}
	if audioKey == "" {
		errMsg := "no audio file available for transcription"
		s.failAndLog(ctx, recording.ID, models.ErrCodeTranscriptionFail, errMsg)
		return errors.New(errMsg)
	}

	audioReader, err := s.storage.Download(ctx, bucket, audioKey)
	if err != nil {
		s.failAndLog(ctx, recording.ID, models.ErrCodeTranscriptionFail, fmt.Sprintf("failed to download audio: %v", err))
		return fmt.Errorf("failed to download audio: %w", err)
	}
	defer audioReader.Close()

	if s.stt == nil {
		errMsg := "stt provider is not configured"
		s.failAndLog(ctx, recording.ID, models.ErrCodeTranscriptionFail, errMsg)
		return errors.New(errMsg)
	}

	sttLang := resolveSTTSourceLanguage(p, recording)

	heartbeatStop := make(chan struct{})
	heartbeatDone := make(chan struct{})
	go func() {
		defer close(heartbeatDone)
		ticker := time.NewTicker(30 * time.Second)
		defer ticker.Stop()
		tick := 0
		for {
			select {
			case <-heartbeatStop:
				return
			case <-ctx.Done():
				return
			case <-ticker.C:
				tick++
				prog := 10 + (tick % 20)
				s.publishCustomProgress(recording.ID, models.RecordingStatusTranscribing, "TRANSCRIBING", prog)
				_ = s.repo.UpdateRecordingStatus(ctx, recording.ID, models.RecordingStatusTranscribing, nil, nil)
				log.Printf("[PIPELINE HEARTBEAT] recording %s: transcription in progress (tick %d, prog %d%%)", recording.ID.String(), tick, prog)
			}
		}
	}()

	sttOpts := dtos.STTOptions{
		Language:      sttLang,
		AudioDuration: recording.DurationSeconds,
		Prompt:        buildContextualSTTPrompt(recording.Title, sttLang),
	}

	sttStart := time.Now()
	sttResult, err := s.TranscribeAudioAdaptive(ctx, audioReader, recording.DurationSeconds, sttOpts, recording.ID)
	sttLatencyMs := int(time.Since(sttStart).Milliseconds())
	close(heartbeatStop)
	<-heartbeatDone
	if err != nil {
		s.failAndLog(ctx, recording.ID, models.ErrCodeTranscriptionFail, fmt.Sprintf("stt transcription failed: %v", err))
		return fmt.Errorf("stt transcription failed: %w", err)
	}

	if sttResult == nil || (len(sttResult.Segments) == 0 && strings.TrimSpace(sttResult.Text) == "") {
		return s.handleNoSpeechTranscription(ctx, recording, p, audioKey)
	}

	durationToSave := sttResult.Duration
	if durationToSave <= 0 && recording.DurationSeconds > 0 {
		durationToSave = recording.DurationSeconds
	}
	if durationToSave <= 0 && len(sttResult.Segments) > 0 {
		durationToSave = sttResult.Segments[len(sttResult.Segments)-1].End
	}

	// Record AI execution usage for STT transcription
	s.RecordAIUsageAsync(dtos.AIUsageRecordInput{
		UserID:       recording.UserID,
		WorkspaceID:  recording.WorkspaceID,
		RecordingID:  &recording.ID,
		ServiceType:  constants.AIServiceTypeSTT.String(),
		ModelName:    s.cfg.STTModel,
		AudioSeconds: durationToSave,
		LatencyMs:    sttLatencyMs,
	})

	// Record separate Diarization usage if acoustic diarizer produced segments
	if len(sttResult.DiarizedSegments) > 0 {
		s.RecordAIUsageAsync(dtos.AIUsageRecordInput{
			UserID:       recording.UserID,
			WorkspaceID:  recording.WorkspaceID,
			RecordingID:  &recording.ID,
			ServiceType:  constants.AIServiceTypeDiarization.String(),
			ModelName:    s.cfg.STTDiarizeModel,
			AudioSeconds: durationToSave,
			LatencyMs:    sttLatencyMs,
		})
	}

	// Idempotent cleanup before saving segments
	if err := s.repo.DeleteTranscriptSegmentsByRecordingID(ctx, recording.ID); err != nil {
		errMsg := fmt.Sprintf("failed to clean up transcript segments: %v", err)
		s.failAndLog(ctx, recording.ID, models.ErrCodeTranscriptionFail, errMsg)
		return fmt.Errorf("failed to clean up transcript segments: %w", err)
	}

	// Pre-filter: remove pure music/non-speech/empty segments and stutter loops
	sttResult.Segments = sttalign.FilterHallucinationsAndNoise(sttResult.Segments)

	// Ensure acoustic alignment and compound dialogue turn splitting if structured diarized segments are present.
	if len(sttResult.DiarizedSegments) > 0 {
		sttResult.Segments = sttalign.AlignSegments(sttResult.Segments, sttResult.DiarizedSegments)
	} else if len(sttResult.Segments) > 0 {
		// Single-model STT mode: no separate acoustic diarizer.
		// Perform compound dialogue turn splitting directly without fabricating false acoustic overlap.
		var splitSegs []dtos.SegmentResult
		for _, seg := range sttResult.Segments {
			turns := sttalign.SplitCompoundDialogue(seg, nil)
			if len(turns) > 1 {
				splitSegs = append(splitSegs, turns...)
			} else {
				splitSegs = append(splitSegs, seg)
			}
		}
		sttResult.Segments = splitSegs
	}

	// 1. Build and persist baseline transcript segments immediately so downstream stages
	// and UI have access to raw acoustic segments even if subsequent LLM processing fails or times out.
	modelSegments := s.buildModelTranscriptSegments(recording.ID, sttResult.Segments, sttResult.Text, durationToSave)
	if len(modelSegments) > 0 {
		if err := s.repo.SaveTranscriptSegments(ctx, modelSegments); err != nil {
			s.failAndLog(ctx, recording.ID, models.ErrCodeTranscriptionFail, fmt.Sprintf("failed to save baseline transcript segments: %v", err))
			return fmt.Errorf("failed to save baseline transcript segments: %w", err)
		}
	}

	// 2. Diarization & Refinement:
	// If native acoustic speaker labels are present from STT, preserve them to avoid
	// unnecessary speaker re-clustering, while still allowing text refinement and role discovery.
	shouldRunRefinement := len(sttResult.Segments) > 0 && s.llm != nil
	if shouldRunRefinement {
		s.publishCustomProgress(recording.ID, models.RecordingStatusTranscribing, "TRANSCRIBING", 35)
		if HasNativeSpeakerLabels(sttResult.Segments) {
			log.Printf("[PIPELINE] recording %s: smart diarization bypass active (native acoustic speaker labels locked)", recording.ID.String())
			for i := range sttResult.Segments {
				if sttResult.Segments[i].SpeakerLabel != "" && sttResult.Segments[i].AcousticSpeaker == "" {
					sttResult.Segments[i].AcousticSpeaker = sttResult.Segments[i].SpeakerLabel
				}
			}
		}
		sttResult.Segments = s.diarizeAndCorrectSegmentsWithLLM(ctx, sttResult.Segments, sttResult.DiarizedText, sttResult.DiarizedSegments, recording.AnalyticsData, recording.ID)
		refinedSegments := s.buildModelTranscriptSegments(recording.ID, sttResult.Segments, sttResult.Text, durationToSave)
		if len(refinedSegments) > 0 {
			if err := s.repo.ReplaceTranscriptSegments(ctx, recording.ID, refinedSegments); err != nil {
				log.Printf("[PIPELINE WARN] recording %s: failed to atomically replace with refined transcript segments: %v", recording.ID.String(), err)
			} else {
				modelSegments = refinedSegments
			}
		}
	}

	rawLang := strings.TrimSpace(sttResult.Language)
	detectedLang := strutil.NormalizeLanguageCode(rawLang, "")
	if detectedLang == "" {
		detectedLang = strutil.DetectLanguage(sttResult.Text, constants.DefaultOutputLanguage)
	}
	if detectedLang == "" {
		detectedLang = constants.DefaultOutputLanguage
	}

	if err := s.repo.UpdateRecordingDurationAndLanguage(ctx, recording.ID, durationToSave, detectedLang); err != nil {
		log.Printf("[PIPELINE WARN] recording %s: failed to update duration and language: %v", recording.ID.String(), err)
	}

	// Dispatch dedicated visual intelligence stage (which handles visual extraction + downstream fan-out)
	nextPayload := buildVisualStagePayload(recording, p, audioKey)
	if err := s.publishEvent(ctx, constants.TopicRecordingVisual, nextPayload); err != nil {
		log.Printf("[PIPELINE ERROR] recording %s: %v", p.RecordingID.String(), err)
	}

	return nil
}

func (s *Service) handleNoSpeechTranscription(ctx context.Context, recording *models.Recording, p queue.RecordingPipelinePayload, audioKey string) error {
	if !isVideoRecordingForFallback(recording, p) {
		errMsg := "No speech detected in audio recording"
		s.failAndLog(ctx, recording.ID, models.ErrCodeNoSpeechDetected, errMsg)
		return errors.New(errMsg)
	}
	log.Printf("[PIPELINE INFO] recording %s: silent video detected (0 speech); dispatching %s for visual fallback", recording.ID.String(), constants.TopicRecordingVisual)
	nextPayload := buildVisualStagePayload(recording, p, audioKey)
	if pubErr := s.publishEvent(ctx, constants.TopicRecordingVisual, nextPayload); pubErr != nil {
		log.Printf("[PIPELINE ERROR] recording %s: %v", p.RecordingID.String(), pubErr)
		return pubErr
	}
	return nil
}

func isVideoRecordingForFallback(recording *models.Recording, p queue.RecordingPipelinePayload) bool {
	if len(p.KeyframePaths) > 0 {
		return true
	}
	sourcePath := p.SourcePath
	if sourcePath == "" && recording != nil && recording.SourceMediaURL != nil {
		sourcePath = *recording.SourceMediaURL
	}
	filename := ""
	if recording != nil {
		filename = recording.OriginalFilename
	}
	return isVideoMedia(sourcePath, filename)
}

func buildVisualStagePayload(recording *models.Recording, p queue.RecordingPipelinePayload, audioKey string) queue.RecordingPipelinePayload {
	nextPayload := p
	if nextPayload.AudioPath == "" {
		nextPayload.AudioPath = audioKey
	}
	if nextPayload.SourcePath == "" && recording != nil && recording.SourceMediaURL != nil {
		nextPayload.SourcePath = *recording.SourceMediaURL
	}
	return nextPayload
}

// ProcessSummarization executes the active template prompt against transcript segments to generate structured notes.
func (s *Service) ProcessSummarization(ctx context.Context, p queue.RecordingPipelinePayload) error {
	recording, err := s.repo.FindRecordingByID(ctx, p.RecordingID)
	if err != nil {
		return fmt.Errorf("failed to find recording: %w", err)
	}

	if err := s.repo.UpdateRecordingStatus(ctx, recording.ID, models.RecordingStatusSummarizing, nil, nil); err != nil {
		return fmt.Errorf("failed to update recording status: %w", err)
	}
	s.publishProgress(recording.ID, models.RecordingStatusSummarizing, nil, nil)

	// Retrieve template
	templateKey := strings.ToUpper(strings.TrimSpace(recording.SelectedTemplate))
	if templateKey == "" {
		templateKey = constants.TemplateKeyGeneral
	}
	template, err := s.repo.FindTemplateByCategoryKey(ctx, templateKey)
	if err != nil || template == nil {
		var fallbackErr error
		template, fallbackErr = s.repo.FindTemplateByCategoryKey(ctx, constants.TemplateKeyGeneral)
		if fallbackErr != nil && !errors.Is(fallbackErr, gorm.ErrRecordNotFound) {
			log.Printf("[PIPELINE WARN] recording %s: failed to load general template fallback: %v", recording.ID.String(), fallbackErr)
		}
	}

	segments, err := s.repo.ListTranscriptSegmentsByRecordingID(ctx, recording.ID)
	if err != nil {
		return fmt.Errorf("failed to list transcript segments: %w", err)
	}
	keyframes, kfErr := s.repo.ListVideoKeyframesByRecordingID(ctx, recording.ID)
	if kfErr != nil && !errors.Is(kfErr, gorm.ErrRecordNotFound) {
		return fmt.Errorf("failed to list video keyframes: %w", kfErr)
	}
	if len(segments) == 0 && len(keyframes) == 0 {
		errMsg := "cannot summarize recording with empty transcript"
		s.failAndLog(ctx, recording.ID, models.ErrCodeSummarizationFail, errMsg)
		return errors.New(errMsg)
	}

	// Build prompt from transcript segments or visual keyframes fallback for silent videos
	var transcriptBody string
	if len(segments) > 0 {
		transcriptBody = formatSegmentsForSummary(recording.ItemType, segments)
	} else {
		transcriptBody = buildVisualTranscriptFallback(keyframes)
	}

	if recording.ItemType == constants.RecordingItemTypeRecording {
		transcriptBody = s.appendAttachedDocumentContext(ctx, recording.ID, transcriptBody)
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

	targetLang := resolveSummaryOutputLanguage(recording.OutputLanguage, recording.DetectedLanguage, p.Language)
	targetAudience := strings.TrimSpace(p.TargetAudience)

	var visualCueViews []templates.VisualCueView
	for _, kf := range keyframes {
		visualCueViews = append(visualCueViews, templates.VisualCueView{
			TimestampFormatted: FormatTimestamp(kf.TimestampSeconds),
			CueType:            kf.CueType,
			Title:              kf.Title,
			ExtractedText:      kf.ExtractedText,
			VisualSummary:      kf.VisualSummary,
		})
	}

	var schema map[string]interface{}
	if template != nil && len(template.OutputSchema) > 0 {
		schema = map[string]interface{}(template.OutputSchema)
	} else {
		schema = templates.DefaultSchemaForTemplate(templateKey)
	}

	if s.llm == nil {
		errMsg := "llm provider is not configured"
		s.failAndLog(ctx, recording.ID, models.ErrCodeSummarizationFail, errMsg)
		return errors.New(errMsg)
	}

	structuredRes, lastErr := s.generateStructuredSummary(
		ctx,
		recording.ID,
		systemPrompt,
		transcriptBody,
		targetLang,
		"",
		targetAudience,
		visualCueViews,
		schema,
	)
	if lastErr != nil {
		if errors.Is(lastErr, context.Canceled) || errors.Is(lastErr, context.DeadlineExceeded) {
			s.failAndLog(context.Background(), recording.ID, models.ErrCodeSummarizationFail, fmt.Sprintf("llm generation cancelled: %v", lastErr))
			return lastErr
		}
		s.failAndLog(ctx, recording.ID, models.ErrCodeSummarizationFail, fmt.Sprintf("llm generation failed: %v", lastErr))
		return fmt.Errorf("llm generation failed: %w", lastErr)
	}
	if structuredRes == nil {
		errMsg := "llm generated empty structured response"
		s.failAndLog(ctx, recording.ID, models.ErrCodeSummarizationFail, errMsg)
		return errors.New(errMsg)
	}

	// Deactivate older summaries for this recording
	if err := s.repo.DeactivatePreviousSummaries(ctx, recording.ID); err != nil {
		log.Printf("[PIPELINE WARN] recording %s: failed to deactivate previous summaries: %v", recording.ID.String(), err)
	}

	structMap, cleanedJSON, err := jsonutil.UnmarshalMapLenient(structuredRes.RawJSON)
	if err != nil {
		log.Printf("[PIPELINE WARN] recording %s: failed to unmarshal structured summary JSON: %v", recording.ID.String(), err)
	}

	markdownContent := AssembleStructuredMarkdown(structMap, cleanedJSON)

	summary := models.Summary{
		RecordingID:      recording.ID,
		TemplateCategory: templateKey,
		Version:          1,
		IsActive:         true,
		StructuredData:   models.JSONMap(structMap),
		MarkdownContent:  markdownContent,
	}

	if err := s.repo.CreateSummary(ctx, &summary); err != nil {
		s.failAndLog(ctx, recording.ID, models.ErrCodeSummarizationFail, fmt.Sprintf("failed to save summary: %v", err))
		return fmt.Errorf("failed to save summary: %w", err)
	}

	// Check if all core tasks are finished to mark COMPLETED
	if _, err := s.CheckAndCompleteRecording(ctx, recording.ID); err != nil {
		log.Printf("[PIPELINE ERROR] recording %s: failed to complete recording after summary: %v", recording.ID.String(), err)
		return fmt.Errorf("failed to check and complete recording: %w", err)
	}
	return nil
}

// ProcessIndexing chunks transcript segments and generates pgvector embeddings for RAG retrieval.
func (s *Service) ProcessIndexing(ctx context.Context, p queue.RecordingPipelinePayload) error {
	recording, err := s.repo.FindRecordingByID(ctx, p.RecordingID)
	if err != nil {
		return fmt.Errorf("failed to find recording: %w", err)
	}

	if err := s.repo.UpdateRecordingStatus(ctx, recording.ID, models.RecordingStatusIndexing, nil, nil); err != nil {
		return fmt.Errorf("failed to update recording status: %w", err)
	}
	s.publishProgress(recording.ID, models.RecordingStatusIndexing, nil, nil)

	segments, err := s.repo.ListTranscriptSegmentsByRecordingID(ctx, recording.ID)
	if err != nil {
		return fmt.Errorf("failed to list transcript segments: %w", err)
	}
	keyframes, kfErr := s.repo.ListVideoKeyframesByRecordingID(ctx, recording.ID)
	if kfErr != nil && !errors.Is(kfErr, gorm.ErrRecordNotFound) {
		return fmt.Errorf("failed to list video keyframes for indexing: %w", kfErr)
	}
	if len(segments) == 0 && len(keyframes) == 0 {
		errMsg := "cannot index recording with empty transcript"
		s.failAndLog(ctx, recording.ID, models.ErrCodeIndexingFail, errMsg)
		return errors.New(errMsg)
	}

	chunkCfg := DefaultChunkerConfig()
	if s.cfg.RAGChunkTokens > 0 {
		chunkCfg.MaxTokens = s.cfg.RAGChunkTokens
	}
	if s.cfg.RAGChunkOverlapTokens > 0 {
		chunkCfg.OverlapTokens = s.cfg.RAGChunkOverlapTokens
	}

	var chunks []dtos.TranscriptChunkData
	if len(segments) > 0 {
		chunks = ChunkModelSegments(segments, chunkCfg)
	}

	// Index visual keyframe contexts into vector store for multimodal RAG retrieval (and silent video fallback)
	if len(keyframes) > 0 {
		chunks = append(chunks, buildVisualKeyframeChunks(keyframes, len(chunks))...)
	}
	if len(chunks) == 0 {
		errMsg := "chunking produced 0 chunks"
		s.failAndLog(ctx, recording.ID, models.ErrCodeIndexingFail, errMsg)
		return errors.New(errMsg)
	}

	chunkTexts := make([]string, len(chunks))
	for i, c := range chunks {
		chunkTexts[i] = c.Content
	}

	if s.embedding == nil {
		errMsg := "embedding provider is not configured"
		s.failAndLog(ctx, recording.ID, models.ErrCodeIndexingFail, errMsg)
		return errors.New(errMsg)
	}

	embStart := time.Now()
	embeddings, err := s.embedding.CreateEmbeddings(ctx, chunkTexts)
	embLatencyMs := int(time.Since(embStart).Milliseconds())
	if err != nil {
		s.failAndLog(ctx, recording.ID, models.ErrCodeIndexingFail, fmt.Sprintf("embedding generation failed: %v", err))
		return fmt.Errorf("embedding generation failed: %w", err)
	}

	// Record AI embedding token consumption
	embTokens := 0
	for _, ct := range chunkTexts {
		embTokens += EstimateTokens(ct)
	}
	s.RecordAIUsageAsync(dtos.AIUsageRecordInput{
		UserID:       recording.UserID,
		WorkspaceID:  recording.WorkspaceID,
		RecordingID:  &recording.ID,
		ServiceType:  constants.AIServiceTypeEmbedding.String(),
		ModelName:    s.cfg.EmbeddingModel,
		PromptTokens: embTokens,
		TotalTokens:  embTokens,
		LatencyMs:    embLatencyMs,
	})

	// Idempotent cleanup before inserting
	if err := s.repo.DeleteTranscriptChunksByRecordingID(ctx, recording.ID); err != nil {
		errMsg := fmt.Sprintf("failed to clean up transcript chunks: %v", err)
		s.failAndLog(ctx, recording.ID, models.ErrCodeIndexingFail, errMsg)
		return fmt.Errorf("failed to clean up transcript chunks: %w", err)
	}

	var modelChunks []models.TranscriptChunk
	for i, c := range chunks {
		var vec models.Vector
		if i < len(embeddings) {
			vec = models.Vector(embeddings[i])
		}
		modelChunks = append(modelChunks, models.TranscriptChunk{
			RecordingID: recording.ID,
			ChunkIndex:  c.ChunkIndex,
			Content:     c.Content,
			StartTime:   c.StartTime,
			EndTime:     c.EndTime,
			Embedding:   vec,
		})
	}

	if err := s.repo.SaveTranscriptChunks(ctx, modelChunks); err != nil {
		s.failAndLog(ctx, recording.ID, models.ErrCodeIndexingFail, fmt.Sprintf("failed to save transcript chunks: %v", err))
		return fmt.Errorf("failed to save transcript chunks: %w", err)
	}

	// Check if all core tasks are finished to mark COMPLETED
	if _, err := s.CheckAndCompleteRecording(ctx, recording.ID); err != nil {
		log.Printf("[PIPELINE ERROR] recording %s: failed to complete recording after indexing: %v", recording.ID.String(), err)
		return fmt.Errorf("failed to check and complete recording: %w", err)
	}
	return nil
}

// ProcessAnalytics calculates speaker talk-time distribution and speaking share metrics.
func (s *Service) ProcessAnalytics(ctx context.Context, p queue.RecordingPipelinePayload) error {
	recording, err := s.repo.FindRecordingByID(ctx, p.RecordingID)
	if err != nil {
		return fmt.Errorf("failed to find recording: %w", err)
	}

	segments, err := s.repo.ListTranscriptSegmentsByRecordingID(ctx, recording.ID)
	if err != nil || len(segments) == 0 {
		return nil
	}

	speakerMap := make(map[string]*dtos.SpeakerAnalytics)
	var totalDuration float64
	var totalWords int

	for _, seg := range segments {
		dur := seg.EndTime - seg.StartTime
		if dur < 0 {
			dur = 0
		}
		words := len(strings.Fields(seg.Text))

		totalDuration += dur
		totalWords += words

		stat, ok := speakerMap[seg.SpeakerName]
		if !ok {
			stat = &dtos.SpeakerAnalytics{Name: seg.SpeakerName}
			speakerMap[seg.SpeakerName] = stat
		}
		stat.TotalSeconds += dur
		stat.WordCount += words
	}

	var speakers []dtos.SpeakerAnalytics
	for _, stat := range speakerMap {
		if totalDuration > 0 {
			stat.SharePercent = (stat.TotalSeconds / totalDuration) * 100.0
		}
		speakers = append(speakers, *stat)
	}

	analyticsData := models.JSONMap{
		"total_duration_seconds": totalDuration,
		"total_words":            totalWords,
		"speakers":               speakers,
	}

	if err := s.repo.UpdateRecordingAnalytics(ctx, recording.ID, analyticsData); err != nil {
		log.Printf("[PIPELINE ERROR] recording %s: failed to update analytics: %v", recording.ID.String(), err)
		return fmt.Errorf("failed to update recording analytics: %w", err)
	}
	if _, err := s.CheckAndCompleteRecording(ctx, recording.ID); err != nil {
		log.Printf("[PIPELINE WARN] recording %s: failed to complete recording after analytics: %v", recording.ID.String(), err)
	}
	return nil
}

// ProcessChapterization generates navigational chapters and key moment highlights.
func (s *Service) ProcessChapterization(ctx context.Context, p queue.RecordingPipelinePayload) error {
	recording, err := s.repo.FindRecordingByID(ctx, p.RecordingID)
	if err != nil {
		return fmt.Errorf("failed to find recording: %w", err)
	}

	segments, err := s.repo.ListTranscriptSegmentsByRecordingID(ctx, recording.ID)
	if err != nil {
		return nil
	}
	if len(segments) == 0 {
		keyframes, kfErr := s.repo.ListVideoKeyframesByRecordingID(ctx, recording.ID)
		if kfErr != nil || len(keyframes) == 0 {
			return nil
		}
		if err := s.chapterizeFromKeyframes(ctx, recording.ID, keyframes); err != nil {
			return err
		}
		if _, err := s.CheckAndCompleteRecording(ctx, recording.ID); err != nil {
			log.Printf("[PIPELINE WARN] recording %s: failed to complete recording after visual chapterization: %v", recording.ID.String(), err)
		}
		return nil
	}

	// Group segments into logical chapters (e.g. per 5-10 minutes or significant topic boundaries)
	var chapters []models.Chapter
	const chapterInterval = 300.0 // 5 minutes

	var currentChapter *models.Chapter
	var chapterIndex int

	for _, seg := range segments {
		if currentChapter == nil || seg.StartTime >= currentChapter.EndTime {
			chapterIndex++
			start := seg.StartTime
			end := start + chapterInterval
			if currentChapter != nil && end <= currentChapter.EndTime {
				end = currentChapter.EndTime + chapterInterval
			}

			titlePreview := seg.Text
			if len(titlePreview) > 40 {
				titlePreview = titlePreview[:40] + "..."
			}

			chap := models.Chapter{
				RecordingID:   recording.ID,
				Title:         fmt.Sprintf("Chapter %d: %s", chapterIndex, strings.TrimSpace(titlePreview)),
				StartTime:     start,
				EndTime:       end,
				Summary:       seg.Text,
				SequenceOrder: chapterIndex,
			}
			chapters = append(chapters, chap)
			currentChapter = &chapters[len(chapters)-1]
		} else {
			if seg.EndTime > currentChapter.EndTime {
				currentChapter.EndTime = seg.EndTime
			}
			if len(currentChapter.Summary) < 300 {
				currentChapter.Summary += " " + seg.Text
			}
		}
	}

	if len(chapters) > 0 {
		if err := s.repo.DeleteChaptersByRecordingID(ctx, recording.ID); err != nil {
			log.Printf("[PIPELINE WARN] recording %s: failed to clean up chapters: %v", recording.ID.String(), err)
		}
		if err := s.repo.SaveChapters(ctx, chapters); err != nil {
			log.Printf("[PIPELINE ERROR] recording %s: failed to save chapters: %v", recording.ID.String(), err)
			return fmt.Errorf("failed to save chapters: %w", err)
		}
	}

	// Generate candidate highlights from first and key segments
	var highlights []models.Highlight
	for i, seg := range segments {
		if i == 0 || (i%5 == 0 && len(highlights) < 5) {
			title := seg.Text
			if len(title) > 50 {
				title = title[:50] + "..."
			}
			highlights = append(highlights, models.Highlight{
				RecordingID: recording.ID,
				StartTime:   seg.StartTime,
				EndTime:     seg.EndTime,
				Title:       &title,
				Source:      constants.HighlightSourceAI,
			})
		}
	}

	if len(highlights) > 0 {
		if err := s.repo.DeleteHighlightsByRecordingID(ctx, recording.ID); err != nil {
			log.Printf("[PIPELINE WARN] recording %s: failed to clean up highlights: %v", recording.ID.String(), err)
		}
		if err := s.repo.SaveHighlights(ctx, highlights); err != nil {
			log.Printf("[PIPELINE ERROR] recording %s: failed to save highlights: %v", recording.ID.String(), err)
			return fmt.Errorf("failed to save highlights: %w", err)
		}
	}

	if _, err := s.CheckAndCompleteRecording(ctx, recording.ID); err != nil {
		log.Printf("[PIPELINE WARN] recording %s: failed to complete recording after chapterization: %v", recording.ID.String(), err)
	}
	return nil
}

// CheckAndCompleteRecording verifies if all mandatory core tasks are done and transitions state to COMPLETED.
func (s *Service) CheckAndCompleteRecording(ctx context.Context, recordingID uuid.UUID) (bool, error) {
	summary, err := s.repo.FindActiveSummaryByRecordingID(ctx, recordingID)
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return false, fmt.Errorf("failed to check active summary: %w", err)
	}
	chunks, err := s.repo.ListTranscriptChunksByRecordingID(ctx, recordingID)
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return false, fmt.Errorf("failed to check transcript chunks: %w", err)
	}

	// Both summary and vector indexing are mandatory for completion
	if summary == nil || len(chunks) == 0 {
		return false, nil
	}

	recording, err := s.repo.FindRecordingByID(ctx, recordingID)
	if err != nil {
		return false, err
	}

	if recording.Status == models.RecordingStatusCompleted {
		return true, nil
	}

	if err := s.repo.UpdateRecordingStatus(ctx, recordingID, models.RecordingStatusCompleted, nil, nil); err != nil {
		return false, err
	}
	s.publishProgress(recordingID, models.RecordingStatusCompleted, nil, nil)

	// Create user notification if tied to registered user
	if recording.UserID != nil {
		notifTitle := "Recording Processed"
		notifMsg := fmt.Sprintf("Your recording '%s' has been transcribed and summarized successfully.", recording.Title)
		if recording.ItemType == constants.RecordingItemTypeDocument {
			notifTitle = "Document Processed"
			notifMsg = fmt.Sprintf("Your document '%s' has been extracted and summarized successfully.", recording.Title)
		}
		notif := models.Notification{
			UserID:      recording.UserID,
			RecordingID: &recordingID,
			Title:       notifTitle,
			Message:     notifMsg,
			Type:        constants.NotificationTypeRecordingCompleted,
			IsRead:      false,
		}
		if err := s.repo.CreateNotification(ctx, &notif); err != nil {
			log.Printf("[PIPELINE WARN] recording %s: failed to create completion notification: %v", recordingID.String(), err)
		}
	}

	// Publish completed domain event (best-effort terminal notification).
	if err := s.publishEvent(ctx, constants.TopicRecordingCompleted, queue.RecordingPipelinePayload{
		RecordingID: recordingID,
		Stage:       models.RecordingStatusCompleted,
	}); err != nil {
		log.Printf("[PIPELINE ERROR] recording %s: %v", recordingID.String(), err)
	}

	log.Printf("[PIPELINE] Recording %s marked as COMPLETED", recordingID.String())
	return true, nil
}

// RetryRecording executes Smart State Recovery: resumes pipeline from failed stage without re-uploading file.
func (s *Service) RetryRecording(ctx context.Context, recordingID uuid.UUID) (*queue.RecordingPipelinePayload, error) {
	recording, err := s.repo.FindRecordingByID(ctx, recordingID)
	if err != nil {
		return nil, fmt.Errorf("failed to find recording: %w", err)
	}

	return s.ResumeRecordingPipeline(ctx, recording)
}

// ResumeRecordingPipeline executes Smart State Recovery using an already-loaded recording model.
func (s *Service) ResumeRecordingPipeline(ctx context.Context, recording *models.Recording) (*queue.RecordingPipelinePayload, error) {
	if recording.Status != models.RecordingStatusFailed {
		return nil, constants.ErrInvalidRetryState
	}

	// Check existing assets to resume at exact failing point
	segments, err := s.repo.ListTranscriptSegmentsByRecordingID(ctx, recording.ID)
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, fmt.Errorf("failed to check existing transcript segments: %w", err)
	}
	summary, err := s.repo.FindActiveSummaryByRecordingID(ctx, recording.ID)
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, fmt.Errorf("failed to check existing active summary: %w", err)
	}
	chunks, err := s.repo.ListTranscriptChunksByRecordingID(ctx, recording.ID)
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, fmt.Errorf("failed to check existing transcript chunks: %w", err)
	}

	p := queue.RecordingPipelinePayload{
		RecordingID: recording.ID,
		Template:    recording.SelectedTemplate,
		Language:    recording.OutputLanguage,
		ItemType:    recording.ItemType,
		IsGuest:     recording.IsGuest,
	}
	if recording.SourceMediaURL != nil && *recording.SourceMediaURL != "" {
		p.SourcePath = *recording.SourceMediaURL
	}
	if recording.MimeType != nil && *recording.MimeType != "" {
		p.MimeType = *recording.MimeType
	}

	if recording.ItemType == constants.RecordingItemTypeDocument {
		return s.resumeDocumentPipeline(ctx, recording, p, segments, summary, chunks)
	}

	// 1. If audio not yet extracted
	if recording.AudioURL == nil || *recording.AudioURL == "" {
		if recording.SourceType == constants.RecordingSourceTypeLink {
			sourceURL := resolveSourceURL(recording)
			if sourceURL == "" {
				errMsg := "remote media URL unavailable for retry, please re-import the media link"
				s.failAndLog(ctx, recording.ID, models.ErrCodeImportFetchFailed, errMsg)
				return nil, errors.New(errMsg)
			}
			p.URL = sourceURL
			p.Stage = models.RecordingStatusExtracting
			p.Status = models.RecordingStatusQueued
			if err := s.repo.UpdateRecordingStatus(ctx, recording.ID, models.RecordingStatusQueued, nil, nil); err != nil {
				return nil, fmt.Errorf("failed to update recording status to queued: %w", err)
			}
			s.publishProgress(recording.ID, models.RecordingStatusQueued, nil, nil)
			if err := s.publishEvent(ctx, constants.TopicRecordingImport, p); err != nil {
				log.Printf("[PIPELINE ERROR] recording %s: %v", recording.ID.String(), err)
			}
			return &p, nil
		}

		p.Stage = models.RecordingStatusExtracting
		p.Status = models.RecordingStatusQueued
		if err := s.repo.UpdateRecordingStatus(ctx, recording.ID, models.RecordingStatusQueued, nil, nil); err != nil {
			return nil, fmt.Errorf("failed to update recording status to queued: %w", err)
		}
		s.publishProgress(recording.ID, models.RecordingStatusQueued, nil, nil)
		if err := s.publishEvent(ctx, constants.TopicRecordingUploaded, p); err != nil {
			log.Printf("[PIPELINE ERROR] recording %s: %v", recording.ID.String(), err)
		}
		return &p, nil
	}

	p.AudioPath = *recording.AudioURL

	// 2. If audio exists but no transcripts: only skip transcription when visual stage already completed (silent video).
	if len(segments) == 0 {
		keyframes, kfErr := s.repo.ListVideoKeyframesByRecordingID(ctx, recording.ID)
		if kfErr != nil && !errors.Is(kfErr, gorm.ErrRecordNotFound) {
			return nil, fmt.Errorf("failed to check existing video keyframes: %w", kfErr)
		}
		visualCompleted := isVisualStatusCompleted(recording.AnalyticsData)
		if len(keyframes) == 0 || !visualCompleted {
			p.Stage = models.RecordingStatusTranscribing
			p.Status = models.RecordingStatusQueued
			if err := s.repo.UpdateRecordingStatus(ctx, recording.ID, models.RecordingStatusQueued, nil, nil); err != nil {
				return nil, fmt.Errorf("failed to update recording status to queued: %w", err)
			}
			s.publishProgress(recording.ID, models.RecordingStatusQueued, nil, nil)
			if err := s.publishEvent(ctx, constants.TopicRecordingTranscribe, p); err != nil {
				log.Printf("[PIPELINE ERROR] recording %s: %v", recording.ID.String(), err)
			}
			return &p, nil
		}
	}

	// 3. If transcripts exist, run fan-out for missing summary or indexing
	p.Stage = models.RecordingStatusTranscribing
	p.Status = models.RecordingStatusTranscribing
	if err := s.repo.UpdateRecordingStatus(ctx, recording.ID, models.RecordingStatusTranscribing, nil, nil); err != nil {
		return nil, fmt.Errorf("failed to update recording status to transcribing: %w", err)
	}
	s.publishProgress(recording.ID, models.RecordingStatusTranscribing, nil, nil)

	if summary == nil {
		if err := s.publishEvent(ctx, constants.TopicRecordingSummarize, p); err != nil {
			log.Printf("[PIPELINE ERROR] recording %s: %v", recording.ID.String(), err)
		}
	}
	if len(chunks) == 0 {
		if err := s.publishEvent(ctx, constants.TopicRecordingIndex, p); err != nil {
			log.Printf("[PIPELINE ERROR] recording %s: %v", recording.ID.String(), err)
		}
	}

	if summary != nil && len(chunks) > 0 {
		if _, err := s.CheckAndCompleteRecording(ctx, recording.ID); err != nil {
			log.Printf("[PIPELINE WARN] recording %s: failed to complete recording on resume: %v", recording.ID.String(), err)
		}
	}

	return &p, nil
}

func formatSegmentsForSummary(itemType string, segments []models.TranscriptSegment) string {
	var sb strings.Builder
	isDocument := itemType == constants.RecordingItemTypeDocument
	for _, seg := range segments {
		if isDocument {
			label := strings.TrimSpace(seg.SpeakerName)
			if label == "" {
				label = strings.TrimSpace(seg.SpeakerLabel)
			}
			if label != "" {
				sb.WriteString(fmt.Sprintf("[%s]\n%s\n\n", label, seg.Text))
			} else {
				sb.WriteString(seg.Text)
				sb.WriteString("\n\n")
			}
			continue
		}
		startStr := FormatTimestamp(seg.StartTime)
		endStr := FormatTimestamp(seg.EndTime)
		sb.WriteString(fmt.Sprintf("[%s - %s] %s: %s\n", startStr, endStr, seg.SpeakerName, seg.Text))
	}
	return sb.String()
}

func (s *Service) appendAttachedDocumentContext(ctx context.Context, recordingID uuid.UUID, transcriptBody string) string {
	if s.repo == nil {
		return transcriptBody
	}
	attachedDocs, err := s.repo.ListAttachedDocumentTexts(ctx, recordingID)
	if err != nil {
		log.Printf("[PIPELINE WARN] recording %s: failed to load attached document texts: %v", recordingID.String(), err)
		return transcriptBody
	}
	if len(attachedDocs) == 0 {
		return transcriptBody
	}

	var sb strings.Builder
	sb.WriteString(transcriptBody)
	sb.WriteString("\n---\nSupplementary Reference Documents:\n")

	remainingBudget := maxAttachedDocumentContextRunes
	for _, doc := range attachedDocs {
		if remainingBudget <= 0 {
			break
		}
		cleanText := strings.TrimSpace(doc.Text)
		if cleanText == "" {
			continue
		}
		title := strings.TrimSpace(doc.Title)
		if title == "" {
			title = "Attached Document"
		}

		header := fmt.Sprintf("\n[Document: %s]\n", title)
		sb.WriteString(header)

		runes := []rune(cleanText)
		if len(runes) > remainingBudget {
			sb.WriteString(string(runes[:remainingBudget]))
			sb.WriteString("\n... [truncated]\n")
			break
		}
		sb.WriteString(cleanText)
		sb.WriteString("\n")
		remainingBudget -= len(runes)
	}

	return sb.String()
}

func (s *Service) resumeDocumentPipeline(
	ctx context.Context,
	recording *models.Recording,
	p queue.RecordingPipelinePayload,
	segments []models.TranscriptSegment,
	summary *models.Summary,
	chunks []models.TranscriptChunk,
) (*queue.RecordingPipelinePayload, error) {
	if len(segments) == 0 {
		p.Stage = models.RecordingStatusExtracting
		p.Status = models.RecordingStatusQueued
		if err := s.repo.UpdateRecordingStatus(ctx, recording.ID, models.RecordingStatusQueued, nil, nil); err != nil {
			return nil, fmt.Errorf("failed to update document status to queued: %w", err)
		}
		s.publishProgress(recording.ID, models.RecordingStatusQueued, nil, nil)
		if err := s.publishEvent(ctx, constants.TopicDocumentExtract, p); err != nil {
			log.Printf("[PIPELINE ERROR] recording %s: %v", recording.ID.String(), err)
		}
		return &p, nil
	}

	p.Stage = models.RecordingStatusSummarizing
	p.Status = models.RecordingStatusSummarizing
	if err := s.repo.UpdateRecordingStatus(ctx, recording.ID, models.RecordingStatusSummarizing, nil, nil); err != nil {
		return nil, fmt.Errorf("failed to update document status to summarizing: %w", err)
	}
	s.publishProgress(recording.ID, models.RecordingStatusSummarizing, nil, nil)

	if summary == nil {
		if err := s.publishEvent(ctx, constants.TopicRecordingSummarize, p); err != nil {
			log.Printf("[PIPELINE ERROR] recording %s: %v", recording.ID.String(), err)
		}
	}
	if len(chunks) == 0 {
		if err := s.publishEvent(ctx, constants.TopicRecordingIndex, p); err != nil {
			log.Printf("[PIPELINE ERROR] recording %s: %v", recording.ID.String(), err)
		}
	}
	if summary != nil && len(chunks) > 0 {
		if _, err := s.CheckAndCompleteRecording(ctx, recording.ID); err != nil {
			log.Printf("[PIPELINE WARN] recording %s: failed to complete document on resume: %v", recording.ID.String(), err)
		}
	}
	return &p, nil
}

// isVisualStatusCompleted reports whether visual extraction has already completed on this recording.
func isVisualStatusCompleted(analytics models.JSONMap) bool {
	if analytics == nil {
		return false
	}
	status, _ := analytics["visual_status"].(string)
	return status == models.RecordingStatusCompleted
}

// FailRecording marks recording state as FAILED with error code and description.
func (s *Service) FailRecording(ctx context.Context, recordingID uuid.UUID, errCode, errMsg string) error {
	log.Printf("[PIPELINE ERROR] Recording %s FAILED: [%s] %s", recordingID.String(), errCode, errMsg)

	cleanMsg := sanitizePipelineErrorMessage(errMsg)
	if err := s.repo.UpdateRecordingStatus(ctx, recordingID, models.RecordingStatusFailed, &errCode, &cleanMsg); err != nil {
		log.Printf("[PIPELINE ERROR] recording %s: failed to update status to FAILED in DB: %v", recordingID.String(), err)
		return err
	}
	s.publishProgress(recordingID, models.RecordingStatusFailed, &errCode, &cleanMsg)

	// Best-effort terminal failure notification.
	if err := s.publishEvent(ctx, constants.TopicRecordingFailed, queue.RecordingPipelinePayload{
		RecordingID: recordingID,
		Stage:       models.RecordingStatusFailed,
	}); err != nil {
		log.Printf("[PIPELINE ERROR] recording %s: %v", recordingID.String(), err)
	}

	return nil
}

// sanitizePipelineErrorMessage strips internal implementation details, raw third-party JSON payloads,
// and vendor model references from user-visible error messages.
func sanitizePipelineErrorMessage(errMsg string) string {
	trimmed := strings.TrimSpace(errMsg)
	lower := strings.ToLower(trimmed)

	// Detect raw JSON errors from STT/LLM APIs (e.g. {"error": {"message": "..."}})
	if strings.Contains(lower, "could not process file") || (strings.Contains(lower, "valid media file") && strings.Contains(lower, "status 400")) {
		return "Audio processing failed: the media file is corrupt, invalid, or contains no readable audio stream."
	}
	if strings.Contains(lower, "stt transcription failed") || strings.Contains(lower, "primary stt") || strings.Contains(lower, "whisper") {
		if strings.Contains(lower, "valid media") || strings.Contains(lower, "400") {
			return "Audio processing failed: the media file is corrupt, invalid, or contains no readable audio stream."
		}
		return "Speech-to-text audio transcription failed. Please try again."
	}
	if strings.Contains(lower, "media resource access denied or private") || strings.Contains(lower, "access denied") {
		return "Google Drive file is private or requires access permission. Please set link sharing to 'Anyone with the link' and retry."
	}
	if strings.Contains(lower, "llm generation failed") || strings.Contains(lower, "openrouter") || strings.Contains(lower, "anthropic") {
		return "AI summarization failed while processing transcript. Please retry."
	}

	// If error string contains raw JSON object {"error": ...}, replace with clean fallback
	if strings.Contains(trimmed, `{"error"`) || strings.Contains(trimmed, `{"message"`) {
		return "An unexpected error occurred during audio processing. Please try again."
	}

	return trimmed
}

func (s *Service) publishProgress(recordingID uuid.UUID, status string, errCode, errMsg *string) {
	if s.sseHub == nil {
		return
	}
	stage, prog := sse.MapStatusToProgress(status)
	s.sseHub.Publish(recordingID, sse.ProgressEvent{
		RecordingID:  recordingID.String(),
		Status:       status,
		Stage:        stage,
		Progress:     prog,
		ErrorCode:    errCode,
		ErrorMessage: errMsg,
		UpdatedAt:    time.Now().UTC(),
	})
}

func (s *Service) publishCustomProgress(recordingID uuid.UUID, status, stage string, progress int) {
	if s.sseHub == nil {
		return
	}
	s.sseHub.Publish(recordingID, sse.ProgressEvent{
		RecordingID: recordingID.String(),
		Status:      status,
		Stage:       stage,
		Progress:    progress,
		UpdatedAt:   time.Now().UTC(),
	})
}

// buildModelTranscriptSegments converts STT segment results or fallback text into persistence-ready TranscriptSegment models.
func (s *Service) buildModelTranscriptSegments(recordingID uuid.UUID, segments []dtos.SegmentResult, fallbackText string, fallbackDuration float64) []models.TranscriptSegment {
	var modelSegments []models.TranscriptSegment
	for _, seg := range segments {
		cleanText := strings.TrimSpace(seg.Text)
		norm := strings.ToLower(strings.Trim(cleanText, "[]() "))
		if cleanText == "" || norm == "musik" || norm == "music" || norm == "instrumental" || norm == "background music" || norm == "intro" {
			continue
		}

		wordsJSON, _ := json.Marshal(seg.Words)
		speaker := seg.SpeakerLabel
		if speaker == "" {
			speaker = constants.DefaultSpeakerLabel
		} else {
			speaker = sttalign.NormalizeSpeakerLabel(speaker)
		}
		speakerName := seg.SpeakerName
		if speakerName == "" {
			speakerName = speaker
		}
		modelSegments = append(modelSegments, models.TranscriptSegment{
			RecordingID:   recordingID,
			SpeakerLabel:  speaker,
			SpeakerName:   speakerName,
			StartTime:     seg.Start,
			EndTime:       seg.End,
			Text:          cleanText,
			WordsData:     json.RawMessage(wordsJSON),
			SequenceOrder: len(modelSegments) + 1,
		})
	}

	// If no segments provided by STT, fallback to a single segment from full text
	if len(modelSegments) == 0 && strings.TrimSpace(fallbackText) != "" {
		fallbackSeg := dtos.SegmentResult{
			Start:        0,
			End:          fallbackDuration,
			Text:         fallbackText,
			SpeakerLabel: constants.DefaultSpeakerLabel,
			SpeakerName:  constants.DefaultSpeakerLabel,
		}
		turns := sttalign.SplitCompoundDialogue(fallbackSeg, nil)
		if len(turns) > 1 {
			for idx, turn := range turns {
				modelSegments = append(modelSegments, models.TranscriptSegment{
					RecordingID:   recordingID,
					SpeakerLabel:  turn.SpeakerLabel,
					SpeakerName:   turn.SpeakerName,
					StartTime:     turn.Start,
					EndTime:       turn.End,
					Text:          turn.Text,
					WordsData:     json.RawMessage("[]"),
					SequenceOrder: idx + 1,
				})
			}
		} else {
			modelSegments = append(modelSegments, models.TranscriptSegment{
				RecordingID:   recordingID,
				SpeakerLabel:  constants.DefaultSpeakerLabel,
				SpeakerName:   constants.DefaultSpeakerLabel,
				StartTime:     0,
				EndTime:       fallbackDuration,
				Text:          fallbackText,
				WordsData:     json.RawMessage("[]"),
				SequenceOrder: 1,
			})
		}
	}

	return mergeConsecutiveSegments(modelSegments, 1.5, 20.0)
}

// needsDiarization returns true if all segments currently have empty or default speaker labels.
func (s *Service) needsDiarization(segments []dtos.SegmentResult) bool {
	for _, seg := range segments {
		lbl := strings.TrimSpace(seg.SpeakerLabel)
		if lbl != "" && lbl != constants.DefaultSpeakerLabel {
			return false
		}
	}
	return true
}

// HasNativeSpeakerLabels returns true if segments already contain acoustic or native speaker labels from the STT provider.
func HasNativeSpeakerLabels(segments []dtos.SegmentResult) bool {
	if len(segments) == 0 {
		return false
	}
	labeled := 0
	for _, seg := range segments {
		lbl := strings.TrimSpace(seg.SpeakerLabel)
		ac := strings.TrimSpace(seg.AcousticSpeaker)
		if (lbl != "" && lbl != constants.DefaultSpeakerLabel) || ac != "" {
			labeled++
		}
	}
	return labeled > len(segments)/2
}

// TranscribeAudioAdaptive slices audio on silence boundaries for parallel transcription when duration exceeds threshold.
func (s *Service) TranscribeAudioAdaptive(ctx context.Context, reader io.Reader, durationSec float64, opts dtos.STTOptions, recordingID uuid.UUID) (*dtos.TranscriptionResult, error) {
	if s.stt == nil {
		return nil, errors.New("stt provider is not configured")
	}
	if reader == nil {
		return nil, errors.New("audio reader is nil")
	}

	// Adaptive silence slicing path
	if slicer, ok := s.audioExtractor.(AudioSlicer); ok && durationSec >= constants.MinAudioDurationForChunkingSeconds {
		audioData, err := io.ReadAll(reader)
		if err != nil {
			return nil, fmt.Errorf("failed to read audio: %w", err)
		}

		chunks, sliceErr := slicer.SliceAudioOnSilence(ctx, bytes.NewReader(audioData), "audio.mp3", durationSec)
		if sliceErr == nil && len(chunks) > 1 {
			if parallelSTT, ok := s.stt.(ParallelSTTProvider); ok {
				log.Printf("[PIPELINE] recording %s: dispatching %d silence-aligned audio chunks in parallel", recordingID.String(), len(chunks))
				return parallelSTT.TranscribeChunksParallel(ctx, chunks, opts)
			}
		} else if sliceErr != nil {
			log.Printf("[PIPELINE WARN] recording %s: silence slicing failed (%v), falling back to single-pass STT", recordingID.String(), sliceErr)
		} else if len(chunks) == 1 {
			return s.stt.Transcribe(ctx, bytes.NewReader(chunks[0].Data), "audio.mp3", opts)
		}

		return s.stt.Transcribe(ctx, bytes.NewReader(audioData), "audio.mp3", opts)
	}

	// Standard single-pass transcription
	return s.stt.Transcribe(ctx, reader, "audio.mp3", opts)
}

var speakerExtractRegex = regexp.MustCompile(`(?i)(?:\[)?(Speaker\s*\d+|Pembicara\s*\d+)(?:\])?\s*:`)

// extractSpeakerLabelsFromText scans text for acoustic speaker patterns (e.g. "Speaker 0:", "Speaker 1:").
func extractSpeakerLabelsFromText(text string) []string {
	if strings.TrimSpace(text) == "" {
		return nil
	}
	matches := speakerExtractRegex.FindAllStringSubmatch(text, -1)
	seen := make(map[string]bool)
	var result []string
	for _, m := range matches {
		if len(m) > 1 {
			lbl := strings.TrimSpace(m[1])
			parts := strings.Fields(lbl)
			if len(parts) >= 2 {
				lbl = "Speaker " + parts[1]
			}
			if !seen[lbl] {
				seen[lbl] = true
				result = append(result, lbl)
			}
		}
	}
	return result
}

// defaultRosterFromSegments constructs a fallback roster when LLM roster discovery is unavailable.
func defaultRosterFromSegments(segments []dtos.SegmentResult, diarizedRef string) []dtos.SpeakerRosterItem {
	acousticSpeakers := extractSpeakerLabelsFromText(diarizedRef)
	if len(acousticSpeakers) > 0 {
		var list []dtos.SpeakerRosterItem
		for _, spk := range acousticSpeakers {
			list = append(list, dtos.SpeakerRosterItem{
				Label: spk,
				Name:  spk,
				Role:  "Speaker",
			})
		}
		return list
	}

	seenLabels := make(map[string]bool)
	var list []dtos.SpeakerRosterItem
	for _, seg := range segments {
		lbl := strings.TrimSpace(seg.SpeakerLabel)
		if lbl != "" && !seenLabels[lbl] {
			seenLabels[lbl] = true
			list = append(list, dtos.SpeakerRosterItem{
				Label: lbl,
				Name:  lbl,
				Role:  "Speaker",
			})
		}
	}
	if len(list) > 0 {
		return list
	}

	return []dtos.SpeakerRosterItem{
		{Label: "Speaker 0", Name: "Speaker 0", Role: "Speaker"},
		{Label: "Speaker 1", Name: "Speaker 1", Role: "Speaker"},
	}
}

// discoverSpeakerRoster analyzes audio foundations (acoustic reference or transcript turns)
// to discover the global cast of participants (handles 2, 3, or 10+ speakers reliably).
func (s *Service) discoverSpeakerRoster(ctx context.Context, segments []dtos.SegmentResult, diarizedRef string, externalRoster ...[]string) []dtos.SpeakerRosterItem {
	if s.llm == nil {
		return defaultRosterFromSegments(segments, diarizedRef)
	}

	systemPrompt, err := templates.DefaultSpeakerRosterSystemPrompt()
	if err != nil {
		systemPrompt = "Anda adalah AI Audio Diarization & Cast Profiler Specialist. " +
			"Identifikasi seluruh pembicara aktif dan nama asli jika disebutkan. " +
			"Keluarkan HANYA JSON array objek dengan keys 'label', 'name', dan 'role'."
	}

	var sb strings.Builder
	if diarizedRef != "" {
		sb.WriteString("REFERENSI AKUSTIK PEMBICARA:\n")
		lines := strings.Split(diarizedRef, "\n")
		maxIntroLines := 45
		if len(lines) < maxIntroLines {
			maxIntroLines = len(lines)
		}
		for i := 0; i < maxIntroLines; i++ {
			if strings.TrimSpace(lines[i]) != "" {
				sb.WriteString(lines[i] + "\n")
			}
		}
		if len(lines) > 90 {
			sb.WriteString("\n... [SAMPEL DIALOG PERTENGAHAN] ...\n")
			mid := len(lines) / 2
			for i := mid; i < mid+25 && i < len(lines); i++ {
				if strings.TrimSpace(lines[i]) != "" {
					sb.WriteString(lines[i] + "\n")
				}
			}
		}
		if len(lines) > 180 {
			sb.WriteString("\n... [SAMPEL DIALOG AKHIR] ...\n")
			late := (len(lines) * 3) / 4
			for i := late; i < late+20 && i < len(lines); i++ {
				if strings.TrimSpace(lines[i]) != "" {
					sb.WriteString(lines[i] + "\n")
				}
			}
		}
	} else if len(segments) > 0 {
		sb.WriteString("SAMPEL SEGMEN TRANSKRIP:\n")
		sampleCount := 25
		if len(segments) < sampleCount {
			sampleCount = len(segments)
		}
		for i := 0; i < sampleCount; i++ {
			sb.WriteString(fmt.Sprintf("%d: %s\n", i, segments[i].Text))
		}
		if len(segments) > 60 {
			sb.WriteString("\n... [SAMPEL PERTENGAHAN] ...\n")
			mid := len(segments) / 2
			for i := mid; i < mid+15 && i < len(segments); i++ {
				sb.WriteString(fmt.Sprintf("%d: %s\n", i, segments[i].Text))
			}
		}
	}

	if len(externalRoster) > 0 && len(externalRoster[0]) > 0 {
		sb.WriteString("\nDAFTAR PESERTA MEETING (Google Meet / Zoom / Teams):\n")
		for _, name := range externalRoster[0] {
			sb.WriteString(fmt.Sprintf("- %s\n", name))
		}
		sb.WriteString("Gunakan daftar peserta ini untuk mencocokkan identitas pembicara asli jika dibuktikan dalam percakapan. Jangan memetakan urutan peserta secara sembarangan.\n")
	}

	if sb.Len() == 0 {
		return defaultRosterFromSegments(segments, diarizedRef)
	}

	temp := 0.0
	chatRes, err := s.llm.GenerateChatResponse(ctx, systemPrompt, []dtos.ChatMessageInput{
		{Role: "user", Content: sb.String()},
	}, dtos.ChatOptions{Temperature: &temp})
	if err != nil {
		log.Printf("[PIPELINE WARN] speaker roster discovery failed: %v, using default roster", err)
		return defaultRosterFromSegments(segments, diarizedRef)
	}

	cleanJSON := cleanLLMJSONResponse(chatRes.Content)

	var items []dtos.SpeakerRosterItem
	if err := json.Unmarshal([]byte(cleanJSON), &items); err != nil {
		return defaultRosterFromSegments(segments, diarizedRef)
	}

	rosterMap := make(map[string]dtos.SpeakerRosterItem)
	for i := range items {
		items[i].Normalize()
		if items[i].Label != "" {
			rosterMap[items[i].Label] = items[i]
		}
	}

	// Guarantee acoustic reference speakers are retained in roster
	acousticSpeakers := extractSpeakerLabelsFromText(diarizedRef)
	for _, spk := range acousticSpeakers {
		if _, exists := rosterMap[spk]; !exists {
			item := dtos.SpeakerRosterItem{
				Label: spk,
				Name:  spk,
				Role:  "Participant",
			}
			rosterMap[spk] = item
			items = append(items, item)
		}
	}

	if len(items) == 0 {
		return defaultRosterFromSegments(segments, diarizedRef)
	}
	return items
}

// sliceAcousticReference extracts the most relevant portion of the diarized acoustic reference
// for a given time window [startTime, endTime] across the audio using timestamp-aligned boundaries.
func sliceAcousticReference(ref string, startTime, endTime, totalDuration float64) string {
	return sttalign.SliceAcousticReferenceByTime(nil, ref, startTime, endTime, totalDuration, 12.0)
}

// pruneGhostSpeakers filters false-positive outlier speaker spikes (e.g. noise/laughter < 1.2% total words,
// <= 3 segments) and reassigns them to adjacent primary speakers while preserving legitimate multi-speaker turns (up to 10+ speakers).
func pruneGhostSpeakers(segments []dtos.SegmentResult, rosterMap map[string]dtos.SpeakerRosterItem) []dtos.SegmentResult {
	if len(segments) == 0 {
		return segments
	}

	type spkStat struct {
		words    int
		duration float64
		count    int
	}
	stats := make(map[string]*spkStat)
	grandTotalWords := 0

	for _, seg := range segments {
		lbl := strings.TrimSpace(seg.SpeakerLabel)
		if lbl == "" {
			lbl = constants.DefaultSpeakerLabel
		}
		st, exists := stats[lbl]
		if !exists {
			st = &spkStat{}
			stats[lbl] = st
		}
		wCount := len(strings.Fields(seg.Text))
		st.words += wCount
		st.duration += (seg.End - seg.Start)
		st.count++
		grandTotalWords += wCount
	}

	// Ghost candidate detection: only applied when > 2 distinct speakers exist and total words >= 60
	ghosts := make(map[string]bool)
	if len(stats) > 2 && grandTotalWords >= 60 {
		for lbl, st := range stats {
			name := ""
			if item, ok := rosterMap[lbl]; ok {
				name = item.Name
			}
			isGeneric := isGenericSpeakerLabel(name)

			pct := float64(st.words) / float64(grandTotalWords)
			// Outlier noise spike: generic placeholder, very low word count, and at most 3 isolated segments with short total duration
			if isGeneric && (st.words < 20 || (st.words < 60 && st.duration < 5.0 && pct < 0.01)) && st.count <= 3 {
				ghosts[lbl] = true
				log.Printf("[PIPELINE INFO] Pruning ghost speaker %s (%d words, %.2fs, %.2f%%, %d segments)", lbl, st.words, st.duration, pct*100, st.count)
			}
		}
	}

	if len(ghosts) > 0 {
		reassignGhostSegments(segments, ghosts)
	}

	// Canonical name propagation from rosterMap to all segments
	for i := range segments {
		lbl := strings.TrimSpace(segments[i].SpeakerLabel)
		if item, ok := rosterMap[lbl]; ok && !isGenericSpeakerLabel(item.Name) {
			segments[i].SpeakerName = item.Name
		} else if isGenericSpeakerLabel(segments[i].SpeakerName) {
			if lbl != "" {
				segments[i].SpeakerName = lbl
			} else {
				segments[i].SpeakerName = constants.DefaultSpeakerLabel
			}
		}
	}

	return segments
}

type diarizeChunkJob struct {
	chunkIdx        int
	startIdx        int
	endIdx          int
	previousContext string
	acousticSlice   string
}

// diarizeAndCorrectSegmentsWithLLM uses an advanced 3-pass architecture:
// Pre-pass: Acoustic temporal alignment and speaker-turn splitting.
// Pass 1: Global Speaker Roster Discovery across acoustic and textual dialogue.
// Pass 2: Concurrent bounded worker-pool chunk consensus with locked roster, timestamp-aligned acoustic slicing,
//
//	and post-chunk systematic inversion detection.
//
// Pass 3: Post-processing ghost speaker pruning, canonical name propagation, and role consistency.
func (s *Service) diarizeAndCorrectSegmentsWithLLM(ctx context.Context, segments []dtos.SegmentResult, extra ...interface{}) []dtos.SegmentResult {
	if len(segments) == 0 {
		return segments
	}

	var rawRef string
	var diarizedList []dtos.SegmentResult
	var externalRoster []string
	var analyticsMap models.JSONMap
	var recordingID uuid.UUID

	for _, arg := range extra {
		switch v := arg.(type) {
		case string:
			rawRef = strings.TrimSpace(v)
		case []dtos.SegmentResult:
			diarizedList = v
		case models.JSONMap:
			analyticsMap = v
			externalRoster = extractExternalRosterFromAnalytics(v)
		case map[string]interface{}:
			analyticsMap = models.JSONMap(v)
			externalRoster = extractExternalRosterFromAnalytics(models.JSONMap(v))
		case uuid.UUID:
			recordingID = v
		}
	}

	// Pre-pass: If acoustic segments provided, perform acoustic alignment & speaker-turn splitting
	if len(diarizedList) > 0 {
		segments = sttalign.AlignSegments(segments, diarizedList)
	}

	if s.llm == nil {
		return segments
	}

	// Pass 1: Global Speaker Roster Discovery with candidate participant context
	rosterList := s.discoverSpeakerRoster(ctx, segments, rawRef, externalRoster)
	rosterMap := make(map[string]dtos.SpeakerRosterItem)
	for _, r := range rosterList {
		rosterMap[r.Label] = r
	}

	// Pre-seed roster with verified visual speaker names (keyed directly by acoustic label)
	seedRosterFromVisualSpeakers(analyticsMap, rosterMap)

	systemPrompt, err := templates.DefaultDiarizeSystemPrompt()
	if err != nil {
		systemPrompt = "Anda adalah AI Speech Consensus Engine dan Diarization Specialist. " +
			"Tentukan speaker label ('Speaker 0', 'Speaker 1'), deteksi nama pembicara, dan koreksi kata fonetik. " +
			"Keluarkan JSON array objek dengan keys 'index', 'speaker', 'speaker_name', dan 'text'."
	}

	maxSegmentsPerChunk := 25
	if len(segments) > 100 {
		maxSegmentsPerChunk = 60
	}

	totalDuration := 0.0
	if len(segments) > 0 {
		totalDuration = segments[len(segments)-1].End
	}

	diarizeTextBudget := s.resolveDiarizeChunkTextBudget(ctx)
	jobs := buildDiarizeChunkJobs(segments, diarizedList, rawRef, totalDuration, maxSegmentsPerChunk, diarizeTextBudget)

	if len(jobs) == 0 {
		return segments
	}

	chunkResults := make([][]dtos.SegmentResult, len(jobs))
	for _, job := range jobs {
		fallback := make([]dtos.SegmentResult, job.endIdx-job.startIdx)
		copy(fallback, segments[job.startIdx:job.endIdx])
		chunkResults[job.chunkIdx] = fallback
	}

	const maxWorkers = 6
	numWorkers := len(jobs)
	if numWorkers > maxWorkers {
		numWorkers = maxWorkers
	}

	jobChan := make(chan diarizeChunkJob, len(jobs))
	for _, job := range jobs {
		jobChan <- job
	}
	close(jobChan)

	var (
		wg             sync.WaitGroup
		rosterMu       sync.RWMutex
		completedCount int64
		totalJobs      = int64(len(jobs))
	)

	for w := 0; w < numWorkers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for job := range jobChan {
				if ctx.Err() != nil {
					return
				}
				res := s.processDiarizationChunk(ctx, job, segments, rosterList, &rosterMu, rosterMap, externalRoster, systemPrompt)
				chunkResults[job.chunkIdx] = res

				done := atomic.AddInt64(&completedCount, 1)
				if recordingID != uuid.Nil {
					prog := 35 + int((float64(done)/float64(totalJobs))*20.0)
					s.publishCustomProgress(recordingID, models.RecordingStatusTranscribing, "TRANSCRIBING", prog)
					if done%5 == 0 || done == totalJobs {
						_ = s.repo.UpdateRecordingStatus(ctx, recordingID, models.RecordingStatusTranscribing, nil, nil)
					}
				}
			}
		}()
	}

	wg.Wait()

	// Reassemble chunks into contiguous segments slice
	for _, job := range jobs {
		res := chunkResults[job.chunkIdx]
		for relIdx := 0; relIdx < len(res); relIdx++ {
			targetIdx := job.startIdx + relIdx
			if targetIdx < len(segments) {
				segments[targetIdx] = res[relIdx]
			}
		}
	}

	// Canonical name propagation from discovered rosterMap before Pass 3
	for i := range segments {
		lbl := segments[i].SpeakerLabel
		if isGenericSpeakerLabel(segments[i].SpeakerName) && lbl != "" {
			rosterMu.RLock()
			if item, ok := rosterMap[lbl]; ok && !isGenericSpeakerLabel(item.Name) {
				segments[i].SpeakerName = item.Name
			}
			rosterMu.RUnlock()
		}
	}

	// Pass 3: Post-processing Ghost Speaker Pruning, Canonical Name Assignment, and Role Consistency.
	segments = pruneGhostSpeakers(segments, rosterMap)
	roleConsistent := sttalign.EnforceDialogueRoleConsistency(segments)
	for i := range segments {
		// Preserve trusted acoustic diarization evidence.
		if segments[i].AcousticConfidence >= 0.70 && segments[i].AcousticSpeaker != "" {
			continue
		}
		segments[i] = roleConsistent[i]
	}
	return segments
}

func buildDiarizeChunkJobs(
	segments []dtos.SegmentResult,
	diarizedList []dtos.SegmentResult,
	rawRef string,
	totalDuration float64,
	maxSegmentsPerChunk int,
	maxRunesPerChunk int,
) []diarizeChunkJob {
	if len(segments) == 0 {
		return nil
	}
	if maxSegmentsPerChunk <= 0 {
		maxSegmentsPerChunk = 25
	}
	if maxRunesPerChunk <= 0 {
		maxRunesPerChunk = diarizeDefaultMaxTextRunes
	}

	var jobs []diarizeChunkJob
	jobIdx := 0
	for i := 0; i < len(segments); {
		end := nextDiarizeChunkEnd(segments, i, maxSegmentsPerChunk, maxRunesPerChunk)
		acousticSlice := sttalign.SliceAcousticReferenceByTime(
			diarizedList, rawRef, segments[i].Start, segments[end-1].End, totalDuration, 12.0,
		)
		jobs = append(jobs, diarizeChunkJob{
			chunkIdx:        jobIdx,
			startIdx:        i,
			endIdx:          end,
			previousContext: buildDiarizePreviousContext(segments, i),
			acousticSlice:   acousticSlice,
		})
		jobIdx++
		i = end
	}
	return jobs
}

func nextDiarizeChunkEnd(segments []dtos.SegmentResult, start int, maxSegments int, maxRunes int) int {
	end := start
	runesUsed := 0
	for end < len(segments) && (end-start) < maxSegments {
		segRunes := utf8.RuneCountInString(segments[end].Text) + 40
		if end > start && runesUsed+segRunes > maxRunes {
			break
		}
		runesUsed += segRunes
		end++
	}
	if end == start {
		return start + 1
	}
	return end
}

func buildDiarizePreviousContext(segments []dtos.SegmentResult, startIdx int) string {
	var ctxSb strings.Builder
	count := 0
	for idx := startIdx - 1; idx >= 0 && count < 3; idx-- {
		if strings.TrimSpace(segments[idx].Text) == "" {
			continue
		}
		spk := segments[idx].SpeakerLabel
		if spk == "" {
			spk = constants.DefaultSpeakerLabel
		}
		name := segments[idx].SpeakerName
		if name == "" {
			name = spk
		}
		ctxSb.WriteString(fmt.Sprintf("- Segmen %d [%s / %s]: %s\n", idx, spk, name, segments[idx].Text))
		count++
	}
	return ctxSb.String()
}

func (s *Service) processDiarizationChunk(
	ctx context.Context,
	job diarizeChunkJob,
	rawSegments []dtos.SegmentResult,
	rosterList []dtos.SpeakerRosterItem,
	rosterMu *sync.RWMutex,
	rosterMap map[string]dtos.SpeakerRosterItem,
	externalRoster []string,
	systemPrompt string,
) []dtos.SegmentResult {
	fallback := make([]dtos.SegmentResult, job.endIdx-job.startIdx)
	copy(fallback, rawSegments[job.startIdx:job.endIdx])

	var sb strings.Builder
	sb.WriteString("ROSTER PEMBICARA RESMI:\n")
	for _, r := range rosterList {
		if r.Name != "" && !isGenericSpeakerLabel(r.Name) {
			sb.WriteString(fmt.Sprintf("- %s: %s (%s)\n", r.Label, r.Name, r.Role))
		} else {
			sb.WriteString(fmt.Sprintf("- %s\n", r.Label))
		}
	}

	if job.previousContext != "" {
		sb.WriteString("\nKONTEKS GILIRAN BICARA SEBELUMNYA:\n")
		sb.WriteString(job.previousContext)
	}

	if len(externalRoster) > 0 {
		sb.WriteString("\nDAFTAR PESERTA MEETING (Google Meet / Zoom / Teams):\n")
		for _, name := range externalRoster {
			sb.WriteString(fmt.Sprintf("- %s\n", name))
		}
		sb.WriteString("Gunakan nama peserta di atas sebagai referensi nama pembicara asli jika dibuktikan dalam percakapan (misal saling menyapa atau memperkenalkan diri). JANGAN mengasumsikan urutan peserta sama dengan nomor speaker akustik.\n")
	}

	if job.acousticSlice != "" {
		sb.WriteString("\nREFERENSI AKUSTIK DEEPGRAM (RENTANG WAKTU INI):\n")
		sb.WriteString(job.acousticSlice)
	}

	sb.WriteString("\n\nSEGMEN NOMOR WHISPER (TENTUKAN SPEAKER & KOREKSI FONETIK):\n")
	hasContent := false
	for idx := job.startIdx; idx < job.endIdx; idx++ {
		txt := strings.TrimSpace(rawSegments[idx].Text)
		if txt == "" {
			continue
		}
		hasContent = true
		acSpk := rawSegments[idx].AcousticSpeaker
		if acSpk == "" {
			acSpk = rawSegments[idx].SpeakerLabel
		}

		if acSpk != "" {
			sb.WriteString(fmt.Sprintf("%d [%.2fs - %.2fs] (Acoustic: %s): %s\n", idx, rawSegments[idx].Start, rawSegments[idx].End, acSpk, txt))
		} else if rawSegments[idx].Start > 0 || rawSegments[idx].End > 0 {
			sb.WriteString(fmt.Sprintf("%d [%.2fs - %.2fs]: %s\n", idx, rawSegments[idx].Start, rawSegments[idx].End, txt))
		} else {
			sb.WriteString(fmt.Sprintf("%d: %s\n", idx, txt))
		}
	}

	if !hasContent {
		return fallback
	}

	temp := 0.0
	chatRes, err := s.llm.GenerateChatResponse(ctx, systemPrompt, []dtos.ChatMessageInput{
		{Role: "user", Content: sb.String()},
	}, dtos.ChatOptions{Temperature: &temp})
	if err != nil {
		log.Printf("[PIPELINE WARN] llm consensus chunk [%d:%d] failed: %v", job.startIdx, job.endIdx, err)
		return fallback
	}

	cleanJSON := cleanLLMJSONResponse(chatRes.Content)

	type correctedItem struct {
		Index       int    `json:"index"`
		Speaker     string `json:"speaker"`
		SpeakerName string `json:"speaker_name"`
		Text        string `json:"text"`
	}

	var items []correctedItem
	if err := json.Unmarshal([]byte(cleanJSON), &items); err != nil {
		return applyLabelMapFallback(cleanJSON, job, fallback, rosterMap, rosterMu)
	}

	hasAbsoluteIndex := false
	for _, it := range items {
		if it.Index >= job.startIdx && it.Index < job.endIdx {
			hasAbsoluteIndex = true
			break
		}
	}

	proposed := make([]dtos.SegmentResult, len(fallback))
	copy(proposed, fallback)

	for _, it := range items {
		targetIdx := it.Index
		if !hasAbsoluteIndex && job.startIdx > 0 && it.Index >= 0 && (job.startIdx+it.Index) < job.endIdx {
			targetIdx = job.startIdx + it.Index
		}

		if targetIdx < job.startIdx || targetIdx >= job.endIdx {
			continue
		}

		relIdx := targetIdx - job.startIdx
		rosterMu.RLock()
		lbl, name := sttalign.ResolveSpeakerLabelAndName(it.Speaker, it.SpeakerName, rosterMap)
		rosterMu.RUnlock()

		if sttalign.IsAcousticallyAnchored(proposed[relIdx], lbl) {
			acSpk := proposed[relIdx].AcousticSpeaker
			if acSpk == "" {
				acSpk = proposed[relIdx].SpeakerLabel
			}
			lbl = acSpk
			rosterMu.RLock()
			if item, ok := rosterMap[lbl]; ok && !isGenericSpeakerLabel(item.Name) {
				name = item.Name
			} else {
				name = lbl
			}
			rosterMu.RUnlock()
		}

		if lbl != "" {
			proposed[relIdx].SpeakerLabel = lbl
		}
		if name != "" {
			proposed[relIdx].SpeakerName = name
		}
		if strings.TrimSpace(it.Text) != "" {
			proposed[relIdx].Text = strings.TrimSpace(it.Text)
		}
	}

	correctedChunk := sttalign.DetectAndCorrectSpeakerInversion(fallback, proposed)
	for relIdx := 0; relIdx < len(correctedChunk); relIdx++ {
		seg := correctedChunk[relIdx]
		if !isGenericSpeakerLabel(seg.SpeakerName) && seg.SpeakerLabel != "" {
			rosterMu.Lock()
			curr := rosterMap[seg.SpeakerLabel]
			curr.Label = seg.SpeakerLabel
			curr.Name = seg.SpeakerName
			rosterMap[seg.SpeakerLabel] = curr
			rosterMu.Unlock()
		}
	}

	return correctedChunk
}

// isGenericSpeakerLabel returns true if the name is empty or a generic placeholder (e.g. "Speaker 0", "Pembicara 1").
func isGenericSpeakerLabel(name string) bool {
	trimmed := strings.ToLower(strings.TrimSpace(name))
	if trimmed == "" {
		return true
	}
	return strings.HasPrefix(trimmed, "speaker") || strings.HasPrefix(trimmed, "pembicara") || trimmed == "unknown"
}

// extractExternalRosterFromAnalytics extracts pre-identified meeting participants from bot webhooks or visual nametags.
func extractExternalRosterFromAnalytics(analytics models.JSONMap) []string {
	if analytics == nil {
		return nil
	}

	var names []string
	seen := make(map[string]bool)
	appendUnique := func(raw string) {
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" || seen[trimmed] || isGenericSpeakerLabel(trimmed) {
			return
		}
		names = append(names, trimmed)
		seen[trimmed] = true
	}

	if participants, ok := unmarshalAnalyticsField[[]dtos.MeetingParticipant](analytics, "meeting_participants"); ok {
		for _, p := range participants {
			appendUnique(p.Name)
		}
	}

	if visMap, ok := unmarshalAnalyticsField[map[string]string](analytics, "visual_speakers"); ok {
		keys := make([]string, 0, len(visMap))
		for k := range visMap {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			appendUnique(visMap[k])
		}
	}

	return names
}

func unmarshalAnalyticsField[T any](analytics models.JSONMap, key string) (T, bool) {
	var zero T
	raw, ok := analytics[key]
	if !ok {
		return zero, false
	}
	rawBytes, err := json.Marshal(raw)
	if err != nil {
		return zero, false
	}
	var out T
	if err := json.Unmarshal(rawBytes, &out); err != nil {
		return zero, false
	}
	return out, true
}

func reassignGhostSegments(segments []dtos.SegmentResult, ghosts map[string]bool) {
	for i := range segments {
		lbl := strings.TrimSpace(segments[i].SpeakerLabel)
		if !ghosts[lbl] {
			continue
		}
		targetLabel, targetName := findAdjacentNonGhostSpeaker(segments, ghosts, i)
		if targetLabel == "" {
			continue
		}
		segments[i].SpeakerLabel = targetLabel
		segments[i].SpeakerName = targetName
	}
}

func findAdjacentNonGhostSpeaker(segments []dtos.SegmentResult, ghosts map[string]bool, idx int) (string, string) {
	hasPrev := idx > 0 && !ghosts[segments[idx-1].SpeakerLabel]
	hasNext := idx < len(segments)-1 && !ghosts[segments[idx+1].SpeakerLabel]
	if hasPrev && hasNext && segments[idx-1].SpeakerLabel == segments[idx+1].SpeakerLabel {
		return segments[idx-1].SpeakerLabel, segments[idx-1].SpeakerName
	}
	if hasPrev {
		return segments[idx-1].SpeakerLabel, segments[idx-1].SpeakerName
	}
	if hasNext {
		return segments[idx+1].SpeakerLabel, segments[idx+1].SpeakerName
	}
	return "", ""
}

func seedRosterFromVisualSpeakers(analyticsMap models.JSONMap, rosterMap map[string]dtos.SpeakerRosterItem) {
	visMap, ok := unmarshalAnalyticsField[map[string]string](analyticsMap, "visual_speakers")
	if !ok {
		return
	}
	keys := make([]string, 0, len(visMap))
	for k := range visMap {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, lbl := range keys {
		name := strings.TrimSpace(visMap[lbl])
		if name == "" || isGenericSpeakerLabel(name) {
			continue
		}
		if existing, exists := rosterMap[lbl]; exists {
			existing.Name = name
			rosterMap[lbl] = existing
			continue
		}
		rosterMap[lbl] = dtos.SpeakerRosterItem{
			Label: lbl,
			Name:  name,
			Role:  "Participant",
		}
	}
}

func applyLabelMapFallback(
	cleanJSON string,
	job diarizeChunkJob,
	fallback []dtos.SegmentResult,
	rosterMap map[string]dtos.SpeakerRosterItem,
	rosterMu *sync.RWMutex,
) []dtos.SegmentResult {
	var labelMap map[string]string
	if err := json.Unmarshal([]byte(cleanJSON), &labelMap); err != nil {
		return fallback
	}
	out := make([]dtos.SegmentResult, len(fallback))
	copy(out, fallback)
	for idx := job.startIdx; idx < job.endIdx; idx++ {
		val, ok := labelMap[strconv.Itoa(idx)]
		if !ok {
			val, ok = labelMap[strconv.Itoa(idx-job.startIdx)]
		}
		if !ok || strings.TrimSpace(val) == "" {
			continue
		}
		rosterMu.RLock()
		lbl, name := sttalign.ResolveSpeakerLabelAndName(val, "", rosterMap)
		rosterMu.RUnlock()
		relIdx := idx - job.startIdx
		if sttalign.IsAcousticallyAnchored(out[relIdx], lbl) {
			continue
		}
		out[relIdx].SpeakerLabel = lbl
		out[relIdx].SpeakerName = name
	}
	return out
}

// mergeConsecutiveSegments combines consecutive segments spoken by the same speaker
// into a single cohesive utterance if the gap between them is within maxGapSeconds
// and total merged duration does not exceed maxDurationSeconds.
func mergeConsecutiveSegments(segments []models.TranscriptSegment, maxGapSeconds float64, maxDurationSeconds float64) []models.TranscriptSegment {
	if len(segments) <= 1 {
		return segments
	}

	var merged []models.TranscriptSegment
	current := segments[0]

	for i := 1; i < len(segments); i++ {
		next := segments[i]
		sameSpeaker := isSameSpeakerSegment(current, next)

		gap := next.StartTime - current.EndTime
		currDuration := current.EndTime - current.StartTime
		addedDuration := next.EndTime - next.StartTime

		// Merge if same speaker, duration under limit, and gap is within allowed range (or overlapping)
		if sameSpeaker && (currDuration+addedDuration <= maxDurationSeconds) && (gap <= maxGapSeconds || next.StartTime <= current.EndTime) {
			if next.EndTime > current.EndTime {
				current.EndTime = next.EndTime
			}
			current.Text = strings.TrimSpace(current.Text + " " + next.Text)
			current.WordsData = mergeWordsJSON(current.WordsData, next.WordsData)
		} else {
			merged = append(merged, current)
			current = next
		}
	}
	merged = append(merged, current)

	for i := range merged {
		merged[i].SequenceOrder = i + 1
	}
	return merged
}

// isSameSpeakerSegment checks if two segments belong to the same speaker.
// Segments with different non-empty SpeakerLabels are never considered the same speaker.
func isSameSpeakerSegment(current, next models.TranscriptSegment) bool {
	currLbl := strings.TrimSpace(current.SpeakerLabel)
	nextLbl := strings.TrimSpace(next.SpeakerLabel)
	if currLbl != "" && nextLbl != "" {
		return strings.EqualFold(currLbl, nextLbl)
	}
	currName := strings.TrimSpace(current.SpeakerName)
	nextName := strings.TrimSpace(next.SpeakerName)
	if currName != "" && nextName != "" && !isGenericSpeakerLabel(currName) && !isGenericSpeakerLabel(nextName) {
		return strings.EqualFold(currName, nextName)
	}
	return false
}

// mergeWordsJSON combines two JSON arrays of dtos.WordResult into one.
func mergeWordsJSON(w1, w2 json.RawMessage) json.RawMessage {
	var list1, list2 []dtos.WordResult
	if len(w1) > 0 {
		_ = json.Unmarshal(w1, &list1)
	}
	if len(w2) > 0 {
		_ = json.Unmarshal(w2, &list2)
	}
	combined := append(list1, list2...)
	if len(combined) == 0 {
		return json.RawMessage("[]")
	}
	res, err := json.Marshal(combined)
	if err != nil {
		return json.RawMessage("[]")
	}
	return json.RawMessage(res)
}

// resolveSourceURL attempts to extract the original source URL for a LINK recording
// from its AnalyticsData or heuristically recovers it from the media ID encoded in OriginalFilename.
func resolveSourceURL(rec *models.Recording) string {
	if rec == nil {
		return ""
	}
	if rec.AnalyticsData != nil {
		if rawURL, ok := rec.AnalyticsData["source_url"].(string); ok && strings.TrimSpace(rawURL) != "" {
			return strings.TrimSpace(rawURL)
		}
	}
	// Fallback heuristic: reconstruct from original_filename if it contains import_<mediaID>.m4a
	filename := rec.OriginalFilename
	if !strings.HasPrefix(filename, "import_") || !strings.HasSuffix(filename, ".m4a") {
		return ""
	}
	mediaID := strings.TrimSuffix(strings.TrimPrefix(filename, "import_"), ".m4a")
	if len(mediaID) == 11 {
		return fmt.Sprintf("https://www.youtube.com/watch?v=%s", mediaID)
	}
	if len(mediaID) >= 25 {
		return fmt.Sprintf("https://drive.google.com/file/d/%s/view", mediaID)
	}
	return ""
}

var (
	thinkTagRegex     = regexp.MustCompile(`(?s)<think>.*?</think>`)
	reasoningTagRegex = regexp.MustCompile(`(?s)<reasoning>.*?</reasoning>`)
	escapeTagRegex    = regexp.MustCompile(`(?s)</?escape>`)
)

// cleanLLMJSONResponse strips thinking tokens, reasoning envelopes, and markdown fences
// before extracting the raw JSON array.
func cleanLLMJSONResponse(raw string) string {
	s := strings.TrimSpace(raw)
	s = thinkTagRegex.ReplaceAllString(s, "")
	s = reasoningTagRegex.ReplaceAllString(s, "")
	s = escapeTagRegex.ReplaceAllString(s, "")
	s = strings.TrimSpace(s)

	if strings.HasPrefix(s, "```") {
		if firstNewline := strings.Index(s, "\n"); firstNewline != -1 {
			s = s[firstNewline+1:]
		}
		if lastFence := strings.LastIndex(s, "```"); lastFence != -1 {
			s = s[:lastFence]
		}
		s = strings.TrimSpace(s)
	}

	if idx := strings.Index(s, "["); idx != -1 {
		s = s[idx:]
	}
	if idx := strings.LastIndex(s, "]"); idx != -1 {
		s = s[:idx+1]
	}
	return strings.TrimSpace(s)
}
