package services_test

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"code-base-golang/internal/config"
	"code-base-golang/internal/constants"
	"code-base-golang/internal/dtos"
	"code-base-golang/internal/services"
)

type mockDocLocalOCR struct {
	available bool
	text      string
	conf      float64
	usable    bool
	err       error
}

func (m *mockDocLocalOCR) IsAvailable() bool { return m.available }
func (m *mockDocLocalOCR) ExtractText(ctx context.Context, imgBytes []byte) (string, float64, bool, error) {
	return m.text, m.conf, m.usable, m.err
}

type mockDocVisionAnalyzer struct {
	calls int
	res   *dtos.KeyframeAnalysisResult
	err   error
}

func (m *mockDocVisionAnalyzer) AnalyzeKeyframe(ctx context.Context, imgBytes []byte, mimeType string, prompt string) (*dtos.KeyframeAnalysisResult, error) {
	m.calls++
	if m.err != nil {
		return nil, m.err
	}
	return m.res, nil
}

func (m *mockDocVisionAnalyzer) AnalyzeKeyframesBatch(ctx context.Context, frames []dtos.KeyframeBatchInput) ([]dtos.KeyframeAnalysisResult, error) {
	return nil, nil
}

func writeTestDOCX(t *testing.T, path string, documentXML string) {
	t.Helper()
	f, err := os.Create(path)
	if err != nil {
		t.Fatalf("failed to create docx: %v", err)
	}
	defer f.Close()

	zw := zip.NewWriter(f)
	if documentXML != "" {
		w, err := zw.Create("word/document.xml")
		if err != nil {
			t.Fatalf("failed to create zip entry: %v", err)
		}
		if _, err := w.Write([]byte(documentXML)); err != nil {
			t.Fatalf("failed to write document.xml: %v", err)
		}
	} else {
		w, err := zw.Create("dummy.txt")
		if err != nil {
			t.Fatalf("failed to create dummy zip entry: %v", err)
		}
		_, _ = w.Write([]byte("no document xml"))
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("failed to close zip writer: %v", err)
	}
}

// buildMinimalPDF builds a valid single-page or multi-page PDF. If pageTexts is empty or contains empty strings,
// the resulting PDF has blank pages (simulating a scanned PDF with no selectable text).
func buildMinimalPDF(pageTexts []string) []byte {
	var buf bytes.Buffer
	offsets := make([]int, 0)
	writeObj := func(num int, body string) {
		offsets = append(offsets, buf.Len())
		buf.WriteString(fmt.Sprintf("%d 0 obj\n%s\nendobj\n", num, body))
	}

	buf.WriteString("%PDF-1.4\n")
	// 1: Catalog, 2: Pages, 3: Font
	pageCount := len(pageTexts)
	var kids []string
	for i := 0; i < pageCount; i++ {
		pageObjNum := 4 + i*2
		kids = append(kids, fmt.Sprintf("%d 0 R", pageObjNum))
	}
	writeObj(1, "<< /Type /Catalog /Pages 2 0 R >>")
	writeObj(2, fmt.Sprintf("<< /Type /Pages /Kids [%s] /Count %d >>", strings.Join(kids, " "), pageCount))
	writeObj(3, "<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>")

	for i, text := range pageTexts {
		pageObjNum := 4 + i*2
		contentObjNum := 5 + i*2
		writeObj(pageObjNum, fmt.Sprintf("<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Resources << /Font << /F1 3 0 R >> >> /Contents %d 0 R >>", contentObjNum))
		stream := ""
		if text != "" {
			escaped := strings.ReplaceAll(text, "\\", "\\\\")
			escaped = strings.ReplaceAll(escaped, "(", "\\(")
			escaped = strings.ReplaceAll(escaped, ")", "\\)")
			stream = fmt.Sprintf("BT /F1 12 Tf 72 720 Td (%s) Tj ET", escaped)
		}
		writeObj(contentObjNum, fmt.Sprintf("<< /Length %d >>\nstream\n%s\nendstream", len(stream), stream))
	}

	xrefPos := buf.Len()
	buf.WriteString(fmt.Sprintf("xref\n0 %d\n0000000000 65535 f \n", len(offsets)+1))
	for _, off := range offsets {
		buf.WriteString(fmt.Sprintf("%010d 00000 n \n", off))
	}
	buf.WriteString(fmt.Sprintf("trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(offsets)+1, xrefPos))
	return buf.Bytes()
}

func TestExtractDocument_TXTAndMD(t *testing.T) {
	svc := services.New(config.Config{}, nil, nil)
	tmpDir := t.TempDir()

	txtPath := filepath.Join(tmpDir, "notes.txt")
	raw := append([]byte("\xef\xbb\xbfFirst paragraph.\r\nLine two.\r\n\r\nSecond paragraph "), []byte{0xff, 0xfe}...)
	raw = append(raw, []byte("cleaned.\x00")...)
	if err := os.WriteFile(txtPath, raw, 0600); err != nil {
		t.Fatalf("write txt failed: %v", err)
	}

	res, err := svc.ExtractDocument(context.Background(), txtPath, "notes.txt", "text/plain", false)
	if err != nil {
		t.Fatalf("expected txt extraction success, got %v", err)
	}
	if len(res.Sections) != 2 {
		t.Fatalf("expected 2 sections, got %d", len(res.Sections))
	}
	if res.Sections[0].Label != "Document" || res.Sections[0].Text != "First paragraph.\nLine two." {
		t.Errorf("unexpected first section: %+v", res.Sections[0])
	}
	if res.Sections[1].Text != "Second paragraph cleaned." {
		t.Errorf("unexpected second section: %q", res.Sections[1].Text)
	}

	mdPath := filepath.Join(tmpDir, "readme.md")
	if err := os.WriteFile(mdPath, []byte("# Heading\n\nBody text here."), 0600); err != nil {
		t.Fatalf("write md failed: %v", err)
	}
	mdRes, err := svc.ExtractDocument(context.Background(), mdPath, "readme.md", "text/markdown", true)
	if err != nil {
		t.Fatalf("expected md extraction success, got %v", err)
	}
	if len(mdRes.Sections) != 2 {
		t.Fatalf("expected 2 md sections, got %d", len(mdRes.Sections))
	}
}

func TestExtractDocument_DOCX(t *testing.T) {
	svc := services.New(config.Config{}, nil, nil)
	tmpDir := t.TempDir()

	docxPath := filepath.Join(tmpDir, "spec.docx")
	xmlBody := `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main">
  <w:body>
    <w:p><w:r><w:t>Architecture Overview</w:t></w:r></w:p>
    <w:tbl>
      <w:tr>
        <w:tc><w:p><w:r><w:t>Component</w:t></w:r></w:p></w:tc>
        <w:tc><w:p><w:r><w:t>Owner</w:t></w:r></w:p></w:tc>
      </w:tr>
      <w:tr>
        <w:tc><w:p><w:r><w:t>API</w:t></w:r></w:p></w:tc>
        <w:tc><w:p><w:r><w:t>Backend</w:t></w:r></w:p></w:tc>
      </w:tr>
    </w:tbl>
  </w:body>
</w:document>`
	writeTestDOCX(t, docxPath, xmlBody)

	res, err := svc.ExtractDocument(context.Background(), docxPath, "spec.docx", "", false)
	if err != nil {
		t.Fatalf("expected docx extraction success, got %v", err)
	}
	if len(res.Sections) != 3 {
		t.Fatalf("expected 3 sections (1 para + 2 table rows), got %d: %+v", len(res.Sections), res.Sections)
	}
	if res.Sections[0].Text != "Architecture Overview" {
		t.Errorf("unexpected para text: %q", res.Sections[0].Text)
	}
	if res.Sections[1].Text != "Component | Owner" {
		t.Errorf("unexpected table row 1: %q", res.Sections[1].Text)
	}
	if res.Sections[2].Text != "API | Backend" {
		t.Errorf("unexpected table row 2: %q", res.Sections[2].Text)
	}

	// Missing word/document.xml
	badDocx := filepath.Join(tmpDir, "bad.docx")
	writeTestDOCX(t, badDocx, "")
	if _, err := svc.ExtractDocument(context.Background(), badDocx, "bad.docx", "", false); !errors.Is(err, constants.ErrDocumentExtractionFail) {
		t.Errorf("expected ErrDocumentExtractionFail for invalid docx, got %v", err)
	}
}

func TestExtractDocument_UnsupportedType(t *testing.T) {
	svc := services.New(config.Config{}, nil, nil)
	_, err := svc.ExtractDocument(context.Background(), "/tmp/archive.zip", "archive.zip", "application/zip", false)
	if !errors.Is(err, constants.ErrUnsupportedDocumentType) {
		t.Errorf("expected ErrUnsupportedDocumentType, got %v", err)
	}
}

func TestExtractDocument_PDF_SelectableAndScannedFallback(t *testing.T) {
	tmpDir := t.TempDir()

	// 1. Selectable PDF
	selectablePath := filepath.Join(tmpDir, "selectable.pdf")
	if err := os.WriteFile(selectablePath, buildMinimalPDF([]string{"Hello World from selectable PDF document!"}), 0600); err != nil {
		t.Fatalf("write selectable pdf failed: %v", err)
	}
	svc := services.New(config.Config{MaxDocumentOCRPages: 2}, nil, nil)
	res, err := svc.ExtractDocument(context.Background(), selectablePath, "selectable.pdf", "application/pdf", true)
	if err != nil {
		t.Fatalf("expected selectable pdf success, got %v", err)
	}
	if len(res.Sections) != 1 || res.Sections[0].Label != "Page 1" || !strings.Contains(res.Sections[0].Text, "Hello World") {
		t.Errorf("unexpected selectable pdf sections: %+v", res.Sections)
	}
	if res.UsedOCR {
		t.Errorf("expected UsedOCR=false for selectable pdf")
	}

	// 2. Scanned PDF (blank pages) as Guest -> ErrPDFScannedNotSupported
	scannedPath := filepath.Join(tmpDir, "scanned.pdf")
	if err := os.WriteFile(scannedPath, buildMinimalPDF([]string{"", "", ""}), 0600); err != nil {
		t.Fatalf("write scanned pdf failed: %v", err)
	}
	_, err = svc.ExtractDocument(context.Background(), scannedPath, "scanned.pdf", "application/pdf", true)
	if !errors.Is(err, constants.ErrPDFScannedNotSupported) {
		t.Errorf("expected ErrPDFScannedNotSupported for guest scanned pdf, got %v", err)
	}

	// 3. Scanned PDF as Authenticated User -> pdftoppm capped at MaxDocumentOCRPages (2) + VisionAnalyzer
	visionMock := &mockDocVisionAnalyzer{
		res: &dtos.KeyframeAnalysisResult{
			ExtractedText: "Scanned page content",
			Model:         "qwen-vl-max",
		},
	}
	svc.SetVisionAnalyzer(visionMock)

	ocrRes, err := svc.ExtractDocument(context.Background(), scannedPath, "scanned.pdf", "application/pdf", false)
	if err != nil {
		t.Fatalf("expected authenticated scanned pdf success, got %v", err)
	}
	if !ocrRes.UsedOCR {
		t.Errorf("expected UsedOCR=true")
	}
	if ocrRes.VisionPagesAnalyzed != 2 {
		t.Errorf("expected 2 vision pages analyzed (capped by MaxDocumentOCRPages=2), got %d", ocrRes.VisionPagesAnalyzed)
	}
	if ocrRes.VisionModel != "qwen-vl-max" {
		t.Errorf("expected VisionModel=qwen-vl-max, got %q", ocrRes.VisionModel)
	}
	if len(ocrRes.Sections) != 2 || ocrRes.Sections[0].Label != "Page 1" || ocrRes.Sections[1].Label != "Page 2" {
		t.Errorf("unexpected scanned pdf sections: %+v", ocrRes.Sections)
	}

	// 4. Scanned PDF with localOCR fast-path available (skips VisionAnalyzer)
	visionMock.calls = 0
	svc.SetLocalOCR(&mockDocLocalOCR{
		available: true,
		text:      "Fast local OCR text",
		conf:      0.92,
		usable:    true,
	})
	fastRes, err := svc.ExtractDocument(context.Background(), scannedPath, "scanned.pdf", "application/pdf", false)
	if err != nil {
		t.Fatalf("expected localOCR scanned pdf success, got %v", err)
	}
	if visionMock.calls != 0 || fastRes.VisionPagesAnalyzed != 0 {
		t.Errorf("expected localOCR fast-path to bypass visionAnalyzer, got visionCalls=%d", visionMock.calls)
	}
	if len(fastRes.Sections) != 2 || fastRes.Sections[0].Text != "Fast local OCR text" {
		t.Errorf("unexpected localOCR sections: %+v", fastRes.Sections)
	}
}
