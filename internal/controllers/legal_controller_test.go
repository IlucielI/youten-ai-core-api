package controllers

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"gorm.io/gorm"

	"code-base-golang/internal/constants"
	"code-base-golang/internal/pkg/ctxmeta"
)

func TestControllers_LegalDocuments(t *testing.T) {
	gin.SetMode(gin.TestMode)

	t.Run("GetPublicLegalDocument success returns 200", func(t *testing.T) {
		ctrls, mock, cleanup := setupAdminTestControllers(t)
		defer cleanup()

		docID := uuid.New()
		now := time.Now()

		mock.ExpectQuery(`SELECT \* FROM "legal_documents"`).
			WithArgs(constants.LegalDocTypePrivacyPolicy, 1).
			WillReturnRows(sqlmock.NewRows([]string{"id", "doc_type", "title", "content_markdown", "version", "is_published", "updated_at"}).
				AddRow(docID, constants.LegalDocTypePrivacyPolicy, "Privacy Policy", "# Privacy", "1.0", true, now))

		r := gin.New()
		r.GET("/v1/legal/:type", ctrls.GetPublicLegalDocument)

		req := httptest.NewRequest(http.MethodGet, "/v1/legal/privacy", nil)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)

		if w.Code != http.StatusOK {
			t.Fatalf("expected status 200, got %d. Body: %s", w.Code, w.Body.String())
		}
	})

	t.Run("GetPublicLegalDocument invalid type returns 400", func(t *testing.T) {
		ctrls, _, cleanup := setupAdminTestControllers(t)
		defer cleanup()

		r := gin.New()
		r.GET("/v1/legal/:type", ctrls.GetPublicLegalDocument)

		req := httptest.NewRequest(http.MethodGet, "/v1/legal/invalid", nil)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)

		if w.Code != http.StatusBadRequest {
			t.Fatalf("expected status 400, got %d. Body: %s", w.Code, w.Body.String())
		}
	})

	t.Run("GetPublicLegalDocument missing or unpublished returns 404", func(t *testing.T) {
		ctrls, mock, cleanup := setupAdminTestControllers(t)
		defer cleanup()

		mock.ExpectQuery(`SELECT \* FROM "legal_documents"`).
			WithArgs(constants.LegalDocTypeTermsOfService, 1).
			WillReturnError(gorm.ErrRecordNotFound)

		r := gin.New()
		r.GET("/v1/legal/:type", ctrls.GetPublicLegalDocument)

		req := httptest.NewRequest(http.MethodGet, "/v1/legal/terms", nil)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)

		if w.Code != http.StatusNotFound {
			t.Fatalf("expected status 404, got %d. Body: %s", w.Code, w.Body.String())
		}
	})

	t.Run("AdminListLegalDocuments success returns 200", func(t *testing.T) {
		ctrls, mock, cleanup := setupAdminTestControllers(t)
		defer cleanup()

		now := time.Now()
		mock.ExpectQuery(`SELECT \* FROM "legal_documents"`).
			WillReturnRows(sqlmock.NewRows([]string{"id", "doc_type", "title", "content_markdown", "version", "is_published", "updated_at"}).
				AddRow(uuid.New(), constants.LegalDocTypePrivacyPolicy, "Privacy Policy", "# Privacy", "1.0", true, now))

		r := gin.New()
		r.Use(func(c *gin.Context) {
			ctx := ctxmeta.WithAdminAuthUser(c.Request.Context(), ctxmeta.AdminAuthUser{
				AdminID:  uuid.New(),
				Username: "sysadmin",
			})
			c.Request = c.Request.WithContext(ctx)
			c.Next()
		})
		r.GET("/v1/admin/legal", ctrls.AdminListLegalDocuments)

		req := httptest.NewRequest(http.MethodGet, "/v1/admin/legal", nil)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)

		if w.Code != http.StatusOK {
			t.Fatalf("expected status 200, got %d. Body: %s", w.Code, w.Body.String())
		}
	})

	t.Run("AdminListLegalDocuments unauthorized without context", func(t *testing.T) {
		ctrls, _, cleanup := setupAdminTestControllers(t)
		defer cleanup()

		r := gin.New()
		r.GET("/v1/admin/legal", ctrls.AdminListLegalDocuments)

		req := httptest.NewRequest(http.MethodGet, "/v1/admin/legal", nil)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)

		if w.Code != http.StatusUnauthorized {
			t.Fatalf("expected status 401, got %d", w.Code)
		}
	})

	t.Run("AdminUpdateLegalDocument success returns 200", func(t *testing.T) {
		ctrls, mock, cleanup := setupAdminTestControllers(t)
		defer cleanup()

		adminID := uuid.New()
		docID := uuid.New()
		now := time.Now()

		mock.ExpectBegin()
		mock.ExpectQuery(`INSERT INTO "legal_documents"`).
			WillReturnRows(sqlmock.NewRows([]string{"id", "created_at", "updated_at"}).AddRow(docID, now, now))
		mock.ExpectCommit()

		mock.ExpectQuery(`SELECT \* FROM "legal_documents"`).
			WithArgs(constants.LegalDocTypePrivacyPolicy, 1).
			WillReturnRows(sqlmock.NewRows([]string{"id", "doc_type", "title", "content_markdown", "version", "is_published", "updated_by", "updated_at"}).
				AddRow(docID, constants.LegalDocTypePrivacyPolicy, "Privacy Policy", "# Updated", "1.1", true, adminID, now))

		mock.ExpectBegin()
		mock.ExpectQuery(`INSERT INTO "admin_audit_logs"`).
			WillReturnRows(sqlmock.NewRows([]string{"id", "created_at"}).AddRow(uuid.New(), now))
		mock.ExpectCommit()

		r := gin.New()
		r.Use(func(c *gin.Context) {
			ctx := ctxmeta.WithAdminAuthUser(c.Request.Context(), ctxmeta.AdminAuthUser{
				AdminID:  adminID,
				Username: "sysadmin",
			})
			c.Request = c.Request.WithContext(ctx)
			c.Next()
		})
		r.PUT("/v1/admin/legal/:type", ctrls.AdminUpdateLegalDocument)

		body := `{"title":"Privacy Policy","content_markdown":"# Updated","version":"1.1","is_published":true}`
		req := httptest.NewRequest(http.MethodPut, "/v1/admin/legal/privacy", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)

		if w.Code != http.StatusOK {
			t.Fatalf("expected status 200, got %d. Body: %s", w.Code, w.Body.String())
		}
	})

	t.Run("AdminUpdateLegalDocument validation error returns 400", func(t *testing.T) {
		ctrls, _, cleanup := setupAdminTestControllers(t)
		defer cleanup()

		r := gin.New()
		r.Use(func(c *gin.Context) {
			ctx := ctxmeta.WithAdminAuthUser(c.Request.Context(), ctxmeta.AdminAuthUser{
				AdminID:  uuid.New(),
				Username: "sysadmin",
			})
			c.Request = c.Request.WithContext(ctx)
			c.Next()
		})
		r.PUT("/v1/admin/legal/:type", ctrls.AdminUpdateLegalDocument)

		req := httptest.NewRequest(http.MethodPut, "/v1/admin/legal/privacy", strings.NewReader(`{"title":""}`))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)

		if w.Code != http.StatusBadRequest {
			t.Fatalf("expected status 400, got %d. Body: %s", w.Code, w.Body.String())
		}
	})
}
