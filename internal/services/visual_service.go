package services

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"code-base-golang/internal/constants"
	"code-base-golang/internal/dtos"
	"code-base-golang/internal/models"
	"code-base-golang/internal/queue"
)

const maxVisionConcurrency = 5

// ProcessVisualStage executes the dedicated visual intelligence pipeline stage,
// cleans up raw Direct Upload video files when audio.mp3 is already persisted,
// and fans out to downstream summarization, indexing, analytics, and chapterization.
func (s *Service) ProcessVisualStage(ctx context.Context, p queue.RecordingPipelinePayload) error {
	recording, err := s.repo.FindRecordingByID(ctx, p.RecordingID)
	if err != nil {
		return fmt.Errorf("failed to find recording: %w", err)
	}

	segments, segErr := s.repo.ListTranscriptSegmentsByRecordingID(ctx, recording.ID)
	if segErr != nil && !errors.Is(segErr, gorm.ErrRecordNotFound) {
		log.Printf("[PIPELINE WARN] recording %s: failed to list transcript segments for visual stage: %v", recording.ID.String(), segErr)
	}

	if err := s.ProcessVisualExtraction(ctx, recording, p, segments); err != nil {
		log.Printf("[PIPELINE WARN] recording %s: visual extraction error: %v", recording.ID.String(), err)
	}

	// Best-effort cleanup of raw Direct Upload video file once audio.mp3 and visual extraction are done
	s.cleanupRawSourceVideoIfReplaced(ctx, recording)

	for _, topic := range []string{
		constants.TopicRecordingSummarize,
		constants.TopicRecordingIndex,
		constants.TopicRecordingAnalytics,
		constants.TopicRecordingChapterize,
	} {
		if pubErr := s.publishEvent(ctx, topic, p); pubErr != nil {
			log.Printf("[PIPELINE ERROR] recording %s: %v", p.RecordingID.String(), pubErr)
		}
	}

	return nil
}

// cleanupRawSourceVideoIfReplaced removes the raw Direct Upload video object from S3
// after visual extraction has succeeded and extracted audio.mp3 is stored separately.
func (s *Service) cleanupRawSourceVideoIfReplaced(ctx context.Context, recording *models.Recording) {
	if s.storage == nil || recording == nil {
		return
	}
	if recording.SourceMediaURL == nil || *recording.SourceMediaURL == "" {
		return
	}
	if recording.AudioURL == nil || *recording.AudioURL == "" {
		return
	}
	if *recording.AudioURL == *recording.SourceMediaURL {
		return
	}
	if !isVideoMedia(*recording.SourceMediaURL, recording.OriginalFilename) {
		return
	}
	if recording.AnalyticsData == nil || recording.AnalyticsData["visual_status"] != models.RecordingStatusCompleted {
		return
	}
	if err := s.storage.Delete(ctx, s.cfg.S3BucketName, *recording.SourceMediaURL); err != nil {
		log.Printf("[PIPELINE WARN] recording %s: failed to delete raw source video %q: %v", recording.ID.String(), *recording.SourceMediaURL, err)
		return
	}
	log.Printf("[PIPELINE INFO] recording %s: deleted raw source video %q to save storage", recording.ID.String(), *recording.SourceMediaURL)
}

// ProcessVisualExtraction coordinates the multi-tier keyframe extraction and dual-engine cascade intelligence.
// If extraction fails or times out, it gracefully degrades to audio-only with a partial warning status.
func (s *Service) ProcessVisualExtraction(ctx context.Context, recording *models.Recording, p queue.RecordingPipelinePayload, segments []models.TranscriptSegment) error {
	if recording == nil {
		return nil
	}

	bucket := s.cfg.S3BucketName
	keyframes, preExtractedKeys, ok := s.resolveKeyframesForExtraction(ctx, recording, p, segments, bucket)
	if !ok {
		return nil
	}

	// Clean up stale S3 keyframe objects and DB rows before replacing on re-extract
	s.cleanupStaleS3Keyframes(ctx, bucket, recording.ID, preExtractedKeys)
	_ = s.repo.DeleteVideoKeyframesByRecordingID(ctx, recording.ID)

	// Upload extracted keyframes (or reuse pre-extracted S3 keys)
	s3Keys := s.persistKeyframeImages(ctx, recording.ID, bucket, keyframes, preExtractedKeys)

	// Run layout triage + bounded-parallel Vision LLM analysis
	analyses, triageState := s.analyzeKeyframesBoundedParallel(ctx, recording, keyframes, s3Keys, segments)

	var (
		modelKeyframes []models.VideoKeyframe
		validKeyframes []dtos.ExtractedKeyframe
		validAnalyses  []*dtos.KeyframeAnalysisResult
		visionLLMCalls   int
		actualVisionModel string
	)

	for idx, kf := range keyframes {
		if s3Keys[idx] == "" || analyses[idx] == nil {
			continue
		}
		analysis := analyses[idx]
		if analysis.Metadata != nil && analysis.Metadata["engine"] == "vision_llm" {
			visionLLMCalls++
			if strings.TrimSpace(analysis.Model) != "" {
				actualVisionModel = strings.TrimSpace(analysis.Model)
			}
		}

		validKeyframes = append(validKeyframes, kf)
		validAnalyses = append(validAnalyses, analysis)

		metaJSON, _ := json.Marshal(analysis.Metadata)
		seqOrder := kf.SequenceOrder
		if seqOrder <= 0 {
			seqOrder = idx + 1
		}

		modelKeyframes = append(modelKeyframes, models.VideoKeyframe{
			RecordingID:      recording.ID,
			TimestampSeconds: kf.TimestampSeconds,
			S3ImageURL:       s3Keys[idx],
			CueType:          analysis.CueType,
			Title:            analysis.Title,
			ExtractedText:    analysis.ExtractedText,
			VisualSummary:    analysis.VisualSummary,
			Metadata:         json.RawMessage(metaJSON),
			Confidence:       analysis.Confidence,
			SequenceOrder:    seqOrder,
		})
	}

	if visionLLMCalls > 0 {
		visionModel := actualVisionModel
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
				"keyframes_analyzed": visionLLMCalls,
			},
		})
	}

	if len(modelKeyframes) == 0 {
		s.recordVisualDegradation(ctx, recording, "failed to persist any analyzed keyframes")
		return nil
	}

	if err := s.repo.SaveVideoKeyframes(ctx, modelKeyframes); err != nil {
		log.Printf("[PIPELINE ERROR] recording %s: failed to save video keyframes: %v", recording.ID.String(), err)
		s.recordVisualDegradation(ctx, recording, fmt.Sprintf("database save failed: %v", err))
		return nil
	}

	// Audiovisual Active Speaker Nametag Binding & Cluster Propagation
	s.bindVisualSpeakerNames(ctx, recording.ID, validKeyframes, validAnalyses, segments, triageState.speakerMap)

	// Update recording analytics with visual completion details and extracted meeting metadata
	if recording.AnalyticsData == nil {
		recording.AnalyticsData = make(models.JSONMap)
	}
	if triageState.isMeetingUI {
		recording.AnalyticsData["meeting_platform"] = triageState.meetingPlatform
	}
	if len(triageState.speakerMap) > 0 {
		recording.AnalyticsData["visual_speakers"] = triageState.speakerMap
	}
	if len(triageState.allParticipants) > 0 {
		participantNames := make([]string, 0, len(triageState.allParticipants))
		for name := range triageState.allParticipants {
			participantNames = append(participantNames, name)
		}
		sort.Strings(participantNames)
		var participants []dtos.MeetingParticipant
		for _, name := range participantNames {
			participants = append(participants, dtos.MeetingParticipant{
				Name: name,
				Role: "Participant",
			})
		}
		recording.AnalyticsData["meeting_participants"] = participants
	}

	s.recordVisualSuccess(ctx, recording, len(modelKeyframes))
	log.Printf("[PIPELINE SUCCESS] recording %s: extracted and saved %d visual keyframes", recording.ID.String(), len(modelKeyframes))
	return nil
}

type visualTriageState struct {
	mu              sync.Mutex
	isMeetingUI     bool
	meetingPlatform string
	layoutTriaged   bool
	speakerMap      map[string]string
	speakerConf     map[string]float64
	allParticipants map[string]bool
}

func (s *Service) resolveKeyframesForExtraction(
	ctx context.Context,
	recording *models.Recording,
	p queue.RecordingPipelinePayload,
	segments []models.TranscriptSegment,
	bucket string,
) ([]dtos.ExtractedKeyframe, []string, bool) {
	// Path 1: Pre-extracted S3 keyframes (e.g. YouTube / Google Drive import)
	if len(p.KeyframePaths) > 0 {
		keyframes, validKeys := s.downloadPreExtractedKeyframes(ctx, bucket, p.KeyframePaths)
		if len(keyframes) == 0 {
			log.Printf("[PIPELINE WARN] recording %s: failed to download pre-extracted keyframes; degrading to audio only", recording.ID.String())
			s.recordVisualDegradation(ctx, recording, "failed to download pre-extracted keyframes")
			return nil, nil, false
		}
		return keyframes, validKeys, true
	}

	// Path 2: Direct Upload video extraction from S3
	sourcePath := p.SourcePath
	if sourcePath == "" && recording.SourceMediaURL != nil {
		sourcePath = *recording.SourceMediaURL
	}
	if sourcePath == "" && recording.AudioURL != nil {
		sourcePath = *recording.AudioURL
	}

	filename := recording.OriginalFilename
	if filename == "" {
		filename = filepath.Base(sourcePath)
	}

	if !isVideoMedia(sourcePath, filename) {
		log.Printf("[PIPELINE INFO] recording %s: source %q is not a video; skipping visual extraction", recording.ID.String(), filename)
		return nil, nil, false
	}

	if s.visualExtractor == nil {
		log.Printf("[PIPELINE WARN] recording %s: visual extractor not configured; degrading to audio only", recording.ID.String())
		s.recordVisualDegradation(ctx, recording, "visual extractor not configured")
		return nil, nil, false
	}

	if s.storage == nil {
		log.Printf("[PIPELINE WARN] recording %s: storage not configured; degrading to audio only", recording.ID.String())
		s.recordVisualDegradation(ctx, recording, "storage not configured")
		return nil, nil, false
	}

	videoReader, err := s.storage.Download(ctx, bucket, sourcePath)
	if err != nil {
		log.Printf("[PIPELINE WARN] recording %s: failed to download source video for visual extraction: %v", recording.ID.String(), err)
		s.recordVisualDegradation(ctx, recording, fmt.Sprintf("download source video failed: %v", err))
		return nil, nil, false
	}
	defer videoReader.Close()

	extractOpts := dtos.KeyframeExtractionOptions{
		SceneThreshold:     0.25,
		MinIntervalSeconds: 5.0,
		MaxFramesPerHour:   60,
		TargetWidth:        1280,
		AudioAnchors:       extractObjectiveSegmentAnchors(segments),
	}

	keyframes, err := s.visualExtractor.ExtractKeyframes(ctx, videoReader, filename, extractOpts)
	if err != nil {
		log.Printf("[PIPELINE WARN] recording %s: keyframe extraction failed: %v; degrading to audio only", recording.ID.String(), err)
		s.recordVisualDegradation(ctx, recording, fmt.Sprintf("keyframe extraction failed: %v", err))
		return nil, nil, false
	}

	if len(keyframes) == 0 {
		log.Printf("[PIPELINE INFO] recording %s: no visual scene changes detected; degrading to audio only", recording.ID.String())
		s.recordVisualDegradation(ctx, recording, "no visual scene changes detected")
		return nil, nil, false
	}

	return keyframes, nil, true
}

func (s *Service) downloadPreExtractedKeyframes(ctx context.Context, bucket string, keys []string) ([]dtos.ExtractedKeyframe, []string) {
	var (
		keyframes []dtos.ExtractedKeyframe
		validKeys []string
	)
	for idx, key := range keys {
		if strings.TrimSpace(key) == "" || s.storage == nil {
			continue
		}
		reader, err := s.storage.Download(ctx, bucket, key)
		if err != nil {
			log.Printf("[PIPELINE WARN] failed to download pre-extracted keyframe %q: %v", key, err)
			continue
		}
		imgBytes, readErr := io.ReadAll(reader)
		_ = reader.Close()
		if readErr != nil || len(imgBytes) == 0 {
			continue
		}
		seqOrder, ts, mimeType := parsePreExtractedKeyframeKey(key, idx)
		keyframes = append(keyframes, dtos.ExtractedKeyframe{
			SequenceOrder:    seqOrder,
			TimestampSeconds: ts,
			ImageBytes:       imgBytes,
			MimeType:         mimeType,
		})
		validKeys = append(validKeys, key)
	}
	return keyframes, validKeys
}

func parsePreExtractedKeyframeKey(key string, idx int) (int, float64, string) {
	seqOrder := idx + 1
	ts := float64(idx) * 5.0
	mimeType := "image/jpeg"
	if strings.EqualFold(filepath.Ext(key), ".webp") {
		mimeType = "image/webp"
	}

	base := strings.TrimSuffix(filepath.Base(key), filepath.Ext(key))
	parts := strings.SplitN(base, "_", 2)
	if len(parts) == 2 {
		if parsedSeq, err := strconv.Atoi(parts[0]); err == nil && parsedSeq > 0 {
			seqOrder = parsedSeq
		}
		if parsedTs, err := strconv.ParseFloat(parts[1], 64); err == nil && parsedTs >= 0 {
			ts = parsedTs
		}
	}
	return seqOrder, ts, mimeType
}

func (s *Service) cleanupStaleS3Keyframes(ctx context.Context, bucket string, recordingID uuid.UUID, keepKeys []string) {
	if s.storage == nil || s.repo == nil {
		return
	}
	existing, err := s.repo.ListVideoKeyframesByRecordingID(ctx, recordingID)
	if err != nil || len(existing) == 0 {
		return
	}
	keepSet := make(map[string]bool, len(keepKeys))
	for _, k := range keepKeys {
		keepSet[k] = true
	}
	for _, oldKf := range existing {
		if oldKf.S3ImageURL == "" || keepSet[oldKf.S3ImageURL] {
			continue
		}
		if delErr := s.storage.Delete(ctx, bucket, oldKf.S3ImageURL); delErr != nil {
			log.Printf("[PIPELINE WARN] recording %s: failed to delete stale S3 keyframe %q: %v", recordingID.String(), oldKf.S3ImageURL, delErr)
		}
	}
}

func (s *Service) persistKeyframeImages(ctx context.Context, recordingID uuid.UUID, bucket string, keyframes []dtos.ExtractedKeyframe, preExtractedKeys []string) []string {
	s3Keys := make([]string, len(keyframes))
	for idx, kf := range keyframes {
		if idx < len(preExtractedKeys) && preExtractedKeys[idx] != "" {
			s3Keys[idx] = preExtractedKeys[idx]
			continue
		}
		if s.storage == nil {
			continue
		}
		seqOrder := idx + 1
		destKey := fmt.Sprintf("%s/%s/keyframes/%04d_%.2f.jpg", constants.StoragePrefixRecordings, recordingID.String(), seqOrder, kf.TimestampSeconds)
		if err := s.storage.Upload(ctx, bucket, destKey, bytes.NewReader(kf.ImageBytes), int64(len(kf.ImageBytes)), kf.MimeType); err != nil {
			log.Printf("[PIPELINE WARN] recording %s: failed to upload keyframe %d to storage: %v", recordingID.String(), seqOrder, err)
			continue
		}
		s3Keys[idx] = destKey
	}
	return s3Keys
}

func (s *Service) analyzeKeyframesBoundedParallel(
	ctx context.Context,
	recording *models.Recording,
	keyframes []dtos.ExtractedKeyframe,
	s3Keys []string,
	segments []models.TranscriptSegment,
) ([]*dtos.KeyframeAnalysisResult, *visualTriageState) {
	state := &visualTriageState{
		meetingPlatform: constants.MeetingPlatformNone,
		speakerMap:      make(map[string]string),
		speakerConf:     make(map[string]float64),
		allParticipants: make(map[string]bool),
	}
	analyses := make([]*dtos.KeyframeAnalysisResult, len(keyframes))
	templateHint := strings.TrimSpace(recording.SelectedTemplate)

	// Phase 1: Synchronous layout triage on initial frames until a non-fallback result triages layout
	nextParallelIdx := 0
	for idx, kf := range keyframes {
		if s3Keys[idx] == "" {
			nextParallelIdx = idx + 1
			continue
		}
		analysis := s.analyzeSingleKeyframeWithState(ctx, idx, kf, segments, state, templateHint)
		analyses[idx] = analysis
		nextParallelIdx = idx + 1
		if state.layoutTriaged {
			break
		}
	}

	if nextParallelIdx >= len(keyframes) {
		return analyses, state
	}

	// Phase 2: Bounded-parallel Vision LLM analysis for remaining keyframes
	sem := make(chan struct{}, maxVisionConcurrency)
	var wg sync.WaitGroup
	for idx := nextParallelIdx; idx < len(keyframes); idx++ {
		if s3Keys[idx] == "" {
			continue
		}
		wg.Add(1)
		go func(frameIdx int, frame dtos.ExtractedKeyframe) {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
				defer func() { <-sem }()
			case <-ctx.Done():
				return
			}
			analyses[frameIdx] = s.analyzeSingleKeyframeWithState(ctx, frameIdx, frame, segments, state, templateHint)
		}(idx, keyframes[idx])
	}
	wg.Wait()

	return analyses, state
}

func (s *Service) analyzeSingleKeyframeWithState(
	ctx context.Context,
	idx int,
	kf dtos.ExtractedKeyframe,
	segments []models.TranscriptSegment,
	state *visualTriageState,
	templateHint string,
) *dtos.KeyframeAnalysisResult {
	seqOrder := kf.SequenceOrder
	if seqOrder <= 0 {
		seqOrder = idx + 1
	}

	currentSpeaker := ""
	if seg := findSegmentAtTimestamp(kf.TimestampSeconds, segments); seg != nil {
		currentSpeaker = strings.TrimSpace(seg.SpeakerLabel)
	}

	state.mu.Lock()
	isMeeting := state.isMeetingUI
	platform := state.meetingPlatform
	triaged := state.layoutTriaged
	cachedName := state.speakerMap[currentSpeaker]
	cachedConf := state.speakerConf[currentSpeaker]
	state.mu.Unlock()

	// Early-Stop per Speaker Optimization
	if isMeeting && currentSpeaker != "" && cachedConf >= 0.8 && cachedName != "" {
		return &dtos.KeyframeAnalysisResult{
			SequenceOrder:    seqOrder,
			TimestampSeconds: kf.TimestampSeconds,
			CueType:          constants.VisualCueTypeActiveSpeaker,
			ActiveSpeaker:    cachedName,
			Title:            "Active Speaker: " + cachedName,
			VisualSummary:    fmt.Sprintf("Active speaker %s continuing speech turn", cachedName),
			Confidence:       cachedConf,
			Metadata: map[string]interface{}{
				"engine": "early_stop_cached",
			},
		}
	}

	meetingPrompt := ""
	if isMeeting {
		meetingPrompt = fmt.Sprintf("Analyze meeting frame (%s). Identify active speaker tile with blue outline, audio waves, or green/purple border, and read nametag. If screenshare dominates and tiles are too small/blurry, leave active_speaker empty.", platform)
	} else if !triaged {
		meetingPrompt = "Analyze this frame for meeting UI layout. Identify whether it is a video meeting interface, the meeting platform, visible speaker tiles, and the active speaker tile using visual indicators such as blue outlines, audio waves, or colored borders. Read visible nametags. If screenshare dominates and tiles are too small or blurry, leave active_speaker empty."
	}

	analysis := s.analyzeKeyframeCascade(ctx, kf, meetingPrompt, templateHint)
	if analysis == nil {
		return nil
	}

	state.mu.Lock()
	defer state.mu.Unlock()

	if !state.layoutTriaged && (analysis.Metadata == nil || analysis.Metadata["engine"] != "fallback") {
		state.layoutTriaged = true
		if detectedUI, detPlatform := triageMeetingLayout(analysis); detectedUI {
			state.isMeetingUI = true
			state.meetingPlatform = detPlatform
			log.Printf("[PIPELINE INFO] detected meeting layout (%s); enabling active speaker tile extraction", detPlatform)
		}
	}

	if detectedName := strings.TrimSpace(analysis.ActiveSpeaker); detectedName != "" && !isGenericSpeakerLabel(detectedName) {
		if currentSpeaker != "" && (state.speakerConf[currentSpeaker] < analysis.Confidence || state.speakerMap[currentSpeaker] == "") {
			state.speakerMap[currentSpeaker] = detectedName
			state.speakerConf[currentSpeaker] = analysis.Confidence
		}
		state.allParticipants[detectedName] = true
	}
	for _, name := range analysis.VisibleSpeakers {
		clean := strings.TrimSpace(name)
		if clean != "" && !isGenericSpeakerLabel(clean) {
			state.allParticipants[clean] = true
		}
	}

	return analysis
}

// isMeetingPlatform checks whether a given platform label represents a recognized video meeting UI.
func isMeetingPlatform(platform string) bool {
	switch platform {
	case constants.MeetingPlatformGoogleMeet,
		constants.MeetingPlatformZoom,
		constants.MeetingPlatformMSTeams,
		constants.MeetingPlatformOther:
		return true
	default:
		return false
	}
}

// triageMeetingLayout inspects the initial keyframe analysis to classify the video layout.
func triageMeetingLayout(analysis *dtos.KeyframeAnalysisResult) (bool, string) {
	if analysis == nil {
		return false, constants.MeetingPlatformNone
	}
	if isMeetingPlatform(analysis.MeetingPlatform) {
		return true, analysis.MeetingPlatform
	}
	hasVisibleSpeaker := false
	for _, speaker := range analysis.VisibleSpeakers {
		if strings.TrimSpace(speaker) != "" {
			hasVisibleSpeaker = true
			break
		}
	}
	if hasVisibleSpeaker || strings.TrimSpace(analysis.ActiveSpeaker) != "" {
		return true, constants.MeetingPlatformOther
	}
	return false, constants.MeetingPlatformNone
}

// analyzeKeyframeCascade executes the Dual-Engine Cascade: local OCR fast-path -> Multimodal Vision LLM.
func (s *Service) analyzeKeyframeCascade(ctx context.Context, kf dtos.ExtractedKeyframe, customPrompt string, templateHint ...string) *dtos.KeyframeAnalysisResult {
	prompt := strings.TrimSpace(customPrompt)
	hint := ""
	if len(templateHint) > 0 {
		hint = strings.TrimSpace(templateHint[0])
	}

	// Stage 1: Fast-Path Local OCR (for presentation slides without specialized meeting prompts)
	if prompt == "" && s.localOCR != nil && s.localOCR.IsAvailable() {
		text, conf, usable, err := s.localOCR.ExtractText(ctx, kf.ImageBytes)
		if err == nil && usable && conf >= 0.75 {
			firstLine := extractFirstLine(text)
			return &dtos.KeyframeAnalysisResult{
				SequenceOrder:    kf.SequenceOrder,
				TimestampSeconds: kf.TimestampSeconds,
				CueType:          constants.VisualCueTypeSlide,
				Title:            firstLine,
				ExtractedText:    text,
				VisualSummary:    "Presentation slide containing textual content",
				Confidence:       conf,
				Metadata: map[string]interface{}{
					"engine": "local_ocr",
				},
			}
		}
	}

	// Stage 2: Multimodal Vision LLM Escalation
	if s.visionAnalyzer != nil {
		visionPrompt := prompt
		if visionPrompt == "" {
			visionPrompt = hint
		}
		result, err := s.visionAnalyzer.AnalyzeKeyframe(ctx, kf.ImageBytes, kf.MimeType, visionPrompt)
		if err == nil && result != nil {
			result.SequenceOrder = kf.SequenceOrder
			result.TimestampSeconds = kf.TimestampSeconds
			if result.Metadata == nil {
				result.Metadata = make(map[string]interface{})
			}
			result.Metadata["engine"] = "vision_llm"
			return result
		}
		log.Printf("[PIPELINE WARN] vision analyzer error for frame at %.2fs: %v", kf.TimestampSeconds, err)
	}

	// Fallback placeholder if both engines are unavailable or failed
	return &dtos.KeyframeAnalysisResult{
		SequenceOrder:    kf.SequenceOrder,
		TimestampSeconds: kf.TimestampSeconds,
		CueType:          constants.VisualCueTypeSlide,
		Title:            "",
		ExtractedText:    "",
		VisualSummary:    "Visual keyframe captured",
		Confidence:       0.40,
		Metadata: map[string]interface{}{
			"engine": "fallback",
		},
	}
}

// recordVisualDegradation stores partial warning status in recording analytics without failing the job.
func (s *Service) recordVisualDegradation(ctx context.Context, recording *models.Recording, reason string) {
	if recording.AnalyticsData == nil {
		recording.AnalyticsData = make(models.JSONMap)
	}
	recording.AnalyticsData["visual_status"] = models.RecordingStatusCompletedAudioOnly
	recording.AnalyticsData["visual_warning"] = reason

	_ = s.repo.UpdateRecordingAnalytics(ctx, recording.ID, recording.AnalyticsData)
}

// recordVisualSuccess stores successful visual extraction metadata in recording analytics.
func (s *Service) recordVisualSuccess(ctx context.Context, recording *models.Recording, keyframeCount int) {
	if recording.AnalyticsData == nil {
		recording.AnalyticsData = make(models.JSONMap)
	}
	delete(recording.AnalyticsData, "visual_warning")
	recording.AnalyticsData["visual_status"] = models.RecordingStatusCompleted
	recording.AnalyticsData["keyframes_count"] = keyframeCount

	_ = s.repo.UpdateRecordingAnalytics(ctx, recording.ID, recording.AnalyticsData)
}

// isVideoMedia determines whether a media path or filename corresponds to a supported video format.
func isVideoMedia(path, filename string) bool {
	ext := strings.ToLower(filepath.Ext(path))
	if ext == "" {
		ext = strings.ToLower(filepath.Ext(filename))
	}

	switch ext {
	case ".mp4", ".webm", ".mov", ".mkv", ".avi", ".m4v":
		return true
	default:
		return false
	}
}

// extractObjectiveSegmentAnchors gathers timestamp anchors from segment boundaries and speaker turns
// without hardcoded language dictionaries. It targets speech midpoints where meeting video UI
// active speaker indicators (green/blue/purple borders) are fully rendered and stable.
func extractObjectiveSegmentAnchors(segments []models.TranscriptSegment) []float64 {
	if len(segments) == 0 {
		return nil
	}

	var anchors []float64
	speakerSampleCount := make(map[string]int)

	for i, seg := range segments {
		duration := seg.EndTime - seg.StartTime
		// Midpoint sample timestamp during active utterance (stable tile highlight)
		sampleTs := seg.StartTime + (duration / 2.0)
		if duration >= 2.0 {
			sampleTs = seg.StartTime + 1.0
		}

		label := strings.TrimSpace(seg.SpeakerLabel)
		if label == "" {
			label = constants.DefaultSpeakerLabel
		}

		// Ensure up to 2 dedicated speech samples per speaker to capture active nametags
		if speakerSampleCount[label] < 2 && duration >= 0.8 {
			anchors = append(anchors, sampleTs)
			speakerSampleCount[label]++
		}

		// Also sample scene boundaries or long speech pauses (>= 2.0s)
		if i == 0 {
			anchors = append(anchors, seg.StartTime)
			continue
		}
		prev := segments[i-1]
		if seg.SpeakerLabel != prev.SpeakerLabel || (seg.StartTime-prev.EndTime) >= 2.0 {
			anchors = append(anchors, seg.StartTime)
		}
	}

	return anchors
}

// extractFirstLine safely returns the first non-empty line of text for title fallback.
func extractFirstLine(text string) string {
	lines := strings.Split(text, "\n")
	for _, l := range lines {
		trim := strings.TrimSpace(l)
		if len(trim) > 0 {
			runes := []rune(trim)
			if len(runes) > 80 {
				return string(runes[:80]) + "..."
			}
			return trim
		}
	}
	return ""
}

// correlateVisualSpeakerNames associates meeting video active speaker nametags with transcript speaker labels.
func correlateVisualSpeakerNames(keyframes []dtos.ExtractedKeyframe, analyses []*dtos.KeyframeAnalysisResult, segments []models.TranscriptSegment) map[string]string {
	if len(keyframes) == 0 || len(analyses) == 0 || len(segments) == 0 {
		return nil
	}

	speakerMap := make(map[string]string)
	for i, kf := range keyframes {
		if i >= len(analyses) || analyses[i] == nil {
			continue
		}
		analysis := analyses[i]

		detectedName := strings.TrimSpace(analysis.ActiveSpeaker)
		if detectedName == "" && len(analysis.VisibleSpeakers) == 1 && analysis.CueType == constants.VisualCueTypeActiveSpeaker {
			detectedName = strings.TrimSpace(analysis.VisibleSpeakers[0])
		}

		if detectedName == "" || isGenericSpeakerLabel(detectedName) {
			continue
		}

		seg := findSegmentAtTimestamp(kf.TimestampSeconds, segments)
		if seg == nil {
			continue
		}

		label := strings.TrimSpace(seg.SpeakerLabel)
		if label == "" {
			label = constants.DefaultSpeakerLabel
		}

		if _, exists := speakerMap[label]; !exists {
			speakerMap[label] = detectedName
		}
	}

	return speakerMap
}

// findSegmentAtTimestamp returns the transcript segment that covers the given timestamp.
func findSegmentAtTimestamp(ts float64, segments []models.TranscriptSegment) *models.TranscriptSegment {
	for i := range segments {
		if ts >= segments[i].StartTime && ts <= segments[i].EndTime {
			return &segments[i]
		}
	}
	return nil
}

func (s *Service) bindVisualSpeakerNames(
	ctx context.Context,
	recordingID uuid.UUID,
	validKeyframes []dtos.ExtractedKeyframe,
	validAnalyses []*dtos.KeyframeAnalysisResult,
	segments []models.TranscriptSegment,
	speakerMap map[string]string,
) {
	if len(segments) == 0 {
		return
	}
	correlated := correlateVisualSpeakerNames(validKeyframes, validAnalyses, segments)
	for k, v := range correlated {
		if _, exists := speakerMap[k]; !exists {
			speakerMap[k] = v
		}
	}
	if len(speakerMap) == 0 {
		return
	}
	count, err := s.repo.UpdateTranscriptSpeakerNames(ctx, recordingID, speakerMap)
	if err != nil {
		log.Printf("[PIPELINE WARN] recording %s: failed to update transcript speaker names from visual detection: %v", recordingID.String(), err)
		return
	}
	log.Printf("[PIPELINE SUCCESS] recording %s: bound %d speaker names from visual nametags (%d segments updated): %v", recordingID.String(), len(speakerMap), count, speakerMap)
}

// buildVisualKeyframeChunks converts persisted video keyframes into TranscriptChunkData for vector indexing and chat retrieval.
func buildVisualKeyframeChunks(keyframes []models.VideoKeyframe, startChunkIndex int) []dtos.TranscriptChunkData {
	if len(keyframes) == 0 {
		return nil
	}
	chunks := make([]dtos.TranscriptChunkData, 0, len(keyframes))
	for _, kf := range keyframes {
		var sb strings.Builder
		sb.WriteString(fmt.Sprintf("[Visual %s @ %s]", kf.CueType, FormatTimestamp(kf.TimestampSeconds)))
		if kf.Title != "" {
			sb.WriteString(" " + kf.Title + ":")
		}
		if kf.ExtractedText != "" {
			sb.WriteString("\n" + kf.ExtractedText)
		}
		if kf.VisualSummary != "" {
			sb.WriteString("\n(" + kf.VisualSummary + ")")
		}
		content := strings.TrimSpace(sb.String())
		if content == "" {
			continue
		}
		chunks = append(chunks, dtos.TranscriptChunkData{
			ChunkIndex: startChunkIndex + len(chunks) + 1,
			Content:    content,
			StartTime:  kf.TimestampSeconds,
			EndTime:    kf.TimestampSeconds + 5.0,
		})
	}
	return chunks
}

// buildVisualTranscriptFallback formats visual keyframes into a chronological text body for silent video summarization.
func buildVisualTranscriptFallback(keyframes []models.VideoKeyframe) string {
	if len(keyframes) == 0 {
		return ""
	}
	var sb strings.Builder
	for _, kf := range keyframes {
		sb.WriteString(fmt.Sprintf("[%s] [%s]", FormatTimestamp(kf.TimestampSeconds), kf.CueType))
		if kf.Title != "" {
			sb.WriteString(" " + kf.Title)
		}
		sb.WriteString("\n")
		if kf.ExtractedText != "" {
			sb.WriteString("Text: " + kf.ExtractedText + "\n")
		}
		if kf.VisualSummary != "" {
			sb.WriteString("Visual Summary: " + kf.VisualSummary + "\n")
		}
		sb.WriteString("\n")
	}
	return strings.TrimSpace(sb.String())
}

// chapterizeFromKeyframes generates chapters and highlights from visual keyframe timestamps and titles for silent videos.
func (s *Service) chapterizeFromKeyframes(ctx context.Context, recordingID uuid.UUID, keyframes []models.VideoKeyframe) error {
	if len(keyframes) == 0 {
		return nil
	}

	var chapters []models.Chapter
	var highlights []models.Highlight
	const chapterInterval = 300.0 // 5 minutes
	var currentChapter *models.Chapter
	chapterIndex := 0

	for i, kf := range keyframes {
		title := strings.TrimSpace(kf.Title)
		if title == "" {
			title = strings.TrimSpace(kf.VisualSummary)
		}
		if title == "" {
			title = kf.CueType
		}
		if runes := []rune(title); len(runes) > 50 {
			title = string(runes[:50]) + "..."
		}

		endTS := kf.TimestampSeconds + 5.0
		if i+1 < len(keyframes) && keyframes[i+1].TimestampSeconds > kf.TimestampSeconds {
			endTS = keyframes[i+1].TimestampSeconds
		}

		if currentChapter == nil || kf.TimestampSeconds >= currentChapter.EndTime {
			chapterIndex++
			chapEnd := kf.TimestampSeconds + chapterInterval
			if endTS > chapEnd {
				chapEnd = endTS
			}
			summary := strings.TrimSpace(kf.VisualSummary)
			if summary == "" {
				summary = strings.TrimSpace(kf.ExtractedText)
			}
			chapters = append(chapters, models.Chapter{
				RecordingID:   recordingID,
				Title:         fmt.Sprintf("Chapter %d: %s", chapterIndex, title),
				StartTime:     kf.TimestampSeconds,
				EndTime:       chapEnd,
				Summary:       summary,
				SequenceOrder: chapterIndex,
			})
			currentChapter = &chapters[len(chapters)-1]
		} else {
			if endTS > currentChapter.EndTime {
				currentChapter.EndTime = endTS
			}
			if len(currentChapter.Summary) < 300 && kf.VisualSummary != "" {
				currentChapter.Summary = strings.TrimSpace(currentChapter.Summary + " " + kf.VisualSummary)
			}
		}

		if len(highlights) < 5 {
			hlTitle := title
			highlights = append(highlights, models.Highlight{
				RecordingID: recordingID,
				StartTime:   kf.TimestampSeconds,
				EndTime:     kf.TimestampSeconds + 5.0,
				Title:       &hlTitle,
				Source:      constants.HighlightSourceAI,
			})
		}
	}

	if len(chapters) > 0 {
		if err := s.repo.DeleteChaptersByRecordingID(ctx, recordingID); err != nil {
			return fmt.Errorf("failed to delete existing chapters: %w", err)
		}
		if err := s.repo.SaveChapters(ctx, chapters); err != nil {
			return fmt.Errorf("failed to save visual chapters: %w", err)
		}
	}
	if len(highlights) > 0 {
		if err := s.repo.DeleteHighlightsByRecordingID(ctx, recordingID); err != nil {
			return fmt.Errorf("failed to delete existing highlights: %w", err)
		}
		if err := s.repo.SaveHighlights(ctx, highlights); err != nil {
			return fmt.Errorf("failed to save visual highlights: %w", err)
		}
	}
	return nil
}

