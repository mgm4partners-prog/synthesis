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

func TestWikiHealthAnalysisValidatesCitedPagesAndRetries(t *testing.T) {
	root, db, _ := rebuildFixture(t)
	ctx := context.Background()
	if _, err := RebuildCatalogue(ctx, db, root); err != nil {
		t.Fatal(err)
	}
	active := provider.ActiveProviders{Chat: provider.ChatProvider{APIBase: "http://localhost:11434/v1", APIKey: "test-key", ConsolidateModel: "test-model"}}
	requests := 0
	client := provider.Client{HTTP: &http.Client{Transport: embeddingTransport(func(request *http.Request) (*http.Response, error) {
		requests++
		if request.URL.Path != "/v1/chat/completions" {
			t.Errorf("unexpected provider path %s", request.URL.Path)
		}
		content := `{"findings":[{"kind":"data_gap","severity":"warning","summary":" Missing evidence ","page_ids":[99],"recommendation":"Find another source."}]}`
		if requests == 2 {
			content = `{"findings":[{"kind":"data_gap","severity":"warning","summary":" Missing evidence ","page_ids":[1,1],"recommendation":"Find another source."}]}`
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(fmt.Sprintf(`{"choices":[{"message":{"content":%q}}]}`, content)))}, nil
	})}}
	result, err := AnalyseWikiHealth(ctx, db, root, active, client, 2000)
	if err != nil || requests != 2 || len(result.Findings) != 1 || result.Findings[0].Summary != "Missing evidence" || len(result.Findings[0].PageIDs) != 1 || result.Findings[0].PageIDs[0] != 1 {
		t.Fatalf("analysis=%+v requests=%d err=%v", result, requests, err)
	}
}
