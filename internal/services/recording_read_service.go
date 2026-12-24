// recording_read_service.go — recording detail, listing, shared read, and progress use-cases.
package services

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"code-base-golang/internal/constants"
	"code-base-golang/internal/dtos"
	"code-base-golang/internal/models"
	"code-base-golang/internal/pkg/ctxmeta"
	"code-base-golang/internal/repositories"
	"code-base-golang/internal/sse"
)

// GetRecordingDetail retrieves complete metadata, segments, active summary, chapters, highlights,
// and presigned playback URL for a recording, with ownership verification.
func (s *Service) GetRecordingDetail(ctx context.Context, id uuid.UUID, ownershipToken string) (*dtos.RecordingDetailResponse, error) {
	rec, err := s.repo.FindRecordingByID(ctx, id)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, constants.ErrRecordingNotFound
		}
		return nil, fmt.Errorf("failed to lookup recording: %w", err)
	}
	return s.getRecordingDetailWithRecord(ctx, rec, ownershipToken)
}

func (s *Service) getRecordingDetailWithRecord(ctx context.Context, rec *models.Recording, ownershipToken string) (*dtos.RecordingDetailResponse, error) {
	id := rec.ID

	// Ownership verification: owner, ownership token, or active share token.
	if !s.authorizeRecordingAccess(ctx, rec, ownershipToken, dtos.RecordingAccessPolicy{AllowShareToken: true}) {
		return nil, constants.ErrForbidden
	}

	// Generate pre-signed audio playback URL if stored in object storage
	playbackURL := s.resolvePlaybackURL(ctx, rec.AudioURL)

	// Fetch related child entities
	segments, err := s.repo.ListTranscriptSegmentsByRecordingID(ctx, id)
	if err != nil {
		return nil, fmt.Errorf("failed to fetch transcript segments: %w", err)
	}

	activeSummary, err := s.repo.FindActiveSummaryByRecordingID(ctx, id)
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, fmt.Errorf("failed to fetch active summary: %w", err)
	}

	chapters, err := s.repo.ListChaptersByRecordingID(ctx, id)
	if err != nil {
		return nil, fmt.Errorf("failed to fetch chapters: %w", err)
	}

	highlights, err := s.repo.ListHighlightsByRecordingID(ctx, id)
	if err != nil {
		return nil, fmt.Errorf("failed to fetch highlights: %w", err)
	}

	segmentDTOs := toTranscriptSegmentDTOs(segments)
	summaryDTO := toSummaryDTO(activeSummary)
	chapterDTOs := toChapterDTOs(chapters)
	highlightDTOs := toHighlightDTOs(highlights)

	var userIDStr *string
	if rec.UserID != nil {
		str := rec.UserID.String()
		userIDStr = &str
	}
	var wsIDStr *string
	if rec.WorkspaceID != nil {
		str := rec.WorkspaceID.String()
		wsIDStr = &str
	}
	var folderIDStr *string
	if rec.FolderID != nil {
		str := rec.FolderID.String()
		folderIDStr = &str
	}

	return &dtos.RecordingDetailResponse{
		ID:               rec.ID.String(),
		WorkspaceID:      wsIDStr,
		FolderID:         folderIDStr,
		UserID:           userIDStr,
		Title:            rec.Title,
		OriginalFilename: rec.OriginalFilename,
		ItemType:         rec.ItemType,
		MimeType:         rec.MimeType,
		FileSizeBytes:    rec.FileSizeBytes,
		DurationSeconds:  rec.DurationSeconds,
		TotalTokensUsed:  rec.TotalTokensUsed,
		AudioURL:         playbackURL,
		PlaybackURL:      playbackURL,
		SourceType:       rec.SourceType,
		Status:           rec.Status,
		ErrorMessage:     rec.ErrorMessage,
		ErrorCode:        rec.ErrorCode,
		SelectedTemplate: rec.SelectedTemplate,
		DetectedLanguage: rec.DetectedLanguage,
		OutputLanguage:   rec.OutputLanguage,
		IsGuest:          rec.IsGuest,
		ConsentGiven:     rec.ConsentGiven,
		ConsentVersion:   rec.ConsentVersion,
		ExpiresAt:        rec.ExpiresAt,
		AnalyticsData:    rec.AnalyticsData,
		Segments:         segmentDTOs,
		ActiveSummary:    summaryDTO,
		Chapters:         chapterDTOs,
		Highlights:       highlightDTOs,
		CreatedAt:        rec.CreatedAt,
		UpdatedAt:        rec.UpdatedAt,
	}, nil
}

// ListRecordings retrieves paginated and filtered recordings owned by the authenticated user.
func (s *Service) ListRecordings(ctx context.Context, query dtos.RecordingFilterQuery) (*dtos.RecordingListResponse, error) {
	isAuth := ctxmeta.IsAuthenticated(ctx)
	userID, hasUserID := ctxmeta.GetAuthUserID(ctx)
	if !isAuth || !hasUserID {
		return nil, constants.ErrUnauthorized
	}

	query.SetDefaults()
	offset := (query.Page - 1) * query.Limit

	repoFilter := repositories.RecordingFilter{
		Search:    query.Search,
		Status:    query.Status,
		Template:  query.Template,
		ItemType:  query.ItemType,
		SortBy:    query.SortBy,
		SortOrder: query.SortOrder,
		Limit:     query.Limit,
		Offset:    offset,
	}

	wsFilter, err := s.resolveRecordingListWorkspaceFilter(ctx, userID, query.WorkspaceID)
	if err != nil {
		return nil, err
	}
	repoFilter.WorkspaceID = wsFilter

	if query.FolderID != nil && *query.FolderID != "" {
		fVal := strings.ToLower(strings.TrimSpace(*query.FolderID))
		if fVal == "root" || fVal == "unassigned" {
			repoFilter.UnassignedFolder = true
		} else {
			parsedFolder, err := uuid.Parse(*query.FolderID)
			if err != nil || parsedFolder == uuid.Nil {
				return nil, fmt.Errorf("invalid folder ID: %q", *query.FolderID)
			}
			repoFilter.FolderID = &parsedFolder
		}
	}

	recordings, total, err := s.repo.ListRecordingsWithFilter(ctx, userID, repoFilter)
	if err != nil {
		return nil, fmt.Errorf("failed to list recordings: %w", err)
	}

	items := make([]dtos.RecordingListItem, len(recordings))
	for i, rec := range recordings {
		var wsIDStr, folderIDStr *string
		if rec.WorkspaceID != nil {
			s := rec.WorkspaceID.String()
			wsIDStr = &s
		}
		if rec.FolderID != nil {
			s := rec.FolderID.String()
			folderIDStr = &s
		}

		items[i] = dtos.RecordingListItem{
			ID:               rec.ID.String(),
			WorkspaceID:      wsIDStr,
			FolderID:         folderIDStr,
			Title:            rec.Title,
			OriginalFilename: rec.OriginalFilename,
			ItemType:         rec.ItemType,
			MimeType:         rec.MimeType,
			FileSizeBytes:    rec.FileSizeBytes,
			DurationSeconds:  rec.DurationSeconds,
		TotalTokensUsed:  rec.TotalTokensUsed,
			SourceType:       rec.SourceType,
			Status:           rec.Status,
			SelectedTemplate: rec.SelectedTemplate,
			DetectedLanguage: rec.DetectedLanguage,
			OutputLanguage:   rec.OutputLanguage,
			CreatedAt:        rec.CreatedAt,
			UpdatedAt:        rec.UpdatedAt,
		}
	}

	return &dtos.RecordingListResponse{
		Items:      items,
		Pagination: dtos.NewPaginationMeta(query.Page, query.Limit, total),
	}, nil
}

// resolveRecordingListWorkspaceFilter validates workspace access for listing recordings.
// Explicit query workspace IDs require membership; stale X-Workspace-ID headers are ignored.
func (s *Service) resolveRecordingListWorkspaceFilter(ctx context.Context, userID uuid.UUID, rawWorkspaceID *string) (*uuid.UUID, error) {
	trimmed := ""
	if rawWorkspaceID != nil {
		trimmed = strings.TrimSpace(*rawWorkspaceID)
	}
	if trimmed != "" {
		parsedWS, err := uuid.Parse(trimmed)
		if err != nil || parsedWS == uuid.Nil {
			return nil, constants.ErrBadRequest.Wrap(fmt.Errorf("invalid workspace ID: %q", trimmed))
		}
		_, err = s.repo.FindWorkspaceMember(ctx, parsedWS, userID)
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, constants.ErrWorkspaceAccessDenied
		}
		if err != nil {
			return nil, fmt.Errorf("failed to verify workspace membership: %w", err)
		}
		return &parsedWS, nil
	}

	activeWS, ok := ctxmeta.GetWorkspaceID(ctx)
	if !ok || activeWS == uuid.Nil {
		return nil, nil
	}
	_, err := s.repo.FindWorkspaceMember(ctx, activeWS, userID)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("failed to verify workspace membership: %w", err)
	}
	return &activeWS, nil
}

// GetSharedRecording retrieves a public read-only recording payload using an active share token.
func (s *Service) GetSharedRecording(ctx context.Context, shareToken string) (*dtos.SharedRecordingResponse, error) {
	token := strings.TrimSpace(shareToken)
	if token == "" {
		return nil, constants.ErrNotFound
	}

	rec, err := s.repo.FindRecordingByShareToken(ctx, token)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, constants.ErrNotFound
		}
		return nil, fmt.Errorf("failed to retrieve shared recording: %w", err)
	}

	// Generate pre-signed audio playback URL if stored in object storage
	playbackURL := s.resolvePlaybackURL(ctx, rec.AudioURL)

	// Fetch related child entities
	segments, err := s.repo.ListTranscriptSegmentsByRecordingID(ctx, rec.ID)
	if err != nil {
		return nil, fmt.Errorf("failed to fetch transcript segments: %w", err)
	}

	activeSummary, err := s.repo.FindActiveSummaryByRecordingID(ctx, rec.ID)
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, fmt.Errorf("failed to fetch active summary: %w", err)
	}

	chapters, err := s.repo.ListChaptersByRecordingID(ctx, rec.ID)
	if err != nil {
		return nil, fmt.Errorf("failed to fetch chapters: %w", err)
	}

	highlights, err := s.repo.ListHighlightsByRecordingID(ctx, rec.ID)
	if err != nil {
		return nil, fmt.Errorf("failed to fetch highlights: %w", err)
	}

	segmentDTOs := toTranscriptSegmentDTOs(segments)
	summaryDTO := toSummaryDTO(activeSummary)
	chapterDTOs := toChapterDTOs(chapters)
	highlightDTOs := toHighlightDTOs(highlights)

	return &dtos.SharedRecordingResponse{
		ID:               rec.ID.String(),
		Title:            rec.Title,
		DurationSeconds:  rec.DurationSeconds,
		TotalTokensUsed:  rec.TotalTokensUsed,
		AudioURL:         playbackURL,
		PlaybackURL:      playbackURL,
		SelectedTemplate: rec.SelectedTemplate,
		DetectedLanguage: rec.DetectedLanguage,
		OutputLanguage:   rec.OutputLanguage,
		Segments:         segmentDTOs,
		ActiveSummary:    summaryDTO,
		Chapters:         chapterDTOs,
		Highlights:       highlightDTOs,
		AnalyticsData:    rec.AnalyticsData,
		CreatedAt:        rec.CreatedAt,
	}, nil
}

// GetRecordingProgress verifies ownership access and returns the current ProgressEvent
// along with an active SSE subscription channel and unsubscribe function.
func (s *Service) GetRecordingProgress(ctx context.Context, id uuid.UUID, ownershipToken string) (*sse.ProgressEvent, <-chan sse.ProgressEvent, func(), error) {
	rec, err := s.repo.FindRecordingByID(ctx, id)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil, nil, constants.ErrRecordingNotFound
		}
		return nil, nil, nil, fmt.Errorf("failed to lookup recording: %w", err)
	}
	return s.getRecordingProgressWithRecord(ctx, rec, ownershipToken)
}

func (s *Service) getRecordingProgressWithRecord(ctx context.Context, rec *models.Recording, ownershipToken string) (*sse.ProgressEvent, <-chan sse.ProgressEvent, func(), error) {
	id := rec.ID

	// Ownership verification: owner, ownership token, or active share token.
	if !s.authorizeRecordingAccess(ctx, rec, ownershipToken, dtos.RecordingAccessPolicy{AllowShareToken: true}) {
		return nil, nil, nil, constants.ErrForbidden
	}

	stage, prog := sse.MapStatusToProgress(rec.Status)
	initialEvent := &sse.ProgressEvent{
		RecordingID:  rec.ID.String(),
		Status:       rec.Status,
		Stage:        stage,
		Progress:     prog,
		ErrorCode:    rec.ErrorCode,
		ErrorMessage: rec.ErrorMessage,
		UpdatedAt:    rec.UpdatedAt,
	}

	if s.sseHub == nil {
		return initialEvent, nil, func() {}, nil
	}

	subCh, unsub := s.sseHub.Subscribe(id)
	return initialEvent, subCh, unsub, nil
}

// PollRecordingProgress fetches the latest progress state for a recording.
func (s *Service) PollRecordingProgress(ctx context.Context, id uuid.UUID) (*sse.ProgressEvent, error) {
	rec, err := s.repo.FindRecordingByID(ctx, id)
	if err != nil {
		return nil, err
	}

	stage, prog := sse.MapStatusToProgress(rec.Status)
	return &sse.ProgressEvent{
		RecordingID:  rec.ID.String(),
		Status:       rec.Status,
		Stage:        stage,
		Progress:     prog,
		ErrorCode:    rec.ErrorCode,
		ErrorMessage: rec.ErrorMessage,
		UpdatedAt:    rec.UpdatedAt,
	}, nil
}

// resolvePlaybackURL resolves a direct playback URL or generates a presigned S3 URL when applicable.
func (s *Service) resolvePlaybackURL(ctx context.Context, audioURL *string) *string {
	if audioURL == nil {
		return nil
	}
	resolved := s.resolveStorageURL(ctx, *audioURL)
	return &resolved
}

// resolveStorageURL resolves a direct HTTP(S) URL or generates a presigned S3 URL for an object key.
func (s *Service) resolveStorageURL(ctx context.Context, rawURL string) string {
	if rawURL == "" || strings.HasPrefix(rawURL, "http://") || strings.HasPrefix(rawURL, "https://") || s.storage == nil {
		return rawURL
	}

	presigned, err := s.storage.PresignGetObject(ctx, s.cfg.S3BucketName, rawURL, 1*time.Hour)
	if err != nil {
		return rawURL
	}

	return presigned
}

// GetRecordingKeyframes retrieves extracted video keyframes with presigned S3 image URLs,
// enforcing the same ownership/share-token authorization as GetRecordingDetail.
func (s *Service) GetRecordingKeyframes(ctx context.Context, id uuid.UUID, ownershipToken string) ([]dtos.VideoKeyframeResponse, error) {
	rec, err := s.repo.FindRecordingByID(ctx, id)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, constants.ErrRecordingNotFound
		}
		return nil, fmt.Errorf("failed to lookup recording: %w", err)
	}

	if !s.authorizeRecordingAccess(ctx, rec, ownershipToken, dtos.RecordingAccessPolicy{AllowShareToken: true}) {
		return nil, constants.ErrForbidden
	}

	frames, err := s.repo.ListVideoKeyframesByRecordingID(ctx, id)
	if err != nil {
		return nil, fmt.Errorf("failed to fetch video keyframes: %w", err)
	}

	return s.toVideoKeyframeDTOs(ctx, frames), nil
}

// GetSharedRecordingKeyframes retrieves video keyframes with presigned S3 image URLs
// for a publicly shared recording identified by its active share token.
func (s *Service) GetSharedRecordingKeyframes(ctx context.Context, shareToken string) ([]dtos.VideoKeyframeResponse, error) {
	token := strings.TrimSpace(shareToken)
	if token == "" {
		return nil, constants.ErrNotFound
	}

	rec, err := s.repo.FindRecordingByShareToken(ctx, token)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, constants.ErrNotFound
		}
		return nil, fmt.Errorf("failed to retrieve shared recording: %w", err)
	}

	frames, err := s.repo.ListVideoKeyframesByRecordingID(ctx, rec.ID)
	if err != nil {
		return nil, fmt.Errorf("failed to fetch video keyframes: %w", err)
	}

	return s.toVideoKeyframeDTOs(ctx, frames), nil
}

func (s *Service) toVideoKeyframeDTOs(ctx context.Context, frames []models.VideoKeyframe) []dtos.VideoKeyframeResponse {
	res := make([]dtos.VideoKeyframeResponse, len(frames))
	for i, kf := range frames {
		var meta map[string]interface{}
		if len(kf.Metadata) > 0 {
			if err := json.Unmarshal(kf.Metadata, &meta); err != nil {
				meta = nil
			}
		}

		res[i] = dtos.VideoKeyframeResponse{
			ID:                 kf.ID,
			RecordingID:        kf.RecordingID,
			TimestampSeconds:   kf.TimestampSeconds,
			TimestampFormatted: FormatTimestamp(kf.TimestampSeconds),
			S3ImageURL:         s.resolveStorageURL(ctx, kf.S3ImageURL),
			CueType:            kf.CueType,
			Title:              kf.Title,
			ExtractedText:      kf.ExtractedText,
			VisualSummary:      kf.VisualSummary,
			Metadata:           meta,
			Confidence:         kf.Confidence,
			SequenceOrder:      kf.SequenceOrder,
			CreatedAt:          kf.CreatedAt,
		}
	}
	return res
}
