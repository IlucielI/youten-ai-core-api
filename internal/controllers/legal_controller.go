package controllers

import (
	"github.com/gin-gonic/gin"

	"code-base-golang/internal/constants"
	"code-base-golang/internal/dtos"
)

// GetPublicLegalDocument handles GET /v1/legal/:type.
func (c *Controllers) GetPublicLegalDocument(ctx *gin.Context) {
	rawType := ctx.Param("type")

	resp, err := c.svc.GetPublicLegalDocument(ctx.Request.Context(), rawType)
	if err != nil {
		c.wrapError(ctx, err)
		return
	}

	c.respondOK(ctx, "Legal document retrieved successfully", resp)
}

// AdminListLegalDocuments handles GET /v1/admin/legal.
func (c *Controllers) AdminListLegalDocuments(ctx *gin.Context) {
	if _, ok := c.getAdminActionMeta(ctx); !ok {
		return
	}

	resp, err := c.svc.AdminListLegalDocuments(ctx.Request.Context())
	if err != nil {
		c.wrapError(ctx, err)
		return
	}

	c.respondOK(ctx, "Legal documents retrieved successfully", resp)
}

// AdminUpdateLegalDocument handles PUT /v1/admin/legal/:type.
func (c *Controllers) AdminUpdateLegalDocument(ctx *gin.Context) {
	meta, ok := c.getAdminActionMeta(ctx)
	if !ok {
		return
	}

	rawType := ctx.Param("type")

	var req dtos.UpdateLegalDocumentRequest
	if err := ctx.ShouldBindJSON(&req); err != nil {
		c.wrapError(ctx, constants.ErrBadRequest.WithMessage("invalid json payload"))
		return
	}
	if err := req.Validate(); err != nil {
		c.wrapError(ctx, constants.ErrBadRequest.WithMessage(err.Error()))
		return
	}

	resp, err := c.svc.AdminUpdateLegalDocument(ctx.Request.Context(), meta, rawType, req)
	if err != nil {
		c.wrapError(ctx, err)
		return
	}

	c.respondOK(ctx, "Legal document updated successfully", resp)
}
