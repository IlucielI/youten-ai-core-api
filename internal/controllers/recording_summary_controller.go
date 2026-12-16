// recording_summary_controller.go — transcript speakers, summary versions, export, and workspace speakers endpoints.
package controllers

import (
	"fmt"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"code-base-golang/internal/constants"
	"code-base-golang/internal/dtos"
	"code-base-golang/internal/validations"
)

// UpdateTranscriptSpeakers handles batch updating speaker names on a recording's transcript segments.
func (c *Controllers) UpdateTranscriptSpeakers(ctx *gin.Context) {

	idParam := ctx.Param("id")
	id, err := uuid.Parse(idParam)
	if err != nil {
		c.wrapError(ctx, constants.ErrBadRequest.Wrap(err))
		return
	}

	var req dtos.UpdateSpeakersRequest
	if err := ctx.ShouldBindJSON(&req); err != nil {
		c.wrapError(ctx, constants.ErrBadRequest.WithMessage(err.Error()))
		return
	}

	if err := validations.ValidateUpdateSpeakersRequest(&req); err != nil {
		c.wrapError(ctx, constants.ErrBadRequest.WithMessage(err.Error()))
		return
	}

	ownershipToken := c.extractOwnershipToken(ctx, req.OwnershipToken)

	resp, err := c.svc.UpdateTranscriptSpeakers(ctx.Request.Context(), id, ownershipToken, req)
	if err != nil {
		c.wrapError(ctx, err)
		return
	}

	c.respondOK(ctx, "transcript speaker labels updated successfully", resp)
}

// UpdateTranscriptSegment handles updating the text of an individual transcript segment.
func (c *Controllers) UpdateTranscriptSegment(ctx *gin.Context) {
	idParam := ctx.Param("id")
	id, err := uuid.Parse(idParam)
	if err != nil {
		c.wrapError(ctx, constants.ErrBadRequest.Wrap(err))
		return
	}

	segmentIDParam := ctx.Param("segmentId")
	segmentID, err := uuid.Parse(segmentIDParam)
	if err != nil {
		c.wrapError(ctx, constants.ErrBadRequest.Wrap(err))
		return
	}

	var req dtos.UpdateTranscriptSegmentRequest
	if err := ctx.ShouldBindJSON(&req); err != nil {
		c.wrapError(ctx, constants.ErrBadRequest.WithMessage(err.Error()))
		return
	}

	if err := validations.ValidateUpdateTranscriptSegmentRequest(&req); err != nil {
		c.wrapError(ctx, constants.ErrBadRequest.WithMessage(err.Error()))
		return
	}

	ownershipToken := c.extractOwnershipToken(ctx, req.OwnershipToken)

	resp, err := c.svc.UpdateTranscriptSegment(ctx.Request.Context(), id, segmentID, ownershipToken, req)
	if err != nil {
		c.wrapError(ctx, err)
		return
	}

	c.respondOK(ctx, "transcript segment updated successfully", resp)
}

// RegenerateSummary handles generating a new summary version with optional template and custom angle.
func (c *Controllers) RegenerateSummary(ctx *gin.Context) {

	idParam := ctx.Param("id")
	id, err := uuid.Parse(idParam)
	if err != nil {
		c.wrapError(ctx, constants.ErrBadRequest.Wrap(err))
		return
	}

	var req dtos.RegenerateSummaryRequest
	if ctx.Request.ContentLength > 0 {
		if err := ctx.ShouldBindJSON(&req); err != nil {
			c.wrapError(ctx, constants.ErrBadRequest.WithMessage(err.Error()))
			return
		}
	}

	if err := validations.ValidateRegenerateSummaryRequest(&req); err != nil {
		c.wrapError(ctx, constants.ErrBadRequest.WithMessage(err.Error()))
		return
	}

	ownershipToken := c.extractOwnershipToken(ctx, req.OwnershipToken)

	resp, err := c.svc.RegenerateSummary(ctx.Request.Context(), id, ownershipToken, req)
	if err != nil {
		c.wrapError(ctx, err)
		return
	}

	c.respondOK(ctx, "summary regenerated successfully", resp)
}

// ListSummaryVersions handles listing all summary versions for a recording.
func (c *Controllers) ListSummaryVersions(ctx *gin.Context) {

	idParam := ctx.Param("id")
	id, err := uuid.Parse(idParam)
	if err != nil {
		c.wrapError(ctx, constants.ErrBadRequest.Wrap(err))
		return
	}

	ownershipToken := c.extractOwnershipToken(ctx)

	resp, err := c.svc.ListSummaryVersions(ctx.Request.Context(), id, ownershipToken)
	if err != nil {
		c.wrapError(ctx, err)
		return
	}

	c.respondOK(ctx, "summary versions retrieved successfully", resp)
}

// ActivateSummaryVersion handles switching the active summary version of a recording.
func (c *Controllers) ActivateSummaryVersion(ctx *gin.Context) {

	idParam := ctx.Param("id")
	id, err := uuid.Parse(idParam)
	if err != nil {
		c.wrapError(ctx, constants.ErrBadRequest.Wrap(err))
		return
	}

	versionID := strings.TrimSpace(ctx.Param("versionId"))
	if versionID == "" {
		c.wrapError(ctx, constants.ErrBadRequest)
		return
	}

	ownershipToken := c.extractOwnershipToken(ctx)

	resp, err := c.svc.ActivateSummaryVersion(ctx.Request.Context(), id, versionID, ownershipToken)
	if err != nil {
		c.wrapError(ctx, err)
		return
	}

	c.respondOK(ctx, "summary version activated successfully", resp)
}

// UpdateSummary handles updating a specific summary version's structured_data and markdown_content in-place.
func (c *Controllers) UpdateSummary(ctx *gin.Context) {
	idParam := ctx.Param("id")
	id, err := uuid.Parse(idParam)
	if err != nil {
		c.wrapError(ctx, constants.ErrBadRequest.Wrap(err))
		return
	}

	versionID := strings.TrimSpace(ctx.Param("versionId"))
	if versionID == "" {
		c.wrapError(ctx, constants.ErrBadRequest)
		return
	}

	var req dtos.UpdateSummaryRequest
	if err := ctx.ShouldBindJSON(&req); err != nil {
		c.wrapError(ctx, constants.ErrBadRequest.WithMessage(err.Error()))
		return
	}

	if err := validations.ValidateUpdateSummaryRequest(&req); err != nil {
		c.wrapError(ctx, constants.ErrBadRequest.WithMessage(err.Error()))
		return
	}

	ownershipToken := c.extractOwnershipToken(ctx, req.OwnershipToken)

	resp, err := c.svc.UpdateSummary(ctx.Request.Context(), id, versionID, ownershipToken, req)
	if err != nil {
		c.wrapError(ctx, err)
		return
	}

	c.respondOK(ctx, "summary updated successfully", resp)
}

// ExportRecording handles downloading meeting MOM and transcript in multiple formats (markdown, txt, json, pdf).
func (c *Controllers) ExportRecording(ctx *gin.Context) {
	if c == nil {
		c.wrapError(ctx, constants.ErrInternalServerError)
		return
	}

	idParam := ctx.Param("id")
	id, err := uuid.Parse(idParam)
	if err != nil {
		c.wrapError(ctx, constants.ErrBadRequest.Wrap(err))
		return
	}

	format := strings.TrimSpace(ctx.DefaultQuery("format", "markdown"))
	version := strings.TrimSpace(ctx.Query("version"))
	if version == "" {
		version = strings.TrimSpace(ctx.Query("version_id"))
	}
	if version == "" {
		version = strings.TrimSpace(ctx.Query("summary_id"))
	}

	ownershipToken := c.extractOwnershipToken(ctx)

	result, err := c.svc.ExportRecordingMOM(ctx.Request.Context(), id, ownershipToken, format, version)
	if err != nil {
		c.wrapError(ctx, err)
		return
	}

	ctx.Header("Content-Disposition", fmt.Sprintf("attachment; filename=%q", result.Filename))
	ctx.Data(http.StatusOK, result.ContentType, result.Data)
}

// GetWorkspaceSpeakers handles retrieving aggregated speaker directory metrics across user meetings.
func (c *Controllers) GetWorkspaceSpeakers(ctx *gin.Context) {

	res, err := c.svc.GetWorkspaceSpeakers(ctx.Request.Context())
	if err != nil {
		c.wrapError(ctx, err)
		return
	}

	c.respondOK(ctx, "workspace speakers retrieved successfully", res)
}
