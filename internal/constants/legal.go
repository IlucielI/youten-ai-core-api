package constants

import (
	"net/http"
	"strings"

	"code-base-golang/internal/pkg/apperror"
)

const (
	// LegalDocTypePrivacyPolicy identifies the platform Privacy Policy document.
	LegalDocTypePrivacyPolicy = "privacy_policy"

	// LegalDocTypeTermsOfService identifies the platform Terms of Service document.
	LegalDocTypeTermsOfService = "terms_of_service"
)

var legalDocTypeAliases = map[string]string{
	"privacy_policy":   LegalDocTypePrivacyPolicy,
	"privacy":          LegalDocTypePrivacyPolicy,
	"terms_of_service": LegalDocTypeTermsOfService,
	"terms":            LegalDocTypeTermsOfService,
}

var (
	// ErrLegalDocumentNotFound is returned when a requested legal document does not exist or is unpublished.
	ErrLegalDocumentNotFound = apperror.New(http.StatusNotFound, "ERR_LEGAL_DOCUMENT_NOT_FOUND", "legal document not found")

	// ErrInvalidLegalDocType is returned when an unsupported legal document type is requested.
	ErrInvalidLegalDocType = apperror.New(http.StatusBadRequest, "ERR_INVALID_LEGAL_DOC_TYPE", "invalid legal document type")
)

// NormalizeLegalDocType maps public aliases and canonical names to a canonical legal document type.
func NormalizeLegalDocType(raw string) (string, bool) {
	normalized, ok := legalDocTypeAliases[strings.ToLower(strings.TrimSpace(raw))]
	return normalized, ok
}
