// usage_controller.go — user and workspace AI usage statistics endpoints.
package controllers

import (
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"code-base-golang/internal/constants"
	"code-base-golang/internal/dtos"
	"code-base-golang/internal/pkg/ctxmeta"
)

// GetUserAIUsage handles GET /v1/usage/ai to retrieve AI token and duration usage statistics
// for the authenticated user or an authorized workspace.
func (c *Controllers) GetUserAIUsage(ctx *gin.Context) {
	userID, ok := ctxmeta.GetAuthUserID(ctx.Request.Context())
	if !ok || userID == uuid.Nil {
		c.wrapError(ctx, constants.ErrUnauthorized)
		return
	}

	var filter dtos.UserAIUsageFilter
	if err := ctx.ShouldBindQuery(&filter); err != nil {
		c.wrapError(ctx, constants.ErrBadRequest.WithMessage("invalid query parameters"))
		return
	}

	filter.SetDefaults()
	if err := filter.Validate(); err != nil {
		c.wrapError(ctx, constants.ErrBadRequest.WithMessage(err.Error()))
		return
	}

	resp, err := c.svc.GetUserAIUsageStats(ctx.Request.Context(), userID, filter)
	if err != nil {
		c.wrapError(ctx, err)
		return
	}

	c.respondOK(ctx, "AI usage statistics retrieved successfully", resp)
}
