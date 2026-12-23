package services

import (
	"archive/zip"
	"context"
	"encoding/xml"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"code-base-golang/internal/constants"
)

const (
	defaultMaxDocumentOCRPages = 30
	minExtractedPDFChars       = 15
	maxDOCXXMLBytes            = 50 << 20 // 50 MiB safety cap against zip bombs
	documentPageVisionPrompt   = "Extract all visible text from this document page verbatim, preserving reading order, headings, lists, and tables."
)

// ExtractedDocumentSection represents a single extracted page, section, or paragraph from a document.
type ExtractedDocumentSection struct {
	Index int
	Label string
	Text  string
}

// ExtractedDocumentResult holds the structured output of document text extraction.
type ExtractedDocumentResult struct {
	Sections            []ExtractedDocumentSection
	UsedOCR             bool
	VisionPagesAnalyzed int
	VisionModel         string
}

// ExtractDocument extracts clean, language-agnostic text sections from a local document file
// (.pdf, .docx, .txt, .md). For scanned PDFs with minimal selectable text, guest uploads
// return constants.ErrPDFScannedNotSupported while authenticated uploads fall back to
// pdftoppm + local OCR / Vision LLM cascade.
func (s *Service) ExtractDocument(ctx context.Context, filePath, originalFilename, mimeType string, isGuest bool) (*ExtractedDocumentResult, error) {
	ext := resolveDocumentExtension(filePath, originalFilename, mimeType)
	switch ext {
	case ".txt", ".md":
		return extractTextDocument(filePath)
	case ".docx":
		return extractDOCXDocument(filePath)
	case ".pdf":
		return s.extractPDFDocument(ctx, filePath, isGuest)
	default:
		return nil, fmt.Errorf("%w: %s", constants.ErrUnsupportedDocumentType, ext)
	}
}

func resolveDocumentExtension(filePath, originalFilename, mimeType string) string {
	for _, candidate := range []string{originalFilename, filePath} {
		ext := strings.ToLower(strings.TrimSpace(filepath.Ext(candidate)))
		if ext == ".markdown" {
			return ".md"
		}
		if ext == ".pdf" || ext == ".docx" || ext == ".txt" || ext == ".md" {
			return ext
		}
	}

	cleanMime := strings.ToLower(strings.TrimSpace(strings.Split(mimeType, ";")[0]))
	switch cleanMime {
	case "application/pdf":
		return ".pdf"
	case "application/vnd.openxmlformats-officedocument.wordprocessingml.document":
		return ".docx"
	case "text/plain":
		return ".txt"
	case "text/markdown", "text/x-markdown":
		return ".md"
	default:
		return strings.ToLower(strings.TrimSpace(filepath.Ext(originalFilename)))
	}
}

func sanitizeUTF8Text(raw string) string {
	if !utf8.ValidString(raw) {
		raw = strings.ToValidUTF8(raw, "")
	}
	raw = strings.TrimPrefix(raw, "\xef\xbb\xbf")
	raw = strings.ReplaceAll(raw, "\x00", "")
	raw = strings.ReplaceAll(raw, "\r\n", "\n")
	raw = strings.ReplaceAll(raw, "\r", "\n")
	return raw
}

func splitIntoParagraphSections(text, label string) []ExtractedDocumentSection {
	lines := strings.Split(text, "\n")
	var sections []ExtractedDocumentSection
	var current []string

	flush := func() {
		if len(current) == 0 {
			return
		}
		joined := strings.TrimSpace(strings.Join(current, "\n"))
		current = current[:0]
		if joined == "" {
			return
		}
		sections = append(sections, ExtractedDocumentSection{
			Index: len(sections) + 1,
			Label: label,
			Text:  joined,
		})
	}

	for _, line := range lines {
		if strings.TrimSpace(line) == "" {
			flush()
			continue
		}
		current = append(current, strings.TrimRight(line, " \t"))
	}
	flush()

	return sections
}

func extractTextDocument(filePath string) (*ExtractedDocumentResult, error) {
	rawBytes, err := os.ReadFile(filePath)
	if err != nil {
		return nil, fmt.Errorf("%w: failed to read text document: %v", constants.ErrDocumentExtractionFail, err)
	}
	cleaned := sanitizeUTF8Text(string(rawBytes))
	sections := splitIntoParagraphSections(cleaned, "Document")
	return &ExtractedDocumentResult{Sections: sections}, nil
}

func extractDOCXDocument(filePath string) (*ExtractedDocumentResult, error) {
	zr, err := zip.OpenReader(filePath)
	if err != nil {
		return nil, fmt.Errorf("%w: failed to open docx archive: %v", constants.ErrDocumentExtractionFail, err)
	}
	defer zr.Close()

	var docFile *zip.File
	for _, f := range zr.File {
		if f.Name == "word/document.xml" {
			docFile = f
			break
		}
	}
	if docFile == nil {
		return nil, fmt.Errorf("%w: word/document.xml not found in docx", constants.ErrDocumentExtractionFail)
	}

	rc, err := docFile.Open()
	if err != nil {
		return nil, fmt.Errorf("%w: failed to open word/document.xml: %v", constants.ErrDocumentExtractionFail, err)
	}
	defer rc.Close()

	paragraphs, err := parseDOCXDocumentXML(io.LimitReader(rc, maxDOCXXMLBytes))
	if err != nil {
		return nil, fmt.Errorf("%w: failed to parse docx xml: %v", constants.ErrDocumentExtractionFail, err)
	}

	sections := make([]ExtractedDocumentSection, 0, len(paragraphs))
	for _, p := range paragraphs {
		cleaned := strings.TrimSpace(sanitizeUTF8Text(p))
		if cleaned == "" {
			continue
		}
		sections = append(sections, ExtractedDocumentSection{
			Index: len(sections) + 1,
			Label: "Document",
			Text:  cleaned,
		})
	}
	return &ExtractedDocumentResult{Sections: sections}, nil
}

func parseDOCXDocumentXML(r io.Reader) ([]string, error) {
	decoder := xml.NewDecoder(r)
	var (
		blocks      []string
		paraBuf     strings.Builder
		cellParts   []string
		rowCells    []string
		inPara      bool
		textDepth   int
		cellDepth   int
		inTableRow  bool
	)

	for {
		tok, err := decoder.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}

		switch t := tok.(type) {
		case xml.StartElement:
			switch t.Name.Local {
			case "tr":
				inTableRow = true
				rowCells = rowCells[:0]
			case "tc":
				cellDepth++
				if cellDepth == 1 {
					cellParts = cellParts[:0]
				}
			case "p":
				inPara = true
				paraBuf.Reset()
			case "t":
				textDepth++
			case "tab":
				if inPara {
					paraBuf.WriteByte(' ')
				}
			case "br", "cr":
				if inPara {
					paraBuf.WriteByte('\n')
				}
			}

		case xml.EndElement:
			switch t.Name.Local {
			case "t":
				if textDepth > 0 {
					textDepth--
				}
			case "p":
				if !inPara {
					continue
				}
				text := strings.TrimSpace(paraBuf.String())
				paraBuf.Reset()
				inPara = false
				if text == "" {
					continue
				}
				if cellDepth > 0 {
					cellParts = append(cellParts, text)
				} else {
					blocks = append(blocks, text)
				}
			case "tc":
				if cellDepth == 1 && inTableRow {
					rowCells = append(rowCells, strings.TrimSpace(strings.Join(cellParts, " ")))
					cellParts = cellParts[:0]
				}
				if cellDepth > 0 {
					cellDepth--
				}
			case "tr":
				if inTableRow {
					nonEmpty := make([]string, 0, len(rowCells))
					for _, c := range rowCells {
						if c != "" {
							nonEmpty = append(nonEmpty, c)
						}
					}
					if len(nonEmpty) > 0 {
						blocks = append(blocks, strings.Join(nonEmpty, " | "))
					}
					rowCells = rowCells[:0]
					inTableRow = false
				}
			}

		case xml.CharData:
			if inPara && textDepth > 0 {
				paraBuf.Write(t)
			}
		}
	}

	return blocks, nil
}

func (s *Service) extractPDFDocument(ctx context.Context, filePath string, isGuest bool) (*ExtractedDocumentResult, error) {
	cmd := exec.CommandContext(ctx, "pdftotext", filePath, "-")
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("%w: pdftotext failed: %v", constants.ErrDocumentExtractionFail, err)
	}

	cleaned := sanitizeUTF8Text(string(out))
	if countNonSpaceRunes(cleaned) >= minExtractedPDFChars {
		return buildPDFPageSections(cleaned), nil
	}

	if isGuest {
		return nil, constants.ErrPDFScannedNotSupported
	}

	return s.extractScannedPDFWithCascade(ctx, filePath)
}

func buildPDFPageSections(text string) *ExtractedDocumentResult {
	pages := strings.Split(text, "\f")
	sections := make([]ExtractedDocumentSection, 0, len(pages))
	for i, page := range pages {
		trimmed := strings.TrimSpace(page)
		if trimmed == "" {
			continue
		}
		sections = append(sections, ExtractedDocumentSection{
			Index: len(sections) + 1,
			Label: fmt.Sprintf("Page %d", i+1),
			Text:  trimmed,
		})
	}
	return &ExtractedDocumentResult{Sections: sections}
}

func countNonSpaceRunes(s string) int {
	count := 0
	for _, r := range s {
		if !unicode.IsSpace(r) {
			count++
		}
	}
	return count
}

func (s *Service) extractScannedPDFWithCascade(ctx context.Context, filePath string) (*ExtractedDocumentResult, error) {
	tmpDir, err := os.MkdirTemp("", "pdf-ocr-*")
	if err != nil {
		return nil, fmt.Errorf("%w: failed to create temp dir: %v", constants.ErrDocumentExtractionFail, err)
	}
	defer os.RemoveAll(tmpDir)

	maxPages := s.cfg.MaxDocumentOCRPages
	if maxPages <= 0 {
		maxPages = defaultMaxDocumentOCRPages
	}

	outPrefix := filepath.Join(tmpDir, "page")
	cmd := exec.CommandContext(ctx, "pdftoppm", "-png", "-r", "150", "-f", "1", "-l", strconv.Itoa(maxPages), filePath, outPrefix)
	if out, err := cmd.CombinedOutput(); err != nil {
		return nil, fmt.Errorf("%w: pdftoppm failed: %v (%s)", constants.ErrDocumentExtractionFail, err, strings.TrimSpace(string(out)))
	}

	pageFiles, err := filepath.Glob(outPrefix + "*.png")
	if err != nil {
		return nil, fmt.Errorf("%w: failed to list rendered pdf pages: %v", constants.ErrDocumentExtractionFail, err)
	}
	sort.Strings(pageFiles)
	if len(pageFiles) > maxPages {
		pageFiles = pageFiles[:maxPages]
	}
	if len(pageFiles) == 0 {
		return nil, fmt.Errorf("%w: pdftoppm produced no page images", constants.ErrDocumentExtractionFail)
	}

	var (
		sections    []ExtractedDocumentSection
		visionCalls int
		visionModel string
	)

	for i, pageFile := range pageFiles {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		imgBytes, readErr := os.ReadFile(pageFile)
		if readErr != nil || len(imgBytes) == 0 {
			continue
		}

		pageText, usedVision, modelName := s.extractDocumentPageText(ctx, imgBytes)
		if usedVision {
			visionCalls++
			if modelName != "" {
				visionModel = modelName
			}
		}

		cleaned := strings.TrimSpace(sanitizeUTF8Text(pageText))
		if cleaned == "" {
			continue
		}
		sections = append(sections, ExtractedDocumentSection{
			Index: len(sections) + 1,
			Label: fmt.Sprintf("Page %d", i+1),
			Text:  cleaned,
		})
	}

	return &ExtractedDocumentResult{
		Sections:            sections,
		UsedOCR:             true,
		VisionPagesAnalyzed: visionCalls,
		VisionModel:         visionModel,
	}, nil
}

func (s *Service) extractDocumentPageText(ctx context.Context, imgBytes []byte) (string, bool, string) {
	if s.localOCR != nil && s.localOCR.IsAvailable() {
		text, conf, usable, err := s.localOCR.ExtractText(ctx, imgBytes)
		if err == nil && usable && conf >= 0.75 && strings.TrimSpace(text) != "" {
			return text, false, ""
		}
	}

	if s.visionAnalyzer == nil {
		return "", false, ""
	}

	res, err := s.visionAnalyzer.AnalyzeKeyframe(ctx, imgBytes, "image/png", documentPageVisionPrompt)
	if err != nil || res == nil {
		if err != nil {
			log.Printf("[DOC EXTRACT WARN] vision page analysis failed: %v", err)
		}
		return "", false, ""
	}

	text := strings.TrimSpace(res.ExtractedText)
	if text == "" {
		text = strings.TrimSpace(res.VisualSummary)
	}
	return text, true, strings.TrimSpace(res.Model)
}
