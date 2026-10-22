package ingest

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"testing"
)

func TestTextUploadChecksEncodingAndType(t *testing.T) {
	result, err := IngestLocalFile(context.Background(), FileInput{
		FileName: "notes.md", MediaType: "text/markdown; charset=utf-8", Bytes: []byte("\xef\xbb\xbf# Heading\r\n\r\nEvidence.\r\n"),
	}, FileLimits{})
	if err != nil {
		t.Fatal(err)
	}
	if result.SourceType != "markdown" || result.Transcript != "# Heading\n\nEvidence." {
		t.Fatalf("unexpected source: %+v", result)
	}
	for _, input := range []struct {
		file FileInput
		code string
	}{
		{FileInput{FileName: "../secret.txt", MediaType: "text/plain", Bytes: []byte("secret")}, "INVALID_FILE"},
		{FileInput{FileName: "bad.txt", MediaType: "text/plain", Bytes: []byte{0xff}}, "INVALID_TEXT_ENCODING"},
		{FileInput{FileName: "bad.docx", MediaType: "application/octet-stream", Bytes: []byte("secret")}, "INVALID_FILE_TYPE"},
	} {
		_, err := IngestLocalFile(context.Background(), input.file, FileLimits{})
		var fileErr *FileError
		if !errors.As(err, &fileErr) || fileErr.Code != input.code {
			t.Errorf("%s: got %v, want %s", input.file.FileName, err, input.code)
		}
	}
}

func TestPDFWorkerExtractsTrackedDocument(t *testing.T) {
	input, err := os.ReadFile("../../docs/presentations/synthesis_overview.pdf")
	if err != nil {
		t.Fatal(err)
	}
	var output bytes.Buffer
	if err := RunPDFWorker([]string{"500", "500000"}, bytes.NewReader(input), &output); err != nil {
		t.Fatal(err)
	}
	var result pdfWorkerResult
	if err := json.Unmarshal(output.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if result.Code != "" || result.PageCount < 1 || len(result.Transcript) < 100 || result.Transcript[:13] != "## PDF page 1" {
		t.Fatalf("PDF extraction failed: code=%q pages=%d text length=%d", result.Code, result.PageCount, len(result.Transcript))
	}
	if err := ValidatePDFPageSpans(result.Transcript, result.PageCount, result.PageSpans); err != nil {
		t.Fatalf("PDF page boundaries are invalid: %v", err)
	}
	result.PageSpans[0].End--
	if err := ValidatePDFPageSpans(result.Transcript, result.PageCount, result.PageSpans); err == nil {
		t.Fatal("modified PDF page boundary was accepted")
	}
}
