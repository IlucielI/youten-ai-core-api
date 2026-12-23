package controllers

import (
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"code-base-golang/internal/constants"
	"code-base-golang/internal/dtos"
)

// UploadDocument handles POST /v1/documents/upload for standalone workspace document ingestion.
func (c *Controllers) UploadDocument(ctx *gin.Context) {
	fh, err := ctx.FormFile("file")
	if err != nil {
		c.wrapError(ctx, constants.ErrBadRequest.WithMessage("missing required multipart file field 'file'"))
		return
	}

	var req dtos.UploadDocumentRequest
	if err := ctx.ShouldBind(&req); err != nil {
		c.wrapError(ctx, constants.ErrBadRequest.WithMessage(err.Error()))
		return
	}
	if err := req.Validate(); err != nil {
		c.wrapError(ctx, constants.ErrBadRequest.WithMessage(err.Error()))
		return
	}

	file, err := fh.Open()
	if err != nil {
		c.wrapError(ctx, constants.ErrBadRequest.WithMessage("failed to read uploaded file"))
		return
	}
	defer file.Close()

	resp, err := c.svc.UploadDocument(
		ctx.Request.Context(),
		file,
		fh.Filename,
		fh.Size,
		fh.Header.Get("Content-Type"),
		req,
	)
	if err != nil {
		c.wrapError(ctx, err)
		return
	}

	c.respondCreated(ctx, "document uploaded successfully", resp)
}

// GetDocumentDownloadURL handles GET /v1/documents/:id/download to return a presigned S3 download URL.
func (c *Controllers) GetDocumentDownloadURL(ctx *gin.Context) {
	id, err := uuid.Parse(ctx.Param("id"))
	if err != nil {
		c.wrapError(ctx, constants.ErrBadRequest.Wrap(err))
		return
	}

	ownershipToken := c.extractOwnershipToken(ctx, "")
	resp, err := c.svc.GetDocumentDownloadURL(ctx.Request.Context(), id, ownershipToken)
	if err != nil {
		c.wrapError(ctx, err)
		return
	}

	c.respondOK(ctx, "document download url generated", resp)
}

// AttachNewDocumentToRecording handles POST /v1/recordings/:id/attachments to upload and attach a new document.
func (c *Controllers) AttachNewDocumentToRecording(ctx *gin.Context) {
	id, err := uuid.Parse(ctx.Param("id"))
	if err != nil {
		c.wrapError(ctx, constants.ErrBadRequest.Wrap(err))
		return
	}

	fh, err := ctx.FormFile("file")
	if err != nil {
		c.wrapError(ctx, constants.ErrBadRequest.WithMessage("missing required multipart file field 'file'"))
		return
	}

	var req dtos.AttachNewDocumentRequest
	if err := ctx.ShouldBind(&req); err != nil {
		c.wrapError(ctx, constants.ErrBadRequest.WithMessage(err.Error()))
		return
	}
	if err := req.Validate(); err != nil {
		c.wrapError(ctx, constants.ErrBadRequest.WithMessage(err.Error()))
		return
	}
	req.OwnershipToken = c.extractOwnershipToken(ctx, req.OwnershipToken)

	file, err := fh.Open()
	if err != nil {
		c.wrapError(ctx, constants.ErrBadRequest.WithMessage("failed to read uploaded file"))
		return
	}
	defer file.Close()

	resp, err := c.svc.AttachNewDocumentToRecording(
		ctx.Request.Context(),
		id,
		file,
		fh.Filename,
		fh.Size,
		fh.Header.Get("Content-Type"),
		req,
	)
	if err != nil {
		c.wrapError(ctx, err)
		return
	}

	c.respondCreated(ctx, "document attached successfully", resp)
}

// LinkExistingDocumentToRecording handles POST /v1/recordings/:id/attachments/link to link an existing workspace document.
func (c *Controllers) LinkExistingDocumentToRecording(ctx *gin.Context) {
	id, err := uuid.Parse(ctx.Param("id"))
	if err != nil {
		c.wrapError(ctx, constants.ErrBadRequest.Wrap(err))
		return
	}

	var req dtos.LinkExistingDocumentRequest
	if err := ctx.ShouldBindJSON(&req); err != nil {
		c.wrapError(ctx, constants.ErrBadRequest.WithMessage(err.Error()))
		return
	}
	if err := req.Validate(); err != nil {
		c.wrapError(ctx, constants.ErrBadRequest.WithMessage(err.Error()))
		return
	}

	docID, err := uuid.Parse(req.DocumentID)
	if err != nil {
		c.wrapError(ctx, constants.ErrBadRequest.Wrap(err))
		return
	}

	resp, err := c.svc.LinkExistingDocumentToRecording(ctx.Request.Context(), id, docID)
	if err != nil {
		c.wrapError(ctx, err)
		return
	}

	c.respondCreated(ctx, "document linked successfully", resp)
}

// ListRecordingAttachments handles GET /v1/recordings/:id/attachments.
func (c *Controllers) ListRecordingAttachments(ctx *gin.Context) {
	id, err := uuid.Parse(ctx.Param("id"))
	if err != nil {
		c.wrapError(ctx, constants.ErrBadRequest.Wrap(err))
		return
	}

	ownershipToken := c.extractOwnershipToken(ctx, "")
	resp, err := c.svc.ListRecordingAttachments(ctx.Request.Context(), id, ownershipToken)
	if err != nil {
		c.wrapError(ctx, err)
		return
	}

	c.respondOK(ctx, "recording attachments retrieved", resp)
}

// DetachDocumentFromRecording handles DELETE /v1/recordings/:id/attachments/:docId.
func (c *Controllers) DetachDocumentFromRecording(ctx *gin.Context) {
	id, err := uuid.Parse(ctx.Param("id"))
	if err != nil {
		c.wrapError(ctx, constants.ErrBadRequest.Wrap(err))
		return
	}

	docID, err := uuid.Parse(ctx.Param("docId"))
	if err != nil {
		c.wrapError(ctx, constants.ErrBadRequest.Wrap(err))
		return
	}

	ownershipToken := c.extractOwnershipToken(ctx, "")
	if err := c.svc.DetachDocumentFromRecording(ctx.Request.Context(), id, docID, ownershipToken); err != nil {
		c.wrapError(ctx, err)
		return
	}

	c.respondOK(ctx, "document detached from recording", nil)
}
