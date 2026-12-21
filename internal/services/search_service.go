package services

import (
	"context"
	"math"
	"strings"
	"time"

	"github.com/google/uuid"

	"code-base-golang/internal/constants"
	"code-base-golang/internal/dtos"
	"code-base-golang/internal/pkg/ctxmeta"
	"code-base-golang/internal/repositories"
)

// SearchWorkspaceSemantic performs cross-meeting semantic search across all recordings owned by the authenticated user.
func (s *Service) SearchWorkspaceSemantic(ctx context.Context, query dtos.SemanticSearchQuery) (*dtos.SemanticSearchResponse, error) {
	authUser, ok := ctxmeta.GetAuthUser(ctx)
	if !ok || authUser.UserID == uuid.Nil {
		return nil, constants.ErrUnauthorized
	}

	trimmedQuery := strings.TrimSpace(query.Q)

	threshold := query.Threshold
	if threshold < 0 {
		threshold = 0
	} else if threshold > 1 {
		threshold = 1
	}

	embStart := time.Now()
	embeddings, err := s.embedding.CreateEmbeddings(ctx, []string{trimmedQuery})
	embLatencyMs := int(time.Since(embStart).Milliseconds())
	if err != nil {
		return nil, constants.ErrInternalServerError.Wrap(err)
	}
	var wsPtr *uuid.UUID
	if activeWsID, ok := ctxmeta.GetWorkspaceID(ctx); ok && activeWsID != uuid.Nil {
		if _, err := s.repo.FindWorkspaceMember(ctx, activeWsID, authUser.UserID); err == nil {
			wsPtr = &activeWsID
		}
	}
	s.recordQueryEmbeddingUsage(&authUser.UserID, wsPtr, nil, trimmedQuery, embLatencyMs)
	if len(embeddings) == 0 || len(embeddings[0]) == 0 {
		return &dtos.SemanticSearchResponse{
			Query:   trimmedQuery,
			Count:   0,
			Results: []dtos.SearchResultItem{},
		}, nil
	}

	var maxDistance float64
	if threshold > 0 {
		maxDistance = math.Round((1.0-threshold)*10000) / 10000
	}

	var (
		matches []repositories.WorkspaceChunkMatch
		mErr    error
	)
	if wsPtr != nil {
		matches, mErr = s.repo.SearchWorkspaceTranscriptChunksByWorkspace(ctx, *wsPtr, embeddings[0], query.Limit, maxDistance)
	} else {
		matches, mErr = s.repo.SearchWorkspaceTranscriptChunks(ctx, authUser.UserID, embeddings[0], query.Limit, maxDistance)
	}
	if mErr != nil {
		return nil, constants.ErrInternalServerError.Wrap(mErr)
	}

	results := make([]dtos.SearchResultItem, 0, len(matches))
	for _, m := range matches {
		score := 1.0 - m.Distance
		if score < 0 {
			score = 0
		} else if score > 1 {
			score = 1
		}
		// Round score to 4 decimal places for clean representation
		score = math.Round(score*10000) / 10000

		results = append(results, dtos.SearchResultItem{
			RecordingID:    m.RecordingID,
			RecordingTitle: m.RecordingTitle,
			ChunkIndex:     m.ChunkIndex,
			Snippet:        m.Content,
			StartTime:      m.StartTime,
			EndTime:        m.EndTime,
			Score:          score,
		})
	}

	return &dtos.SemanticSearchResponse{
		Query:   trimmedQuery,
		Count:   len(results),
		Results: results,
	}, nil
}
