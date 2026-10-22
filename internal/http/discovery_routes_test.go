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

func TestDiscoveryListFilteringAndPagination(t *testing.T) {
	h := readerFixture(t)
	ctx := context.Background()
	if err := h.DB.Immediate(ctx, func(conn *sql.Conn) error {
		for _, item := range []struct {
			id    int
			title string
		}{{2, "München finding"}, {3, "Other finding"}} {
			if _, err := conn.ExecContext(ctx, `INSERT INTO notes(id,title,file_path) VALUES(?,?,?)`, item.id, item.title, "notes/other"+string(rune('0'+item.id))+".md"); err != nil {
				return err
			}
		}
		if _, err := conn.ExecContext(ctx, `INSERT INTO sources(id,content_hash,title,source_type,file_path,summary) VALUES(2,?,'Français source','text','sources/other.txt','Summary')`, strings.Repeat("f", 64)); err != nil {
			return err
		}
		for i, item := range []struct {
			relationship string
			explanation  string
			pages        string
			sources      string
		}{
			{"supports", "A finding.", `[1,2]`, `[1]`},
			{"contradicts", "Another finding.", `[1,3]`, `[2]`},
			{"supports", "100% close.", `[1,3]`, `[1]`},
		} {
			_, err := conn.ExecContext(ctx, `INSERT INTO discoveries(fingerprint,relationship_type,explanation,significance,page_ids_json,page_hashes_json,source_ids_json,production_method,model,confidence) VALUES(?,?,?,?,?,?,?,?,?,?)`, strings.Repeat(string(rune('a'+i)), 64), item.relationship, item.explanation, "Useful comparison.", item.pages, `["`+strings.Repeat("a", 64)+`","`+strings.Repeat("b", 64)+`"]`, item.sources, "cross-source-v4", "test-model", 0.7)
			if err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	check := func(path string, wantTotal, wantID int) {
		t.Helper()
		status, data, _ := response(t, h, http.MethodGet, path, nil)
		if status != 200 || data["total"] != float64(wantTotal) {
			t.Fatalf("%s: status=%d data=%v", path, status, data)
		}
		items := data["discoveries"].([]any)
		if len(items) != 1 || items[0].(map[string]any)["id"] != float64(wantID) {
			t.Fatalf("%s: discoveries=%v", path, items)
		}
	}
	check("/api/discoveries?limit=1&offset=1", 3, 2)
	check("/api/discoveries?q=M%C3%9CNCHEN", 1, 1)
	check("/api/discoveries?q=fran%C3%A7ais", 1, 2)
	check("/api/discoveries?q=%25", 1, 3)
	check("/api/discoveries?type=contradicts&limit=1", 1, 2)
	status, legacy, _ := response(t, h, http.MethodGet, "/api/discoveries", nil)
	if status != 200 || len(legacy) != 1 || len(legacy["discoveries"].([]any)) != 3 {
		t.Fatalf("legacy response changed: %d %v", status, legacy)
	}
	status, legacy, _ = response(t, h, http.MethodGet, "/api/discoveries?ignored=value", nil)
	if status != 200 || len(legacy) != 1 || len(legacy["discoveries"].([]any)) != 3 {
		t.Fatalf("legacy query response changed: %d %v", status, legacy)
	}
	for _, path := range []string{
		"/api/discoveries?limit=101", "/api/discoveries?offset=-1",
		"/api/discoveries?type=unknown", "/api/discoveries?limit=1&limit=2",
		"/api/discoveries?limit=1&bad=value", "/api/discoveries?q=%GG", "/api/discoveries?%71=%GG",
		"/api/discoveries?q=" + strings.Repeat("x", 201),
	} {
		status, result, _ := response(t, h, http.MethodGet, path, nil)
		if status != 400 || result["code"] != "INVALID_INPUT" {
			t.Fatalf("%s: status=%d result=%v", path, status, result)
		}
	}
}
