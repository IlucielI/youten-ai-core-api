package dtos

import (
	"time"

	"github.com/google/uuid"
)

// RegisterRequest defines the input payload for user registration.
type RegisterRequest struct {
	Email     string `json:"email"`
	Password  string `json:"password"`
	FullName  string `json:"full_name"`
	AnonToken string `json:"anon_token,omitempty"`
}

// UserResponse represents the public user response representation.
type UserResponse struct {
	ID                 uuid.UUID  `json:"id"`
	Email              string     `json:"email"`
	FullName           string     `json:"full_name"`
	Status             string     `json:"status"`
	RoleID             *uuid.UUID `json:"role_id,omitempty"`
	RoleCode           string     `json:"role_code,omitempty"`
	RoleName           string     `json:"role_name,omitempty"`
	Permissions        []string   `json:"permissions,omitempty"`
	DailyQuota            int        `json:"daily_quota"`
	DailyQuotaOverride    *int       `json:"daily_quota_override,omitempty"`
	MaxFileSizeMB         int        `json:"max_file_size_mb"`
	MaxFileSizeMBOverride *int       `json:"max_file_size_mb_override,omitempty"`
	EmailVerified         bool       `json:"email_verified"`
	HasPassword           bool       `json:"has_password"`
	GoogleLinked          bool       `json:"google_linked"`
	CreatedAt             time.Time  `json:"created_at"`
}

// UserProfileResponse represents the detailed authenticated user profile with live daily quota calculations.
type UserProfileResponse struct {
	ID             uuid.UUID  `json:"id"`
	Email          string     `json:"email"`
	FullName       string     `json:"full_name"`
	Status         string     `json:"status"`
	RoleID         *uuid.UUID `json:"role_id,omitempty"`
	RoleCode       string     `json:"role_code,omitempty"`
	RoleName       string     `json:"role_name,omitempty"`
	Permissions    []string   `json:"permissions,omitempty"`
	DailyQuota     int        `json:"daily_quota"`
	QuotaUsedToday int        `json:"quota_used_today"`
	QuotaRemaining int        `json:"quota_remaining"`
	MaxFileSizeMB  int        `json:"max_file_size_mb"`
	EmailVerified  bool       `json:"email_verified"`
	CreatedAt      time.Time  `json:"created_at"`
}

// UpdateProfileRequest defines the input payload for updating user profile attributes.
type UpdateProfileRequest struct {
	FullName string `json:"full_name"`
}

// ChangePasswordRequest defines the input payload for changing an authenticated user's password.
type ChangePasswordRequest struct {
	OldPassword string `json:"old_password"`
	NewPassword string `json:"new_password"`
}

// LoginRequest defines the input payload for user authentication.
type LoginRequest struct {
	Email     string `json:"email"`
	Password  string `json:"password"`
	AnonToken string `json:"anon_token,omitempty"`
}

// AuthResponse represents the response envelope containing tokens and authenticated user info.
type AuthResponse struct {
	AccessToken            string       `json:"access_token"`
	RefreshToken           string       `json:"refresh_token"`
	TokenType              string       `json:"token_type"`
	ExpiresIn              int64        `json:"expires_in"`
	RefreshExpiresIn       int64        `json:"refresh_expires_in"`
	User                   UserResponse `json:"user"`
	ClaimedRecordingsCount int          `json:"claimed_recordings_count,omitempty"`
}

// RefreshTokenRequest defines the input payload for rotating session tokens.
type RefreshTokenRequest struct {
	RefreshToken string `json:"refresh_token"`
}

// LogoutRequest defines the input payload for terminating a session via refresh token.
type LogoutRequest struct {
	RefreshToken string `json:"refresh_token"`
}

// ForgotPasswordRequest defines the input payload for requesting a password reset email.
type ForgotPasswordRequest struct {
	Email string `json:"email"`
}

// ResetPasswordRequest defines the input payload for confirming a password reset with a valid token.
type ResetPasswordRequest struct {
	Token       string `json:"token"`
	NewPassword string `json:"new_password"`
}

// AnonTokenResponse represents the response envelope containing the scoped anonymous session token and its claims metadata.
type AnonTokenResponse struct {
	AnonToken string    `json:"anon_token"`
	SessionID uuid.UUID `json:"session_id"`
	ClientID  string    `json:"client_id"`
	TokenType string    `json:"token_type"`
	ExpiresIn int64     `json:"expires_in"`
	Scopes    []string  `json:"scopes"`
}

// VerifyEmailRequest defines the input payload for email verification via 6-digit code or magic token.
type VerifyEmailRequest struct {
	Email string `json:"email,omitempty"`
	Code  string `json:"code,omitempty"`
	Token string `json:"token,omitempty"`
}

// ResendVerificationRequest defines the input payload for requesting a new verification email.
type ResendVerificationRequest struct {
	Email string `json:"email"`
}

// RegisterResponse represents the response envelope returned upon successful registration.
type RegisterResponse struct {
	User                 UserResponse `json:"user"`
	RequiresVerification bool         `json:"requires_verification"`
	Message              string       `json:"message"`
}

// GoogleAuthURLResponse represents the Google OAuth login authorization URL and CSRF state.
type GoogleAuthURLResponse struct {
	AuthURL string `json:"auth_url"`
	State   string `json:"state"`
}

// GoogleAuthCallbackRequest defines the input payload for Google OAuth login callback.
type GoogleAuthCallbackRequest struct {
	Code      string `json:"code"`
	State     string `json:"state"`
	AnonToken string `json:"anon_token,omitempty"`
}

// SetPasswordRequest defines the input payload for setting an initial password on an OAuth-only account.
type SetPasswordRequest struct {
	NewPassword string `json:"new_password"`
}


