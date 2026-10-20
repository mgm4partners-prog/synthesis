package wiki

import (
	"os"
	"path/filepath"
	"testing"
)

func TestGraphExplicitLinksOverrideSemanticSuggestions(t *testing.T) {
	root := t.TempDir()
	notes := []GraphSourceNote{}
	for index, entry := range []struct {
		title string
		links []string
	}{
		{"Alpha", []string{"Beta"}}, {"Beta", []string{}}, {"Gamma", []string{}},
	} {
		markdown, err := RenderPage(Page{Title: entry.title, Type: "concept", Body: "Evidence body.", Tags: []string{}, Links: entry.links}, nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(root, entry.title+".md")
		if err := os.WriteFile(path, []byte(markdown), 0600); err != nil {
			t.Fatal(err)
		}
		notes = append(notes, GraphSourceNote{ID: int64(index + 1), Title: entry.title, FilePath: path})
	}
	graph := BuildGraph(notes, []GraphSemanticLink{
		{Source: 1, Target: 2, Similarity: .95},
		{Source: 1, Target: 3, Similarity: .7},
	})
	if len(graph.Nodes) != 3 || len(graph.Links) != 2 {
		t.Fatalf("graph = %+v", graph)
	}
	if graph.Links[0].Kind != "explicit" || graph.Links[0].Target != 2 || graph.Links[1].Kind != "semantic" {
		t.Fatalf("unexpected link priority: %+v", graph.Links)
	}
	related := graph.Related(1)
	if len(related) != 2 || related[0].Title != "Beta" || related[1].Title != "Gamma" {
		t.Fatalf("related = %+v", related)
	}
}
