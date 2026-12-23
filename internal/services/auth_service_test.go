package services_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/google/uuid"
	gormPostgres "gorm.io/driver/postgres"
	"gorm.io/gorm"

	"code-base-golang/internal/config"
	"code-base-golang/internal/constants"
	"code-base-golang/internal/dtos"
	"code-base-golang/internal/models"
	"code-base-golang/internal/pkg/apperror"
	"code-base-golang/internal/pkg/crypto"
	"code-base-golang/internal/pkg/hasher"
	"code-base-golang/internal/pkg/jwt"
	"code-base-golang/internal/repositories"
	"code-base-golang/internal/services"
)

type mockMailer struct {
	pingErr error
	sendErr error
	sent    []dtos.EmailMessage
}

func (m *mockMailer) Ping(ctx context.Context) error {
	return m.pingErr
}

func (m *mockMailer) Send(ctx context.Context, msg dtos.EmailMessage) error {
	if m.sendErr != nil {
		return m.sendErr
	}
	m.sent = append(m.sent, msg)
	return nil
}

func setupAuthServiceMock(t *testing.T) (*services.Service, sqlmock.Sqlmock, func()) {
	sqlDB, mock, err := sqlmock.New()
	if err != nil {

		t.Fatalf("failed to open sqlmock: %v", err)
	}

	gormDB, err := gorm.Open(gormPostgres.New(gormPostgres.Config{
		Conn: sqlDB,
	}), &gorm.Config{})
	if err != nil {
		sqlDB.Close()
		t.Fatalf("failed to initialize gorm: %v", err)
	}

	repo := repositories.New(gormDB)
	cfg := config.Config{
		AppName:              "youten-test",
		JWTSecret:            "test-jwt-secret-key-1234567890",
		JWTAccessExpiration:  15 * time.Minute,
		JWTRefreshExpiration: 7 * 24 * time.Hour,
	}
	svc := services.New(cfg, repo, nil)

	cleanup := func() {
		sqlDB.Close()
	}

	return svc, mock, cleanup
}

func TestService_Register_Success(t *testing.T) {
	svc, mock, cleanup := setupAuthServiceMock(t)
	defer cleanup()

	email := "newuser@example.com"
	req := &dtos.RegisterRequest{
		Email:    email,
		Password: "Password123",
		FullName: "Test User",
	}

	// 1. Expect query for checking duplicate email (returns 0 rows -> record not found)
	mock.ExpectQuery(`SELECT \* FROM "users" WHERE \(email = \$1 AND deleted_at IS NULL\) AND "users"\."deleted_at" IS NULL ORDER BY "users"\."id" LIMIT \$2`).
		WithArgs(email, 1).
		WillReturnRows(sqlmock.NewRows([]string{"id"}))

	// 2. Expect insert user
	userID := uuid.New()
	now := time.Now()
	mock.ExpectBegin()
	mock.ExpectQuery(`INSERT INTO "users"`).
		WillReturnRows(sqlmock.NewRows([]string{"id", "created_at", "updated_at"}).AddRow(userID, now, now))
	mock.ExpectCommit()

	resp, err := svc.Register(context.Background(), req)
	if err != nil {
		t.Fatalf("unexpected error registering user: %v", err)
	}

	if resp == nil {
		t.Fatal("expected non-nil response")
	}

	if resp.Email != email {
		t.Errorf("expected email %s, got %s", email, resp.Email)
	}
	if resp.FullName != req.FullName {
		t.Errorf("expected full_name %s, got %s", req.FullName, resp.FullName)
	}
	if resp.Status != constants.UserStatusPending {
		t.Errorf("expected status %s, got %s", constants.UserStatusPending, resp.Status)
	}
	if resp.EmailVerified {
		t.Errorf("expected EmailVerified false, got true")
	}
	if resp.DailyQuota != constants.DefaultUserDailyQuota {
		t.Errorf("expected default quota %d, got %d", constants.DefaultUserDailyQuota, resp.DailyQuota)
	}

	if err := mock.ExpectationsWereMet(); err != nil {
		t.Errorf("there were unfulfilled expectations: %s", err)
	}
}

func TestService_Register_DuplicateEmail(t *testing.T) {
	svc, mock, cleanup := setupAuthServiceMock(t)
	defer cleanup()

	email := "existing@example.com"
	req := &dtos.RegisterRequest{
		Email:    email,
		Password: "Password123",
		FullName: "Existing User",
	}

	// Expect query finding existing user
	userID := uuid.New()
	mock.ExpectQuery(`SELECT \* FROM "users" WHERE \(email = \$1 AND deleted_at IS NULL\) AND "users"\."deleted_at" IS NULL ORDER BY "users"\."id" LIMIT \$2`).
		WithArgs(email, 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "email", "full_name"}).AddRow(userID, email, "Existing User"))

	resp, err := svc.Register(context.Background(), req)
	if err == nil {
		t.Fatal("expected duplicate email error, got nil")
	}

	if !errors.Is(err, constants.ErrEmailAlreadyExists) {
		t.Errorf("expected ErrEmailAlreadyExists, got %v", err)
	}
	if resp != nil {
		t.Errorf("expected nil response, got %v", resp)
	}

	if err := mock.ExpectationsWereMet(); err != nil {
		t.Errorf("there were unfulfilled expectations: %s", err)
	}
}

func TestService_Register_DBError(t *testing.T) {
	svc, mock, cleanup := setupAuthServiceMock(t)
	defer cleanup()

	email := "error@example.com"
	req := &dtos.RegisterRequest{
		Email:    email,
		Password: "Password123",
		FullName: "Error User",
	}

	mock.ExpectQuery(`SELECT \* FROM "users"`).
		WithArgs(email, 1).
		WillReturnError(errors.New("database connection failed"))

	resp, err := svc.Register(context.Background(), req)
	if err == nil {
		t.Fatal("expected error, got nil")
	}
	if resp != nil {
		t.Errorf("expected nil response, got %v", resp)
	}

	if err := mock.ExpectationsWereMet(); err != nil {
		t.Errorf("there were unfulfilled expectations: %s", err)
	}
}

func TestService_Login_Success(t *testing.T) {
	svc, mock, cleanup := setupAuthServiceMock(t)
	defer cleanup()

	email := "login@example.com"
	password := "Password123"
	hashedPassword, err := hasher.HashPassword(password)
	if err != nil {
		t.Fatalf("failed to hash password: %v", err)
	}

	userID := uuid.New()
	now := time.Now()

	// 1. Expect FindUserByEmail
	mock.ExpectQuery(`SELECT \* FROM "users" WHERE \(email = \$1 AND deleted_at IS NULL\) AND "users"\."deleted_at" IS NULL ORDER BY "users"\."id" LIMIT \$2`).
		WithArgs(email, 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "email", "password_hash", "full_name", "status", "email_verified", "created_at"}).
			AddRow(userID, email, hashedPassword, "Login User", constants.UserStatusActive, true, now))

	// 2. Expect CreateAuthToken
	mock.ExpectBegin()
	mock.ExpectQuery(`INSERT INTO "auth_tokens"`).
		WillReturnRows(sqlmock.NewRows([]string{"id", "created_at", "updated_at"}).AddRow(uuid.New(), now, now))
	mock.ExpectCommit()

	req := &dtos.LoginRequest{
		Email:    email,
		Password: password,
	}

	resp, err := svc.Login(context.Background(), req)
	if err != nil {
		t.Fatalf("unexpected error on login: %v", err)
	}

	if resp == nil {
		t.Fatal("expected non-nil response")
	}

	if resp.AccessToken == "" {
		t.Error("expected non-empty access token")
	}
	if resp.RefreshToken == "" {
		t.Error("expected non-empty refresh token")
	}
	if resp.TokenType != "Bearer" {
		t.Errorf("expected token type Bearer, got %s", resp.TokenType)
	}
	if resp.User.Email != email {
		t.Errorf("expected user email %s, got %s", email, resp.User.Email)
	}

	if err := mock.ExpectationsWereMet(); err != nil {
		t.Errorf("there were unfulfilled expectations: %s", err)
	}
}

func TestService_Login_RespectsConfigDefaultMaxFileSizeMB(t *testing.T) {
	sqlDB, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("failed to open sqlmock: %v", err)
	}
	defer sqlDB.Close()

	gormDB, err := gorm.Open(gormPostgres.New(gormPostgres.Config{Conn: sqlDB}), &gorm.Config{})
	if err != nil {
		t.Fatalf("failed to initialize gorm: %v", err)
	}

	svc := services.New(config.Config{
		AppName:              "youten-test",
		JWTSecret:            "test-jwt-secret-key-1234567890",
		JWTAccessExpiration:  15 * time.Minute,
		JWTRefreshExpiration: 7 * 24 * time.Hour,
		DefaultMaxFileSizeMB: 500,
	}, repositories.New(gormDB), nil)

	email := "customlimit@example.com"
	password := "Password123"
	hashedPassword, err := hasher.HashPassword(password)
	if err != nil {
		t.Fatalf("failed to hash password: %v", err)
	}

	userID := uuid.New()
	now := time.Now()

	mock.ExpectQuery(`SELECT \* FROM "users" WHERE \(email = \$1 AND deleted_at IS NULL\) AND "users"\."deleted_at" IS NULL ORDER BY "users"\."id" LIMIT \$2`).
		WithArgs(email, 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "email", "password_hash", "full_name", "status", "email_verified", "created_at"}).
			AddRow(userID, email, hashedPassword, "Limit User", constants.UserStatusActive, true, now))

	mock.ExpectBegin()
	mock.ExpectQuery(`INSERT INTO "auth_tokens"`).
		WillReturnRows(sqlmock.NewRows([]string{"id", "created_at", "updated_at"}).AddRow(uuid.New(), now, now))
	mock.ExpectCommit()

	resp, err := svc.Login(context.Background(), &dtos.LoginRequest{
		Email:    email,
		Password: password,
	})
	if err != nil {
		t.Fatalf("unexpected error on login: %v", err)
	}
	if resp.User.MaxFileSizeMB != 500 {
		t.Errorf("expected MaxFileSizeMB 500 from config, got %d", resp.User.MaxFileSizeMB)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Errorf("there were unfulfilled expectations: %s", err)
	}
}

func TestService_Login_InvalidPassword(t *testing.T) {
	svc, mock, cleanup := setupAuthServiceMock(t)
	defer cleanup()

	email := "login@example.com"
	correctPassword := "Password123"
	hashedPassword, _ := hasher.HashPassword(correctPassword)
	userID := uuid.New()
	now := time.Now()

	mock.ExpectQuery(`SELECT \* FROM "users" WHERE \(email = \$1 AND deleted_at IS NULL\) AND "users"\."deleted_at" IS NULL ORDER BY "users"\."id" LIMIT \$2`).
		WithArgs(email, 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "email", "password_hash", "full_name", "status", "created_at"}).
			AddRow(userID, email, hashedPassword, "Login User", constants.UserStatusActive, now))

	req := &dtos.LoginRequest{
		Email:    email,
		Password: "WrongPassword999",
	}

	resp, err := svc.Login(context.Background(), req)
	if err == nil {
		t.Fatal("expected unauthorized error, got nil")
	}
	if !errors.Is(err, constants.ErrInvalidCredentials) {
		t.Errorf("expected ErrInvalidCredentials, got %v", err)
	}
	if resp != nil {
		t.Errorf("expected nil response, got %v", resp)
	}

	if err := mock.ExpectationsWereMet(); err != nil {
		t.Errorf("there were unfulfilled expectations: %s", err)
	}
}

func TestService_Login_UserNotFound(t *testing.T) {
	svc, mock, cleanup := setupAuthServiceMock(t)
	defer cleanup()

	email := "notfound@example.com"
	mock.ExpectQuery(`SELECT \* FROM "users" WHERE \(email = \$1 AND deleted_at IS NULL\) AND "users"\."deleted_at" IS NULL ORDER BY "users"\."id" LIMIT \$2`).
		WithArgs(email, 1).
		WillReturnRows(sqlmock.NewRows([]string{"id"}))

	req := &dtos.LoginRequest{
		Email:    email,
		Password: "Password123",
	}

	resp, err := svc.Login(context.Background(), req)
	if err == nil {
		t.Fatal("expected unauthorized error, got nil")
	}
	if !errors.Is(err, constants.ErrInvalidCredentials) {
		t.Errorf("expected ErrInvalidCredentials, got %v", err)
	}
	if resp != nil {
		t.Errorf("expected nil response, got %v", resp)
	}

	if err := mock.ExpectationsWereMet(); err != nil {
		t.Errorf("there were unfulfilled expectations: %s", err)
	}
}

func TestService_Login_SuspendedUser(t *testing.T) {
	svc, mock, cleanup := setupAuthServiceMock(t)
	defer cleanup()

	email := "suspended@example.com"
	password := "Password123"
	hashedPassword, _ := hasher.HashPassword(password)
	userID := uuid.New()
	now := time.Now()

	mock.ExpectQuery(`SELECT \* FROM "users" WHERE \(email = \$1 AND deleted_at IS NULL\) AND "users"\."deleted_at" IS NULL ORDER BY "users"\."id" LIMIT \$2`).
		WithArgs(email, 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "email", "password_hash", "full_name", "status", "created_at"}).
			AddRow(userID, email, hashedPassword, "Suspended User", constants.UserStatusSuspended, now))

	req := &dtos.LoginRequest{
		Email:    email,
		Password: password,
	}

	resp, err := svc.Login(context.Background(), req)
	if err == nil {
		t.Fatal("expected unauthorized error, got nil")
	}
	if !errors.Is(err, constants.ErrInvalidCredentials) {
		t.Errorf("expected ErrInvalidCredentials, got %v", err)
	}
	if resp != nil {
		t.Errorf("expected nil response, got %v", resp)
	}

	if err := mock.ExpectationsWereMet(); err != nil {
		t.Errorf("there were unfulfilled expectations: %s", err)
	}
}

func TestService_Login_NilUserNoError(t *testing.T) {
	svc, mock, cleanup := setupAuthServiceMock(t)
	defer cleanup()

	email := "niluser@example.com"
	mock.ExpectQuery(`SELECT \* FROM "users"`).
		WithArgs(email, 1).
		WillReturnRows(sqlmock.NewRows([]string{"id"}))

	req := &dtos.LoginRequest{
		Email:    email,
		Password: "Password123",
	}

	resp, err := svc.Login(context.Background(), req)
	if err == nil {
		t.Fatal("expected error for nil user, got nil")
	}
	if !errors.Is(err, constants.ErrInvalidCredentials) {
		t.Errorf("expected ErrInvalidCredentials, got %v", err)
	}
	if resp != nil {
		t.Errorf("expected nil response, got %v", resp)
	}
}

func TestService_RefreshToken_Success(t *testing.T) {
	svc, mock, cleanup := setupAuthServiceMock(t)
	defer cleanup()

	userID := uuid.New()
	email := "refresh@example.com"
	now := time.Now()

	cfg := config.Config{
		AppName:              "youten-test",
		JWTSecret:            "test-jwt-secret-key-1234567890",
		JWTAccessExpiration:  15 * time.Minute,
		JWTRefreshExpiration: 7 * 24 * time.Hour,
	}

	tokenPair, err := jwt.GenerateTokenPair(cfg, userID, email, "session-old")
	if err != nil {
		t.Fatalf("failed to generate token pair: %v", err)
	}

	tokenHash := hasher.HashToken(tokenPair.RefreshToken)
	tokenID := uuid.New()

	// 1. FindAuthTokenByHashAndType
	mock.ExpectQuery(`SELECT \* FROM "auth_tokens" WHERE token_hash = \$1 AND type = \$2 AND revoked_at IS NULL AND expires_at > \$3 ORDER BY "auth_tokens"\."id" LIMIT \$4`).
		WithArgs(tokenHash, constants.AuthTokenTypeRefresh, sqlmock.AnyArg(), 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "user_id", "type", "token_hash", "expires_at", "created_at", "updated_at"}).
			AddRow(tokenID, userID, constants.AuthTokenTypeRefresh, tokenHash, now.Add(24*time.Hour), now, now))

	// 2. FindUserByID
	mock.ExpectQuery(`SELECT \* FROM "users" WHERE id = \$1 AND "users"\."deleted_at" IS NULL ORDER BY "users"\."id" LIMIT \$2`).
		WithArgs(userID, 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "email", "full_name", "status", "created_at"}).
			AddRow(userID, email, "Refresh User", constants.UserStatusActive, now))

	// 3. RotateAuthToken (Transaction: revoke old token + insert new token)
	mock.ExpectBegin()
	mock.ExpectExec(`UPDATE "auth_tokens"`).
		WithArgs(sqlmock.AnyArg(), sqlmock.AnyArg(), tokenID).
		WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectQuery(`INSERT INTO "auth_tokens"`).
		WillReturnRows(sqlmock.NewRows([]string{"id", "created_at", "updated_at"}).AddRow(uuid.New(), now, now))
	mock.ExpectCommit()

	req := &dtos.RefreshTokenRequest{
		RefreshToken: tokenPair.RefreshToken,
	}

	resp, err := svc.RefreshToken(context.Background(), req)
	if err != nil {
		t.Fatalf("unexpected error refreshing token: %v", err)
	}

	if resp == nil {
		t.Fatal("expected non-nil response")
	}
	if resp.AccessToken == "" || resp.RefreshToken == "" {
		t.Error("expected non-empty tokens in response")
	}
	if resp.User.Email != email {
		t.Errorf("expected email %s, got %s", email, resp.User.Email)
	}

	newClaims, err := jwt.ValidateToken(cfg, resp.AccessToken)
	if err != nil {
		t.Fatalf("failed to validate refreshed access token: %v", err)
	}
	if !newClaims.HasPermission("recordings:create") {
		t.Errorf("expected refreshed access token to have recordings:create permission")
	}

	if err := mock.ExpectationsWereMet(); err != nil {
		t.Errorf("there were unfulfilled expectations: %s", err)
	}
}

func TestService_RefreshToken_PreservesRolePermissions(t *testing.T) {
	svc, mock, cleanup := setupAuthServiceMock(t)
	defer cleanup()

	userID := uuid.New()
	email := "pro-refresh@example.com"
	roleID := uuid.New()
	now := time.Now()

	cfg := config.Config{
		AppName:              "youten-test",
		JWTSecret:            "test-jwt-secret-key-1234567890",
		JWTAccessExpiration:  15 * time.Minute,
		JWTRefreshExpiration: 7 * 24 * time.Hour,
	}

	tokenPair, err := jwt.GenerateTokenPair(cfg, userID, email, "session-old")
	if err != nil {
		t.Fatalf("failed to generate token pair: %v", err)
	}

	tokenHash := hasher.HashToken(tokenPair.RefreshToken)
	tokenID := uuid.New()

	// 1. FindAuthTokenByHashAndType
	mock.ExpectQuery(`SELECT \* FROM "auth_tokens" WHERE token_hash = \$1 AND type = \$2 AND revoked_at IS NULL AND expires_at > \$3 ORDER BY "auth_tokens"\."id" LIMIT \$4`).
		WithArgs(tokenHash, constants.AuthTokenTypeRefresh, sqlmock.AnyArg(), 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "user_id", "type", "token_hash", "expires_at", "created_at", "updated_at"}).
			AddRow(tokenID, userID, constants.AuthTokenTypeRefresh, tokenHash, now.Add(24*time.Hour), now, now))

	// 2. FindUserByID
	mock.ExpectQuery(`SELECT \* FROM "users" WHERE id = \$1 AND "users"\."deleted_at" IS NULL ORDER BY "users"\."id" LIMIT \$2`).
		WithArgs(userID, 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "email", "full_name", "status", "role_id", "created_at"}).
			AddRow(userID, email, "Pro Refresh User", constants.UserStatusActive, roleID, now))

	// 3. FindUserRoleByID
	mock.ExpectQuery(`SELECT \* FROM "user_roles" WHERE id = \$1 ORDER BY "user_roles"\."id" LIMIT \$2`).
		WithArgs(roleID, 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "name", "code", "permissions", "daily_quota"}).
			AddRow(roleID, "Pro Member", "PRO", []byte(`["recordings:*", "workspace:search", "workspace:memory"]`), 25))

	// 4. RotateAuthToken (Transaction: revoke old token + insert new token)
	mock.ExpectBegin()
	mock.ExpectExec(`UPDATE "auth_tokens"`).
		WithArgs(sqlmock.AnyArg(), sqlmock.AnyArg(), tokenID).
		WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectQuery(`INSERT INTO "auth_tokens"`).
		WillReturnRows(sqlmock.NewRows([]string{"id", "created_at", "updated_at"}).AddRow(uuid.New(), now, now))
	mock.ExpectCommit()

	req := &dtos.RefreshTokenRequest{
		RefreshToken: tokenPair.RefreshToken,
	}

	resp, err := svc.RefreshToken(context.Background(), req)
	if err != nil {
		t.Fatalf("unexpected error refreshing token: %v", err)
	}

	if resp == nil {
		t.Fatal("expected non-nil response")
	}

	claims, err := jwt.ValidateToken(cfg, resp.AccessToken)
	if err != nil {
		t.Fatalf("failed to validate access token: %v", err)
	}

	if claims.RoleCode != "PRO" {
		t.Errorf("expected role PRO, got %s", claims.RoleCode)
	}
	if !claims.HasPermission("recordings:create") {
		t.Errorf("expected permission recordings:create to be granted by recordings:*")
	}
	if !claims.HasPermission("workspace:search") {
		t.Errorf("expected permission workspace:search to be granted")
	}
	if claims.DailyQuota != 25 {
		t.Errorf("expected daily quota 25, got %d", claims.DailyQuota)
	}

	if err := mock.ExpectationsWereMet(); err != nil {
		t.Errorf("unfulfilled mock expectations: %s", err)
	}
}

func TestService_RefreshToken_InvalidJWT(t *testing.T) {
	svc, _, cleanup := setupAuthServiceMock(t)
	defer cleanup()

	req := &dtos.RefreshTokenRequest{
		RefreshToken: "invalid-token-string",
	}

	resp, err := svc.RefreshToken(context.Background(), req)
	if err == nil {
		t.Fatal("expected invalid token error, got nil")
	}
	if !errors.Is(err, constants.ErrInvalidToken) {
		t.Errorf("expected ErrInvalidToken, got %v", err)
	}
	if resp != nil {
		t.Errorf("expected nil response, got %v", resp)
	}
}

func TestService_RefreshToken_WrongTokenType(t *testing.T) {
	svc, _, cleanup := setupAuthServiceMock(t)
	defer cleanup()

	cfg := config.Config{
		AppName:              "youten-test",
		JWTSecret:            "test-jwt-secret-key-1234567890",
		JWTAccessExpiration:  15 * time.Minute,
		JWTRefreshExpiration: 7 * 24 * time.Hour,
	}

	tokenPair, err := jwt.GenerateTokenPair(cfg, uuid.New(), "user@example.com", "session-1")
	if err != nil {
		t.Fatalf("failed to generate token: %v", err)
	}

	// Pass access token instead of refresh token
	req := &dtos.RefreshTokenRequest{
		RefreshToken: tokenPair.AccessToken,
	}

	resp, err := svc.RefreshToken(context.Background(), req)
	if err == nil {
		t.Fatal("expected error when passing access token to refresh, got nil")
	}
	if !errors.Is(err, constants.ErrInvalidToken) {
		t.Errorf("expected ErrInvalidToken, got %v", err)
	}
	if resp != nil {
		t.Errorf("expected nil response, got %v", resp)
	}
}

func TestService_RefreshToken_TokenNotFoundOrRevoked(t *testing.T) {
	svc, mock, cleanup := setupAuthServiceMock(t)
	defer cleanup()

	cfg := config.Config{
		AppName:              "youten-test",
		JWTSecret:            "test-jwt-secret-key-1234567890",
		JWTAccessExpiration:  15 * time.Minute,
		JWTRefreshExpiration: 7 * 24 * time.Hour,
	}

	tokenPair, err := jwt.GenerateTokenPair(cfg, uuid.New(), "user@example.com", "session-1")
	if err != nil {
		t.Fatalf("failed to generate token pair: %v", err)
	}
	tokenHash := hasher.HashToken(tokenPair.RefreshToken)

	mock.ExpectQuery(`SELECT \* FROM "auth_tokens" WHERE token_hash = \$1 AND type = \$2 AND revoked_at IS NULL AND expires_at > \$3 ORDER BY "auth_tokens"\."id" LIMIT \$4`).
		WithArgs(tokenHash, constants.AuthTokenTypeRefresh, sqlmock.AnyArg(), 1).
		WillReturnRows(sqlmock.NewRows([]string{"id"}))

	req := &dtos.RefreshTokenRequest{
		RefreshToken: tokenPair.RefreshToken,
	}

	resp, err := svc.RefreshToken(context.Background(), req)
	if err == nil {
		t.Fatal("expected invalid token error, got nil")
	}
	if !errors.Is(err, constants.ErrInvalidToken) {
		t.Errorf("expected ErrInvalidToken, got %v", err)
	}
	if resp != nil {
		t.Errorf("expected nil response, got %v", resp)
	}

	if err := mock.ExpectationsWereMet(); err != nil {
		t.Errorf("there were unfulfilled expectations: %s", err)
	}
}

func TestService_RefreshToken_InactiveUser(t *testing.T) {
	svc, mock, cleanup := setupAuthServiceMock(t)
	defer cleanup()

	userID := uuid.New()
	email := "suspended@example.com"
	now := time.Now()

	cfg := config.Config{
		AppName:              "youten-test",
		JWTSecret:            "test-jwt-secret-key-1234567890",
		JWTAccessExpiration:  15 * time.Minute,
		JWTRefreshExpiration: 7 * 24 * time.Hour,
	}

	tokenPair, err := jwt.GenerateTokenPair(cfg, userID, email, "session-1")
	if err != nil {
		t.Fatalf("failed to generate token pair: %v", err)
	}
	tokenHash := hasher.HashToken(tokenPair.RefreshToken)
	tokenID := uuid.New()

	// 1. FindAuthTokenByHashAndType
	mock.ExpectQuery(`SELECT \* FROM "auth_tokens" WHERE token_hash = \$1 AND type = \$2 AND revoked_at IS NULL AND expires_at > \$3 ORDER BY "auth_tokens"\."id" LIMIT \$4`).
		WithArgs(tokenHash, constants.AuthTokenTypeRefresh, sqlmock.AnyArg(), 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "user_id", "type", "token_hash", "expires_at", "created_at", "updated_at"}).
			AddRow(tokenID, userID, constants.AuthTokenTypeRefresh, tokenHash, now.Add(24*time.Hour), now, now))

	// 2. FindUserByID -> status suspended
	mock.ExpectQuery(`SELECT \* FROM "users"`).
		WithArgs(userID, 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "email", "full_name", "status", "created_at"}).
			AddRow(userID, email, "Suspended User", constants.UserStatusSuspended, now))

	// 3. RevokeAuthToken
	mock.ExpectBegin()
	mock.ExpectExec(`UPDATE "auth_tokens" SET "revoked_at"=\$1,"updated_at"=\$2 WHERE id = \$3`).
		WithArgs(sqlmock.AnyArg(), sqlmock.AnyArg(), tokenID).
		WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectCommit()

	req := &dtos.RefreshTokenRequest{
		RefreshToken: tokenPair.RefreshToken,
	}

	resp, err := svc.RefreshToken(context.Background(), req)
	if err == nil {
		t.Fatal("expected invalid token error for inactive user, got nil")
	}
	if !errors.Is(err, constants.ErrInvalidToken) {
		t.Errorf("expected ErrInvalidToken, got %v", err)
	}
	if resp != nil {
		t.Errorf("expected nil response, got %v", resp)
	}

	if err := mock.ExpectationsWereMet(); err != nil {
		t.Errorf("there were unfulfilled expectations: %s", err)
	}
}

func TestService_RefreshToken_InactiveUser_RevokeError(t *testing.T) {
	svc, mock, cleanup := setupAuthServiceMock(t)
	defer cleanup()

	userID := uuid.New()
	email := "suspended@example.com"
	now := time.Now()

	cfg := config.Config{
		AppName:              "youten-test",
		JWTSecret:            "test-jwt-secret-key-1234567890",
		JWTAccessExpiration:  15 * time.Minute,
		JWTRefreshExpiration: 7 * 24 * time.Hour,
	}

	tokenPair, err := jwt.GenerateTokenPair(cfg, userID, email, "session-1")
	if err != nil {
		t.Fatalf("failed to generate token pair: %v", err)
	}
	tokenHash := hasher.HashToken(tokenPair.RefreshToken)
	tokenID := uuid.New()

	// 1. FindAuthTokenByHashAndType
	mock.ExpectQuery(`SELECT \* FROM "auth_tokens"`).
		WithArgs(tokenHash, constants.AuthTokenTypeRefresh, sqlmock.AnyArg(), 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "user_id", "type", "token_hash", "expires_at", "created_at", "updated_at"}).
			AddRow(tokenID, userID, constants.AuthTokenTypeRefresh, tokenHash, now.Add(24*time.Hour), now, now))

	// 2. FindUserByID -> status suspended
	mock.ExpectQuery(`SELECT \* FROM "users"`).
		WithArgs(userID, 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "email", "full_name", "status", "created_at"}).
			AddRow(userID, email, "Suspended User", constants.UserStatusSuspended, now))

	// 3. RevokeAuthToken -> DB error
	mock.ExpectBegin()
	mock.ExpectExec(`UPDATE "auth_tokens"`).
		WithArgs(sqlmock.AnyArg(), sqlmock.AnyArg(), tokenID).
		WillReturnError(errors.New("db error on revoke"))
	mock.ExpectRollback()

	req := &dtos.RefreshTokenRequest{
		RefreshToken: tokenPair.RefreshToken,
	}

	resp, err := svc.RefreshToken(context.Background(), req)
	if err == nil {
		t.Fatal("expected error on revoke failure, got nil")
	}
	if resp != nil {
		t.Errorf("expected nil response, got %v", resp)
	}

	if err := mock.ExpectationsWereMet(); err != nil {
		t.Errorf("there were unfulfilled expectations: %s", err)
	}
}

func TestService_Logout_Success(t *testing.T) {
	svc, mock, cleanup := setupAuthServiceMock(t)
	defer cleanup()

	refreshToken := "valid.refresh.token.for.logout"
	tokenHash := hasher.HashToken(refreshToken)
	tokenID := uuid.New()
	userID := uuid.New()
	now := time.Now()

	// 1. FindAuthTokenByHashAndType
	mock.ExpectQuery(`SELECT \* FROM "auth_tokens" WHERE token_hash = \$1 AND type = \$2 AND revoked_at IS NULL AND expires_at > \$3 ORDER BY "auth_tokens"\."id" LIMIT \$4`).
		WithArgs(tokenHash, constants.AuthTokenTypeRefresh, sqlmock.AnyArg(), 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "user_id", "type", "token_hash", "expires_at", "created_at", "updated_at"}).
			AddRow(tokenID, userID, constants.AuthTokenTypeRefresh, tokenHash, now.Add(24*time.Hour), now, now))

	// 2. RevokeAuthToken
	mock.ExpectBegin()
	mock.ExpectExec(`UPDATE "auth_tokens" SET "revoked_at"=\$1,"updated_at"=\$2 WHERE id = \$3`).
		WithArgs(sqlmock.AnyArg(), sqlmock.AnyArg(), tokenID).
		WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectCommit()

	req := &dtos.LogoutRequest{
		RefreshToken: refreshToken,
	}

	err := svc.Logout(context.Background(), req)
	if err != nil {
		t.Fatalf("expected nil error on logout, got %v", err)
	}

	if err := mock.ExpectationsWereMet(); err != nil {
		t.Errorf("there were unfulfilled expectations: %s", err)
	}
}

func TestService_Logout_Idempotent_NotFound(t *testing.T) {
	svc, mock, cleanup := setupAuthServiceMock(t)
	defer cleanup()

	refreshToken := "unknown.or.expired.refresh.token"
	tokenHash := hasher.HashToken(refreshToken)

	// Token not found in DB
	mock.ExpectQuery(`SELECT \* FROM "auth_tokens" WHERE token_hash = \$1 AND type = \$2 AND revoked_at IS NULL AND expires_at > \$3 ORDER BY "auth_tokens"\."id" LIMIT \$4`).
		WithArgs(tokenHash, constants.AuthTokenTypeRefresh, sqlmock.AnyArg(), 1).
		WillReturnRows(sqlmock.NewRows([]string{"id"}))

	req := &dtos.LogoutRequest{
		RefreshToken: refreshToken,
	}

	err := svc.Logout(context.Background(), req)
	if err != nil {
		t.Fatalf("expected nil error on idempotent logout when token not found, got %v", err)
	}

	if err := mock.ExpectationsWereMet(); err != nil {
		t.Errorf("there were unfulfilled expectations: %s", err)
	}
}

func TestService_Logout_Idempotent_AlreadyRevoked(t *testing.T) {
	svc, mock, cleanup := setupAuthServiceMock(t)
	defer cleanup()

	refreshToken := "already.revoked.refresh.token"
	tokenHash := hasher.HashToken(refreshToken)
	tokenID := uuid.New()
	userID := uuid.New()
	now := time.Now()

	// 1. FindAuthTokenByHashAndType
	mock.ExpectQuery(`SELECT \* FROM "auth_tokens" WHERE token_hash = \$1 AND type = \$2 AND revoked_at IS NULL AND expires_at > \$3 ORDER BY "auth_tokens"\."id" LIMIT \$4`).
		WithArgs(tokenHash, constants.AuthTokenTypeRefresh, sqlmock.AnyArg(), 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "user_id", "type", "token_hash", "expires_at", "created_at", "updated_at"}).
			AddRow(tokenID, userID, constants.AuthTokenTypeRefresh, tokenHash, now.Add(24*time.Hour), now, now))

	// 2. RevokeAuthToken returns 0 rows affected (concurrently revoked)
	mock.ExpectBegin()
	mock.ExpectExec(`UPDATE "auth_tokens" SET "revoked_at"=\$1,"updated_at"=\$2 WHERE id = \$3`).
		WithArgs(sqlmock.AnyArg(), sqlmock.AnyArg(), tokenID).
		WillReturnResult(sqlmock.NewResult(0, 0))
	mock.ExpectCommit()

	req := &dtos.LogoutRequest{
		RefreshToken: refreshToken,
	}

	err := svc.Logout(context.Background(), req)
	if err != nil {
		t.Fatalf("expected nil error on idempotent logout when already revoked, got %v", err)
	}

	if err := mock.ExpectationsWereMet(); err != nil {
		t.Errorf("there were unfulfilled expectations: %s", err)
	}
}

func TestService_Logout_DatabaseError(t *testing.T) {
	svc, mock, cleanup := setupAuthServiceMock(t)
	defer cleanup()

	refreshToken := "error.refresh.token"
	tokenHash := hasher.HashToken(refreshToken)

	mock.ExpectQuery(`SELECT \* FROM "auth_tokens" WHERE token_hash = \$1 AND type = \$2 AND revoked_at IS NULL AND expires_at > \$3 ORDER BY "auth_tokens"\."id" LIMIT \$4`).
		WithArgs(tokenHash, constants.AuthTokenTypeRefresh, sqlmock.AnyArg(), 1).
		WillReturnError(errors.New("db connection failure"))

	req := &dtos.LogoutRequest{
		RefreshToken: refreshToken,
	}

	err := svc.Logout(context.Background(), req)
	if err == nil {
		t.Fatal("expected error on DB lookup failure, got nil")
	}

	if err := mock.ExpectationsWereMet(); err != nil {
		t.Errorf("there were unfulfilled expectations: %s", err)
	}
}

func TestService_Logout_RevokeDatabaseError(t *testing.T) {
	svc, mock, cleanup := setupAuthServiceMock(t)
	defer cleanup()

	refreshToken := "revoke.error.refresh.token"
	tokenHash := hasher.HashToken(refreshToken)
	tokenID := uuid.New()
	userID := uuid.New()
	now := time.Now()

	mock.ExpectQuery(`SELECT \* FROM "auth_tokens" WHERE token_hash = \$1 AND type = \$2 AND revoked_at IS NULL AND expires_at > \$3 ORDER BY "auth_tokens"\."id" LIMIT \$4`).
		WithArgs(tokenHash, constants.AuthTokenTypeRefresh, sqlmock.AnyArg(), 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "user_id", "type", "token_hash", "expires_at", "created_at", "updated_at"}).
			AddRow(tokenID, userID, constants.AuthTokenTypeRefresh, tokenHash, now.Add(24*time.Hour), now, now))

	mock.ExpectBegin()
	mock.ExpectExec(`UPDATE "auth_tokens" SET "revoked_at"=\$1,"updated_at"=\$2 WHERE id = \$3`).
		WithArgs(sqlmock.AnyArg(), sqlmock.AnyArg(), tokenID).
		WillReturnError(errors.New("db update deadlock"))
	mock.ExpectRollback()

	req := &dtos.LogoutRequest{
		RefreshToken: refreshToken,
	}

	err := svc.Logout(context.Background(), req)
	if err == nil {
		t.Fatal("expected error on DB revoke failure, got nil")
	}

	if err := mock.ExpectationsWereMet(); err != nil {
		t.Errorf("there were unfulfilled expectations: %s", err)
	}
}

func TestService_ForgotPassword_Success(t *testing.T) {
	svc, mock, cleanup := setupAuthServiceMock(t)
	defer cleanup()

	mailer := &mockMailer{}
	svc.SetMailer(mailer)

	email := "forgot@example.com"
	userID := uuid.New()
	now := time.Now()

	// 1. FindUserByEmail
	mock.ExpectQuery(`SELECT \* FROM "users" WHERE \(email = \$1 AND deleted_at IS NULL\) AND "users"\."deleted_at" IS NULL ORDER BY "users"\."id" LIMIT \$2`).
		WithArgs(email, 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "email", "full_name", "status", "created_at"}).
			AddRow(userID, email, "Forgot User", constants.UserStatusActive, now))

	// 2. RevokeAllAuthTokensByUserID
	mock.ExpectBegin()
	mock.ExpectExec(`UPDATE "auth_tokens" SET "revoked_at"=\$1,"updated_at"=\$2 WHERE \(user_id = \$3 AND revoked_at IS NULL\) AND type = \$4`).
		WithArgs(sqlmock.AnyArg(), sqlmock.AnyArg(), userID, constants.AuthTokenTypeReset).
		WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectCommit()

	// 3. CreateAuthToken
	mock.ExpectBegin()
	mock.ExpectQuery(`INSERT INTO "auth_tokens"`).
		WillReturnRows(sqlmock.NewRows([]string{"id", "created_at", "updated_at"}).
			AddRow(uuid.New(), now, now))
	mock.ExpectCommit()

	req := &dtos.ForgotPasswordRequest{
		Email: email,
	}

	err := svc.ForgotPassword(context.Background(), req)
	if err != nil {
		t.Fatalf("unexpected error on forgot password: %v", err)
	}

	if len(mailer.sent) != 1 {
		t.Fatalf("expected 1 email to be sent, got %d", len(mailer.sent))
	}
	sentMsg := mailer.sent[0]
	if len(sentMsg.To) != 1 || sentMsg.To[0] != email {
		t.Errorf("expected recipient %s, got %v", email, sentMsg.To)
	}
	if !strings.Contains(sentMsg.Subject, "Reset Your Password") {
		t.Errorf("expected subject to contain 'Reset Your Password', got %s", sentMsg.Subject)
	}
	if !strings.Contains(sentMsg.TextBody, "Forgot User") {
		t.Errorf("expected text body to contain user name 'Forgot User', got %s", sentMsg.TextBody)
	}
	if !strings.Contains(sentMsg.HTMLBody, "/reset-password?token=") {
		t.Errorf("expected HTML body to contain reset link '/reset-password?token=', got %s", sentMsg.HTMLBody)
	}
	if !strings.Contains(sentMsg.TextBody, "/reset-password?token=") {
		t.Errorf("expected text body to contain reset link '/reset-password?token=', got %s", sentMsg.TextBody)
	}

	if err := mock.ExpectationsWereMet(); err != nil {
		t.Errorf("there were unfulfilled expectations: %s", err)
	}
}

func TestService_ForgotPassword_UserNotFound(t *testing.T) {
	svc, mock, cleanup := setupAuthServiceMock(t)
	defer cleanup()

	mailer := &mockMailer{}
	svc.SetMailer(mailer)

	email := "nonexistent@example.com"

	// Mock email not found in DB -> safe silent success to prevent enumeration
	mock.ExpectQuery(`SELECT \* FROM "users" WHERE \(email = \$1 AND deleted_at IS NULL\) AND "users"\."deleted_at" IS NULL ORDER BY "users"\."id" LIMIT \$2`).
		WithArgs(email, 1).
		WillReturnRows(sqlmock.NewRows([]string{"id"}))

	req := &dtos.ForgotPasswordRequest{
		Email: email,
	}

	err := svc.ForgotPassword(context.Background(), req)
	if err != nil {
		t.Fatalf("expected nil error on non-existent email, got %v", err)
	}

	if len(mailer.sent) != 0 {
		t.Errorf("expected 0 emails to be sent, got %d", len(mailer.sent))
	}

	if err := mock.ExpectationsWereMet(); err != nil {
		t.Errorf("there were unfulfilled expectations: %s", err)
	}
}

func TestService_ForgotPassword_InactiveUser(t *testing.T) {
	svc, mock, cleanup := setupAuthServiceMock(t)
	defer cleanup()

	mailer := &mockMailer{}
	svc.SetMailer(mailer)

	email := "suspended@example.com"
	userID := uuid.New()
	now := time.Now()

	// Suspended user
	mock.ExpectQuery(`SELECT \* FROM "users" WHERE \(email = \$1 AND deleted_at IS NULL\) AND "users"\."deleted_at" IS NULL ORDER BY "users"\."id" LIMIT \$2`).
		WithArgs(email, 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "email", "full_name", "status", "created_at"}).
			AddRow(userID, email, "Suspended User", constants.UserStatusSuspended, now))

	req := &dtos.ForgotPasswordRequest{
		Email: email,
	}

	err := svc.ForgotPassword(context.Background(), req)
	if err != nil {
		t.Fatalf("expected nil error on suspended user, got %v", err)
	}

	if len(mailer.sent) != 0 {
		t.Errorf("expected 0 emails to be sent for inactive user, got %d", len(mailer.sent))
	}

	if err := mock.ExpectationsWereMet(); err != nil {
		t.Errorf("there were unfulfilled expectations: %s", err)
	}
}

func TestService_ForgotPassword_DatabaseError(t *testing.T) {
	svc, mock, cleanup := setupAuthServiceMock(t)
	defer cleanup()

	email := "dberr@example.com"

	mock.ExpectQuery(`SELECT \* FROM "users" WHERE \(email = \$1 AND deleted_at IS NULL\) AND "users"\."deleted_at" IS NULL ORDER BY "users"\."id" LIMIT \$2`).
		WithArgs(email, 1).
		WillReturnError(errors.New("db query timeout"))

	req := &dtos.ForgotPasswordRequest{
		Email: email,
	}

	err := svc.ForgotPassword(context.Background(), req)
	if err == nil {
		t.Fatal("expected error on DB failure, got nil")
	}

	if err := mock.ExpectationsWereMet(); err != nil {
		t.Errorf("there were unfulfilled expectations: %s", err)
	}
}

func TestService_ForgotPassword_RevokeTokensError(t *testing.T) {
	svc, mock, cleanup := setupAuthServiceMock(t)
	defer cleanup()

	email := "revokeerr@example.com"
	userID := uuid.New()
	now := time.Now()

	mock.ExpectQuery(`SELECT \* FROM "users" WHERE \(email = \$1 AND deleted_at IS NULL\) AND "users"\."deleted_at" IS NULL ORDER BY "users"\."id" LIMIT \$2`).
		WithArgs(email, 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "email", "full_name", "status", "created_at"}).
			AddRow(userID, email, "Revoke Err User", constants.UserStatusActive, now))

	mock.ExpectBegin()
	mock.ExpectExec(`UPDATE "auth_tokens" SET "revoked_at"=\$1,"updated_at"=\$2 WHERE \(user_id = \$3 AND revoked_at IS NULL\) AND type = \$4`).
		WithArgs(sqlmock.AnyArg(), sqlmock.AnyArg(), userID, constants.AuthTokenTypeReset).
		WillReturnError(errors.New("db update error"))
	mock.ExpectRollback()

	req := &dtos.ForgotPasswordRequest{
		Email: email,
	}

	err := svc.ForgotPassword(context.Background(), req)
	if err == nil {
		t.Fatal("expected error on token revocation failure, got nil")
	}

	if err := mock.ExpectationsWereMet(); err != nil {
		t.Errorf("there were unfulfilled expectations: %s", err)
	}
}

func TestService_ForgotPassword_CreateTokenError(t *testing.T) {
	svc, mock, cleanup := setupAuthServiceMock(t)
	defer cleanup()

	email := "createerr@example.com"
	userID := uuid.New()
	now := time.Now()

	mock.ExpectQuery(`SELECT \* FROM "users" WHERE \(email = \$1 AND deleted_at IS NULL\) AND "users"\."deleted_at" IS NULL ORDER BY "users"\."id" LIMIT \$2`).
		WithArgs(email, 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "email", "full_name", "status", "created_at"}).
			AddRow(userID, email, "Create Err User", constants.UserStatusActive, now))

	mock.ExpectBegin()
	mock.ExpectExec(`UPDATE "auth_tokens" SET "revoked_at"=\$1,"updated_at"=\$2 WHERE \(user_id = \$3 AND revoked_at IS NULL\) AND type = \$4`).
		WithArgs(sqlmock.AnyArg(), sqlmock.AnyArg(), userID, constants.AuthTokenTypeReset).
		WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectCommit()

	mock.ExpectBegin()
	mock.ExpectQuery(`INSERT INTO "auth_tokens"`).
		WillReturnError(errors.New("db insert token deadlock"))
	mock.ExpectRollback()

	req := &dtos.ForgotPasswordRequest{
		Email: email,
	}

	err := svc.ForgotPassword(context.Background(), req)
	if err == nil {
		t.Fatal("expected error on token creation failure, got nil")
	}

	if err := mock.ExpectationsWereMet(); err != nil {
		t.Errorf("there were unfulfilled expectations: %s", err)
	}
}

func TestService_ForgotPassword_MailerError(t *testing.T) {
	svc, mock, cleanup := setupAuthServiceMock(t)
	defer cleanup()

	mailer := &mockMailer{sendErr: errors.New("smtp connection refused")}
	svc.SetMailer(mailer)

	email := "mailerr@example.com"
	userID := uuid.New()
	now := time.Now()

	mock.ExpectQuery(`SELECT \* FROM "users" WHERE \(email = \$1 AND deleted_at IS NULL\) AND "users"\."deleted_at" IS NULL ORDER BY "users"\."id" LIMIT \$2`).
		WithArgs(email, 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "email", "full_name", "status", "created_at"}).
			AddRow(userID, email, "Mail Err User", constants.UserStatusActive, now))

	mock.ExpectBegin()
	mock.ExpectExec(`UPDATE "auth_tokens" SET "revoked_at"=\$1,"updated_at"=\$2 WHERE \(user_id = \$3 AND revoked_at IS NULL\) AND type = \$4`).
		WithArgs(sqlmock.AnyArg(), sqlmock.AnyArg(), userID, constants.AuthTokenTypeReset).
		WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectCommit()

	mock.ExpectBegin()
	mock.ExpectQuery(`INSERT INTO "auth_tokens"`).
		WillReturnRows(sqlmock.NewRows([]string{"id", "created_at", "updated_at"}).
			AddRow(uuid.New(), now, now))
	mock.ExpectCommit()

	req := &dtos.ForgotPasswordRequest{
		Email: email,
	}

	err := svc.ForgotPassword(context.Background(), req)
	if err == nil {
		t.Fatal("expected error on mailer send failure, got nil")
	}

	if err := mock.ExpectationsWereMet(); err != nil {
		t.Errorf("there were unfulfilled expectations: %s", err)
	}
}

func TestService_ResetPassword_Success(t *testing.T) {
	svc, mock, cleanup := setupAuthServiceMock(t)
	defer cleanup()

	rawToken := "valid-reset-token-hex"
	tokenHash := hasher.HashToken(rawToken)
	tokenID := uuid.New()
	userID := uuid.New()
	now := time.Now()

	// 1. Mock finding reset token in auth_tokens
	mock.ExpectQuery(`SELECT \* FROM "auth_tokens" WHERE token_hash = \$1 AND type = \$2 AND revoked_at IS NULL AND expires_at > \$3 ORDER BY "auth_tokens"\."id" LIMIT \$4`).
		WithArgs(tokenHash, constants.AuthTokenTypeReset, sqlmock.AnyArg(), 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "user_id", "type", "token_hash", "expires_at", "created_at", "updated_at"}).
			AddRow(tokenID, userID, constants.AuthTokenTypeReset, tokenHash, now.Add(15*time.Minute), now, now))

	// 2. Mock finding user in users table
	mock.ExpectQuery(`SELECT \* FROM "users" WHERE id = \$1 AND "users"\."deleted_at" IS NULL ORDER BY "users"\."id" LIMIT \$2`).
		WithArgs(userID, 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "email", "full_name", "status", "created_at"}).
			AddRow(userID, "user@example.com", "Test User", constants.UserStatusActive, now))

	// 3. Mock updating user password hash
	mock.ExpectBegin()
	mock.ExpectExec(`UPDATE "users" SET "password_hash"=\$1,"updated_at"=\$2 WHERE id = \$3 AND "users"\."deleted_at" IS NULL`).
		WithArgs(sqlmock.AnyArg(), sqlmock.AnyArg(), userID).
		WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectCommit()

	// 4. Mock revoking the reset token
	mock.ExpectBegin()
	mock.ExpectExec(`UPDATE "auth_tokens" SET "revoked_at"=\$1,"updated_at"=\$2 WHERE id = \$3`).
		WithArgs(sqlmock.AnyArg(), sqlmock.AnyArg(), tokenID).
		WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectCommit()

	// 5. Mock revoking all active refresh tokens for the user
	mock.ExpectBegin()
	mock.ExpectExec(`UPDATE "auth_tokens" SET "revoked_at"=\$1,"updated_at"=\$2 WHERE \(user_id = \$3 AND revoked_at IS NULL\) AND type = \$4`).
		WithArgs(sqlmock.AnyArg(), sqlmock.AnyArg(), userID, constants.AuthTokenTypeRefresh).
		WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectCommit()

	req := &dtos.ResetPasswordRequest{
		Token:       rawToken,
		NewPassword: "newSecurePassword123",
	}

	err := svc.ResetPassword(context.Background(), req)
	if err != nil {
		t.Fatalf("expected nil error on valid reset password, got %v", err)
	}

	if err := mock.ExpectationsWereMet(); err != nil {
		t.Errorf("there were unfulfilled expectations: %s", err)
	}
}

func TestService_ResetPassword_TokenNotFoundOrExpired(t *testing.T) {
	svc, mock, cleanup := setupAuthServiceMock(t)
	defer cleanup()

	rawToken := "expired-or-invalid-token"
	tokenHash := hasher.HashToken(rawToken)

	mock.ExpectQuery(`SELECT \* FROM "auth_tokens" WHERE token_hash = \$1 AND type = \$2 AND revoked_at IS NULL AND expires_at > \$3 ORDER BY "auth_tokens"\."id" LIMIT \$4`).
		WithArgs(tokenHash, constants.AuthTokenTypeReset, sqlmock.AnyArg(), 1).
		WillReturnRows(sqlmock.NewRows([]string{"id"}))

	req := &dtos.ResetPasswordRequest{
		Token:       rawToken,
		NewPassword: "newSecurePassword123",
	}

	err := svc.ResetPassword(context.Background(), req)
	if err == nil {
		t.Fatal("expected error on non-existent or expired reset token, got nil")
	}

	if err := mock.ExpectationsWereMet(); err != nil {
		t.Errorf("there were unfulfilled expectations: %s", err)
	}
}

func TestService_ResetPassword_UserNotFound(t *testing.T) {
	svc, mock, cleanup := setupAuthServiceMock(t)
	defer cleanup()

	rawToken := "valid-token-for-missing-user"
	tokenHash := hasher.HashToken(rawToken)
	tokenID := uuid.New()
	userID := uuid.New()
	now := time.Now()

	mock.ExpectQuery(`SELECT \* FROM "auth_tokens" WHERE token_hash = \$1 AND type = \$2 AND revoked_at IS NULL AND expires_at > \$3 ORDER BY "auth_tokens"\."id" LIMIT \$4`).
		WithArgs(tokenHash, constants.AuthTokenTypeReset, sqlmock.AnyArg(), 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "user_id", "type", "token_hash", "expires_at", "created_at", "updated_at"}).
			AddRow(tokenID, userID, constants.AuthTokenTypeReset, tokenHash, now.Add(15*time.Minute), now, now))

	mock.ExpectQuery(`SELECT \* FROM "users" WHERE id = \$1 AND "users"\."deleted_at" IS NULL ORDER BY "users"\."id" LIMIT \$2`).
		WithArgs(userID, 1).
		WillReturnRows(sqlmock.NewRows([]string{"id"}))

	req := &dtos.ResetPasswordRequest{
		Token:       rawToken,
		NewPassword: "newSecurePassword123",
	}

	err := svc.ResetPassword(context.Background(), req)
	if err == nil {
		t.Fatal("expected error when user not found, got nil")
	}

	if err := mock.ExpectationsWereMet(); err != nil {
		t.Errorf("there were unfulfilled expectations: %s", err)
	}
}

func TestService_ResetPassword_InactiveUser(t *testing.T) {
	svc, mock, cleanup := setupAuthServiceMock(t)
	defer cleanup()

	rawToken := "valid-token-for-suspended-user"
	tokenHash := hasher.HashToken(rawToken)
	tokenID := uuid.New()
	userID := uuid.New()
	now := time.Now()

	mock.ExpectQuery(`SELECT \* FROM "auth_tokens" WHERE token_hash = \$1 AND type = \$2 AND revoked_at IS NULL AND expires_at > \$3 ORDER BY "auth_tokens"\."id" LIMIT \$4`).
		WithArgs(tokenHash, constants.AuthTokenTypeReset, sqlmock.AnyArg(), 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "user_id", "type", "token_hash", "expires_at", "created_at", "updated_at"}).
			AddRow(tokenID, userID, constants.AuthTokenTypeReset, tokenHash, now.Add(15*time.Minute), now, now))

	mock.ExpectQuery(`SELECT \* FROM "users" WHERE id = \$1 AND "users"\."deleted_at" IS NULL ORDER BY "users"\."id" LIMIT \$2`).
		WithArgs(userID, 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "email", "full_name", "status", "created_at"}).
			AddRow(userID, "suspended@example.com", "Suspended User", constants.UserStatusSuspended, now))

	req := &dtos.ResetPasswordRequest{
		Token:       rawToken,
		NewPassword: "newSecurePassword123",
	}

	err := svc.ResetPassword(context.Background(), req)
	if err == nil {
		t.Fatal("expected error on inactive user, got nil")
	}

	if err := mock.ExpectationsWereMet(); err != nil {
		t.Errorf("there were unfulfilled expectations: %s", err)
	}
}

func TestService_ResetPassword_UpdatePasswordError(t *testing.T) {
	svc, mock, cleanup := setupAuthServiceMock(t)
	defer cleanup()

	rawToken := "token-update-pass-err"
	tokenHash := hasher.HashToken(rawToken)
	tokenID := uuid.New()
	userID := uuid.New()
	now := time.Now()

	mock.ExpectQuery(`SELECT \* FROM "auth_tokens" WHERE token_hash = \$1 AND type = \$2 AND revoked_at IS NULL AND expires_at > \$3 ORDER BY "auth_tokens"\."id" LIMIT \$4`).
		WithArgs(tokenHash, constants.AuthTokenTypeReset, sqlmock.AnyArg(), 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "user_id", "type", "token_hash", "expires_at", "created_at", "updated_at"}).
			AddRow(tokenID, userID, constants.AuthTokenTypeReset, tokenHash, now.Add(15*time.Minute), now, now))

	mock.ExpectQuery(`SELECT \* FROM "users" WHERE id = \$1 AND "users"\."deleted_at" IS NULL ORDER BY "users"\."id" LIMIT \$2`).
		WithArgs(userID, 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "email", "full_name", "status", "created_at"}).
			AddRow(userID, "user@example.com", "Test User", constants.UserStatusActive, now))

	mock.ExpectBegin()
	mock.ExpectExec(`UPDATE "users" SET "password_hash"=\$1,"updated_at"=\$2 WHERE id = \$3 AND "users"\."deleted_at" IS NULL`).
		WithArgs(sqlmock.AnyArg(), sqlmock.AnyArg(), userID).
		WillReturnError(errors.New("db deadlock on password update"))
	mock.ExpectRollback()

	req := &dtos.ResetPasswordRequest{
		Token:       rawToken,
		NewPassword: "newSecurePassword123",
	}

	err := svc.ResetPassword(context.Background(), req)
	if err == nil {
		t.Fatal("expected error on password update DB error, got nil")
	}

	if err := mock.ExpectationsWereMet(); err != nil {
		t.Errorf("there were unfulfilled expectations: %s", err)
	}
}

func TestService_ResetPassword_RevokeTokenError(t *testing.T) {
	svc, mock, cleanup := setupAuthServiceMock(t)
	defer cleanup()

	rawToken := "token-revoke-err"
	tokenHash := hasher.HashToken(rawToken)
	tokenID := uuid.New()
	userID := uuid.New()
	now := time.Now()

	mock.ExpectQuery(`SELECT \* FROM "auth_tokens" WHERE token_hash = \$1 AND type = \$2 AND revoked_at IS NULL AND expires_at > \$3 ORDER BY "auth_tokens"\."id" LIMIT \$4`).
		WithArgs(tokenHash, constants.AuthTokenTypeReset, sqlmock.AnyArg(), 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "user_id", "type", "token_hash", "expires_at", "created_at", "updated_at"}).
			AddRow(tokenID, userID, constants.AuthTokenTypeReset, tokenHash, now.Add(15*time.Minute), now, now))

	mock.ExpectQuery(`SELECT \* FROM "users" WHERE id = \$1 AND "users"\."deleted_at" IS NULL ORDER BY "users"\."id" LIMIT \$2`).
		WithArgs(userID, 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "email", "full_name", "status", "created_at"}).
			AddRow(userID, "user@example.com", "Test User", constants.UserStatusActive, now))

	mock.ExpectBegin()
	mock.ExpectExec(`UPDATE "users" SET "password_hash"=\$1,"updated_at"=\$2 WHERE id = \$3 AND "users"\."deleted_at" IS NULL`).
		WithArgs(sqlmock.AnyArg(), sqlmock.AnyArg(), userID).
		WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectCommit()

	mock.ExpectBegin()
	mock.ExpectExec(`UPDATE "auth_tokens" SET "revoked_at"=\$1,"updated_at"=\$2 WHERE id = \$3`).
		WithArgs(sqlmock.AnyArg(), sqlmock.AnyArg(), tokenID).
		WillReturnError(errors.New("db error revoking reset token"))
	mock.ExpectRollback()

	req := &dtos.ResetPasswordRequest{
		Token:       rawToken,
		NewPassword: "newSecurePassword123",
	}

	err := svc.ResetPassword(context.Background(), req)
	if err == nil {
		t.Fatal("expected error on token revocation DB error, got nil")
	}

	if err := mock.ExpectationsWereMet(); err != nil {
		t.Errorf("there were unfulfilled expectations: %s", err)
	}
}

func TestService_Authenticate(t *testing.T) {
	svc, _, cleanup := setupAuthServiceMock(t)
	defer cleanup()

	cfg := config.Config{
		AppName:              "youten-test",
		JWTSecret:            "test-jwt-secret-key-1234567890",
		JWTAccessExpiration:  15 * time.Minute,
		JWTRefreshExpiration: 7 * 24 * time.Hour,
	}

	userID := uuid.New()
	email := "authuser@example.com"
	sessionID := "sess-xyz"

	// 1. Valid Access Token
	tokenPair, err := jwt.GenerateTokenPair(cfg, userID, email, sessionID)
	if err != nil {
		t.Fatalf("failed to generate token pair: %v", err)
	}

	authUser, err := svc.Authenticate(context.Background(), tokenPair.AccessToken)
	if err != nil {
		t.Fatalf("expected valid authentication, got error: %v", err)
	}
	if authUser.UserID != userID || authUser.Email != email || authUser.SessionID != sessionID || authUser.IsGuest {
		t.Fatalf("unexpected authUser: %+v", authUser)
	}

	// 2. Reject Refresh Token passed as Access Token
	_, err = svc.Authenticate(context.Background(), tokenPair.RefreshToken)
	if !errors.Is(err, constants.ErrInvalidToken) {
		t.Fatalf("expected ErrInvalidToken when refresh token passed, got: %v", err)
	}

	// 3. Reject invalid/malformed token string
	_, err = svc.Authenticate(context.Background(), "invalid-token-string")
	if !errors.Is(err, constants.ErrInvalidToken) {
		t.Fatalf("expected ErrInvalidToken on malformed token, got: %v", err)
	}

	// 4. Valid Anonymous Guest Session Token
	anonSessionID := uuid.New()
	anonTokenStr, _, err := jwt.GenerateAnonToken(cfg, anonSessionID, "client-app", []string{"recordings:create", "recordings:read"})
	if err != nil {
		t.Fatalf("failed to generate anon token: %v", err)
	}

	anonAuthUser, err := svc.Authenticate(context.Background(), anonTokenStr)
	if err != nil {
		t.Fatalf("expected valid anonymous authentication, got error: %v", err)
	}
	if !anonAuthUser.IsGuest || anonAuthUser.RoleCode != "ANON" || anonAuthUser.SessionID != anonSessionID.String() {
		t.Fatalf("unexpected anonAuthUser: %+v", anonAuthUser)
	}
	if len(anonAuthUser.Permissions) != 2 || anonAuthUser.Permissions[0] != "recordings:create" {
		t.Fatalf("unexpected permissions on anonAuthUser: %+v", anonAuthUser.Permissions)
	}
}

func TestService_AuthenticateAdmin(t *testing.T) {
	svc, mock, cleanup := setupAuthServiceMock(t)
	defer cleanup()

	cfg := config.Config{
		AppName:             "youten-test",
		JWTSecret:           "test-jwt-secret-key-1234567890",
		JWTAccessExpiration: 15 * time.Minute,
	}

	adminID := uuid.New()
	roleID := uuid.New()
	username := "admin_bob"
	fullName := "Bob Administrator"
	roleName := "Security"
	permissions := []string{"users:read", "audit:read"}

	tokenStr, err := jwt.GenerateAdminToken(cfg, adminID, username)
	if err != nil {
		t.Fatalf("failed to generate admin token: %v", err)
	}

	// 1. Success case
	mock.ExpectQuery(`SELECT \* FROM "admin_users"`).
		WithArgs(adminID, 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "username", "full_name", "role_id", "status"}).
			AddRow(adminID, username, fullName, roleID, constants.UserStatusActive))

	mock.ExpectQuery(`SELECT \* FROM "admin_roles"`).
		WithArgs(roleID).
		WillReturnRows(sqlmock.NewRows([]string{"id", "name", "permissions"}).
			AddRow(roleID, roleName, []byte(`["users:read", "audit:read"]`)))

	adminUser, err := svc.AuthenticateAdmin(context.Background(), tokenStr)
	if err != nil {
		t.Fatalf("expected valid admin authentication, got: %v", err)
	}
	if adminUser.AdminID != adminID || adminUser.Username != username || adminUser.RoleName != roleName {
		t.Fatalf("unexpected adminUser: %+v", adminUser)
	}
	if len(adminUser.Permissions) != len(permissions) {
		t.Fatalf("expected %d permissions, got %d", len(permissions), len(adminUser.Permissions))
	}

	// 2. Inactive admin user returns ErrUserInactive
	mock.ExpectQuery(`SELECT \* FROM "admin_users"`).
		WithArgs(adminID, 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "username", "full_name", "role_id", "status"}).
			AddRow(adminID, username, fullName, roleID, "suspended"))

	mock.ExpectQuery(`SELECT \* FROM "admin_roles"`).
		WithArgs(roleID).
		WillReturnRows(sqlmock.NewRows([]string{"id", "name", "permissions"}).
			AddRow(roleID, roleName, []byte(`["users:read"]`)))

	_, err = svc.AuthenticateAdmin(context.Background(), tokenStr)
	if !errors.Is(err, constants.ErrUserInactive) {
		t.Fatalf("expected ErrUserInactive, got: %v", err)
	}

	// 3. Admin not found in DB returns ErrUnauthorized
	mock.ExpectQuery(`SELECT \* FROM "admin_users"`).
		WithArgs(adminID, 1).
		WillReturnError(gorm.ErrRecordNotFound)

	_, err = svc.AuthenticateAdmin(context.Background(), tokenStr)
	if !errors.Is(err, constants.ErrUnauthorized) {
		t.Fatalf("expected ErrUnauthorized, got: %v", err)
	}

	// 4. Malformed token returns ErrInvalidToken
	_, err = svc.AuthenticateAdmin(context.Background(), "invalid-token-string")
	if !errors.Is(err, constants.ErrInvalidToken) {
		t.Fatalf("expected ErrInvalidToken on malformed token, got: %v", err)
	}
}

func TestService_GetProfile_Success_DefaultQuota(t *testing.T) {
	svc, mock, cleanup := setupAuthServiceMock(t)
	defer cleanup()

	userID := uuid.New()
	email := "profile@example.com"
	now := time.Now()

	// 1. FindUserByID
	mock.ExpectQuery(`SELECT \* FROM "users"`).
		WithArgs(userID, 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "email", "full_name", "status", "daily_quota_override", "email_verified", "created_at"}).
			AddRow(userID, email, "Jane Doe", constants.UserStatusActive, nil, true, now))

	// 2. CountUserRecordingsToday
	mock.ExpectQuery(`SELECT count\(\*\) FROM "recordings"`).
		WithArgs(userID, sqlmock.AnyArg()).
		WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(2))

	resp, err := svc.GetProfile(context.Background(), userID)
	if err != nil {
		t.Fatalf("expected successful profile retrieval, got: %v", err)
	}
	if resp.ID != userID || resp.Email != email || resp.FullName != "Jane Doe" {
		t.Fatalf("unexpected user info: %+v", resp)
	}
	if resp.DailyQuota != constants.DefaultUserDailyQuota {
		t.Errorf("expected daily quota %d, got %d", constants.DefaultUserDailyQuota, resp.DailyQuota)
	}
	if resp.QuotaUsedToday != 2 {
		t.Errorf("expected quota used today 2, got %d", resp.QuotaUsedToday)
	}
	if resp.QuotaRemaining != constants.DefaultUserDailyQuota-2 {
		t.Errorf("expected quota remaining %d, got %d", constants.DefaultUserDailyQuota-2, resp.QuotaRemaining)
	}

	if err := mock.ExpectationsWereMet(); err != nil {
		t.Errorf("unfulfilled expectations: %s", err)
	}
}

func TestService_GetProfile_Success_QuotaOverride_Exceeded(t *testing.T) {
	svc, mock, cleanup := setupAuthServiceMock(t)
	defer cleanup()

	userID := uuid.New()
	email := "power@example.com"
	now := time.Now()
	override := 10

	// 1. FindUserByID with override = 10
	mock.ExpectQuery(`SELECT \* FROM "users"`).
		WithArgs(userID, 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "email", "full_name", "status", "daily_quota_override", "email_verified", "created_at"}).
			AddRow(userID, email, "Power User", constants.UserStatusActive, override, false, now))

	// 2. CountUserRecordingsToday returns 12 (exceeded)
	mock.ExpectQuery(`SELECT count\(\*\) FROM "recordings"`).
		WithArgs(userID, sqlmock.AnyArg()).
		WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(12))

	resp, err := svc.GetProfile(context.Background(), userID)
	if err != nil {
		t.Fatalf("expected successful profile retrieval, got: %v", err)
	}
	if resp.DailyQuota != 10 {
		t.Errorf("expected daily quota 10, got %d", resp.DailyQuota)
	}
	if resp.QuotaUsedToday != 12 {
		t.Errorf("expected quota used today 12, got %d", resp.QuotaUsedToday)
	}
	if resp.QuotaRemaining != 0 {
		t.Errorf("expected quota remaining 0 when exceeded, got %d", resp.QuotaRemaining)
	}

	if err := mock.ExpectationsWereMet(); err != nil {
		t.Errorf("unfulfilled expectations: %s", err)
	}
}

func TestService_GetProfile_Errors(t *testing.T) {
	svc, mock, cleanup := setupAuthServiceMock(t)
	defer cleanup()

	// 1. User not found
	unknownID := uuid.New()
	mock.ExpectQuery(`SELECT \* FROM "users"`).
		WithArgs(unknownID, 1).
		WillReturnError(gorm.ErrRecordNotFound)

	_, err := svc.GetProfile(context.Background(), unknownID)
	if !errors.Is(err, constants.ErrUserNotFound) {
		t.Fatalf("expected ErrUserNotFound, got: %v", err)
	}

	// 2. DB error on count
	existingID := uuid.New()
	mock.ExpectQuery(`SELECT \* FROM "users"`).
		WithArgs(existingID, 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "email", "full_name", "status", "created_at"}).
			AddRow(existingID, "user@example.com", "User", constants.UserStatusActive, time.Now()))

	mock.ExpectQuery(`SELECT count\(\*\) FROM "recordings"`).
		WithArgs(existingID, sqlmock.AnyArg()).
		WillReturnError(errors.New("db connection failure"))

	_, err = svc.GetProfile(context.Background(), existingID)
	if err == nil {
		t.Fatal("expected error on count failure, got nil")
	}

	if err := mock.ExpectationsWereMet(); err != nil {
		t.Errorf("unfulfilled expectations: %s", err)
	}
}

func TestService_UpdateProfile_Success(t *testing.T) {
	svc, mock, cleanup := setupAuthServiceMock(t)
	defer cleanup()

	userID := uuid.New()
	email := "updated@example.com"
	now := time.Now()

	// 1. UpdateUserFullName
	mock.ExpectBegin()
	mock.ExpectExec(`UPDATE "users" SET "full_name"=\$1,"updated_at"=\$2 WHERE id = \$3 AND "users"\."deleted_at" IS NULL`).
		WithArgs("John Wick", sqlmock.AnyArg(), userID).
		WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectCommit()

	// 2. GetProfile -> FindUserByID
	mock.ExpectQuery(`SELECT \* FROM "users"`).
		WithArgs(userID, 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "email", "full_name", "status", "daily_quota_override", "email_verified", "created_at"}).
			AddRow(userID, email, "John Wick", constants.UserStatusActive, nil, true, now))

	// 3. GetProfile -> CountUserRecordingsToday
	mock.ExpectQuery(`SELECT count\(\*\) FROM "recordings"`).
		WithArgs(userID, sqlmock.AnyArg()).
		WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(0))

	resp, err := svc.UpdateProfile(context.Background(), userID, &dtos.UpdateProfileRequest{
		FullName: "  John Wick  ",
	})
	if err != nil {
		t.Fatalf("expected successful profile update, got error: %v", err)
	}

	if resp.FullName != "John Wick" {
		t.Errorf("expected updated full name 'John Wick', got %q", resp.FullName)
	}

	if err := mock.ExpectationsWereMet(); err != nil {
		t.Errorf("unfulfilled expectations: %s", err)
	}
}

func TestService_UpdateProfile_Errors(t *testing.T) {
	svc, mock, cleanup := setupAuthServiceMock(t)
	defer cleanup()

	userID := uuid.New()

	// 1. User not found (0 rows affected)
	mock.ExpectBegin()
	mock.ExpectExec(`UPDATE "users" SET "full_name"=\$1,"updated_at"=\$2 WHERE id = \$3 AND "users"\."deleted_at" IS NULL`).
		WithArgs("Ghost", sqlmock.AnyArg(), userID).
		WillReturnResult(sqlmock.NewResult(0, 0))
	mock.ExpectCommit()

	_, err := svc.UpdateProfile(context.Background(), userID, &dtos.UpdateProfileRequest{FullName: "Ghost"})
	if !errors.Is(err, constants.ErrUserNotFound) {
		t.Fatalf("expected ErrUserNotFound on 0 rows affected, got: %v", err)
	}

	// 2. DB error
	mock.ExpectBegin()
	mock.ExpectExec(`UPDATE "users" SET "full_name"=\$1,"updated_at"=\$2 WHERE id = \$3 AND "users"\."deleted_at" IS NULL`).
		WithArgs("Failure", sqlmock.AnyArg(), userID).
		WillReturnError(errors.New("db update error"))
	mock.ExpectRollback()

	_, err = svc.UpdateProfile(context.Background(), userID, &dtos.UpdateProfileRequest{FullName: "Failure"})
	if err == nil {
		t.Fatal("expected DB error on update failure, got nil")
	}

	if err := mock.ExpectationsWereMet(); err != nil {
		t.Errorf("unfulfilled expectations: %s", err)
	}
}

func TestService_ChangePassword_Success(t *testing.T) {
	svc, mock, cleanup := setupAuthServiceMock(t)
	defer cleanup()

	userID := uuid.New()
	email := "change@example.com"
	now := time.Now()
	oldPassword := "OldPassword123"
	oldHash, err := hasher.HashPassword(oldPassword)
	if err != nil {
		t.Fatalf("failed to hash password: %v", err)
	}

	// 1. FindUserByID
	mock.ExpectQuery(`SELECT \* FROM "users"`).
		WithArgs(userID, 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "email", "password_hash", "status", "created_at"}).
			AddRow(userID, email, oldHash, constants.UserStatusActive, now))

	// 2. UpdateUserPassword
	mock.ExpectBegin()
	mock.ExpectExec(`UPDATE "users" SET "password_hash"=\$1,"updated_at"=\$2 WHERE id = \$3 AND "users"\."deleted_at" IS NULL`).
		WithArgs(sqlmock.AnyArg(), sqlmock.AnyArg(), userID).
		WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectCommit()

	// 3. RevokeAllAuthTokensByUserID
	mock.ExpectBegin()
	mock.ExpectExec(`UPDATE "auth_tokens" SET "revoked_at"=\$1,"updated_at"=\$2 WHERE \(user_id = \$3 AND revoked_at IS NULL\) AND type = \$4`).
		WithArgs(sqlmock.AnyArg(), sqlmock.AnyArg(), userID, constants.AuthTokenTypeRefresh).
		WillReturnResult(sqlmock.NewResult(2, 2))
	mock.ExpectCommit()

	err = svc.ChangePassword(context.Background(), userID, &dtos.ChangePasswordRequest{
		OldPassword: oldPassword,
		NewPassword: "BrandNewPassword456",
	})
	if err != nil {
		t.Fatalf("expected successful password change, got: %v", err)
	}

	if err := mock.ExpectationsWereMet(); err != nil {
		t.Errorf("unfulfilled expectations: %s", err)
	}
}

func TestService_ChangePassword_Errors(t *testing.T) {
	svc, mock, cleanup := setupAuthServiceMock(t)
	defer cleanup()

	userID := uuid.New()
	now := time.Now()
	correctPassword := "CorrectPassword123"
	correctHash, _ := hasher.HashPassword(correctPassword)

	// 1. User not found
	mock.ExpectQuery(`SELECT \* FROM "users"`).
		WithArgs(userID, 1).
		WillReturnError(gorm.ErrRecordNotFound)

	err := svc.ChangePassword(context.Background(), userID, &dtos.ChangePasswordRequest{
		OldPassword: correctPassword,
		NewPassword: "NewPassword123",
	})
	if !errors.Is(err, constants.ErrUserNotFound) {
		t.Fatalf("expected ErrUserNotFound, got: %v", err)
	}

	// 2. Inactive/Suspended user
	mock.ExpectQuery(`SELECT \* FROM "users"`).
		WithArgs(userID, 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "email", "password_hash", "status", "created_at"}).
			AddRow(userID, "user@example.com", correctHash, constants.UserStatusSuspended, now))

	err = svc.ChangePassword(context.Background(), userID, &dtos.ChangePasswordRequest{
		OldPassword: correctPassword,
		NewPassword: "NewPassword123",
	})
	if !errors.Is(err, constants.ErrUserInactive) {
		t.Fatalf("expected ErrUserInactive, got: %v", err)
	}

	// 3. Incorrect old password
	mock.ExpectQuery(`SELECT \* FROM "users"`).
		WithArgs(userID, 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "email", "password_hash", "status", "created_at"}).
			AddRow(userID, "user@example.com", correctHash, constants.UserStatusActive, now))

	err = svc.ChangePassword(context.Background(), userID, &dtos.ChangePasswordRequest{
		OldPassword: "WrongOldPassword999",
		NewPassword: "NewPassword123",
	})
	if err == nil {
		t.Fatal("expected error on incorrect old password, got nil")
	}

	if err := mock.ExpectationsWereMet(); err != nil {
		t.Errorf("unfulfilled expectations: %s", err)
	}
}

func TestService_Register_WithAnonToken_AutoClaim(t *testing.T) {
	svc, mock, cleanup := setupAuthServiceMock(t)
	defer cleanup()

	email := "newguestuser@example.com"
	password := "Password123"
	fullName := "Guest User"
	defaultRoleID := uuid.New()
	anonSessionID := uuid.New()
	recordingID := uuid.New()

	anonTokenStr, _, err := jwt.GenerateAnonToken(config.Config{JWTSecret: "test-jwt-secret-key-1234567890"}, anonSessionID, "client-app", []string{"recordings:create"})
	if err != nil {
		t.Fatalf("failed to generate anon token: %v", err)
	}

	// 1. Check if email exists
	mock.ExpectQuery(`SELECT \* FROM "users" WHERE \(email = \$1 AND deleted_at IS NULL\) AND "users"\."deleted_at" IS NULL ORDER BY "users"\."id" LIMIT \$2`).
		WithArgs(email, 1).
		WillReturnError(gorm.ErrRecordNotFound)

	// 2. Default user role lookup
	roleRows := sqlmock.NewRows([]string{"id", "name", "code", "daily_quota", "is_default"}).
		AddRow(defaultRoleID, "Free Member", "FREE", 5, true)
	mock.ExpectQuery(`SELECT \* FROM "user_roles" WHERE is_default = TRUE ORDER BY "user_roles"\."id" LIMIT \$1`).
		WithArgs(1).
		WillReturnRows(roleRows)

	// 3. Insert user
	mock.ExpectBegin()
	userRows := sqlmock.NewRows([]string{"id", "created_at", "updated_at"}).
		AddRow(uuid.New(), time.Now(), time.Now())
	mock.ExpectQuery(`INSERT INTO "users"`).
		WillReturnRows(userRows)
	mock.ExpectCommit()

	// 4. Auto-claim guest recordings
	mock.ExpectBegin()
	recRows := sqlmock.NewRows([]string{"id", "ownership_token", "is_guest"}).
		AddRow(recordingID, anonSessionID.String(), true)
	mock.ExpectQuery(`SELECT \* FROM "recordings" WHERE \(ownership_token IN \(\$1,\$2\) AND is_guest = TRUE\) AND "recordings"\."deleted_at" IS NULL`).
		WithArgs(anonTokenStr, anonSessionID.String()).
		WillReturnRows(recRows)
	mock.ExpectQuery(`SELECT "document_id" FROM "recording_attachments" WHERE recording_id IN \(\$1\)`).
		WithArgs(recordingID).
		WillReturnRows(sqlmock.NewRows([]string{"document_id"}))
	mock.ExpectQuery(`SELECT \* FROM "workspaces" WHERE \(owner_user_id = \$1 AND type = \$2\) AND "workspaces"\."deleted_at" IS NULL.*LIMIT \$3`).
		WithArgs(sqlmock.AnyArg(), constants.WorkspaceTypePersonal, 1).
		WillReturnError(gorm.ErrRecordNotFound)
	mock.ExpectExec(`UPDATE "recordings" SET "expires_at"=\$1,"is_guest"=\$2,"user_id"=\$3,"updated_at"=\$4 WHERE \(id IN \(\$5\) AND is_guest = TRUE\)`).
		WithArgs(nil, false, sqlmock.AnyArg(), sqlmock.AnyArg(), recordingID).
		WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectCommit()

	req := &dtos.RegisterRequest{
		Email:     email,
		Password:  password,
		FullName:  fullName,
		AnonToken: anonTokenStr,
	}

	resp, err := svc.Register(context.Background(), req)
	if err != nil {
		t.Fatalf("unexpected error registering user with auto-claim: %v", err)
	}
	if resp == nil || resp.Email != email {
		t.Fatalf("unexpected user response: %+v", resp)
	}

	if err := mock.ExpectationsWereMet(); err != nil {
		t.Errorf("unfulfilled expectations: %s", err)
	}
}

func TestService_Login_WithAnonToken_AutoClaim(t *testing.T) {
	svc, mock, cleanup := setupAuthServiceMock(t)
	defer cleanup()

	email := "returningguest@example.com"
	rawPassword := "Password123"
	hashedPassword, _ := hasher.HashPassword(rawPassword)
	userID := uuid.New()
	roleID := uuid.New()
	anonSessionID := uuid.New()
	recordingID := uuid.New()
	now := time.Now()

	anonTokenStr, _, err := jwt.GenerateAnonToken(config.Config{JWTSecret: "test-jwt-secret-key-1234567890"}, anonSessionID, "client-app", []string{"recordings:create"})
	if err != nil {
		t.Fatalf("failed to generate anon token: %v", err)
	}

	// 1. User lookup
	mock.ExpectQuery(`SELECT \* FROM "users" WHERE \(email = \$1 AND deleted_at IS NULL\) AND "users"\."deleted_at" IS NULL ORDER BY "users"\."id" LIMIT \$2`).
		WithArgs(email, 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "email", "password_hash", "status", "role_id", "email_verified", "created_at"}).
			AddRow(userID, email, hashedPassword, constants.UserStatusActive, roleID, true, now))

	// 2. User role lookup
	roleRows := sqlmock.NewRows([]string{"id", "name", "code", "daily_quota", "is_default"}).
		AddRow(roleID, "Free Member", "FREE", 5, true)
	mock.ExpectQuery(`SELECT \* FROM "user_roles" WHERE id = \$1 ORDER BY "user_roles"\."id" LIMIT \$2`).
		WithArgs(roleID, 1).
		WillReturnRows(roleRows)

	// 3. Create AuthToken
	mock.ExpectBegin()
	mock.ExpectQuery(`INSERT INTO "auth_tokens"`).
		WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(uuid.New()))
	mock.ExpectCommit()

	// 4. Auto-claim guest recordings
	mock.ExpectBegin()
	recRows := sqlmock.NewRows([]string{"id", "ownership_token", "is_guest"}).
		AddRow(recordingID, anonSessionID.String(), true)
	mock.ExpectQuery(`SELECT \* FROM "recordings" WHERE \(ownership_token IN \(\$1,\$2\) AND is_guest = TRUE\) AND "recordings"\."deleted_at" IS NULL`).
		WithArgs(anonTokenStr, anonSessionID.String()).
		WillReturnRows(recRows)
	mock.ExpectQuery(`SELECT "document_id" FROM "recording_attachments" WHERE recording_id IN \(\$1\)`).
		WithArgs(recordingID).
		WillReturnRows(sqlmock.NewRows([]string{"document_id"}))
	mock.ExpectQuery(`SELECT \* FROM "workspaces" WHERE \(owner_user_id = \$1 AND type = \$2\) AND "workspaces"\."deleted_at" IS NULL.*LIMIT \$3`).
		WithArgs(userID, constants.WorkspaceTypePersonal, 1).
		WillReturnError(gorm.ErrRecordNotFound)
	mock.ExpectExec(`UPDATE "recordings" SET "expires_at"=\$1,"is_guest"=\$2,"user_id"=\$3,"updated_at"=\$4 WHERE \(id IN \(\$5\) AND is_guest = TRUE\)`).
		WithArgs(nil, false, userID, sqlmock.AnyArg(), recordingID).
		WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectCommit()

	req := &dtos.LoginRequest{
		Email:     email,
		Password:  rawPassword,
		AnonToken: anonTokenStr,
	}

	resp, err := svc.Login(context.Background(), req)
	if err != nil {
		t.Fatalf("unexpected error during login with auto-claim: %v", err)
	}
	if resp == nil || resp.ClaimedRecordingsCount != 1 {
		t.Fatalf("expected ClaimedRecordingsCount = 1, got %+v", resp)
	}

	if err := mock.ExpectationsWereMet(); err != nil {
		t.Errorf("unfulfilled expectations: %s", err)
	}
}

func TestService_VerifyEmail_WithToken_Success(t *testing.T) {
	svc, mock, cleanup := setupAuthServiceMock(t)
	defer cleanup()

	token := "valid-hex-token-1234567890abcdef"
	tokenHash := hasher.HashToken(token)
	userID := uuid.New()
	now := time.Now()
	expiresAt := now.Add(24 * time.Hour)

	// 1. FindAuthTokenByHashAndType
	mock.ExpectQuery(`SELECT \* FROM "auth_tokens" WHERE token_hash = \$1 AND type = \$2 AND revoked_at IS NULL AND expires_at > \$3 ORDER BY "auth_tokens"\."id" LIMIT \$4`).
		WithArgs(tokenHash, constants.AuthTokenTypeEmailVerification, sqlmock.AnyArg(), 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "user_id", "type", "token_hash", "expires_at"}).
			AddRow(uuid.New(), userID, constants.AuthTokenTypeEmailVerification, tokenHash, expiresAt))

	// 2. FindUserByIDWithRole
	mock.ExpectQuery(`SELECT \* FROM "users" WHERE id = \$1 AND "users"\."deleted_at" IS NULL ORDER BY "users"\."id" LIMIT \$2`).
		WithArgs(userID, 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "email", "full_name", "status", "email_verified", "created_at"}).
			AddRow(userID, "test@example.com", "Test User", constants.UserStatusPending, false, now))

	// 3. MarkEmailVerified
	mock.ExpectBegin()
	mock.ExpectExec(`UPDATE "users" SET "email_verified"=\$1,"status"=\$2,"updated_at"=\$3 WHERE \(id = \$4 AND deleted_at IS NULL\) AND "users"\."deleted_at" IS NULL`).
		WithArgs(true, constants.UserStatusActive, sqlmock.AnyArg(), userID).
		WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectCommit()

	// 4. RevokeAllAuthTokensByUserID (verification token)
	mock.ExpectBegin()
	mock.ExpectExec(`UPDATE "auth_tokens" SET "revoked_at"=\$1,"updated_at"=\$2 WHERE \(user_id = \$3 AND revoked_at IS NULL\) AND type = \$4`).
		WithArgs(sqlmock.AnyArg(), sqlmock.AnyArg(), userID, constants.AuthTokenTypeEmailVerification).
		WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectCommit()

	// 5. RevokeAllAuthTokensByUserID (verification code)
	mock.ExpectBegin()
	mock.ExpectExec(`UPDATE "auth_tokens" SET "revoked_at"=\$1,"updated_at"=\$2 WHERE \(user_id = \$3 AND revoked_at IS NULL\) AND type = \$4`).
		WithArgs(sqlmock.AnyArg(), sqlmock.AnyArg(), userID, constants.AuthTokenTypeEmailVerificationCode).
		WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectCommit()

	// 6. CreateAuthToken (refresh token for session)
	mock.ExpectBegin()
	mock.ExpectQuery(`INSERT INTO "auth_tokens"`).
		WillReturnRows(sqlmock.NewRows([]string{"id", "created_at", "updated_at"}).AddRow(uuid.New(), now, now))
	mock.ExpectCommit()

	req := &dtos.VerifyEmailRequest{
		Token: token,
	}

	resp, err := svc.VerifyEmail(context.Background(), req)
	if err != nil {
		t.Fatalf("unexpected error verifying email: %v", err)
	}

	if resp == nil || resp.AccessToken == "" {
		t.Fatal("expected non-empty access token")
	}
	if !resp.User.EmailVerified {
		t.Error("expected EmailVerified true")
	}
	if resp.User.Status != constants.UserStatusActive {
		t.Errorf("expected status %s, got %s", constants.UserStatusActive, resp.User.Status)
	}

	if err := mock.ExpectationsWereMet(); err != nil {
		t.Errorf("unfulfilled expectations: %s", err)
	}
}

func TestService_VerifyEmail_WithCode_Success(t *testing.T) {
	svc, mock, cleanup := setupAuthServiceMock(t)
	defer cleanup()

	email := "code@example.com"
	code := "123456"
	codeHash := hasher.HashToken(email + ":" + code)
	userID := uuid.New()
	now := time.Now()
	expiresAt := now.Add(24 * time.Hour)

	// 1. FindUserByEmail
	mock.ExpectQuery(`SELECT \* FROM "users" WHERE \(email = \$1 AND deleted_at IS NULL\) AND "users"\."deleted_at" IS NULL ORDER BY "users"\."id" LIMIT \$2`).
		WithArgs(email, 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "email", "full_name", "status", "email_verified", "created_at"}).
			AddRow(userID, email, "Code User", constants.UserStatusPending, false, now))

	// 2. FindAuthTokenByHashAndType
	mock.ExpectQuery(`SELECT \* FROM "auth_tokens" WHERE token_hash = \$1 AND type = \$2 AND revoked_at IS NULL AND expires_at > \$3 ORDER BY "auth_tokens"\."id" LIMIT \$4`).
		WithArgs(codeHash, constants.AuthTokenTypeEmailVerificationCode, sqlmock.AnyArg(), 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "user_id", "type", "token_hash", "expires_at"}).
			AddRow(uuid.New(), userID, constants.AuthTokenTypeEmailVerificationCode, codeHash, expiresAt))

	// 3. FindUserByIDWithRole
	mock.ExpectQuery(`SELECT \* FROM "users" WHERE id = \$1 AND "users"\."deleted_at" IS NULL ORDER BY "users"\."id" LIMIT \$2`).
		WithArgs(userID, 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "email", "full_name", "status", "email_verified", "created_at"}).
			AddRow(userID, email, "Code User", constants.UserStatusPending, false, now))

	// 4. MarkEmailVerified
	mock.ExpectBegin()
	mock.ExpectExec(`UPDATE "users" SET "email_verified"=\$1,"status"=\$2,"updated_at"=\$3 WHERE \(id = \$4 AND deleted_at IS NULL\) AND "users"\."deleted_at" IS NULL`).
		WithArgs(true, constants.UserStatusActive, sqlmock.AnyArg(), userID).
		WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectCommit()

	// 5. RevokeAllAuthTokensByUserID (verification token)
	mock.ExpectBegin()
	mock.ExpectExec(`UPDATE "auth_tokens" SET "revoked_at"=\$1,"updated_at"=\$2 WHERE \(user_id = \$3 AND revoked_at IS NULL\) AND type = \$4`).
		WithArgs(sqlmock.AnyArg(), sqlmock.AnyArg(), userID, constants.AuthTokenTypeEmailVerification).
		WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectCommit()

	// 6. RevokeAllAuthTokensByUserID (verification code)
	mock.ExpectBegin()
	mock.ExpectExec(`UPDATE "auth_tokens" SET "revoked_at"=\$1,"updated_at"=\$2 WHERE \(user_id = \$3 AND revoked_at IS NULL\) AND type = \$4`).
		WithArgs(sqlmock.AnyArg(), sqlmock.AnyArg(), userID, constants.AuthTokenTypeEmailVerificationCode).
		WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectCommit()

	// 7. CreateAuthToken (refresh token for session)
	mock.ExpectBegin()
	mock.ExpectQuery(`INSERT INTO "auth_tokens"`).
		WillReturnRows(sqlmock.NewRows([]string{"id", "created_at", "updated_at"}).AddRow(uuid.New(), now, now))
	mock.ExpectCommit()

	req := &dtos.VerifyEmailRequest{
		Email: email,
		Code:  code,
	}

	resp, err := svc.VerifyEmail(context.Background(), req)
	if err != nil {
		t.Fatalf("unexpected error verifying email with code: %v", err)
	}

	if resp == nil || resp.AccessToken == "" {
		t.Fatal("expected non-empty access token")
	}
	if !resp.User.EmailVerified {
		t.Error("expected EmailVerified true")
	}

	if err := mock.ExpectationsWereMet(); err != nil {
		t.Errorf("unfulfilled expectations: %s", err)
	}
}

func TestService_VerifyEmail_InvalidCodeOrToken(t *testing.T) {
	svc, mock, cleanup := setupAuthServiceMock(t)
	defer cleanup()

	// Empty request
	_, err := svc.VerifyEmail(context.Background(), &dtos.VerifyEmailRequest{})
	if !errors.Is(err, constants.ErrInvalidVerificationCode) {
		t.Errorf("expected ErrInvalidVerificationCode, got %v", err)
	}

	// Non-existent token
	mock.ExpectQuery(`SELECT \* FROM "auth_tokens"`).
		WillReturnRows(sqlmock.NewRows([]string{"id"}))

	_, err = svc.VerifyEmail(context.Background(), &dtos.VerifyEmailRequest{Token: "bad-token"})
	if !errors.Is(err, constants.ErrInvalidVerificationCode) {
		t.Errorf("expected ErrInvalidVerificationCode, got %v", err)
	}
}

func TestService_ResendVerificationEmail_Success(t *testing.T) {
	svc, mock, cleanup := setupAuthServiceMock(t)
	defer cleanup()

	mailer := &mockMailer{}
	svc.SetMailer(mailer)

	email := "resend@example.com"
	userID := uuid.New()
	now := time.Now()

	// 1. FindUserByEmail
	mock.ExpectQuery(`SELECT \* FROM "users" WHERE \(email = \$1 AND deleted_at IS NULL\) AND "users"\."deleted_at" IS NULL ORDER BY "users"\."id" LIMIT \$2`).
		WithArgs(email, 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "email", "full_name", "status", "email_verified", "created_at"}).
			AddRow(userID, email, "Resend User", constants.UserStatusPending, false, now))

	// 2. RevokeAllAuthTokensByUserID (verification token)
	mock.ExpectBegin()
	mock.ExpectExec(`UPDATE "auth_tokens" SET "revoked_at"=\$1,"updated_at"=\$2 WHERE \(user_id = \$3 AND revoked_at IS NULL\) AND type = \$4`).
		WithArgs(sqlmock.AnyArg(), sqlmock.AnyArg(), userID, constants.AuthTokenTypeEmailVerification).
		WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectCommit()

	// 3. RevokeAllAuthTokensByUserID (verification code)
	mock.ExpectBegin()
	mock.ExpectExec(`UPDATE "auth_tokens" SET "revoked_at"=\$1,"updated_at"=\$2 WHERE \(user_id = \$3 AND revoked_at IS NULL\) AND type = \$4`).
		WithArgs(sqlmock.AnyArg(), sqlmock.AnyArg(), userID, constants.AuthTokenTypeEmailVerificationCode).
		WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectCommit()

	// 4. CreateAuthToken (verification token)
	mock.ExpectBegin()
	mock.ExpectQuery(`INSERT INTO "auth_tokens"`).
		WillReturnRows(sqlmock.NewRows([]string{"id", "created_at", "updated_at"}).AddRow(uuid.New(), now, now))
	mock.ExpectCommit()

	// 5. CreateAuthToken (verification code)
	mock.ExpectBegin()
	mock.ExpectQuery(`INSERT INTO "auth_tokens"`).
		WillReturnRows(sqlmock.NewRows([]string{"id", "created_at", "updated_at"}).AddRow(uuid.New(), now, now))
	mock.ExpectCommit()

	req := &dtos.ResendVerificationRequest{
		Email: email,
	}

	err := svc.ResendVerificationEmail(context.Background(), req)
	if err != nil {
		t.Fatalf("unexpected error resending verification: %v", err)
	}

	if len(mailer.sent) != 1 {
		t.Fatalf("expected 1 email sent, got %d", len(mailer.sent))
	}
	if mailer.sent[0].To[0] != email {
		t.Errorf("expected email to %s, got %s", email, mailer.sent[0].To[0])
	}

	// Calling again immediately triggers cooldown rate limit
	err2 := svc.ResendVerificationEmail(context.Background(), req)
	if !errors.Is(err2, constants.ErrResendCooldown) {
		t.Errorf("expected ErrResendCooldown, got %v", err2)
	}
}

func TestService_ResendVerificationEmail_AlreadyVerified(t *testing.T) {
	svc, mock, cleanup := setupAuthServiceMock(t)
	defer cleanup()

	email := "verified@example.com"
	userID := uuid.New()
	now := time.Now()

	// User is already verified
	mock.ExpectQuery(`SELECT \* FROM "users" WHERE \(email = \$1 AND deleted_at IS NULL\) AND "users"\."deleted_at" IS NULL ORDER BY "users"\."id" LIMIT \$2`).
		WithArgs(email, 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "email", "full_name", "status", "email_verified", "created_at"}).
			AddRow(userID, email, "Verified User", constants.UserStatusActive, true, now))

	req := &dtos.ResendVerificationRequest{
		Email: email,
	}

	err := svc.ResendVerificationEmail(context.Background(), req)
	if err != nil {
		t.Fatalf("unexpected error for already verified user: %v", err)
	}
}

func TestResolveMaxFileSizeMB(t *testing.T) {
	t.Run("user override takes highest precedence", func(t *testing.T) {
		userOverride := 1024
		roleLimit := 250
		user := &models.User{
			MaxFileSizeMB: &userOverride,
			Role: &models.UserRole{
				MaxFileSizeMB: &roleLimit,
			},
		}
		res := services.ResolveMaxFileSizeMB(user, 500)
		if res != 1024 {
			t.Errorf("expected 1024, got %d", res)
		}
	})

	t.Run("role limit used when user override is nil", func(t *testing.T) {
		roleLimit := 300
		user := &models.User{
			MaxFileSizeMB: nil,
			Role: &models.UserRole{
				MaxFileSizeMB: &roleLimit,
			},
		}
		res := services.ResolveMaxFileSizeMB(user, 500)
		if res != 300 {
			t.Errorf("expected 300, got %d", res)
		}
	})

	t.Run("fallback used when both user override and role are nil", func(t *testing.T) {
		user := &models.User{
			MaxFileSizeMB: nil,
			Role:          nil,
		}
		res := services.ResolveMaxFileSizeMB(user, 750)
		if res != 750 {
			t.Errorf("expected 750, got %d", res)
		}
	})

	t.Run("default constant used when fallback <= 0", func(t *testing.T) {
		res := services.ResolveMaxFileSizeMB(nil, 0)
		if res != constants.DefaultMaxFileSizeMB {
			t.Errorf("expected %d, got %d", constants.DefaultMaxFileSizeMB, res)
		}
	})
}

func setupGoogleOAuthServiceMock(t *testing.T) (*services.Service, sqlmock.Sqlmock, func()) {
	sqlDB, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("failed to open sqlmock: %v", err)
	}

	gormDB, err := gorm.Open(gormPostgres.New(gormPostgres.Config{
		Conn: sqlDB,
	}), &gorm.Config{})
	if err != nil {
		sqlDB.Close()
		t.Fatalf("failed to initialize gorm: %v", err)
	}

	repo := repositories.New(gormDB)
	cfg := config.Config{
		AppName:                     "youten-test",
		JWTSecret:                   "test-jwt-secret-key-1234567890",
		JWTAccessExpiration:         15 * time.Minute,
		JWTRefreshExpiration:        7 * 24 * time.Hour,
		GoogleOAuthClientID:         "google-client-id",
		GoogleOAuthClientSecret:     "google-client-secret",
		GoogleOAuthLoginRedirectURI: "http://localhost:3000/auth/google/callback",
		CalendarTokenEncryptionKey:  "test-calendar-secret-encryption-key-32b",
	}
	svc := services.New(cfg, repo, nil)
	return svc, mock, func() { sqlDB.Close() }
}

func mockGoogleOAuthServer(t *testing.T, info map[string]interface{}) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if strings.Contains(r.URL.Path, "/token") {
			_ = json.NewEncoder(w).Encode(map[string]interface{}{
				"access_token": "google-access-token",
				"token_type":   "Bearer",
			})
			return
		}
		if strings.Contains(r.URL.Path, "/userinfo") {
			_ = json.NewEncoder(w).Encode(info)
			return
		}
		http.NotFound(w, r)
	}))
}

type rewriteHostTransport struct {
	targetURL string
}

func (rt *rewriteHostTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	newURL := rt.targetURL + req.URL.Path
	if req.URL.RawQuery != "" {
		newURL += "?" + req.URL.RawQuery
	}
	newReq, err := http.NewRequestWithContext(req.Context(), req.Method, newURL, req.Body)
	if err != nil {
		return nil, err
	}
	newReq.Header = req.Header
	return http.DefaultTransport.RoundTrip(newReq)
}

func TestService_GetGoogleLoginAuthURL(t *testing.T) {
	svc, _, cleanup := setupGoogleOAuthServiceMock(t)
	defer cleanup()

	res, err := svc.GetGoogleLoginAuthURL(context.Background())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !strings.Contains(res.AuthURL, "client_id=google-client-id") {
		t.Errorf("expected client_id in AuthURL, got %s", res.AuthURL)
	}
	if !strings.Contains(res.AuthURL, "prompt=select_account") {
		t.Errorf("expected prompt=select_account in AuthURL, got %s", res.AuthURL)
	}
	if !strings.Contains(res.AuthURL, "scope=openid+email+profile") {
		t.Errorf("expected openid email profile scope in AuthURL, got %s", res.AuthURL)
	}

	decrypted, decErr := crypto.Decrypt(res.State, "test-calendar-secret-encryption-key-32b")
	if decErr != nil || !strings.HasPrefix(decrypted, "google_login:") {
		t.Errorf("unexpected decrypted state: %q, err=%v", decrypted, decErr)
	}
}

func TestService_GoogleLoginCallback_NewUser(t *testing.T) {
	svc, mock, cleanup := setupGoogleOAuthServiceMock(t)
	defer cleanup()

	server := mockGoogleOAuthServer(t, map[string]interface{}{
		"id":             "sub-123",
		"email":          "newgoogle@example.com",
		"verified_email": true,
		"name":           "Google User",
	})
	defer server.Close()
	svc.SetGoogleOAuthHTTPClient(&http.Client{Transport: &rewriteHostTransport{targetURL: server.URL}})

	urlResp, err := svc.GetGoogleLoginAuthURL(context.Background())
	if err != nil {
		t.Fatalf("failed to generate state: %v", err)
	}

	// 1. FindUserByGoogleSub -> not found
	mock.ExpectQuery(`SELECT \* FROM "users" WHERE \(google_sub = \$1 AND deleted_at IS NULL\)`).
		WithArgs("sub-123", 1).
		WillReturnRows(sqlmock.NewRows([]string{"id"}))
	// 2. FindUserByEmail -> not found
	mock.ExpectQuery(`SELECT \* FROM "users" WHERE \(email = \$1 AND deleted_at IS NULL\)`).
		WithArgs("newgoogle@example.com", 1).
		WillReturnRows(sqlmock.NewRows([]string{"id"}))
	// 3. FindDefaultUserRole
	roleID := uuid.New()
	mock.ExpectQuery(`SELECT \* FROM "user_roles"`).
		WillReturnRows(sqlmock.NewRows([]string{"id", "code", "name"}).AddRow(roleID, "FREE", "Free Member"))
	// 4. CreateUser
	userID := uuid.New()
	now := time.Now()
	mock.ExpectBegin()
	mock.ExpectQuery(`INSERT INTO "users"`).
		WillReturnRows(sqlmock.NewRows([]string{"id", "created_at", "updated_at"}).AddRow(userID, now, now))
	mock.ExpectCommit()
	// 5. CreateAuthToken (refresh token)
	mock.ExpectBegin()
	mock.ExpectQuery(`INSERT INTO "auth_tokens"`).
		WillReturnRows(sqlmock.NewRows([]string{"id", "created_at", "updated_at"}).AddRow(uuid.New(), now, now))
	mock.ExpectCommit()

	resp, err := svc.GoogleLoginCallback(context.Background(), &dtos.GoogleAuthCallbackRequest{
		Code:  "valid-code",
		State: urlResp.State,
	})
	if err != nil {
		t.Fatalf("expected success, got %v", err)
	}
	if resp.AccessToken == "" || resp.RefreshToken == "" {
		t.Errorf("expected non-empty tokens")
	}
	if resp.User.HasPassword {
		t.Errorf("expected HasPassword=false for new Google user")
	}
	if !resp.User.GoogleLinked || !resp.User.EmailVerified {
		t.Errorf("expected GoogleLinked=true and EmailVerified=true, got %+v", resp.User)
	}
}

func TestService_GoogleLoginCallback_ExistingUserAutoLink(t *testing.T) {
	svc, mock, cleanup := setupGoogleOAuthServiceMock(t)
	defer cleanup()

	server := mockGoogleOAuthServer(t, map[string]interface{}{
		"id":             "sub-999",
		"email":          "existing@example.com",
		"verified_email": true,
		"name":           "Existing User",
	})
	defer server.Close()
	svc.SetGoogleOAuthHTTPClient(&http.Client{Transport: &rewriteHostTransport{targetURL: server.URL}})

	urlResp, err := svc.GetGoogleLoginAuthURL(context.Background())
	if err != nil {
		t.Fatalf("failed to generate state: %v", err)
	}

	userID := uuid.New()
	now := time.Now()
	// 1. FindUserByGoogleSub -> not found
	mock.ExpectQuery(`SELECT \* FROM "users" WHERE \(google_sub = \$1 AND deleted_at IS NULL\)`).
		WithArgs("sub-999", 1).
		WillReturnRows(sqlmock.NewRows([]string{"id"}))
	// 2. FindUserByEmail -> found pending user without google_sub
	mock.ExpectQuery(`SELECT \* FROM "users" WHERE \(email = \$1 AND deleted_at IS NULL\)`).
		WithArgs("existing@example.com", 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "email", "password_hash", "full_name", "status", "email_verified"}).
			AddRow(userID, "existing@example.com", "hashed-pw", "Existing User", models.UserStatusPending, false))
	// 3. UpdateUserGoogleSub
	mock.ExpectBegin()
	mock.ExpectExec(`UPDATE "users" SET "google_sub"=\$1`).
		WithArgs("sub-999", sqlmock.AnyArg(), userID).
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectCommit()
	// 4. MarkEmailVerified
	mock.ExpectBegin()
	mock.ExpectExec(`UPDATE "users" SET "email_verified"=\$1,"status"=\$2`).
		WithArgs(true, models.UserStatusActive, sqlmock.AnyArg(), userID).
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectCommit()
	// 5. CreateAuthToken
	mock.ExpectBegin()
	mock.ExpectQuery(`INSERT INTO "auth_tokens"`).
		WillReturnRows(sqlmock.NewRows([]string{"id", "created_at", "updated_at"}).AddRow(uuid.New(), now, now))
	mock.ExpectCommit()

	resp, err := svc.GoogleLoginCallback(context.Background(), &dtos.GoogleAuthCallbackRequest{
		Code:  "valid-code",
		State: urlResp.State,
	})
	if err != nil {
		t.Fatalf("expected success, got %v", err)
	}
	if !resp.User.GoogleLinked || !resp.User.HasPassword || !resp.User.EmailVerified {
		t.Errorf("expected GoogleLinked=true, HasPassword=true, EmailVerified=true, got %+v", resp.User)
	}
}

func TestService_GoogleLoginCallback_UnverifiedEmail(t *testing.T) {
	svc, _, cleanup := setupGoogleOAuthServiceMock(t)
	defer cleanup()

	server := mockGoogleOAuthServer(t, map[string]interface{}{
		"id":             "sub-unverified",
		"email":          "unverified@example.com",
		"verified_email": false,
		"name":           "Unverified",
	})
	defer server.Close()
	svc.SetGoogleOAuthHTTPClient(&http.Client{Transport: &rewriteHostTransport{targetURL: server.URL}})

	urlResp, err := svc.GetGoogleLoginAuthURL(context.Background())
	if err != nil {
		t.Fatalf("failed to generate state: %v", err)
	}

	_, err = svc.GoogleLoginCallback(context.Background(), &dtos.GoogleAuthCallbackRequest{
		Code:  "valid-code",
		State: urlResp.State,
	})
	if err == nil {
		t.Fatal("expected error for unverified google email, got nil")
	}
	var appErr *apperror.AppError
	if !errors.As(err, &appErr) || appErr.HTTPStatus != http.StatusBadRequest {
		t.Errorf("expected 400 Bad Request, got %v", err)
	}
}

func TestService_GoogleLoginCallback_InvalidAndExpiredState(t *testing.T) {
	svc, _, cleanup := setupGoogleOAuthServiceMock(t)
	defer cleanup()

	// Invalid state
	_, err := svc.GoogleLoginCallback(context.Background(), &dtos.GoogleAuthCallbackRequest{
		Code:  "code",
		State: "tampered-state",
	})
	if err == nil {
		t.Fatal("expected error for invalid state")
	}

	// Expired state (15 minutes ago)
	expiredPayload := fmt.Sprintf("google_login:abcdef:%d", time.Now().Add(-15*time.Minute).Unix())
	expiredState, _ := crypto.Encrypt(expiredPayload, "test-calendar-secret-encryption-key-32b")
	_, err = svc.GoogleLoginCallback(context.Background(), &dtos.GoogleAuthCallbackRequest{
		Code:  "code",
		State: expiredState,
	})
	if err == nil {
		t.Fatal("expected error for expired state")
	}
}

func TestService_Login_NoPassword(t *testing.T) {
	svc, mock, cleanup := setupAuthServiceMock(t)
	defer cleanup()

	userID := uuid.New()
	mock.ExpectQuery(`SELECT \* FROM "users" WHERE \(email = \$1 AND deleted_at IS NULL\)`).
		WithArgs("oauth@example.com", 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "email", "password_hash", "status", "email_verified"}).
			AddRow(userID, "oauth@example.com", "", models.UserStatusActive, true))

	_, err := svc.Login(context.Background(), &dtos.LoginRequest{
		Email:    "oauth@example.com",
		Password: "Password123",
	})
	if err == nil {
		t.Fatal("expected error for Google-only user logging in with password")
	}
	if !strings.Contains(err.Error(), "Google Sign-In") {
		t.Errorf("expected Google Sign-In guidance message, got %v", err)
	}
}

func TestService_SetPassword_And_ChangePasswordGuard(t *testing.T) {
	svc, mock, cleanup := setupAuthServiceMock(t)
	defer cleanup()

	userID := uuid.New()

	// 1. SetPassword succeeds when password_hash is empty
	mock.ExpectQuery(`SELECT \* FROM "users" WHERE id = \$1`).
		WithArgs(userID, 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "email", "password_hash", "status"}).
			AddRow(userID, "oauth@example.com", "", models.UserStatusActive))
	mock.ExpectBegin()
	mock.ExpectExec(`UPDATE "users" SET "password_hash"=\$1`).
		WithArgs(sqlmock.AnyArg(), sqlmock.AnyArg(), userID).
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectCommit()

	if err := svc.SetPassword(context.Background(), userID, &dtos.SetPasswordRequest{NewPassword: "Password123"}); err != nil {
		t.Fatalf("expected SetPassword to succeed, got %v", err)
	}

	// 2. SetPassword fails when password_hash is already set
	mock.ExpectQuery(`SELECT \* FROM "users" WHERE id = \$1`).
		WithArgs(userID, 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "email", "password_hash", "status"}).
			AddRow(userID, "oauth@example.com", "already-hashed", models.UserStatusActive))

	if err := svc.SetPassword(context.Background(), userID, &dtos.SetPasswordRequest{NewPassword: "Password123"}); err == nil {
		t.Fatal("expected SetPassword to fail when password already set")
	}

	// 3. ChangePassword fails when password_hash is empty
	mock.ExpectQuery(`SELECT \* FROM "users" WHERE id = \$1`).
		WithArgs(userID, 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "email", "password_hash", "status"}).
			AddRow(userID, "oauth@example.com", "", models.UserStatusActive))

	err := svc.ChangePassword(context.Background(), userID, &dtos.ChangePasswordRequest{
		OldPassword: "OldPassword1",
		NewPassword: "NewPassword1",
	})
	if err == nil || !strings.Contains(err.Error(), "set-password") {
		t.Errorf("expected set-password error from ChangePassword, got %v", err)
	}
}

