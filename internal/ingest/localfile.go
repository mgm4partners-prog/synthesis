package ingest

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/ledongthuc/pdf"
)

type OriginalFile struct {
	FileName  string
	MediaType string
	Bytes     []byte
}

type Source struct {
	Transcript   string
	SourceURL    string
	Title        string
	SourceType   string
	OriginalFile OriginalFile
	PageCount    int
	PageSpans    []PDFPageSpan
}

// PDFPageSpan addresses UTF-8 bytes in the archived extracted transcript.
type PDFPageSpan struct {
	Start int `json:"start"`
	End   int `json:"end"`
}

type FileInput struct {
	FileName  string
	MediaType string
	Bytes     []byte
	Title     string
}

type FileLimits struct {
	MaxExtractedChars int
	MaxPDFPages       int
	PDFTimeout        time.Duration
}

type FileError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

func (e *FileError) Error() string { return e.Message }

func fileError(code, message string) error { return &FileError{code, message} }

func defaultLimits(value FileLimits) FileLimits {
	if value.MaxExtractedChars == 0 {
		value.MaxExtractedChars = 500_000
	}
	if value.MaxPDFPages == 0 {
		value.MaxPDFPages = 500
	}
	if value.PDFTimeout == 0 {
		value.PDFTimeout = 30 * time.Second
	}
	return value
}

func validFileName(value string) (string, error) {
	name := strings.TrimSpace(value)
	if name == "" || len(utf16.Encode([]rune(name))) > 255 || strings.ContainsAny(name, `/\`) {
		return "", fileError("INVALID_FILE", "The file name is invalid")
	}
	for _, r := range name {
		if unicode.IsControl(r) {
			return "", fileError("INVALID_FILE", "The file name is invalid")
		}
	}
	return name, nil
}

func mediaType(value string) string {
	parsed, _, err := mime.ParseMediaType(value)
	if err == nil {
		return parsed
	}
	return strings.ToLower(strings.TrimSpace(strings.SplitN(value, ";", 2)[0]))
}

func decodeText(bytes []byte) (string, error) {
	if !utf8.Valid(bytes) {
		return "", fileError("INVALID_TEXT_ENCODING", "Text and Markdown files must use UTF-8 encoding")
	}
	text := strings.TrimSpace(strings.TrimPrefix(string(bytes), "\ufeff"))
	text = strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\r", "\n")
	if text == "" {
		return "", fileError("INVALID_FILE", "The file contains no text")
	}
	return text, nil
}

// IngestLocalFile validates the full upload before yielding an immutable source.
func IngestLocalFile(ctx context.Context, input FileInput, limits FileLimits) (Source, error) {
	name, err := validFileName(input.FileName)
	if err != nil {
		return Source{}, err
	}
	limits = defaultLimits(limits)
	if limits.MaxExtractedChars < 1 || limits.MaxExtractedChars > 500_000 || limits.MaxPDFPages < 1 || limits.MaxPDFPages > 500 {
		return Source{}, fileError("INVALID_FILE", "File limits are invalid")
	}
	if len(input.Bytes) > 25*1024*1024 {
		return Source{}, fileError("INPUT_TOO_LARGE", "The selected file exceeds the upload limit")
	}
	title := strings.TrimSpace(input.Title)
	if title == "" {
		title = strings.TrimSuffix(name, filepath.Ext(name))
	}
	if title == "" {
		return Source{}, fileError("INVALID_FILE", "The file title is invalid")
	}
	kind := mediaType(input.MediaType)
	original := OriginalFile{name, kind, bytes.Clone(input.Bytes)}
	if original.MediaType == "" {
		original.MediaType = "application/octet-stream"
	}
	extension := strings.ToLower(filepath.Ext(name))
	source := Source{Title: title, OriginalFile: original}
	switch {
	case extension == ".pdf" && (kind == "" || kind == "application/octet-stream" || kind == "application/pdf"):
		if !bytes.HasPrefix(input.Bytes, []byte("%PDF-")) {
			return Source{}, fileError("INVALID_FILE_TYPE", "The selected .pdf file does not have a PDF signature")
		}
		transcript, pages, spans, err := extractPDFSubprocess(ctx, input.Bytes, limits)
		if err != nil {
			return Source{}, err
		}
		source.SourceType = "pdf"
		source.OriginalFile.MediaType = "application/pdf"
		source.Transcript = transcript
		source.PageCount = pages
		source.PageSpans = spans
		return source, nil
	case (extension == ".md" || extension == ".markdown") && (kind == "" || kind == "application/octet-stream" || kind == "text/markdown" || kind == "text/plain"):
		source.SourceType = "markdown"
	case extension == ".txt" && (kind == "" || kind == "application/octet-stream" || kind == "text/plain"):
		source.SourceType = "text"
	default:
		return Source{}, fileError("INVALID_FILE_TYPE", "Select a PDF, Markdown (.md or .markdown), or text (.txt) file")
	}
	text, err := decodeText(input.Bytes)
	if err != nil {
		return Source{}, err
	}
	if len(utf16.Encode([]rune(text))) > limits.MaxExtractedChars {
		return Source{}, fileError("INPUT_TOO_LARGE", "Text exceeds the configured size limit")
	}
	source.Transcript = text
	return source, nil
}

type pdfWorkerResult struct {
	Transcript string        `json:"transcript,omitempty"`
	PageCount  int           `json:"pageCount,omitempty"`
	PageSpans  []PDFPageSpan `json:"pageSpans,omitempty"`
	Code       string        `json:"code,omitempty"`
	Message    string        `json:"message,omitempty"`
}

func extractPDFSubprocess(ctx context.Context, input []byte, limits FileLimits) (string, int, []PDFPageSpan, error) {
	self, err := os.Executable()
	if err != nil {
		return "", 0, nil, fileError("PDF_PARSE_FAILED", "The PDF could not be parsed")
	}
	ctx, cancel := context.WithTimeout(ctx, limits.PDFTimeout)
	defer cancel()
	command := exec.CommandContext(ctx, self, "--pdf-worker", strconv.Itoa(limits.MaxPDFPages), strconv.Itoa(limits.MaxExtractedChars))
	command.Stdin = bytes.NewReader(input)
	var output bytes.Buffer
	command.Stdout = &output
	command.Stderr = io.Discard
	if err := command.Run(); err != nil {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return "", 0, nil, fileError("PDF_PARSE_FAILED", "PDF text extraction timed out")
		}
		return "", 0, nil, fileError("PDF_PARSE_FAILED", "The PDF could not be parsed")
	}
	if output.Len() > limits.MaxExtractedChars*4+64*1024 {
		return "", 0, nil, fileError("PDF_PARSE_FAILED", "The PDF could not be parsed")
	}
	var result pdfWorkerResult
	if err := json.Unmarshal(output.Bytes(), &result); err != nil {
		return "", 0, nil, fileError("PDF_PARSE_FAILED", "The PDF could not be parsed")
	}
	if result.Code != "" {
		return "", 0, nil, &FileError{result.Code, result.Message}
	}
	if result.PageCount < 1 || result.PageCount > limits.MaxPDFPages || result.Transcript == "" || ValidatePDFPageSpans(result.Transcript, result.PageCount, result.PageSpans) != nil {
		return "", 0, nil, fileError("PDF_PARSE_FAILED", "The PDF could not be parsed")
	}
	return result.Transcript, result.PageCount, result.PageSpans, nil
}

// PDFPageFromOriginal locates a legacy archive page using immutable original bytes.
func PDFPageFromOriginal(ctx context.Context, original []byte, page int) (string, error) {
	transcript, count, spans, err := extractPDFSubprocess(ctx, original, defaultLimits(FileLimits{}))
	if err != nil || page < 1 || page > count {
		return "", errors.New("archived PDF page could not be extracted from its original")
	}
	span := spans[page-1]
	return transcript[span.Start:span.End], nil
}

// ValidatePDFPageSpans checks every boundary against the full archived text.
func ValidatePDFPageSpans(transcript string, pageCount int, spans []PDFPageSpan) error {
	if pageCount < 1 || pageCount > 500 || len(spans) != pageCount {
		return errors.New("PDF page boundaries are invalid")
	}
	var reconstructed strings.Builder
	for index, span := range spans {
		if span.Start < 0 || span.End <= span.Start || span.End > len(transcript) {
			return errors.New("PDF page boundaries are invalid")
		}
		if index > 0 {
			reconstructed.WriteString("\n\n")
		}
		reconstructed.WriteString(fmt.Sprintf("## PDF page %d\n\n", index+1))
		reconstructed.WriteString(transcript[span.Start:span.End])
	}
	if reconstructed.String() != transcript {
		return errors.New("PDF page boundaries do not match extracted text")
	}
	return nil
}

// RunPDFWorker is the isolated --pdf-worker executable entrypoint.
func RunPDFWorker(args []string, in io.Reader, out io.Writer) error {
	if len(args) != 2 {
		return errors.New("PDF worker needs page and character limits")
	}
	maxPages, err := strconv.Atoi(args[0])
	if err != nil || maxPages < 1 || maxPages > 500 {
		return errors.New("invalid PDF page limit")
	}
	maxChars, err := strconv.Atoi(args[1])
	if err != nil || maxChars < 1 || maxChars > 500_000 {
		return errors.New("invalid PDF character limit")
	}
	input, err := io.ReadAll(io.LimitReader(in, 25*1024*1024+1))
	if err != nil || len(input) > 25*1024*1024 {
		return errors.New("invalid PDF worker input")
	}
	transcript, pages, spans, err := extractPDFDirect(input, maxPages, maxChars)
	result := pdfWorkerResult{Transcript: transcript, PageCount: pages, PageSpans: spans}
	if err != nil {
		var fileErr *FileError
		if errors.As(err, &fileErr) {
			result = pdfWorkerResult{Code: fileErr.Code, Message: fileErr.Message}
		} else {
			result = pdfWorkerResult{Code: "PDF_PARSE_FAILED", Message: "The PDF could not be parsed"}
		}
	}
	return json.NewEncoder(out).Encode(result)
}

func extractPDFDirect(input []byte, maxPages, maxChars int) (string, int, []PDFPageSpan, error) {
	if !bytes.HasPrefix(input, []byte("%PDF-")) {
		return "", 0, nil, fileError("INVALID_FILE_TYPE", "The selected .pdf file does not have a PDF signature")
	}
	document, err := pdf.NewReader(bytes.NewReader(input), int64(len(input)))
	if err != nil {
		if strings.Contains(strings.ToLower(err.Error()), "password") || strings.Contains(strings.ToLower(err.Error()), "encrypt") {
			return "", 0, nil, fileError("PDF_ENCRYPTED", "Password-protected PDFs are not supported")
		}
		return "", 0, nil, fileError("PDF_PARSE_FAILED", "The PDF could not be parsed")
	}
	pageCount := document.NumPage()
	if pageCount > maxPages {
		return "", 0, nil, fileError("PDF_TOO_MANY_PAGES", fmt.Sprintf("PDF has %d pages; maximum is %d", pageCount, maxPages))
	}
	var transcript strings.Builder
	spans := make([]PDFPageSpan, 0, pageCount)
	charCount := 0
	for page := 1; page <= pageCount; page++ {
		text, err := document.Page(page).GetPlainText(nil)
		if err != nil {
			return "", 0, nil, fileError("PDF_PARSE_FAILED", "The PDF could not be parsed")
		}
		text = strings.TrimSpace(strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\r", "\n"))
		charCount += len(utf16.Encode([]rune(text)))
		if charCount > maxChars {
			return "", 0, nil, fileError("INPUT_TOO_LARGE", "Extracted PDF text exceeds the configured size limit")
		}
		if text == "" {
			text = "[No extractable text]"
		}
		if page > 1 {
			transcript.WriteString("\n\n")
		}
		transcript.WriteString(fmt.Sprintf("## PDF page %d\n\n", page))
		start := transcript.Len()
		transcript.WriteString(text)
		spans = append(spans, PDFPageSpan{Start: start, End: transcript.Len()})
	}
	if charCount == 0 {
		return "", 0, nil, fileError("PDF_NO_TEXT", "The PDF has no extractable text; scanned PDFs require OCR before ingestion")
	}
	return transcript.String(), pageCount, spans, nil
}
