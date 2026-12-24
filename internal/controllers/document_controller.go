package controllers

import (
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"code-base-golang/internal/constants"
	"code-base-golang/internal/dtos"
	"code-base-golang/internal/validations"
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

// ListDocuments handles GET /v1/documents to list paginated and filtered documents.
func (c *Controllers) ListDocuments(ctx *gin.Context) {
	var query dtos.RecordingFilterQuery
	if err := ctx.ShouldBindQuery(&query); err != nil {
		c.wrapError(ctx, constants.ErrBadRequest.Wrap(err))
		return
	}
	query.SetDefaults()

	resp, err := c.svc.ListDocuments(ctx.Request.Context(), query)
	if err != nil {
		c.wrapError(ctx, err)
		return
	}

	c.respondOK(ctx, "documents retrieved successfully", resp)
}

// GetDocumentDetail handles GET /v1/documents/:id to retrieve document detail and extracted content.
func (c *Controllers) GetDocumentDetail(ctx *gin.Context) {
	id, err := uuid.Parse(ctx.Param("id"))
	if err != nil {
		c.wrapError(ctx, constants.ErrBadRequest.Wrap(err))
		return
	}

	token := c.extractOwnershipToken(ctx)
	resp, err := c.svc.GetDocumentDetail(ctx.Request.Context(), id, token)
	if err != nil {
		c.wrapError(ctx, err)
		return
	}

	c.respondOK(ctx, "document detail retrieved successfully", resp)
}

// DeleteDocument handles DELETE /v1/documents/:id to soft-delete a document.
func (c *Controllers) DeleteDocument(ctx *gin.Context) {
	id, err := uuid.Parse(ctx.Param("id"))
	if err != nil {
		c.wrapError(ctx, constants.ErrBadRequest.Wrap(err))
		return
	}

	ownershipToken := c.extractOwnershipToken(ctx)
	if err := c.svc.DeleteDocument(ctx.Request.Context(), id, ownershipToken); err != nil {
		c.wrapError(ctx, err)
		return
	}

	c.respondEmpty(ctx, "document deleted successfully")
}

// StreamDocumentProgress handles GET /v1/documents/:id/progress for real-time SSE pipeline progress.
func (c *Controllers) StreamDocumentProgress(ctx *gin.Context) {
	id, err := uuid.Parse(ctx.Param("id"))
	if err != nil {
		c.wrapError(ctx, constants.ErrBadRequest.Wrap(err))
		return
	}

	ownershipToken := c.extractOwnershipToken(ctx)
	initial, subCh, unsub, err := c.svc.GetDocumentProgress(ctx.Request.Context(), id, ownershipToken)
	if err != nil {
		c.wrapError(ctx, err)
		return
	}
	c.streamProgressSSE(ctx, id, initial, subCh, unsub)
}

// RetryDocument handles POST /v1/documents/:id/retry to retry a failed document extraction pipeline.
func (c *Controllers) RetryDocument(ctx *gin.Context) {
	id, err := uuid.Parse(ctx.Param("id"))
	if err != nil {
		c.wrapError(ctx, constants.ErrBadRequest.Wrap(err))
		return
	}

	var bodyToken string
	if ctx.Request.Body != nil && ctx.Request.ContentLength > 0 {
		var req dtos.RetryRecordingRequest
		if err := ctx.ShouldBindJSON(&req); err == nil {
			bodyToken = req.OwnershipToken
		}
	}
	ownershipToken := c.extractOwnershipToken(ctx, bodyToken)

	resp, err := c.svc.RetryDocument(ctx.Request.Context(), id, ownershipToken)
	if err != nil {
		c.wrapError(ctx, err)
		return
	}

	c.respondOK(ctx, "document pipeline retry initiated successfully", resp)
}

// MoveDocumentFolder handles PATCH /v1/documents/:id/folder to move a document into a folder.
func (c *Controllers) MoveDocumentFolder(ctx *gin.Context) {
	id, err := uuid.Parse(ctx.Param("id"))
	if err != nil {
		c.wrapError(ctx, constants.ErrBadRequest.Wrap(err))
		return
	}

	var req dtos.MoveRecordingRequest
	if err := ctx.ShouldBindJSON(&req); err != nil {
		c.wrapError(ctx, constants.ErrBadRequest.WithMessage(err.Error()))
		return
	}

	if err := c.svc.MoveDocumentFolder(ctx.Request.Context(), id, req); err != nil {
		c.wrapError(ctx, err)
		return
	}

	c.respondOK(ctx, "document moved successfully", nil)
}

// InitiateDocumentChatStream handles POST /v1/documents/:id/chat for interactive grounded RAG chat streaming.
func (c *Controllers) InitiateDocumentChatStream(ctx *gin.Context) {
	id, req, ownershipToken, ok := c.parseChatStreamRequest(ctx)
	if !ok {
		return
	}

	result, err := c.svc.InitiateDocumentChatStream(ctx.Request.Context(), id, ownershipToken, req)
	if err != nil {
		c.wrapError(ctx, err)
		return
	}

	c.streamChatSSE(ctx, id, result)
}

// CreateDocumentShareLink handles POST /v1/documents/:id/share to toggle public sharing for a document.
func (c *Controllers) CreateDocumentShareLink(ctx *gin.Context) {
	id, err := uuid.Parse(ctx.Param("id"))
	if err != nil {
		c.wrapError(ctx, constants.ErrBadRequest.Wrap(err))
		return
	}

	var req dtos.ShareToggleRequest
	if err := ctx.ShouldBindJSON(&req); err != nil {
		c.wrapError(ctx, constants.ErrBadRequest.WithMessage(err.Error()))
		return
	}

	if err := validations.ValidateShareToggleRequest(&req); err != nil {
		c.wrapError(ctx, constants.ErrBadRequest.WithMessage(err.Error()))
		return
	}

	resp, err := c.svc.CreateDocumentShareLink(ctx.Request.Context(), id, req)
	if err != nil {
		c.wrapError(ctx, err)
		return
	}

	c.respondOK(ctx, "document share settings updated successfully", resp)
}

// RegenerateDocumentSummary handles POST /v1/documents/:id/regenerate to regenerate a document summary.
func (c *Controllers) RegenerateDocumentSummary(ctx *gin.Context) {
	id, err := uuid.Parse(ctx.Param("id"))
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
	resp, err := c.svc.RegenerateDocumentSummary(ctx.Request.Context(), id, ownershipToken, req)
	if err != nil {
		c.wrapError(ctx, err)
		return
	}

	c.respondOK(ctx, "document summary regenerated successfully", resp)
}
