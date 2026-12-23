package services

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"code-base-golang/internal/constants"
	"code-base-golang/internal/dtos"
	"code-base-golang/internal/models"
	"code-base-golang/internal/pkg/apperror"
	"code-base-golang/internal/pkg/crypto"
	"code-base-golang/internal/pkg/ctxmeta"
	"code-base-golang/internal/pkg/hasher"
	"code-base-golang/internal/pkg/jwt"
	"code-base-golang/internal/templates"
)

// resolveDailyQuota returns the effective daily quota for a user, honoring a per-user override when set.
func resolveDailyQuota(user *models.User) int {
	if user.DailyQuotaOverride != nil {
		return *user.DailyQuotaOverride
	}
	if user.Role != nil && user.Role.DailyQuota > 0 {
		return user.Role.DailyQuota
	}
	return constants.DefaultUserDailyQuota
}

// ResolveMaxFileSizeMB returns the effective max file size in MB for a user, honoring overrides and role tiers.
func ResolveMaxFileSizeMB(user *models.User, fallbackMB int) int {
	if user != nil && user.MaxFileSizeMB != nil && *user.MaxFileSizeMB > 0 {
		return *user.MaxFileSizeMB
	}
	if user != nil && user.Role != nil && user.Role.MaxFileSizeMB != nil && *user.Role.MaxFileSizeMB > 0 {
		return *user.Role.MaxFileSizeMB
	}
	if fallbackMB > 0 {
		return fallbackMB
	}
	return constants.DefaultMaxFileSizeMB
}

func resolveMaxFileSizeMB(user *models.User, fallbackMB int) int {
	return ResolveMaxFileSizeMB(user, fallbackMB)
}

// defaultMemberPermissions returns baseline permissions granted to Free Member tier.
func defaultMemberPermissions() []string {
	return []string{
		string(constants.ScopeRecordingsCreate),
		string(constants.ScopeRecordingsRead),
		string(constants.ScopeRecordingsChat),
		string(constants.ScopeRecordingsShare),
		string(constants.ScopeProfileManage),
	}
}

// resolveUserRoleClaims resolves role code, permissions list, and daily quota for a user.
// It loads the user's role if available, falling back to Free Member baseline scopes
// so that tokens and response payloads never lose critical execution scopes upon token refresh.
func (s *Service) resolveUserRoleClaims(ctx context.Context, user *models.User) jwt.UserRoleClaims {
	if user == nil {
		return jwt.UserRoleClaims{
			RoleCode:    "FREE",
			Permissions: defaultMemberPermissions(),
			DailyQuota:  constants.DefaultUserDailyQuota,
		}
	}

	if user.Role == nil && user.RoleID != nil {
		if r, err := s.repo.FindUserRoleByID(ctx, *user.RoleID); err == nil && r != nil {
			user.Role = r
		}
	}

	var roleCode string
	var perms []string
	if user.Role != nil {
		roleCode = user.Role.Code
		perms = user.Role.PermissionsList()
	}

	if len(perms) == 0 {
		perms = defaultMemberPermissions()
		if roleCode == "" {
			roleCode = "FREE"
		}
	}

	return jwt.UserRoleClaims{
		RoleCode:    roleCode,
		Permissions: perms,
		DailyQuota:  resolveDailyQuota(user),
	}
}

// newUserResponse maps a user model into its public response representation.
func (s *Service) newUserResponse(user *models.User) dtos.UserResponse {
	var roleCode string
	var roleName string
	var permissions []string
	if user.Role != nil {
		roleCode = user.Role.Code
		roleName = user.Role.Name
		permissions = user.Role.PermissionsList()
	}
	return dtos.UserResponse{
		ID:                    user.ID,
		Email:                 user.Email,
		FullName:              user.FullName,
		Status:                string(user.Status),
		RoleID:                user.RoleID,
		RoleCode:              roleCode,
		RoleName:              roleName,
		Permissions:           permissions,
		DailyQuota:            resolveDailyQuota(user),
		DailyQuotaOverride:    user.DailyQuotaOverride,
		MaxFileSizeMB:         resolveMaxFileSizeMB(user, s.cfg.DefaultMaxFileSizeMB),
		MaxFileSizeMBOverride: user.MaxFileSizeMB,
		EmailVerified:         user.EmailVerified,
		HasPassword:           strings.TrimSpace(user.PasswordHash) != "",
		GoogleLinked:          user.GoogleSub != nil && *user.GoogleSub != "",
		CreatedAt:             user.CreatedAt,
	}
}

// Register creates a new user account with a hashed password and default daily quota.
func (s *Service) Register(ctx context.Context, req *dtos.RegisterRequest) (*dtos.UserResponse, error) {

	email := strings.TrimSpace(strings.ToLower(req.Email))

	// Check if user with this email already exists
	existingUser, err := s.repo.FindUserByEmail(ctx, email)
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, s.wrapError(ctx, err)
	}
	if existingUser != nil {
		return nil, constants.ErrEmailAlreadyExists
	}

	// Hash password with bcrypt cost 12
	passwordHash, err := hasher.HashPassword(req.Password)
	if err != nil {
		return nil, s.wrapError(ctx, err)
	}

	// Find default user role
	defaultRole, err := s.repo.FindDefaultUserRole(ctx)
	var defaultRoleID *uuid.UUID
	if err == nil && defaultRole != nil {
		defaultRoleID = &defaultRole.ID
	} else {
		fallbackID := uuid.MustParse("00000000-0000-0000-0000-000000000020")
		defaultRoleID = &fallbackID
	}

	user := &models.User{
		Email:         email,
		PasswordHash:  passwordHash,
		FullName:      strings.TrimSpace(req.FullName),
		Status:        constants.UserStatusPending,
		RoleID:        defaultRoleID,
		EmailVerified: false,
	}

	if err := s.repo.CreateUser(ctx, user); err != nil {
		return nil, s.wrapError(ctx, err)
	}

	user.Role = defaultRole

	if req.AnonToken != "" {
		s.autoClaimGuestRecordings(ctx, user.ID, req.AnonToken)
	}

	// Generate verification token and 6-digit code
	code, rawToken, codeHash, tokenHash, err := generateVerificationCodeAndToken(email)
	if err == nil {
		expiresAt := time.Now().Add(24 * time.Hour)
		_ = s.repo.CreateAuthToken(ctx, &models.AuthToken{
			UserID:    user.ID,
			Type:      constants.AuthTokenTypeEmailVerification,
			TokenHash: tokenHash,
			ExpiresAt: expiresAt,
		})
		_ = s.repo.CreateAuthToken(ctx, &models.AuthToken{
			UserID:    user.ID,
			Type:      constants.AuthTokenTypeEmailVerificationCode,
			TokenHash: codeHash,
			ExpiresAt: expiresAt,
		})
		if s.mailer != nil {
			go func() {
				bgCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
				defer cancel()
				_ = s.sendVerificationEmail(bgCtx, user.Email, user.FullName, code, rawToken)
			}()
		}
	}

	resp := s.newUserResponse(user)
	return &resp, nil
}

// autoClaimGuestRecordings claims any pending guest recordings associated with the anon_token or ownership token.
func (s *Service) autoClaimGuestRecordings(ctx context.Context, userID uuid.UUID, rawAnonToken string) int {
	rawAnonToken = strings.TrimSpace(rawAnonToken)
	if rawAnonToken == "" {
		return 0
	}

	tokens := []string{rawAnonToken}
	if anonClaims, err := jwt.ValidateAnonToken(s.cfg, rawAnonToken); err == nil && anonClaims != nil {
		tokens = append(tokens, anonClaims.SessionID.String())
	}

	claimedIDs, err := s.repo.ClaimRecordingsByTokens(ctx, tokens, userID)
	if err != nil {
		return 0
	}
	return len(claimedIDs)
}

// Login authenticates a user by email and password, returning an access and refresh token pair.
func (s *Service) Login(ctx context.Context, req *dtos.LoginRequest) (*dtos.AuthResponse, error) {

	email := strings.TrimSpace(strings.ToLower(req.Email))

	user, err := s.repo.FindUserByEmail(ctx, email)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, constants.ErrInvalidCredentials
		}
		return nil, s.wrapError(ctx, err)
	}

	if user == nil {
		return nil, constants.ErrInvalidCredentials
	}

	if user.Status != constants.UserStatusActive && user.Status != constants.UserStatusPending {
		return nil, constants.ErrInvalidCredentials
	}

	if strings.TrimSpace(user.PasswordHash) == "" {
		return nil, constants.ErrBadRequest.WithMessage("this account uses Google Sign-In; please continue with Google or reset your password")
	}

	if !hasher.VerifyPassword(user.PasswordHash, req.Password) {
		return nil, constants.ErrInvalidCredentials
	}

	if !user.EmailVerified || user.Status == constants.UserStatusPending {
		return nil, constants.ErrEmailNotVerified
	}

	return s.issueAuthTokens(ctx, user, req.AnonToken)
}

// issueAuthTokens generates an access/refresh token pair, persists the refresh token,
// optionally auto-claims guest recordings, and builds AuthResponse.
func (s *Service) issueAuthTokens(ctx context.Context, user *models.User, anonToken string) (*dtos.AuthResponse, error) {
	claims := s.resolveUserRoleClaims(ctx, user)

	sessionID := uuid.New().String()
	tokenPair, err := jwt.GenerateTokenPair(s.cfg, user.ID, user.Email, sessionID, claims)
	if err != nil {
		return nil, s.wrapError(ctx, err)
	}

	refreshTokenHash := hasher.HashToken(tokenPair.RefreshToken)
	authToken := &models.AuthToken{
		UserID:    user.ID,
		Type:      constants.AuthTokenTypeRefresh,
		TokenHash: refreshTokenHash,
		ExpiresAt: time.Now().Add(s.cfg.JWTRefreshExpiration),
	}

	if err := s.repo.CreateAuthToken(ctx, authToken); err != nil {
		return nil, s.wrapError(ctx, err)
	}

	claimedCount := 0
	if anonToken != "" {
		claimedCount = s.autoClaimGuestRecordings(ctx, user.ID, anonToken)
	}

	return &dtos.AuthResponse{
		AccessToken:            tokenPair.AccessToken,
		RefreshToken:           tokenPair.RefreshToken,
		TokenType:              tokenPair.TokenType,
		ExpiresIn:              tokenPair.ExpiresIn,
		RefreshExpiresIn:       tokenPair.RefreshExpiresIn,
		User:                   s.newUserResponse(user),
		ClaimedRecordingsCount: claimedCount,
	}, nil
}

// RefreshToken rotates session tokens by validating the active refresh token, revoking it, and issuing a new token pair.
func (s *Service) RefreshToken(ctx context.Context, req *dtos.RefreshTokenRequest) (*dtos.AuthResponse, error) {
	rawToken := strings.TrimSpace(req.RefreshToken)

	// 1. Validate JWT structure and signature
	claims, err := jwt.ValidateToken(s.cfg, rawToken)
	if err != nil || claims == nil || claims.TokenType != constants.JWTTokenTypeRefresh {
		return nil, constants.ErrInvalidToken
	}

	// 2. Lookup unrevoked, unexpired token in database by SHA-256 hash
	tokenHash := hasher.HashToken(rawToken)
	authToken, err := s.repo.FindAuthTokenByHashAndType(ctx, tokenHash, constants.AuthTokenTypeRefresh)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, constants.ErrInvalidToken
		}
		return nil, s.wrapError(ctx, err)
	}
	if authToken == nil {
		return nil, constants.ErrInvalidToken
	}

	// 3. Retrieve associated user and verify active status
	user, err := s.repo.FindUserByID(ctx, authToken.UserID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, constants.ErrInvalidToken
		}
		return nil, s.wrapError(ctx, err)
	}
	if user == nil || user.Status != constants.UserStatusActive {
		// Invalidate token for inactive user
		if revokeErr := s.repo.RevokeAuthToken(ctx, authToken.ID); revokeErr != nil {
			return nil, s.wrapError(ctx, revokeErr)
		}
		return nil, constants.ErrInvalidToken
	}

	roleClaims := s.resolveUserRoleClaims(ctx, user)

	// 4. Generate fresh token pair with a new session ID
	sessionID := uuid.New().String()
	tokenPair, err := jwt.GenerateTokenPair(s.cfg, user.ID, user.Email, sessionID, roleClaims)
	if err != nil {
		return nil, s.wrapError(ctx, err)
	}

	// 5. Atomically rotate tokens: revoke old refresh token and insert new refresh token in transaction
	newTokenHash := hasher.HashToken(tokenPair.RefreshToken)
	newAuthToken := &models.AuthToken{
		UserID:    user.ID,
		Type:      constants.AuthTokenTypeRefresh,
		TokenHash: newTokenHash,
		ExpiresAt: time.Now().Add(s.cfg.JWTRefreshExpiration),
	}

	if err := s.repo.RotateAuthToken(ctx, authToken.ID, newAuthToken); err != nil {
		return nil, s.wrapError(ctx, err)
	}

	return &dtos.AuthResponse{
		AccessToken:      tokenPair.AccessToken,
		RefreshToken:     tokenPair.RefreshToken,
		TokenType:        tokenPair.TokenType,
		ExpiresIn:        tokenPair.ExpiresIn,
		RefreshExpiresIn: tokenPair.RefreshExpiresIn,
		User:             s.newUserResponse(user),
	}, nil
}

// Logout terminates a user session by revoking the provided refresh token.
// Revocation is implemented idempotently: if the token is non-existent, expired, or already revoked,
// the method returns nil so that callers can safely terminate sessions without error.
func (s *Service) Logout(ctx context.Context, req *dtos.LogoutRequest) error {
	refreshToken := strings.TrimSpace(req.RefreshToken)

	tokenHash := hasher.HashToken(refreshToken)
	authToken, err := s.repo.FindAuthTokenByHashAndType(ctx, tokenHash, constants.AuthTokenTypeRefresh)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil
		}
		return s.wrapError(ctx, err)
	}
	if authToken == nil {
		return nil
	}

	if err := s.repo.RevokeAuthToken(ctx, authToken.ID); err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil
		}
		return s.wrapError(ctx, err)
	}

	return nil
}

// ForgotPassword initiates the password recovery flow by generating a one-time reset token
// and dispatching a transactional reset email. To prevent email enumeration attacks, this method
// always succeeds silently (returns nil) even if the email does not exist in the system.
func (s *Service) ForgotPassword(ctx context.Context, req *dtos.ForgotPasswordRequest) error {
	email := strings.TrimSpace(strings.ToLower(req.Email))

	// Look up user by email
	user, err := s.repo.FindUserByEmail(ctx, email)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			// Non-existent email: return nil to prevent account enumeration
			return nil
		}
		return s.wrapError(ctx, err)
	}
	if user == nil || user.Status != constants.UserStatusActive {
		// Inactive or missing user: safe no-op response
		return nil
	}

	// Generate secure 32-byte cryptographically random token
	randomBytes := make([]byte, 32)
	if _, err := rand.Read(randomBytes); err != nil {
		return s.wrapError(ctx, err)
	}
	rawToken := hex.EncodeToString(randomBytes)
	tokenHash := hasher.HashToken(rawToken)

	// Revoke any previous unconsumed reset tokens for this user
	if err := s.repo.RevokeAllAuthTokensByUserID(ctx, user.ID, constants.AuthTokenTypeReset); err != nil {
		return s.wrapError(ctx, err)
	}

	// Store new reset token with 15-minute expiry
	authToken := &models.AuthToken{
		UserID:    user.ID,
		Type:      constants.AuthTokenTypeReset,
		TokenHash: tokenHash,
		ExpiresAt: time.Now().Add(15 * time.Minute),
	}
	if err := s.repo.CreateAuthToken(ctx, authToken); err != nil {
		return s.wrapError(ctx, err)
	}

	// Dispatch transactional email if mailer is configured
	if s.mailer != nil {
		appURL := strings.TrimRight(s.cfg.AppURL, "/")
		if appURL == "" {
			appURL = "http://localhost:3000"
		}
		resetURL := fmt.Sprintf("%s/reset-password?token=%s", appURL, rawToken)

		htmlBody, textBody, err := templates.RenderResetPasswordEmail(templates.ResetPasswordEmailData{
			FullName: user.FullName,
			Token:    rawToken,
			ResetURL: resetURL,
		})
		if err != nil {
			return s.wrapError(ctx, fmt.Errorf("render reset password email template: %w", err))
		}

		msg := dtos.EmailMessage{
			To:       []string{user.Email},
			Subject:  "Reset Your Password - Youten AI",
			TextBody: textBody,
			HTMLBody: htmlBody,
		}
		if err := s.mailer.Send(ctx, msg); err != nil {
			return s.wrapError(ctx, err)
		}
	}

	return nil
}

// ResetPassword confirms a password reset request using a valid, unexpired reset token.
// Upon successful reset, the user's password is updated with bcrypt hash, the reset token
// is marked as revoked, and all other active user sessions (refresh tokens) are revoked.
func (s *Service) ResetPassword(ctx context.Context, req *dtos.ResetPasswordRequest) error {
	token := strings.TrimSpace(req.Token)

	// Hash raw token with SHA256 to query database
	tokenHash := hasher.HashToken(token)

	// Retrieve valid unrevoked, unexpired reset token
	authToken, err := s.repo.FindAuthTokenByHashAndType(ctx, tokenHash, constants.AuthTokenTypeReset)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return constants.ErrInvalidToken.WithMessage("invalid or expired reset token")
		}
		return s.wrapError(ctx, err)
	}
	if authToken == nil {
		return constants.ErrInvalidToken.WithMessage("invalid or expired reset token")
	}

	// Retrieve user by ID
	user, err := s.repo.FindUserByID(ctx, authToken.UserID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return constants.ErrNotFound.WithMessage("user not found")
		}
		return s.wrapError(ctx, err)
	}
	if user == nil || user.Status != constants.UserStatusActive {
		return constants.ErrUserInactive
	}

	// Hash new password using bcrypt
	passwordHash, err := hasher.HashPassword(req.NewPassword)
	if err != nil {
		return s.wrapError(ctx, err)
	}

	// Update user's password in database
	if err := s.repo.UpdateUserPassword(ctx, user.ID, passwordHash); err != nil {
		return s.wrapError(ctx, err)
	}

	// Mark the reset token as consumed
	if err := s.repo.RevokeAuthToken(ctx, authToken.ID); err != nil {
		return s.wrapError(ctx, err)
	}

	// Invalidate all other active sessions (refresh tokens) for security
	if err := s.repo.RevokeAllAuthTokensByUserID(ctx, user.ID, constants.AuthTokenTypeRefresh); err != nil {
		return s.wrapError(ctx, err)
	}

	return nil
}

// Authenticate validates a JWT token (user access token or scoped anonymous session token)
// and returns the AuthUser context metadata.
func (s *Service) Authenticate(ctx context.Context, tokenStr string) (*ctxmeta.AuthUser, error) {
	// 1. Attempt validation as registered user access token
	claims, err := jwt.ValidateToken(s.cfg, tokenStr)
	if err == nil && claims != nil && claims.TokenType == constants.JWTTokenTypeAccess {
		return &ctxmeta.AuthUser{
			UserID:      claims.UserID,
			Email:       claims.Email,
			SessionID:   claims.SessionID,
			RoleCode:    claims.RoleCode,
			Permissions: claims.Permissions,
			DailyQuota:  claims.DailyQuota,
			IsGuest:     false,
		}, nil
	}

	// 2. Attempt validation as scoped anonymous guest session token
	anonClaims, aErr := jwt.ValidateAnonToken(s.cfg, tokenStr)
	if aErr == nil && anonClaims != nil && anonClaims.TokenType == constants.JWTTokenTypeAnonAccess {
		return &ctxmeta.AuthUser{
			UserID:      anonClaims.SessionID,
			Email:       "",
			SessionID:   anonClaims.SessionID.String(),
			RoleCode:    "ANON",
			Permissions: anonClaims.Scopes,
			DailyQuota:  constants.DefaultGuestDailyQuota,
			IsGuest:     true,
		}, nil
	}

	// 3. Attempt validation as staff administrator token
	adminClaims, adErr := jwt.ValidateAdminToken(s.cfg, tokenStr)
	if adErr == nil && adminClaims != nil && adminClaims.TokenType == constants.JWTTokenTypeAdminAccess {
		return &ctxmeta.AuthUser{
			UserID:      adminClaims.AdminID,
			Email:       adminClaims.Username,
			SessionID:   adminClaims.AdminID.String(),
			RoleCode:    "ADMIN",
			Permissions: []string{"*"},
			DailyQuota:  999999,
			IsGuest:     false,
		}, nil
	}

	return nil, constants.ErrInvalidToken
}

// AuthenticateAdmin validates an Admin JWT token, checks its validity and status, and returns the AdminAuthUser context metadata.
func (s *Service) AuthenticateAdmin(ctx context.Context, tokenStr string) (*ctxmeta.AdminAuthUser, error) {
	claims, err := jwt.ValidateAdminToken(s.cfg, tokenStr)
	if err != nil || claims == nil {
		return nil, constants.ErrInvalidToken
	}
	if claims.TokenType != constants.JWTTokenTypeAdminAccess {
		return nil, constants.ErrInvalidToken
	}

	// Verify admin exists and is active in database
	admin, err := s.repo.FindAdminByID(ctx, claims.AdminID)
	if err != nil || admin == nil {
		return nil, constants.ErrUnauthorized
	}
	if admin.Status != constants.UserStatusActive {
		return nil, constants.ErrUserInactive
	}

	var permissions []string
	roleName := ""
	if admin.Role != nil {
		roleName = admin.Role.Name
		permissions = admin.Role.PermissionsList()
	}

	return &ctxmeta.AdminAuthUser{
		AdminID:     admin.ID,
		Username:    admin.Username,
		FullName:    admin.FullName,
		RoleID:      admin.RoleID,
		RoleName:    roleName,
		Permissions: permissions,
	}, nil
}

// GetProfile retrieves the profile and dynamic daily quota calculation for an authenticated user.
func (s *Service) GetProfile(ctx context.Context, userID uuid.UUID) (*dtos.UserProfileResponse, error) {
	user, err := s.repo.FindUserByID(ctx, userID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, constants.ErrUserNotFound
		}
		return nil, s.wrapError(ctx, err)
	}

	claims := s.resolveUserRoleClaims(ctx, user)
	roleCode := claims.RoleCode
	roleName := ""
	if user.Role != nil {
		roleName = user.Role.Name
	}
	permissions := claims.Permissions
	dailyQuota := claims.DailyQuota

	countToday, err := s.repo.CountUserRecordingsToday(ctx, user.ID)
	if err != nil {
		return nil, s.wrapError(ctx, err)
	}

	quotaUsedToday := int(countToday)
	quotaRemaining := dailyQuota - quotaUsedToday
	if quotaRemaining < 0 {
		quotaRemaining = 0
	}

	maxFileSizeMB := resolveMaxFileSizeMB(user, s.cfg.DefaultMaxFileSizeMB)

	return &dtos.UserProfileResponse{
		ID:             user.ID,
		Email:          user.Email,
		FullName:       user.FullName,
		Status:         string(user.Status),
		RoleID:         user.RoleID,
		RoleCode:       roleCode,
		RoleName:       roleName,
		Permissions:    permissions,
		DailyQuota:     dailyQuota,
		QuotaUsedToday: quotaUsedToday,
		QuotaRemaining: quotaRemaining,
		MaxFileSizeMB:  maxFileSizeMB,
		EmailVerified:  user.EmailVerified,
		CreatedAt:      user.CreatedAt,
	}, nil
}

// UpdateProfile updates mutable profile attributes for the authenticated user and returns the refreshed profile.
func (s *Service) UpdateProfile(ctx context.Context, userID uuid.UUID, req *dtos.UpdateProfileRequest) (*dtos.UserProfileResponse, error) {
	fullName := strings.TrimSpace(req.FullName)

	if err := s.repo.UpdateUserFullName(ctx, userID, fullName); err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, constants.ErrUserNotFound
		}
		return nil, s.wrapError(ctx, err)
	}

	return s.GetProfile(ctx, userID)
}

// ChangePassword verifies the user's current password and securely updates it with a new hashed password.
// All other active refresh sessions for the user are revoked upon successful password change.
func (s *Service) ChangePassword(ctx context.Context, userID uuid.UUID, req *dtos.ChangePasswordRequest) error {
	user, err := s.repo.FindUserByID(ctx, userID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return constants.ErrUserNotFound
		}
		return s.wrapError(ctx, err)
	}
	if user == nil || user.Status != constants.UserStatusActive {
		return constants.ErrUserInactive
	}

	if strings.TrimSpace(user.PasswordHash) == "" {
		return constants.ErrBadRequest.WithMessage("no password set; please use set-password")
	}

	// Verify old password against stored hash
	if !hasher.VerifyPassword(user.PasswordHash, req.OldPassword) {
		return constants.ErrBadRequest.WithMessage("current password is incorrect")
	}

	// Hash new password using bcrypt
	newPasswordHash, err := hasher.HashPassword(req.NewPassword)
	if err != nil {
		return s.wrapError(ctx, err)
	}

	// Update user password in database
	if err := s.repo.UpdateUserPassword(ctx, user.ID, newPasswordHash); err != nil {
		return s.wrapError(ctx, err)
	}

	// Revoke all other active sessions (refresh tokens) for security
	if err := s.repo.RevokeAllAuthTokensByUserID(ctx, user.ID, constants.AuthTokenTypeRefresh); err != nil {
		return s.wrapError(ctx, err)
	}

	return nil
}

// SetPassword sets an initial password for an OAuth-only account that has no password_hash yet.
func (s *Service) SetPassword(ctx context.Context, userID uuid.UUID, req *dtos.SetPasswordRequest) error {
	user, err := s.repo.FindUserByID(ctx, userID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return constants.ErrUserNotFound
		}
		return s.wrapError(ctx, err)
	}
	if user == nil || user.Status != constants.UserStatusActive {
		return constants.ErrUserInactive
	}
	if strings.TrimSpace(user.PasswordHash) != "" {
		return constants.ErrBadRequest.WithMessage("password is already set; please use change-password")
	}

	passwordHash, err := hasher.HashPassword(req.NewPassword)
	if err != nil {
		return s.wrapError(ctx, err)
	}

	if err := s.repo.UpdateUserPassword(ctx, user.ID, passwordHash); err != nil {
		return s.wrapError(ctx, err)
	}

	return nil
}

const (
	googleOAuthStatePrefix = "google_login:"
	googleOAuthStateTTL    = 10 * time.Minute
	googleOAuthAuthBaseURL = "https://accounts.google.com/o/oauth2/v2/auth"
	googleOAuthTokenURL    = "https://oauth2.googleapis.com/token"
	googleOAuthUserInfoURL = "https://www.googleapis.com/oauth2/v2/userinfo"
)

type googleUserInfo struct {
	ID            string `json:"id"`
	Email         string `json:"email"`
	VerifiedEmail bool   `json:"verified_email"`
	Name          string `json:"name"`
}

func (s *Service) oauthHTTPClient() *http.Client {
	if s.googleOAuthHTTPClient != nil {
		return s.googleOAuthHTTPClient
	}
	return &http.Client{Timeout: 15 * time.Second}
}

// GetGoogleLoginAuthURL generates the Google OAuth 2.0 sign-in URL with an encrypted CSRF state token.
func (s *Service) GetGoogleLoginAuthURL(ctx context.Context) (*dtos.GoogleAuthURLResponse, error) {
	if strings.TrimSpace(s.cfg.GoogleOAuthClientID) == "" {
		return nil, apperror.New(http.StatusServiceUnavailable, constants.ErrCodeFeatureComingSoon, "google sign-in is currently unavailable")
	}

	randomBytes := make([]byte, 16)
	if _, err := rand.Read(randomBytes); err != nil {
		return nil, s.wrapError(ctx, err)
	}

	statePayload := fmt.Sprintf("%s%s:%d", googleOAuthStatePrefix, hex.EncodeToString(randomBytes), time.Now().Unix())
	encryptedState, err := crypto.Encrypt(statePayload, s.getCalendarEncryptionKey())
	if err != nil {
		return nil, s.wrapError(ctx, fmt.Errorf("failed to generate secure oauth state: %w", err))
	}

	params := url.Values{}
	params.Set("client_id", s.cfg.GoogleOAuthClientID)
	params.Set("redirect_uri", s.cfg.GoogleOAuthLoginRedirectURI)
	params.Set("response_type", "code")
	params.Set("scope", "openid email profile")
	params.Set("access_type", "online")
	params.Set("prompt", "select_account")
	params.Set("state", encryptedState)

	return &dtos.GoogleAuthURLResponse{
		AuthURL: fmt.Sprintf("%s?%s", googleOAuthAuthBaseURL, params.Encode()),
		State:   encryptedState,
	}, nil
}

// GoogleLoginCallback verifies the OAuth state, exchanges the code with Google,
// finds or creates the user, auto-claims any guest recordings, and issues session tokens.
func (s *Service) GoogleLoginCallback(ctx context.Context, req *dtos.GoogleAuthCallbackRequest) (*dtos.AuthResponse, error) {
	if strings.TrimSpace(s.cfg.GoogleOAuthClientID) == "" || strings.TrimSpace(s.cfg.GoogleOAuthClientSecret) == "" {
		return nil, apperror.New(http.StatusServiceUnavailable, constants.ErrCodeFeatureComingSoon, "google sign-in is currently unavailable")
	}

	if err := s.validateGoogleLoginState(req.State); err != nil {
		return nil, err
	}

	info, err := s.exchangeGoogleLoginCode(ctx, req.Code)
	if err != nil {
		return nil, err
	}

	if !info.VerifiedEmail {
		return nil, constants.ErrBadRequest.WithMessage("google account email is not verified")
	}
	if strings.TrimSpace(info.ID) == "" || strings.TrimSpace(info.Email) == "" {
		return nil, constants.ErrBadRequest.WithMessage("incomplete google user profile")
	}

	user, err := s.findOrCreateGoogleUser(ctx, info)
	if err != nil {
		return nil, err
	}

	return s.issueAuthTokens(ctx, user, req.AnonToken)
}

func (s *Service) validateGoogleLoginState(state string) error {
	decrypted, err := crypto.Decrypt(state, s.getCalendarEncryptionKey())
	if err != nil || !strings.HasPrefix(decrypted, googleOAuthStatePrefix) {
		return constants.ErrBadRequest.WithMessage("invalid or expired oauth state")
	}

	parts := strings.Split(decrypted, ":")
	if len(parts) != 3 {
		return constants.ErrBadRequest.WithMessage("invalid or expired oauth state")
	}

	ts, err := strconv.ParseInt(parts[2], 10, 64)
	if err != nil || ts <= 0 {
		return constants.ErrBadRequest.WithMessage("invalid or expired oauth state")
	}

	issuedAt := time.Unix(ts, 0)
	age := time.Since(issuedAt)
	if age > googleOAuthStateTTL || age < -time.Minute {
		return constants.ErrBadRequest.WithMessage("invalid or expired oauth state")
	}
	return nil
}

func (s *Service) exchangeGoogleLoginCode(ctx context.Context, code string) (*googleUserInfo, error) {
	data := url.Values{}
	data.Set("code", code)
	data.Set("client_id", s.cfg.GoogleOAuthClientID)
	data.Set("client_secret", s.cfg.GoogleOAuthClientSecret)
	data.Set("redirect_uri", s.cfg.GoogleOAuthLoginRedirectURI)
	data.Set("grant_type", "authorization_code")

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, googleOAuthTokenURL, strings.NewReader(data.Encode()))
	if err != nil {
		return nil, s.wrapError(ctx, fmt.Errorf("failed to create google token request: %w", err))
	}
	httpReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	resp, err := s.oauthHTTPClient().Do(httpReq)
	if err != nil {
		return nil, constants.ErrBadRequest.WithMessage("google token exchange failed")
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil || resp.StatusCode != http.StatusOK {
		return nil, constants.ErrBadRequest.WithMessage("google token exchange failed")
	}

	var tokenResp struct {
		AccessToken string `json:"access_token"`
	}
	if err := json.Unmarshal(body, &tokenResp); err != nil || strings.TrimSpace(tokenResp.AccessToken) == "" {
		return nil, constants.ErrBadRequest.WithMessage("invalid google token response")
	}

	return s.fetchGoogleUserInfo(ctx, tokenResp.AccessToken)
}

func (s *Service) fetchGoogleUserInfo(ctx context.Context, accessToken string) (*googleUserInfo, error) {
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodGet, googleOAuthUserInfoURL, nil)
	if err != nil {
		return nil, s.wrapError(ctx, fmt.Errorf("failed to create google userinfo request: %w", err))
	}
	httpReq.Header.Set("Authorization", "Bearer "+accessToken)

	resp, err := s.oauthHTTPClient().Do(httpReq)
	if err != nil {
		return nil, constants.ErrBadRequest.WithMessage("failed to fetch google user profile")
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, constants.ErrBadRequest.WithMessage("failed to fetch google user profile")
	}

	var info googleUserInfo
	if err := json.NewDecoder(resp.Body).Decode(&info); err != nil {
		return nil, constants.ErrBadRequest.WithMessage("invalid google user profile response")
	}
	return &info, nil
}

func (s *Service) findOrCreateGoogleUser(ctx context.Context, info *googleUserInfo) (*models.User, error) {
	email := strings.ToLower(strings.TrimSpace(info.Email))

	user, err := s.repo.FindUserByGoogleSub(ctx, info.ID)
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, s.wrapError(ctx, err)
	}

	if user == nil {
		user, err = s.repo.FindUserByEmail(ctx, email)
		if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, s.wrapError(ctx, err)
		}
	}

	if user != nil {
		if err := s.syncExistingGoogleUser(ctx, user, info); err != nil {
			return nil, err
		}
		return user, nil
	}

	defaultRole, roleErr := s.repo.FindDefaultUserRole(ctx)
	var defaultRoleID *uuid.UUID
	if roleErr == nil && defaultRole != nil {
		defaultRoleID = &defaultRole.ID
	} else {
		fallbackID := uuid.MustParse("00000000-0000-0000-0000-000000000020")
		defaultRoleID = &fallbackID
	}

	fullName := strings.TrimSpace(info.Name)
	if fullName == "" {
		fullName = strings.Split(email, "@")[0]
	}
	sub := info.ID

	newUser := &models.User{
		Email:         email,
		GoogleSub:     &sub,
		FullName:      fullName,
		Status:        constants.UserStatusActive,
		RoleID:        defaultRoleID,
		EmailVerified: true,
	}
	if err := s.repo.CreateUser(ctx, newUser); err != nil {
		return nil, s.wrapError(ctx, err)
	}
	newUser.Role = defaultRole
	return newUser, nil
}

func (s *Service) syncExistingGoogleUser(ctx context.Context, user *models.User, info *googleUserInfo) error {
	if user.Status == constants.UserStatusSuspended {
		return constants.ErrUserInactive
	}
	if user.GoogleSub != nil && *user.GoogleSub != info.ID {
		return constants.ErrConflict.WithMessage("this email is already linked to another Google account")
	}

	if user.GoogleSub == nil {
		if err := s.repo.UpdateUserGoogleSub(ctx, user.ID, info.ID); err != nil {
			return s.wrapError(ctx, err)
		}
		sub := info.ID
		user.GoogleSub = &sub
	}

	if !user.EmailVerified || user.Status == constants.UserStatusPending {
		if err := s.repo.MarkEmailVerified(ctx, user.ID); err != nil {
			return s.wrapError(ctx, err)
		}
		user.EmailVerified = true
		user.Status = constants.UserStatusActive
	}

	trimmedName := strings.TrimSpace(info.Name)
	if strings.TrimSpace(user.FullName) == "" && trimmedName != "" {
		if err := s.repo.UpdateUserFullName(ctx, user.ID, trimmedName); err != nil {
			return s.wrapError(ctx, err)
		}
		user.FullName = trimmedName
	}
	return nil
}

// GenerateAnonToken authenticates a client application via its client_id and secret,
// and issues a scoped 7-day anonymous session token.
func (s *Service) GenerateAnonToken(ctx context.Context, clientID, clientSecret string) (*dtos.AnonTokenResponse, error) {
	cleanClientID := strings.TrimSpace(clientID)
	cleanSecret := strings.TrimSpace(clientSecret)

	if cleanClientID == "" || cleanSecret == "" {
		return nil, constants.ErrUnauthorized.WithMessage("missing basic auth client credentials")
	}

	clientApp, err := s.repo.FindClientAppByClientID(ctx, cleanClientID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, constants.ErrUnauthorized.WithMessage("invalid basic auth client credentials")
		}
		return nil, s.wrapError(ctx, err)
	}

	if !clientApp.IsActive {
		return nil, constants.ErrUnauthorized.WithMessage("client application is inactive or revoked")
	}

	if !hasher.VerifyPassword(clientApp.ClientSecretHash, cleanSecret) {
		return nil, constants.ErrUnauthorized.WithMessage("invalid basic auth client credentials")
	}

	scopes := clientApp.ScopesList()
	if len(scopes) == 0 {
		scopes = constants.DefaultClientAppScopes()
	}

	sessionID := uuid.New()
	tokenStr, expiresIn, err := jwt.GenerateAnonToken(s.cfg, sessionID, clientApp.ClientID, scopes)
	if err != nil {
		return nil, s.wrapError(ctx, err)
	}

	return &dtos.AnonTokenResponse{
		AnonToken: tokenStr,
		SessionID: sessionID,
		ClientID:  clientApp.ClientID,
		TokenType: "Bearer",
		ExpiresIn: expiresIn,
		Scopes:    scopes,
	}, nil
}

// generateVerificationCodeAndToken generates a secure 6-digit OTP code and a 32-byte hex token.
func generateVerificationCodeAndToken(email string) (code string, token string, codeHash string, tokenHash string, err error) {
	nBig, err := rand.Int(rand.Reader, big.NewInt(900000))
	if err != nil {
		return "", "", "", "", err
	}
	code = fmt.Sprintf("%06d", nBig.Int64()+100000)

	tokenBytes := make([]byte, 32)
	if _, err := rand.Read(tokenBytes); err != nil {
		return "", "", "", "", err
	}
	token = hex.EncodeToString(tokenBytes)

	codeHash = hasher.HashToken(email + ":" + code)
	tokenHash = hasher.HashToken(token)
	return code, token, codeHash, tokenHash, nil
}

// sendVerificationEmail dispatches an email containing the 6-digit OTP code and magic link.
func (s *Service) sendVerificationEmail(ctx context.Context, email, fullName, code, rawToken string) error {
	if s.mailer == nil {
		return nil
	}

	appURL := strings.TrimRight(s.cfg.AppURL, "/")
	if appURL == "" {
		appURL = "http://localhost:3000"
	}
	verifyURL := fmt.Sprintf("%s/verify-email?token=%s", appURL, rawToken)

	htmlBody, textBody, err := templates.RenderVerifyEmail(templates.VerifyEmailData{
		FullName:  fullName,
		Code:      code,
		VerifyURL: verifyURL,
	})
	if err != nil {
		return s.wrapError(ctx, fmt.Errorf("render verification email template: %w", err))
	}

	msg := dtos.EmailMessage{
		To:       []string{email},
		Subject:  "Verify Your Email - Youten AI",
		TextBody: textBody,
		HTMLBody: htmlBody,
	}
	return s.mailer.Send(ctx, msg)
}

// VerifyEmail confirms email verification using 6-digit OTP code or magic link token,
// marks the user active and email_verified=true, and generates fresh session tokens.
func (s *Service) VerifyEmail(ctx context.Context, req *dtos.VerifyEmailRequest) (*dtos.AuthResponse, error) {
	var user *models.User
	var err error

	token := strings.TrimSpace(req.Token)
	code := strings.TrimSpace(req.Code)
	email := strings.TrimSpace(strings.ToLower(req.Email))

	if token != "" {
		tokenHash := hasher.HashToken(token)
		authToken, err := s.repo.FindAuthTokenByHashAndType(ctx, tokenHash, constants.AuthTokenTypeEmailVerification)
		if err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return nil, constants.ErrInvalidVerificationCode
			}
			return nil, s.wrapError(ctx, err)
		}
		if authToken == nil || authToken.ExpiresAt.Before(time.Now()) {
			return nil, constants.ErrInvalidVerificationCode
		}

		user, err = s.repo.FindUserByIDWithRole(ctx, authToken.UserID)
		if err != nil {
			return nil, s.wrapError(ctx, err)
		}
	} else if code != "" && email != "" {
		u, err := s.repo.FindUserByEmail(ctx, email)
		if err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return nil, constants.ErrInvalidVerificationCode
			}
			return nil, s.wrapError(ctx, err)
		}
		if u == nil {
			return nil, constants.ErrInvalidVerificationCode
		}

		codeHash := hasher.HashToken(email + ":" + code)
		authToken, err := s.repo.FindAuthTokenByHashAndType(ctx, codeHash, constants.AuthTokenTypeEmailVerificationCode)
		if err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return nil, constants.ErrInvalidVerificationCode
			}
			return nil, s.wrapError(ctx, err)
		}
		if authToken == nil || authToken.UserID != u.ID || authToken.ExpiresAt.Before(time.Now()) {
			return nil, constants.ErrInvalidVerificationCode
		}

		user, err = s.repo.FindUserByIDWithRole(ctx, u.ID)
		if err != nil {
			return nil, s.wrapError(ctx, err)
		}
	} else {
		return nil, constants.ErrInvalidVerificationCode
	}

	if user == nil {
		return nil, constants.ErrInvalidVerificationCode
	}

	// Update user status
	if err := s.repo.MarkEmailVerified(ctx, user.ID); err != nil {
		return nil, s.wrapError(ctx, err)
	}
	user.EmailVerified = true
	user.Status = constants.UserStatusActive

	// Revoke all verification tokens for this user
	_ = s.repo.RevokeAllAuthTokensByUserID(ctx, user.ID, constants.AuthTokenTypeEmailVerification)
	_ = s.repo.RevokeAllAuthTokensByUserID(ctx, user.ID, constants.AuthTokenTypeEmailVerificationCode)

	// Generate authenticated session token pair
	claims := s.resolveUserRoleClaims(ctx, user)
	sessionID := uuid.New().String()

	tokenPair, err := jwt.GenerateTokenPair(s.cfg, user.ID, user.Email, sessionID, claims)
	if err != nil {
		return nil, s.wrapError(ctx, err)
	}

	refreshTokenHash := hasher.HashToken(tokenPair.RefreshToken)
	sessionAuthToken := &models.AuthToken{
		UserID:    user.ID,
		Type:      constants.AuthTokenTypeRefresh,
		TokenHash: refreshTokenHash,
		ExpiresAt: time.Now().Add(s.cfg.JWTRefreshExpiration),
	}
	if err := s.repo.CreateAuthToken(ctx, sessionAuthToken); err != nil {
		return nil, s.wrapError(ctx, err)
	}

	return &dtos.AuthResponse{
		AccessToken:      tokenPair.AccessToken,
		RefreshToken:     tokenPair.RefreshToken,
		TokenType:        tokenPair.TokenType,
		ExpiresIn:        tokenPair.ExpiresIn,
		RefreshExpiresIn: tokenPair.RefreshExpiresIn,
		User:             s.newUserResponse(user),
	}, nil
}

// ResendVerificationEmail sends a fresh verification code and link to a pending user.
// Enforces rate limiting (60s cooldown and max 3 resends per 24 hours).
func (s *Service) ResendVerificationEmail(ctx context.Context, req *dtos.ResendVerificationRequest) error {
	email := strings.TrimSpace(strings.ToLower(req.Email))

	if err := s.checkResendRateLimit(ctx, email); err != nil {
		return err
	}

	user, err := s.repo.FindUserByEmail(ctx, email)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil
		}
		return s.wrapError(ctx, err)
	}
	if user == nil || user.EmailVerified {
		return nil
	}

	_ = s.repo.RevokeAllAuthTokensByUserID(ctx, user.ID, constants.AuthTokenTypeEmailVerification)
	_ = s.repo.RevokeAllAuthTokensByUserID(ctx, user.ID, constants.AuthTokenTypeEmailVerificationCode)

	code, rawToken, codeHash, tokenHash, err := generateVerificationCodeAndToken(email)
	if err != nil {
		return s.wrapError(ctx, err)
	}

	expiresAt := time.Now().Add(24 * time.Hour)
	if err := s.repo.CreateAuthToken(ctx, &models.AuthToken{
		UserID:    user.ID,
		Type:      constants.AuthTokenTypeEmailVerification,
		TokenHash: tokenHash,
		ExpiresAt: expiresAt,
	}); err != nil {
		return s.wrapError(ctx, err)
	}
	if err := s.repo.CreateAuthToken(ctx, &models.AuthToken{
		UserID:    user.ID,
		Type:      constants.AuthTokenTypeEmailVerificationCode,
		TokenHash: codeHash,
		ExpiresAt: expiresAt,
	}); err != nil {
		return s.wrapError(ctx, err)
	}

	s.recordResendAttempt(ctx, email)

	if s.mailer != nil {
		return s.sendVerificationEmail(ctx, user.Email, user.FullName, code, rawToken)
	}
	return nil
}

func (s *Service) checkResendRateLimit(ctx context.Context, email string) error {
	cooldownKey := fmt.Sprintf("email_verify:cooldown:%s", email)
	dailyKey := fmt.Sprintf("email_verify:daily:%s", email)

	if s.repo != nil && s.repo.Redis() != nil && s.repo.Redis().Client() != nil {
		rdb := s.repo.Redis().Client()
		cooldownExists, err := rdb.Exists(ctx, cooldownKey).Result()
		if err == nil && cooldownExists > 0 {
			return constants.ErrResendCooldown
		}

		dailyCount, err := rdb.Get(ctx, dailyKey).Int()
		if err == nil && dailyCount >= 3 {
			return constants.ErrResendDailyLimit
		}
	} else {
		s.resendMu.Lock()
		defer s.resendMu.Unlock()
		if s.resendCooldowns != nil {
			if expireTime, ok := s.resendCooldowns[email]; ok && time.Now().Before(expireTime) {
				return constants.ErrResendCooldown
			}
		}
		if s.resendDailyCounts != nil {
			if count, ok := s.resendDailyCounts[email]; ok && count >= 3 {
				return constants.ErrResendDailyLimit
			}
		}
	}
	return nil
}

func (s *Service) recordResendAttempt(ctx context.Context, email string) {
	cooldownKey := fmt.Sprintf("email_verify:cooldown:%s", email)
	dailyKey := fmt.Sprintf("email_verify:daily:%s", email)

	if s.repo != nil && s.repo.Redis() != nil && s.repo.Redis().Client() != nil {
		rdb := s.repo.Redis().Client()
		_ = rdb.Set(ctx, cooldownKey, "1", 60*time.Second).Err()
		pipe := rdb.Pipeline()
		pipe.Incr(ctx, dailyKey)
		pipe.Expire(ctx, dailyKey, 24*time.Hour)
		_, _ = pipe.Exec(ctx)
	} else {
		s.resendMu.Lock()
		defer s.resendMu.Unlock()
		if s.resendCooldowns == nil {
			s.resendCooldowns = make(map[string]time.Time)
		}
		s.resendCooldowns[email] = time.Now().Add(60 * time.Second)

		if s.resendDailyCounts == nil {
			s.resendDailyCounts = make(map[string]int)
		}
		s.resendDailyCounts[email]++
	}
}


