package controllers

import (
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"code-base-golang/internal/constants"
	"code-base-golang/internal/dtos"
	"code-base-golang/internal/pkg/ctxmeta"
	"code-base-golang/internal/validations"
)

// Register handles user registration request.
func (c *Controllers) Register(ctx *gin.Context) {
	var req dtos.RegisterRequest
	if err := ctx.ShouldBindJSON(&req); err != nil {
		c.wrapError(ctx, constants.ErrBadRequest.WithMessage("invalid request payload"))
		return
	}

	req.AnonToken = extractAnonToken(ctx, req.AnonToken)

	if err := validations.ValidateRegisterRequest(&req); err != nil {
		c.wrapError(ctx, constants.ErrBadRequest.WithMessage(err.Error()))
		return
	}

	user, err := c.svc.Register(ctx.Request.Context(), &req)
	if err != nil {
		c.wrapError(ctx, err)
		return
	}

	c.respondCreated(ctx, "User registered successfully", user)
}

// extractAnonToken retrieves anonymous session token from payload or request headers.
func extractAnonToken(ctx *gin.Context, currentToken string) string {
	currentToken = strings.TrimSpace(currentToken)
	if currentToken != "" {
		return currentToken
	}
	if headerToken := strings.TrimSpace(ctx.GetHeader("X-Anon-Token")); headerToken != "" {
		return headerToken
	}
	if authHeader := strings.TrimSpace(ctx.GetHeader("Authorization")); strings.HasPrefix(strings.ToLower(authHeader), "bearer ") {
		return strings.TrimSpace(authHeader[7:])
	}
	return ""
}

// Login handles user authentication and JWT session token generation.
func (c *Controllers) Login(ctx *gin.Context) {
	var req dtos.LoginRequest
	if err := ctx.ShouldBindJSON(&req); err != nil {
		c.wrapError(ctx, constants.ErrBadRequest.WithMessage("invalid request payload"))
		return
	}

	req.AnonToken = extractAnonToken(ctx, req.AnonToken)

	if err := validations.ValidateLoginRequest(&req); err != nil {
		c.wrapError(ctx, constants.ErrBadRequest.WithMessage(err.Error()))
		return
	}

	authResp, err := c.svc.Login(ctx.Request.Context(), &req)
	if err != nil {
		c.wrapError(ctx, err)
		return
	}

	c.respondOK(ctx, "Login successful", authResp)
}

// RefreshToken handles session token rotation request.
func (c *Controllers) RefreshToken(ctx *gin.Context) {
	var req dtos.RefreshTokenRequest
	if err := ctx.ShouldBindJSON(&req); err != nil {
		c.wrapError(ctx, constants.ErrBadRequest.WithMessage("invalid request payload"))
		return
	}

	if err := validations.ValidateRefreshTokenRequest(&req); err != nil {
		c.wrapError(ctx, constants.ErrBadRequest.WithMessage(err.Error()))
		return
	}

	authResp, err := c.svc.RefreshToken(ctx.Request.Context(), &req)
	if err != nil {
		c.wrapError(ctx, err)
		return
	}

	c.respondOK(ctx, "Token refreshed successfully", authResp)
}

// Logout handles session termination and refresh token revocation.
func (c *Controllers) Logout(ctx *gin.Context) {
	var req dtos.LogoutRequest
	if err := ctx.ShouldBindJSON(&req); err != nil {
		c.wrapError(ctx, constants.ErrBadRequest.WithMessage("invalid request payload"))
		return
	}

	if err := validations.ValidateLogoutRequest(&req); err != nil {
		c.wrapError(ctx, constants.ErrBadRequest.WithMessage(err.Error()))
		return
	}

	if err := c.svc.Logout(ctx.Request.Context(), &req); err != nil {
		c.wrapError(ctx, err)
		return
	}

	c.respondEmpty(ctx, "Logout successful")
}

// ForgotPassword handles requesting a password reset email.
// Always returns 200 OK with a generic message to prevent email enumeration.
func (c *Controllers) ForgotPassword(ctx *gin.Context) {
	var req dtos.ForgotPasswordRequest
	if err := ctx.ShouldBindJSON(&req); err != nil {
		c.wrapError(ctx, constants.ErrBadRequest.WithMessage("invalid request payload"))
		return
	}

	if err := validations.ValidateForgotPasswordRequest(&req); err != nil {
		c.wrapError(ctx, constants.ErrBadRequest.WithMessage(err.Error()))
		return
	}

	if err := c.svc.ForgotPassword(ctx.Request.Context(), &req); err != nil {
		c.wrapError(ctx, err)
		return
	}

	c.respondEmpty(ctx, "If your email is registered, you will receive a password reset link shortly")
}

// ResetPassword handles resetting the user password using a valid reset token.
func (c *Controllers) ResetPassword(ctx *gin.Context) {
	var req dtos.ResetPasswordRequest
	if err := ctx.ShouldBindJSON(&req); err != nil {
		c.wrapError(ctx, constants.ErrBadRequest.WithMessage("invalid request payload"))
		return
	}

	if err := validations.ValidateResetPasswordRequest(&req); err != nil {
		c.wrapError(ctx, constants.ErrBadRequest.WithMessage(err.Error()))
		return
	}

	if err := c.svc.ResetPassword(ctx.Request.Context(), &req); err != nil {
		c.wrapError(ctx, err)
		return
	}

	c.respondEmpty(ctx, "Password reset successfully")
}

// GetMe retrieves the authenticated user's profile and dynamic daily quota.
func (c *Controllers) GetMe(ctx *gin.Context) {
	userID, ok := ctxmeta.GetAuthUserID(ctx.Request.Context())
	if !ok || userID == uuid.Nil {
		c.wrapError(ctx, constants.ErrUnauthorized)
		return
	}

	profile, err := c.svc.GetProfile(ctx.Request.Context(), userID)
	if err != nil {
		c.wrapError(ctx, err)
		return
	}

	c.respondOK(ctx, "User profile retrieved successfully", profile)
}

// UpdateProfile handles updating the authenticated user's profile information.
func (c *Controllers) UpdateProfile(ctx *gin.Context) {
	userID, ok := ctxmeta.GetAuthUserID(ctx.Request.Context())
	if !ok || userID == uuid.Nil {
		c.wrapError(ctx, constants.ErrUnauthorized)
		return
	}

	var req dtos.UpdateProfileRequest
	if err := ctx.ShouldBindJSON(&req); err != nil {
		c.wrapError(ctx, constants.ErrBadRequest.WithMessage("invalid request payload"))
		return
	}

	if err := validations.ValidateUpdateProfileRequest(&req); err != nil {
		c.wrapError(ctx, constants.ErrBadRequest.WithMessage(err.Error()))
		return
	}

	profile, err := c.svc.UpdateProfile(ctx.Request.Context(), userID, &req)
	if err != nil {
		c.wrapError(ctx, err)
		return
	}

	c.respondOK(ctx, "User profile updated successfully", profile)
}

// ChangePassword handles password update for the authenticated user.
func (c *Controllers) ChangePassword(ctx *gin.Context) {
	userID, ok := ctxmeta.GetAuthUserID(ctx.Request.Context())
	if !ok || userID == uuid.Nil {
		c.wrapError(ctx, constants.ErrUnauthorized)
		return
	}

	var req dtos.ChangePasswordRequest
	if err := ctx.ShouldBindJSON(&req); err != nil {
		c.wrapError(ctx, constants.ErrBadRequest.WithMessage("invalid request payload"))
		return
	}

	if err := validations.ValidateChangePasswordRequest(&req); err != nil {
		c.wrapError(ctx, constants.ErrBadRequest.WithMessage(err.Error()))
		return
	}

	if err := c.svc.ChangePassword(ctx.Request.Context(), userID, &req); err != nil {
		c.wrapError(ctx, err)
		return
	}

	c.respondEmpty(ctx, "Password changed successfully")
}

// SetPassword sets an initial password for an OAuth-only user account.
func (c *Controllers) SetPassword(ctx *gin.Context) {
	userID, ok := ctxmeta.GetAuthUserID(ctx.Request.Context())
	if !ok || userID == uuid.Nil {
		c.wrapError(ctx, constants.ErrUnauthorized)
		return
	}

	var req dtos.SetPasswordRequest
	if err := ctx.ShouldBindJSON(&req); err != nil {
		c.wrapError(ctx, constants.ErrBadRequest.WithMessage("invalid request payload"))
		return
	}

	if err := validations.ValidateSetPasswordRequest(&req); err != nil {
		c.wrapError(ctx, constants.ErrBadRequest.WithMessage(err.Error()))
		return
	}

	if err := c.svc.SetPassword(ctx.Request.Context(), userID, &req); err != nil {
		c.wrapError(ctx, err)
		return
	}

	c.respondEmpty(ctx, "Password set successfully")
}

// GoogleLoginURL returns the Google OAuth 2.0 authorization URL and CSRF state for sign-in.
func (c *Controllers) GoogleLoginURL(ctx *gin.Context) {
	resp, err := c.svc.GetGoogleLoginAuthURL(ctx.Request.Context())
	if err != nil {
		c.wrapError(ctx, err)
		return
	}

	c.respondOK(ctx, "Google OAuth URL generated successfully", resp)
}

// GoogleLoginCallback exchanges a Google OAuth authorization code and issues session tokens.
func (c *Controllers) GoogleLoginCallback(ctx *gin.Context) {
	var req dtos.GoogleAuthCallbackRequest
	if err := ctx.ShouldBindJSON(&req); err != nil {
		c.wrapError(ctx, constants.ErrBadRequest.WithMessage("invalid request payload"))
		return
	}

	req.AnonToken = extractAnonToken(ctx, req.AnonToken)

	if err := validations.ValidateGoogleAuthCallbackRequest(&req); err != nil {
		c.wrapError(ctx, constants.ErrBadRequest.WithMessage(err.Error()))
		return
	}

	authResp, err := c.svc.GoogleLoginCallback(ctx.Request.Context(), &req)
	if err != nil {
		c.wrapError(ctx, err)
		return
	}

	c.respondOK(ctx, "Google login successful", authResp)
}

// AnonToken handles scoped anonymous session token generation for client apps via HTTP Basic Authentication.
func (c *Controllers) AnonToken(ctx *gin.Context) {
	clientID, clientSecret, ok := ctx.Request.BasicAuth()
	if !ok || clientID == "" || clientSecret == "" {
		c.wrapError(ctx, constants.ErrUnauthorized.WithMessage("missing or invalid HTTP Basic Auth credentials"))
		return
	}

	tokenResp, err := c.svc.GenerateAnonToken(ctx.Request.Context(), clientID, clientSecret)
	if err != nil {
		c.wrapError(ctx, err)
		return
	}

	c.respondOK(ctx, "Anonymous token issued successfully", tokenResp)
}

// VerifyEmail handles email verification request via 6-digit OTP code or magic link token.
func (c *Controllers) VerifyEmail(ctx *gin.Context) {
	var req dtos.VerifyEmailRequest
	if err := ctx.ShouldBindJSON(&req); err != nil {
		c.wrapError(ctx, constants.ErrBadRequest.WithMessage("invalid request payload"))
		return
	}

	if err := validations.ValidateVerifyEmailRequest(&req); err != nil {
		c.wrapError(ctx, constants.ErrBadRequest.WithMessage(err.Error()))
		return
	}

	authResp, err := c.svc.VerifyEmail(ctx.Request.Context(), &req)
	if err != nil {
		c.wrapError(ctx, err)
		return
	}

	c.respondOK(ctx, "Email verified successfully", authResp)
}

// ResendVerificationEmail sends a fresh verification code and magic link.
func (c *Controllers) ResendVerificationEmail(ctx *gin.Context) {
	var req dtos.ResendVerificationRequest
	if err := ctx.ShouldBindJSON(&req); err != nil {
		c.wrapError(ctx, constants.ErrBadRequest.WithMessage("invalid request payload"))
		return
	}

	if err := validations.ValidateResendVerificationRequest(&req); err != nil {
		c.wrapError(ctx, constants.ErrBadRequest.WithMessage(err.Error()))
		return
	}

	if err := c.svc.ResendVerificationEmail(ctx.Request.Context(), &req); err != nil {
		c.wrapError(ctx, err)
		return
	}

	c.respondEmpty(ctx, "Verification email sent successfully")
}

