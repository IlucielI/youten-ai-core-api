package googledrive

import (
	"context"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"code-base-golang/internal/adapters/video"
	"code-base-golang/internal/dtos"
	"code-base-golang/internal/pkg/ssrf"
	"code-base-golang/internal/services"
)

const (
	// DefaultGoogleDriveBaseURL is the official production Google Drive endpoint.
	DefaultGoogleDriveBaseURL = "https://drive.google.com"
	// DefaultMetadataTimeout is the deadline for header and metadata inspections.
	DefaultMetadataTimeout = 30 * time.Second
	// DefaultDownloadTimeout is the deadline for streaming media downloads.
	DefaultDownloadTimeout = 10 * time.Minute
	// DefaultMaxAudioSizeBytes sets the hard 2GB ceiling for media downloads.
	DefaultMaxAudioSizeBytes = 2048 * 1024 * 1024
	// DefaultMaxConcurrency limits simultaneous download goroutines.
	DefaultMaxConcurrency = 5
	// MaxFilenameLength limits sanitized filename string lengths.
	MaxFilenameLength = 255
)

// AllowedDomains defines the official Google Drive URL hostnames.
var AllowedDomains = []string{
	"drive.google.com",
	"docs.google.com",
	"drive.usercontent.google.com",
}

var (
	// gdriveIDRegex validates alphanumeric Google Drive file IDs.
	gdriveIDRegex = regexp.MustCompile(`^[a-zA-Z0-9_-]{10,}$`)
	// gdrivePathRegex matches /file/d/{id} or /d/{id} paths.
	gdrivePathRegex = regexp.MustCompile(`^/(?:file/)?d/([a-zA-Z0-9_-]{10,})`)
	// confirmTokenRegex extracts Google Drive virus-scan bypass confirmation tokens.
	confirmTokenRegex = regexp.MustCompile(`(?:confirm=([a-zA-Z0-9_-]+)|download_warning_([a-zA-Z0-9_-]+))`)
	// formActionRegex extracts form action URL from Google Drive HTML warning page.
	formActionRegex = regexp.MustCompile(`(?i)<form[^>]+action=["']([^"']+)["']`)
	// inputFieldRegex extracts name and value attributes from HTML input tags.
	inputFieldRegex = regexp.MustCompile(`(?i)<input[^>]+name=["']([^"']+)["'][^>]+value=["']([^"']*)["']`)
	// inputFieldReverseRegex extracts value and name attributes in reverse order.
	inputFieldReverseRegex = regexp.MustCompile(`(?i)<input[^>]+value=["']([^"']*)["'][^>]+name=["']([^"']+)["']`)
	// warningPageFilenameRegex extracts filename displayed on virus warning page.
	warningPageFilenameRegex = regexp.MustCompile(`(?i)class=["']uc-name-size["'][^>]*><a[^>]*>([^<]+)</a>`)
	// filenameHeaderRegex parses filename parameter from Content-Disposition headers.
	filenameHeaderRegex = regexp.MustCompile(`filename[*]?=(?:UTF-8'')?["']?([^"';]+)["']?`)
)

// Config specifies runtime parameters for Google Drive extraction.
type Config struct {
	Transport         http.RoundTripper
	MaxAudioSizeBytes int64
	MaxConcurrency    int
	MetadataTimeout   time.Duration
	DownloadTimeout   time.Duration
	AudioExtractor    services.AudioExtractor
	VisualExtractor   services.VisualExtractor
	DisableVisual     bool
}

// Extractor implements services.MediaLinkExtractor and services.VideoMediaLinkExtractor for Google Drive files.
type Extractor struct {
	cfg             Config
	baseURL         string
	isTest          bool
	semaphore       chan struct{}
	audioExtractor  services.AudioExtractor
	visualExtractor services.VisualExtractor
	client          *http.Client
}

// NewExtractor initializes a Google Drive media link extractor with defaults.
func NewExtractor() *Extractor {
	return NewExtractorWithConfig(Config{})
}

// NewExtractorWithConfig initializes a Google Drive media link extractor with explicit config.
func NewExtractorWithConfig(cfg Config) *Extractor {
	return newExtractorInternal(DefaultGoogleDriveBaseURL, false, cfg)
}

// NewExtractorForTest initializes an Extractor wired to a local mock server for unit testing.
func NewExtractorForTest(testEndpoint string, cfg Config) *Extractor {
	return newExtractorInternal(testEndpoint, true, cfg)
}

func newExtractorInternal(baseURL string, isTest bool, c Config) *Extractor {
	if !isTest {
		baseURL = DefaultGoogleDriveBaseURL
	}

	if c.MaxAudioSizeBytes <= 0 {
		c.MaxAudioSizeBytes = DefaultMaxAudioSizeBytes
	}
	if c.MaxConcurrency <= 0 {
		c.MaxConcurrency = DefaultMaxConcurrency
	}
	if c.MetadataTimeout <= 0 {
		c.MetadataTimeout = DefaultMetadataTimeout
	}
	if c.DownloadTimeout <= 0 {
		c.DownloadTimeout = DefaultDownloadTimeout
	}

	jar, _ := cookiejar.New(nil)
	var transport http.RoundTripper = c.Transport
	if transport == nil {
		transport = ssrf.NewSafeTransport(c.DownloadTimeout)
	}

	client := &http.Client{
		Transport: transport,
		Jar:       jar,
		Timeout:   c.DownloadTimeout,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 5 {
				return errors.New("stopped after 5 redirects")
			}
			if !isTest {
				if _, err := ssrf.ValidateURL(req.Context(), req.URL.String()); err != nil {
					return fmt.Errorf("redirect blocked by ssrf policy: %w", err)
				}
			}
			return nil
		},
	}

	visualExt := resolveVisualExtractor(c.DisableVisual, c.VisualExtractor)

	return &Extractor{
		cfg:             c,
		baseURL:         baseURL,
		isTest:          isTest,
		semaphore:       make(chan struct{}, c.MaxConcurrency),
		audioExtractor:  c.AudioExtractor,
		visualExtractor: visualExt,
		client:          client,
	}
}

// Supports checks whether rawURL is an authentic, HTTPS Google Drive file link.
func (e *Extractor) Supports(rawURL string) bool {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return false
	}

	if strings.ToLower(u.Scheme) != "https" {
		return false
	}

	hostname := strings.ToLower(u.Hostname())
	if !ssrf.IsAllowedDomain(hostname, AllowedDomains) {
		return false
	}

	_, extractErr := e.ExtractID(rawURL)
	return extractErr == nil
}

// ExtractID extracts the Google Drive file identifier from a URL.
func (e *Extractor) ExtractID(rawURL string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return "", fmt.Errorf("invalid google drive url: %w", err)
	}

	hostname := strings.ToLower(u.Hostname())
	if !ssrf.IsAllowedDomain(hostname, AllowedDomains) {
		return "", errors.New("unsupported or untrusted domain for google drive extraction")
	}

	// Pattern 1: /file/d/{id}/... or /d/{id}/...
	if matches := gdrivePathRegex.FindStringSubmatch(u.Path); len(matches) > 1 {
		id := matches[1]
		if gdriveIDRegex.MatchString(id) {
			return id, nil
		}
	}

	// Pattern 2: ?id={id} query parameter
	q := u.Query()
	if id := q.Get("id"); id != "" && gdriveIDRegex.MatchString(id) {
		return id, nil
	}

	return "", errors.New("unable to extract valid file ID from google drive URL")
}

// NormalizeURL converts various Google Drive link formats into the canonical view link.
func (e *Extractor) NormalizeURL(rawURL string) (string, error) {
	id, err := e.ExtractID(rawURL)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("https://drive.google.com/file/d/%s/view", id), nil
}

// FetchMetadata retrieves file attributes from Google Drive headers.
func (e *Extractor) FetchMetadata(ctx context.Context, rawURL string) (*dtos.MediaMetadata, error) {
	id, err := e.ExtractID(rawURL)
	if err != nil {
		return nil, err
	}

	timeout := e.cfg.MetadataTimeout
	if dl, ok := ctx.Deadline(); ok {
		remaining := time.Until(dl)
		if remaining < timeout {
			timeout = remaining
		}
	}
	metaCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	downloadURL := fmt.Sprintf("%s/uc?export=download&id=%s", e.baseURL, id)
	if !e.isTest {
		if _, err := ssrf.ValidateURL(metaCtx, downloadURL); err != nil {
			return nil, fmt.Errorf("ssrf validation failed: %w", err)
		}
	}

	req, err := http.NewRequestWithContext(metaCtx, http.MethodHead, downloadURL, nil)
	if err != nil {
		return nil, fmt.Errorf("failed to construct metadata request: %w", err)
	}
	req.Header.Set("User-Agent", "Youten-AI-MediaFetcher/1.0")

	resp, err := e.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("failed to fetch metadata: %w", err)
	}
	defer resp.Body.Close()

	if isAccessDeniedResponse(resp) {
		return nil, services.ErrMediaAccessDenied
	}

	title := parseFilenameFromHeader(resp.Header.Get("Content-Disposition"))
	if title == "" {
		if strings.Contains(strings.ToLower(resp.Header.Get("Content-Type")), "text/html") {
			if parsedTitle := e.peekFilenameFromWarningPage(metaCtx, downloadURL); parsedTitle != "" {
				title = parsedTitle
			}
		}
	}
	if title == "" {
		title = fmt.Sprintf("Google Drive (%s)", id)
	}

	return &dtos.MediaMetadata{
		ID:        id,
		Title:     title,
		Thumbnail: fmt.Sprintf("https://drive.google.com/thumbnail?id=%s", id),
	}, nil
}

type downloadedDriveFile struct {
	file        *os.File
	path        string
	filename    string
	contentType string
	written     int64
	isVideo     bool
}

func (d *downloadedDriveFile) cleanup() {
	if d == nil {
		return
	}
	if d.file != nil {
		_ = d.file.Close()
	}
	if d.path != "" {
		_ = os.Remove(d.path)
	}
}

// ExtractAudio securely downloads the Google Drive media file, handles virus scan
// confirmation redirects, converts video to mono audio when required, and returns
// a resource-managed ExtractedAudio stream.
func (e *Extractor) ExtractAudio(ctx context.Context, rawURL string) (*dtos.ExtractedAudio, error) {
	id, err := e.ExtractID(rawURL)
	if err != nil {
		return nil, err
	}

	if err := e.acquireSemaphore(ctx); err != nil {
		return nil, err
	}
	defer func() { <-e.semaphore }()

	dlCtx, cancel := e.withDownloadDeadline(ctx)
	defer cancel()

	dl, err := e.downloadMediaToTempFile(dlCtx, id)
	if err != nil {
		return nil, err
	}

	keepTempFile := false
	defer func() {
		if !keepTempFile {
			dl.cleanup()
		}
	}()

	if dl.isVideo {
		return e.convertVideoToAudio(dlCtx, dl)
	}

	keepTempFile = true
	return dl.toExtractedAudio(), nil
}

// ExtractMedia securely downloads the Google Drive media file, extracts mono audio
// and local JPEG keyframes when the file is a video, and immediately deletes the
// temporary downloaded video file. Gracefully degrades to audio-only if FFmpeg or
// visual extraction is unavailable.
func (e *Extractor) ExtractMedia(ctx context.Context, rawURL string, opts dtos.KeyframeExtractionOptions) (*dtos.ExtractedMedia, error) {
	id, err := e.ExtractID(rawURL)
	if err != nil {
		return nil, err
	}

	if err := e.acquireSemaphore(ctx); err != nil {
		return nil, err
	}
	defer func() { <-e.semaphore }()

	dlCtx, cancel := e.withDownloadDeadline(ctx)
	defer cancel()

	dl, err := e.downloadMediaToTempFile(dlCtx, id)
	if err != nil {
		return nil, err
	}

	keepTempFile := false
	defer func() {
		if !keepTempFile {
			dl.cleanup()
		}
	}()

	if !dl.isVideo {
		keepTempFile = true
		return &dtos.ExtractedMedia{
			Audio: dl.toExtractedAudio(),
		}, nil
	}

	extractedAudio, err := e.convertVideoToAudio(dlCtx, dl)
	if err != nil {
		return nil, err
	}

	keyframes := e.extractKeyframesFromTempFile(dlCtx, dl, opts)
	return &dtos.ExtractedMedia{
		Audio:     extractedAudio,
		Keyframes: keyframes,
	}, nil
}

func (e *Extractor) acquireSemaphore(ctx context.Context) error {
	select {
	case e.semaphore <- struct{}{}:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (e *Extractor) withDownloadDeadline(ctx context.Context) (context.Context, context.CancelFunc) {
	timeout := e.cfg.DownloadTimeout
	if dl, ok := ctx.Deadline(); ok {
		if remaining := time.Until(dl); remaining < timeout {
			timeout = remaining
		}
	}
	return context.WithTimeout(ctx, timeout)
}

func (e *Extractor) convertVideoToAudio(ctx context.Context, dl *downloadedDriveFile) (*dtos.ExtractedAudio, error) {
	if e.audioExtractor == nil {
		return nil, errors.New("video file detected but audio extractor is not configured")
	}
	convResult, err := e.audioExtractor.ExtractMonoAudio(ctx, dl.file, dl.filename)
	if err != nil {
		return nil, fmt.Errorf("audio conversion failed: %w", err)
	}

	baseTitle := strings.TrimSuffix(dl.filename, filepath.Ext(dl.filename))
	return &dtos.ExtractedAudio{
		Stream:          convResult.Reader,
		SizeBytes:       convResult.SizeBytes,
		DurationSeconds: convResult.DurationSeconds,
		ContentType:     "audio/mpeg",
		Filename:        baseTitle + ".mp3",
		Title:           baseTitle,
	}, nil
}

func (e *Extractor) extractKeyframesFromTempFile(ctx context.Context, dl *downloadedDriveFile, opts dtos.KeyframeExtractionOptions) []dtos.ExtractedKeyframe {
	if e.visualExtractor == nil || dl == nil || dl.file == nil {
		return nil
	}
	if _, err := dl.file.Seek(0, io.SeekStart); err != nil {
		return nil
	}
	keyframes, err := e.visualExtractor.ExtractKeyframes(ctx, dl.file, dl.filename, opts)
	if err != nil {
		return nil
	}
	return keyframes
}

func (d *downloadedDriveFile) toExtractedAudio() *dtos.ExtractedAudio {
	audioStream := &tempFileReadCloser{
		File: d.file,
		path: d.path,
	}
	return &dtos.ExtractedAudio{
		Stream:          audioStream,
		SizeBytes:       d.written,
		DurationSeconds: 0,
		ContentType:     d.contentType,
		Filename:        d.filename,
		Title:           strings.TrimSuffix(d.filename, filepath.Ext(d.filename)),
	}
}

func (e *Extractor) downloadMediaToTempFile(ctx context.Context, id string) (*downloadedDriveFile, error) {
	downloadURL := fmt.Sprintf("%s/uc?export=download&id=%s", e.baseURL, id)
	resp, err := e.executeDownloadRequest(ctx, downloadURL)
	if err != nil {
		return nil, err
	}
	defer func() {
		if resp != nil && resp.Body != nil {
			_ = resp.Body.Close()
		}
	}()

	if isAccessDeniedResponse(resp) {
		return nil, services.ErrMediaAccessDenied
	}

	contentType := strings.ToLower(resp.Header.Get("Content-Type"))
	if strings.Contains(contentType, "text/html") {
		confirmedURL, confirmErr := e.handleConfirmToken(resp, id)
		if confirmErr != nil {
			return nil, confirmErr
		}
		_ = resp.Body.Close()

		resp, err = e.executeDownloadRequest(ctx, confirmedURL)
		if err != nil {
			return nil, err
		}
		if isAccessDeniedResponse(resp) {
			return nil, services.ErrMediaAccessDenied
		}
		contentType = strings.ToLower(resp.Header.Get("Content-Type"))
		if strings.Contains(contentType, "text/html") {
			bodyBytes, _ := io.ReadAll(io.LimitReader(resp.Body, 16*1024))
			if containsAccessDeniedKeywords(string(bodyBytes)) {
				return nil, services.ErrMediaAccessDenied
			}
			return nil, fmt.Errorf("unexpected html response from google drive during media download")
		}
	}

	filename := parseFilenameFromHeader(resp.Header.Get("Content-Disposition"))
	if filename == "" {
		filename = fmt.Sprintf("%s.mp3", id)
	}

	tempFile, err := os.CreateTemp("", "gdrive-download-*")
	if err != nil {
		return nil, fmt.Errorf("failed to allocate temporary download file: %w", err)
	}
	tempFilePath := tempFile.Name()

	dl := &downloadedDriveFile{
		file:        tempFile,
		path:        tempFilePath,
		filename:    filename,
		contentType: contentType,
	}

	maxAudioSize := services.GetMaxAudioSizeBytes(ctx, e.cfg.MaxAudioSizeBytes)
	limitedReader := io.LimitReader(resp.Body, maxAudioSize+1)
	written, copyErr := io.Copy(tempFile, limitedReader)
	if copyErr != nil {
		dl.cleanup()
		return nil, fmt.Errorf("failed during streaming download: %w", copyErr)
	}
	if written > maxAudioSize {
		dl.cleanup()
		return nil, fmt.Errorf("downloaded file exceeds maximum allowed size of %d bytes", maxAudioSize)
	}
	if written == 0 {
		dl.cleanup()
		return nil, errors.New("downloaded file is empty")
	}

	if _, err := tempFile.Seek(0, io.SeekStart); err != nil {
		dl.cleanup()
		return nil, fmt.Errorf("failed to seek temp file: %w", err)
	}

	ext := strings.ToLower(filepath.Ext(filename))
	dl.written = written
	dl.isVideo = strings.HasPrefix(contentType, "video/") ||
		ext == ".mp4" || ext == ".mov" || ext == ".mkv" || ext == ".webm" || ext == ".avi"

	return dl, nil
}

func (e *Extractor) executeDownloadRequest(ctx context.Context, targetURL string) (*http.Response, error) {
	if !e.isTest {
		if _, err := ssrf.ValidateURL(ctx, targetURL); err != nil {
			return nil, fmt.Errorf("ssrf validation failed for download request: %w", err)
		}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, targetURL, nil)
	if err != nil {
		return nil, fmt.Errorf("failed to build request: %w", err)
	}
	req.Header.Set("User-Agent", "Youten-AI-MediaFetcher/1.0")

	resp, err := e.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("failed to download from google drive: %w", err)
	}
	return resp, nil
}

func (e *Extractor) handleConfirmToken(resp *http.Response, fileID string) (string, error) {
	bodyBytes, err := io.ReadAll(io.LimitReader(resp.Body, 64*1024))
	if err != nil {
		return "", fmt.Errorf("failed to read confirmation page: %w", err)
	}

	bodyStr := string(bodyBytes)
	if containsAccessDeniedKeywords(bodyStr) {
		return "", services.ErrMediaAccessDenied
	}

	// 1. Modern Google Drive virus scan warning form (<form id="download-form" action="..." method="get">)
	if formActionMatch := formActionRegex.FindStringSubmatch(bodyStr); len(formActionMatch) > 1 {
		action := strings.ReplaceAll(formActionMatch[1], "&amp;", "&")
		targetURL, parseErr := e.resolveTargetURL(action)
		if parseErr == nil && targetURL != nil {
			q := targetURL.Query()
			inputs := extractFormInputs(bodyStr)
			for k, v := range inputs {
				q.Set(k, v)
			}
			if q.Get("id") == "" {
				q.Set("id", fileID)
			}
			if q.Get("export") == "" {
				q.Set("export", "download")
			}
			if q.Get("confirm") != "" || q.Get("uuid") != "" {
				targetURL.RawQuery = q.Encode()
				return targetURL.String(), nil
			}
		}
	}

	// 2. Legacy link / query string confirmation token
	matches := confirmTokenRegex.FindStringSubmatch(bodyStr)
	var token string
	if len(matches) > 1 && matches[1] != "" {
		token = matches[1]
	} else if len(matches) > 2 && matches[2] != "" {
		token = matches[2]
	}

	if token != "" {
		u, err := url.Parse(fmt.Sprintf("%s/uc", e.baseURL))
		if err != nil {
			return "", fmt.Errorf("failed to parse base URL: %w", err)
		}
		q := u.Query()
		q.Set("export", "download")
		q.Set("confirm", token)
		q.Set("id", fileID)
		u.RawQuery = q.Encode()
		return u.String(), nil
	}

	return "", services.ErrMediaAccessDenied
}

func (e *Extractor) resolveTargetURL(action string) (*url.URL, error) {
	if strings.HasPrefix(action, "http://") || strings.HasPrefix(action, "https://") {
		parsed, err := url.Parse(action)
		if err != nil {
			return nil, err
		}
		if e.isTest {
			base, err := url.Parse(e.baseURL)
			if err == nil {
				parsed.Scheme = base.Scheme
				parsed.Host = base.Host
			}
		}
		return parsed, nil
	}

	base, err := url.Parse(e.baseURL)
	if err != nil {
		return nil, err
	}
	ref, err := url.Parse(action)
	if err != nil {
		return nil, err
	}
	return base.ResolveReference(ref), nil
}

func extractFormInputs(html string) map[string]string {
	inputs := make(map[string]string)
	for _, m := range inputFieldRegex.FindAllStringSubmatch(html, -1) {
		if len(m) > 2 {
			inputs[m[1]] = strings.ReplaceAll(m[2], "&amp;", "&")
		}
	}
	for _, m := range inputFieldReverseRegex.FindAllStringSubmatch(html, -1) {
		if len(m) > 2 {
			if _, exists := inputs[m[2]]; !exists {
				inputs[m[2]] = strings.ReplaceAll(m[1], "&amp;", "&")
			}
		}
	}
	return inputs
}

func (e *Extractor) peekFilenameFromWarningPage(ctx context.Context, downloadURL string) string {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, downloadURL, nil)
	if err != nil {
		return ""
	}
	req.Header.Set("User-Agent", "Youten-AI-MediaFetcher/1.0")
	resp, err := e.client.Do(req)
	if err != nil {
		return ""
	}
	defer resp.Body.Close()

	bodyBytes, err := io.ReadAll(io.LimitReader(resp.Body, 16*1024))
	if err != nil {
		return ""
	}
	matches := warningPageFilenameRegex.FindStringSubmatch(string(bodyBytes))
	if len(matches) > 1 {
		return strings.TrimSpace(matches[1])
	}
	return ""
}

func isAccessDeniedResponse(resp *http.Response) bool {
	if resp == nil {
		return false
	}
	if resp.StatusCode == http.StatusForbidden || resp.StatusCode == http.StatusUnauthorized {
		return true
	}
	if resp.Request != nil && resp.Request.URL != nil && strings.Contains(strings.ToLower(resp.Request.URL.Hostname()), "accounts.google.com") {
		return true
	}
	return false
}

func containsAccessDeniedKeywords(bodyStr string) bool {
	lowerBody := strings.ToLower(bodyStr)
	return strings.Contains(lowerBody, "accounts.google.com") ||
		strings.Contains(lowerBody, "you need permission") ||
		strings.Contains(lowerBody, "you need access") ||
		strings.Contains(lowerBody, "access denied") ||
		strings.Contains(lowerBody, "request access") ||
		strings.Contains(lowerBody, "servicelogin") ||
		strings.Contains(lowerBody, "sign in - google accounts") ||
		strings.Contains(lowerBody, "sign in to continue")
}

func parseFilenameFromHeader(contentDisposition string) string {
	if contentDisposition == "" {
		return ""
	}
	var filename string
	_, params, err := mime.ParseMediaType(contentDisposition)
	if err == nil && params["filename"] != "" {
		filename = filepath.Base(params["filename"])
	} else {
		matches := filenameHeaderRegex.FindStringSubmatch(contentDisposition)
		if len(matches) > 1 {
			filename = filepath.Base(matches[1])
		}
	}

	// Sanitize control characters and filesystem delimiters
	filename = strings.Map(func(r rune) rune {
		if r < 32 || r == 127 || strings.ContainsRune(`<>:"/\|?*`, r) {
			return -1
		}
		return r
	}, filename)
	filename = strings.TrimSpace(filename)

	if len(filename) > MaxFilenameLength {
		ext := filepath.Ext(filename)
		base := filename[:MaxFilenameLength-len(ext)]
		filename = base + ext
	}
	return filename
}

type tempFileReadCloser struct {
	*os.File
	path string
}

func (t *tempFileReadCloser) Close() error {
	closeErr := t.File.Close()
	removeErr := os.Remove(t.path)
	if closeErr != nil {
		return closeErr
	}
	return removeErr
}

func resolveVisualExtractor(disable bool, custom services.VisualExtractor) services.VisualExtractor {
	if disable {
		return nil
	}
	if custom != nil {
		return custom
	}
	if ffVisual := video.NewFFmpegVisualExtractor(); ffVisual.IsAvailable() {
		return ffVisual
	}
	return nil
}

// Ensure Extractor satisfies services.MediaLinkExtractor and services.VideoMediaLinkExtractor.
var _ services.MediaLinkExtractor = (*Extractor)(nil)
var _ services.VideoMediaLinkExtractor = (*Extractor)(nil)
