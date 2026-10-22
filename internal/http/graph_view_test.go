package server

import (
	"github.com/The-Strategy-Unit/synthesis/internal/provider"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestGraphViewOptionsAreBoundedAndExact(t *testing.T) {
	for _, query := range []string{
		"view=", "view=0", "view=2", "view=1&view=1", "view=1&other=1",
		"view=1&breadth=", "view=1&breadth=-1", "view=1&breadth=9", "view=1&breadth=1.5", "view=1&breadth=1&breadth=2",
		"view=1&focus=0", "view=1&focus=-1", "view=1&focus=9007199254740992", "view=1&focus=NaN",
		"view=1&matches=1,1", "view=1&matches=1,", "view=1&matches=0", "view=1&matches=9007199254740992",
		"view=1&matches=" + strings.TrimSuffix(strings.Repeat("1,", 21), ","),
		"view=1&pageQuery=" + strings.Repeat("a", 501),
		"view=1&connectionQuery=" + strings.Repeat("a", 501),
		"view=1&pageQuery=%FF", "view=1&pageQuery=%XX",
		"ignored=" + strings.Repeat("a", 16*1024),
	} {
		t.Run(query[:min(len(query), 70)], func(t *testing.T) {
			h := Handler{} // Invalid input must fail before touching the catalogue.
			status, body, _ := response(t, h, http.MethodGet, "/api/graph?"+query, nil)
			if status != 400 || body["code"] != "INVALID_INPUT" || body["requestId"] == "" {
				t.Fatalf("status=%d response=%v", status, body)
			}
		})
	}
	options, view, err := graphViewOptions(httptest.NewRequest("GET", "/api/graph?view=1&breadth=0&matches=&focus=2&pageQuery=Example", nil))
	if err != nil || !view || options.Breadth != 0 || !options.Search || len(options.MatchIDs) != 0 || options.FocusID != 2 || options.PageQuery != "Example" {
		t.Fatalf("valid options = %+v, view=%v error=%v", options, view, err)
	}
}

func TestGraphViewRetainsLegacyResponseAndProviderFreeOperation(t *testing.T) {
	h := readerFixture(t)
	h.ResolveProviders = func() (active provider.ActiveProviders, err error) {
		t.Fatal("graph view tried to use a provider")
		return
	}
	status, legacy, _ := response(t, h, "GET", "/api/graph", nil)
	if status != 200 || len(legacy) != 2 || legacy["nodes"] == nil || legacy["links"] == nil {
		t.Fatalf("legacy graph = %v", legacy)
	}
	status, view, _ := response(t, h, "GET", "/api/graph?view=1&matches=1&focus=1", nil)
	if status != 200 || len(view["nodes"].([]any)) != 1 || view["focusId"] != float64(1) || view["directory"] == nil || view["connectionGroups"] == nil {
		t.Fatalf("view = %v", view)
	}
	node := view["nodes"].([]any)[0].(map[string]any)
	if node["display"].(map[string]any)["radius"] != float64(6) || node["visibleNeighbours"] == nil {
		t.Fatalf("node display = %v", node)
	}
	status, empty, _ := response(t, h, "GET", "/api/graph?view=1&matches=", nil)
	if status != 200 || len(empty["nodes"].([]any)) != 0 || len(empty["links"].([]any)) != 0 {
		t.Fatalf("empty search = %v", empty)
	}
}
