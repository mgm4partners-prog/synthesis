package wiki

import (
	"os"
	"path/filepath"
	"reflect"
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

func TestGraphMetadataRanksAndNeighbourOrder(t *testing.T) {
	root := t.TempDir()
	entries := []struct {
		id    int64
		title string
		links []string
	}{
		{1, "Alpha", []string{"Beta"}},
		{2, "Beta", nil},
		{3, "Charlie", nil},
		{10, "Delta", nil},
	}
	notes := make([]GraphSourceNote, 0, len(entries))
	for _, entry := range entries {
		markdown, err := RenderPage(Page{Title: entry.title, Type: "concept", Body: "Evidence body.", Links: entry.links}, nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(root, entry.title+".md")
		if err := os.WriteFile(path, []byte(markdown), 0600); err != nil {
			t.Fatal(err)
		}
		notes = append(notes, GraphSourceNote{ID: entry.id, Title: entry.title, FilePath: path})
	}
	graph := BuildGraph(notes, []GraphSemanticLink{
		{Source: 1, Target: 2, Similarity: .99}, // Reviewed edge wins.
		{Source: 1, Target: 3, Similarity: .8},
		{Source: 1, Target: 10, Similarity: .8},
		{Source: 3, Target: 10, Similarity: .9},
		{Source: 2, Target: 3, Similarity: .8},
	})
	wantNodes := []GraphNode{
		{ID: 1, Title: "Alpha", ReviewedConnections: 1, SuggestedConnections: 2, Neighbours: []GraphNeighbour{{2, "explicit"}, {3, "semantic"}, {10, "semantic"}}},
		{ID: 2, Title: "Beta", ReviewedConnections: 1, SuggestedConnections: 1, Neighbours: []GraphNeighbour{{1, "explicit"}, {3, "semantic"}}},
		{ID: 3, Title: "Charlie", SuggestedConnections: 3, Neighbours: []GraphNeighbour{{1, "semantic"}, {2, "semantic"}, {10, "semantic"}}},
		{ID: 10, Title: "Delta", SuggestedConnections: 2, Neighbours: []GraphNeighbour{{1, "semantic"}, {3, "semantic"}}},
	}
	if !reflect.DeepEqual(graph.Nodes, wantNodes) {
		t.Fatalf("nodes = %+v; want %+v", graph.Nodes, wantNodes)
	}
	ranks := map[[2]int64][2]int{}
	for _, link := range graph.Links {
		if link.Kind == "semantic" {
			ranks[[2]int64{link.Source, link.Target}] = [2]int{link.SourceRank, link.TargetRank}
		}
	}
	wantRanks := map[[2]int64][2]int{
		{1, 3}:  {2, 2},
		{1, 10}: {1, 2},
		{2, 3}:  {1, 3},
		{3, 10}: {1, 1},
	}
	if !reflect.DeepEqual(ranks, wantRanks) {
		t.Fatalf("semantic ranks = %+v; want %+v", ranks, wantRanks)
	}
	for _, link := range graph.Links {
		if link.Kind == "explicit" && (link.SourceRank != 0 || link.TargetRank != 0) {
			t.Fatalf("reviewed edge has semantic ranks: %+v", link)
		}
	}
}
