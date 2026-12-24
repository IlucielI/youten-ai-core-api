package middlewares

import (
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"runtime/debug"
	"time"

	"github.com/gin-gonic/gin"

	"code-base-golang/internal/constants"
	"code-base-golang/internal/dtos"
	"code-base-golang/internal/pkg/ctxmeta"
)

type recoveryOptions struct {
	writer io.Writer
}

// RecoveryOption configures the Recovery middleware.
type RecoveryOption func(*recoveryOptions)

// WithRecoveryWriter sets a custom output destination for recovery stack trace logs (useful for testing).
func WithRecoveryWriter(w io.Writer) RecoveryOption {
	return func(o *recoveryOptions) {
		if w != nil {
			o.writer = w
		}
	}
}

// Recovery returns a Gin middleware that recovers from any panics, logs the stack trace server-side,
// and returns a unified HTTP 500 JSON error envelope without exposing internal details.
func Recovery(opts ...RecoveryOption) gin.HandlerFunc {
	cfg := &recoveryOptions{
		writer: os.Stderr,
	}
	for _, opt := range opts {
		opt(cfg)
	}

	return func(c *gin.Context) {
		defer func() {
			if r := recover(); r != nil {
				handlePanicRecovery(c, cfg.writer, r)
			}
		}()

		c.Next()
	}
}

func extractRecoveryRequestID(c *gin.Context) string {
	if c.Request != nil {
		if reqID := ctxmeta.GetRequestID(c.Request.Context()); reqID != "" {
			return reqID
		}
	}
	if id, exists := c.Get("request_id"); exists {
		if idStr, ok := id.(string); ok && idStr != "" {
			return idStr
		}
	}
	return c.GetHeader("X-Request-ID")
}

func handlePanicRecovery(c *gin.Context, writer io.Writer, recovered any) {
	reqID := extractRecoveryRequestID(c)
	method, path := "", ""
	if c.Request != nil {
		method = c.Request.Method
		if c.Request.URL != nil {
			path = c.Request.URL.Path
		}
	}

	logMsg := fmt.Sprintf(
		"[PANIC RECOVERED] time=%s request_id=%s method=%s path=%s error=%v\nstack:\n%s\n",
		time.Now().UTC().Format(time.RFC3339),
		reqID,
		method,
		path,
		recovered,
		string(debug.Stack()),
	)
	if n, writeErr := writer.Write([]byte(logMsg)); writeErr != nil {
		log.Printf("failed to write recovery log (bytes: %d): %v", n, writeErr)
	}

	resp := dtos.BaseResponse{
		Status:    constants.ResponseStatusError,
		Code:      constants.ResponseCodeInternalError,
		Message:   "An internal server error occurred",
		Timestamp: time.Now().UTC(),
	}
	c.AbortWithStatusJSON(http.StatusInternalServerError, resp)
}
