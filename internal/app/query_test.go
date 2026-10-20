package app

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/The-Strategy-Unit/synthesis/internal/provider"
)

func TestQueryUsesOnlyRetrievedWikiPagesAndValidatesCitations(t *testing.T) {
	root, db, _ := rebuildFixture(t)
	if _, err := RebuildCatalogue(context.Background(), db, root); err != nil {
		t.Fatal(err)
	}
	active := provider.ActiveProviders{
		Chat:      provider.ChatProvider{APIBase: "http://localhost:11434/v1", APIKey: "key", ConsolidateModel: "chat-model"},
		Embedding: provider.EmbeddingProvider{APIBase: "http://localhost:11434/v1", APIKey: "key", Model: "embed-model"},
	}
	requests := 0
	client := provider.Client{HTTP: &http.Client{Transport: embeddingTransport(func(request *http.Request) (*http.Response, error) {
		requests++
		if request.URL.Path != "/v1/chat/completions" {
			t.Errorf("query contacted %s", request.URL.Path)
		}
		content := `{"answer":"The durable finding is supported.","citations":[99],"suggested_page":{"title":"Durable synthesis","tags":["research"]}}`
		if requests == 2 {
			content = `{"answer":"The durable finding is supported.","citations":[1],"suggested_page":{"title":"Durable synthesis","tags":["research"]}}`
		}
		body := fmt.Sprintf(`{"choices":[{"message":{"content":%q}}]}`, content)
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
	})}}
	answer, pages, err := AnswerWiki(context.Background(), db, root, active, client, "What is the durable finding?", 64)
	if err != nil || len(pages) != 1 || answer.Citations[0] != 1 || answer.SuggestedPage.Type != "synthesis" || requests != 2 {
		t.Fatalf("answer=%+v pages=%+v requests=%d err=%v", answer, pages, requests, err)
	}
}
