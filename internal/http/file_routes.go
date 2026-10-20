package server

import (
	"bytes"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"strings"
	"unicode/utf16"

	"github.com/The-Strategy-Unit/synthesis/internal/ingest"
)

const maxUploadBytes = 25 * 1024 * 1024

func readUpload(r *http.Request) (ingest.FileInput, error) {
	_, parameters, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || parameters["boundary"] == "" {
		return ingest.FileInput{}, failure(400, "INVALID_MULTIPART", "Invalid file upload body")
	}
	content, err := io.ReadAll(io.LimitReader(r.Body, maxUploadBytes+1))
	if err != nil {
		return ingest.FileInput{}, failure(400, "INVALID_MULTIPART", "Invalid file upload body")
	}
	if len(content) > maxUploadBytes {
		return ingest.FileInput{}, failure(413, "INPUT_TOO_LARGE", "Uploaded file is too large")
	}
	reader := multipart.NewReader(bytes.NewReader(content), parameters["boundary"])
	input := ingest.FileInput{}
	files, titles := 0, 0
	for {
		part, err := reader.NextPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			return ingest.FileInput{}, failure(400, "INVALID_MULTIPART", "Invalid file upload body")
		}
		switch part.FormName() {
		case "file":
			files++
			if files > 1 {
				part.Close()
				return ingest.FileInput{}, failure(400, "INVALID_INPUT", "Provide exactly one file")
			}
			_, disposition, err := mime.ParseMediaType(part.Header.Get("Content-Disposition"))
			if err != nil || disposition["filename"] == "" {
				part.Close()
				return ingest.FileInput{}, failure(400, "INVALID_INPUT", "Provide exactly one file")
			}
			input.FileName = disposition["filename"]
			input.MediaType = part.Header.Get("Content-Type")
			input.Bytes, err = io.ReadAll(io.LimitReader(part, maxUploadBytes+1))
		case "title":
			titles++
			if titles > 1 || part.FileName() != "" {
				part.Close()
				return ingest.FileInput{}, failure(400, "INVALID_INPUT", "Provide at most one title")
			}
			var title []byte
			title, err = io.ReadAll(io.LimitReader(part, 4*1024))
			input.Title = strings.TrimSpace(string(title))
		default:
			part.Close()
			return ingest.FileInput{}, failure(400, "INVALID_INPUT", "Unexpected upload field")
		}
		part.Close()
		if err != nil {
			return ingest.FileInput{}, failure(400, "INVALID_MULTIPART", "Invalid file upload body")
		}
	}
	if files != 1 {
		return ingest.FileInput{}, failure(400, "INVALID_INPUT", "Provide exactly one file")
	}
	if len(input.Bytes) == 0 {
		return ingest.FileInput{}, failure(400, "INVALID_FILE", "The selected file is empty")
	}
	if len(input.Bytes) > maxUploadBytes {
		return ingest.FileInput{}, failure(413, "INPUT_TOO_LARGE", "Uploaded file is too large")
	}
	if len(utf16.Encode([]rune(input.Title))) > 200 {
		return ingest.FileInput{}, failure(400, "INVALID_INPUT", "'title' is invalid")
	}
	return input, nil
}

func (h Handler) ingestFile(w http.ResponseWriter, r *http.Request, requestID string) error {
	if err := h.requireIngester(r); err != nil {
		return err
	}
	if r.ContentLength > maxUploadBytes {
		return failure(413, "INPUT_TOO_LARGE", "Uploaded file is too large")
	}
	return h.serveStagedIngest(w, r, requestID, func() (ingest.Source, error) {
		input, err := readUpload(r)
		if err != nil {
			return ingest.Source{}, err
		}
		return ingest.IngestLocalFile(r.Context(), input, ingest.FileLimits{})
	})
}
