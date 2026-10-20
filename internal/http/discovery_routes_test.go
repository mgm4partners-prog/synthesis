package server

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestDiscoveryReadAndRejectKeepReviewState(t *testing.T) {
	h := readerFixture(t)
	ctx := context.Background()
	if err := h.DB.Immediate(ctx, func(conn *sql.Conn) error {
		if _, err := conn.ExecContext(ctx, `INSERT INTO notes(id,title,file_path) VALUES(2,'Second','notes/second.md')`); err != nil {
			return err
		}
		_, err := conn.ExecContext(ctx, `INSERT INTO discoveries(fingerprint,relationship_type,explanation,significance,page_ids_json,page_hashes_json,source_ids_json,production_method,model,confidence) VALUES(?,?,?,?,?,?,?,?,?,?)`, strings.Repeat("c", 64), "supports", "One finding supports another.", "Useful comparison.", `[1,2]`, `["`+strings.Repeat("a", 64)+`","`+strings.Repeat("b", 64)+`"]`, `[1]`, "cross-source-v4", "test-model", 0.7)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	status, listed, _ := response(t, h, http.MethodGet, "/api/discoveries", nil)
	if status != 200 || len(listed["discoveries"].([]any)) != 1 {
		t.Fatalf("open discoveries status=%d result=%v", status, listed)
	}
	status, detail, _ := response(t, h, http.MethodGet, "/api/discoveries/1", nil)
	if status != 200 || detail["discovery"].(map[string]any)["proposalKind"] != "relationship" {
		t.Fatalf("discovery detail status=%d result=%v", status, detail)
	}
	status, rejected, _ := response(t, h, http.MethodPost, "/api/discoveries/1/reject", map[string]string{"Origin": "http://127.0.0.1:8000", "Content-Type": "application/json"})
	if status != 200 || rejected["discovery"].(map[string]any)["status"] != "rejected" {
		t.Fatalf("reject status=%d result=%v", status, rejected)
	}
	status, listed, _ = response(t, h, http.MethodGet, "/api/discoveries", nil)
	if status != 200 || len(listed["discoveries"].([]any)) != 0 {
		t.Fatalf("open after reject status=%d result=%v", status, listed)
	}
	status, rejected, _ = response(t, h, http.MethodPost, "/api/discoveries/1/reject", map[string]string{"Origin": "http://127.0.0.1:8000", "Content-Type": "application/json"})
	if status != 409 || rejected["code"] != "DISCOVERY_NOT_REVIEWABLE" {
		t.Fatalf("repeated reject status=%d result=%v", status, rejected)
	}
}

func TestDiscoveryBatchRequiresExactCountBoundConfirmation(t *testing.T) {
	h := readerFixture(t)
	ctx := context.Background()
	if err := h.DB.Immediate(ctx, func(conn *sql.Conn) error {
		if _, err := conn.ExecContext(ctx, `INSERT INTO notes(id,title,file_path) VALUES(2,'Second','notes/second.md')`); err != nil {
			return err
		}
		_, err := conn.ExecContext(ctx, `INSERT INTO discoveries(fingerprint,relationship_type,explanation,significance,page_ids_json,page_hashes_json,source_ids_json,production_method,model,confidence) VALUES(?,?,?,?,?,?,?,?,?,?)`, strings.Repeat("c", 64), "supports", "One finding supports another.", "Useful comparison.", `[1,2]`, `["`+strings.Repeat("a", 64)+`","`+strings.Repeat("b", 64)+`"]`, `[1]`, "cross-source-v4", "test-model", 0.7)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	post := func(body string) (int, map[string]any) {
		t.Helper()
		req := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:8000/api/discoveries/batch", strings.NewReader(body))
		req.Header.Set("Origin", "http://127.0.0.1:8000")
		req.Header.Set("Content-Type", "application/json")
		recorder := httptest.NewRecorder()
		h.ServeHTTP(recorder, req)
		var data map[string]any
		if err := json.Unmarshal(recorder.Body.Bytes(), &data); err != nil {
			t.Fatal(err)
		}
		return recorder.Code, data
	}
	for _, body := range []string{
		`{"action":"reject","ids":[1],"confirm":"REJECT 2 PROPOSALS"}`,
		`{"action":"reject","ids":[1,1],"confirm":"REJECT 2 PROPOSALS"}`,
	} {
		status, result := post(body)
		if status != 400 || result["code"] == nil {
			t.Fatalf("invalid batch: %d %+v", status, result)
		}
	}
	status, result := post(`{"action":"reject","ids":[1],"confirm":"REJECT 1 PROPOSALS"}`)
	if status != 200 || result["linksAdded"] != float64(0) || result["action"] != "reject" {
		t.Fatalf("review batch: %d %+v", status, result)
	}
	status, result = post(`{"action":"reject","ids":[1],"confirm":"REJECT 1 PROPOSALS"}`)
	if status != 409 || result["code"] != "DISCOVERY_NOT_REVIEWABLE" {
		t.Fatalf("repeated batch: %d %+v", status, result)
	}
}
