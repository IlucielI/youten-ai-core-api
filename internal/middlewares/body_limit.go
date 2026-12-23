package middlewares

import (
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
)

const (
	// DefaultMaxRequestBodySize is 2MB, providing generous headroom for rich JSON payloads
	// while preventing memory exhaustion DoS attacks.
	DefaultMaxRequestBodySize = 2 * 1024 * 1024
)

// BodyLimit returns a Gin middleware that restricts the maximum request body size
// to prevent Denial of Service (DoS) and memory exhaustion attacks.
// If maxBytes <= 0, DefaultMaxRequestBodySize is used as a safe fallback.
// Optional multipartMaxBytes overrides the cap for multipart document upload endpoints.
func BodyLimit(maxBytes int64, multipartMaxBytes ...int64) gin.HandlerFunc {
	limit := maxBytes
	if limit <= 0 {
		limit = DefaultMaxRequestBodySize
	}

	var docLimit int64
	if len(multipartMaxBytes) > 0 && multipartMaxBytes[0] > limit {
		docLimit = multipartMaxBytes[0]
	}

	return func(c *gin.Context) {
		if c.Request != nil && c.Request.Body != nil {
			effectiveLimit := limit
			if docLimit > 0 && isDocumentMultipartUpload(c.Request) {
				effectiveLimit = docLimit
			}
			c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, effectiveLimit)
		}
		c.Next()
	}
}

func isDocumentMultipartUpload(req *http.Request) bool {
	if req.Method != http.MethodPost {
		return false
	}
	if !strings.HasPrefix(strings.ToLower(req.Header.Get("Content-Type")), "multipart/form-data") {
		return false
	}
	p := req.URL.Path
	if p == "/v1/documents/upload" {
		return true
	}
	return strings.HasPrefix(p, "/v1/recordings/") && strings.HasSuffix(p, "/attachments")
}
