package wiki

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"reflect"
	"strings"
	"testing"
)

func viewFixture() Graph {
	graph := Graph{Nodes: []GraphNode{{ID: 6, Title: "Isolated"}, {ID: 4, Title: "Delta"}, {ID: 3, Title: "Charlie"}, {ID: 1, Title: "Alpha"}, {ID: 2, Title: "Beta"}, {ID: 5, Title: "Echo"}}}
	graph.Links = append(graph.Links, GraphLink{Source: 1, Target: 2, Kind: "explicit"})
	for _, edge := range []struct {
		source, target int64
		similarity     float64
	}{{1, 3, .9}, {1, 4, .8}, {3, 4, .7}, {4, 5, .6}} {
		similarity := edge.similarity
		graph.Links = append(graph.Links, GraphLink{Source: edge.source, Target: edge.target, Kind: "semantic", Similarity: &similarity})
	}
	graph.addMetadata()
	return graph
}

func TestGraphViewSearchBreadthFocusAndFullCounts(t *testing.T) {
	graph := viewFixture()
	before, _ := json.Marshal(graph)
	view := graph.View(GraphViewOptions{Breadth: 1, Search: true, MatchIDs: []int64{1, 999, 1}, FocusID: 1, PageQuery: "CHAR"})
	ids := []int64{}
	for _, node := range view.Nodes {
		ids = append(ids, node.ID)
	}
	if !reflect.DeepEqual(ids, []int64{1, 2, 3, 4}) || !reflect.DeepEqual(view.MatchedIDs, []int64{1}) {
		t.Fatalf("search did not stay within one hop: nodes=%v matches=%v", ids, view.MatchedIDs)
	}
	if len(view.Links) != 3 || view.Links[len(view.Links)-1].Kind != "explicit" {
		t.Fatalf("visible links = %+v", view.Links)
	}
	if view.FocusID == nil || *view.FocusID != 1 || view.FocusConnections != 3 || view.Directory.Total != 3 || len(view.Directory.Rows) != 1 || view.Directory.Rows[0].ID != 3 {
		t.Fatalf("focused directory = %+v, focus=%v count=%d", view.Directory, view.FocusID, view.FocusConnections)
	}
	for _, node := range view.Nodes {
		if node.ID == 3 && (node.SuggestedConnections != 2 || node.Display.SuggestedConnections != 1) {
			t.Fatalf("full counts changed or hidden suggestion counted: %+v", node)
		}
		if node.ID == 1 && (node.Display.Radius != 8 || node.Display.HaloRadius != 11) {
			t.Fatalf("node display = %+v", node.Display)
		}
	}
	// Either endpoint's rank may retain an edge; raising breadth includes the
	// neighbour-to-neighbour edge without expanding search to another hop.
	wider := graph.View(GraphViewOptions{Breadth: 2, Search: true, MatchIDs: []int64{1}})
	if len(wider.Nodes) != 4 || len(wider.Links) != 4 {
		t.Fatalf("wider search = %+v", wider)
	}
	after, _ := json.Marshal(graph)
	if string(before) != string(after) {
		t.Fatal("view mutated the full graph")
	}
}

func TestGraphViewZeroBreadthEmptyMatchesAndMissingFocus(t *testing.T) {
	graph := viewFixture()
	view := graph.View(GraphViewOptions{Breadth: 0, FocusID: 999})
	if len(view.Nodes) != 6 || len(view.Links) != 1 || view.FocusID != nil || view.Directory.Total != 6 {
		t.Fatalf("explicit-only overview = %+v", view)
	}
	for _, node := range view.Nodes {
		if node.Display.SuggestedConnections != 0 || node.Display.HaloOpacity != 0 || node.Display.HaloRadius != node.Display.Radius {
			t.Fatalf("hidden suggestions affected display: %+v", node)
		}
	}
	empty := graph.View(GraphViewOptions{Breadth: 8, Search: true})
	if len(empty.Nodes) != 0 || len(empty.Links) != 0 || empty.Directory.Total != 0 || empty.Nodes == nil || empty.Directory.Rows == nil {
		t.Fatalf("empty search = %+v", empty)
	}
	isolated := graph.View(GraphViewOptions{Breadth: 8, FocusID: 6})
	if isolated.FocusID == nil || isolated.FocusConnections != 0 || isolated.Directory.Total != 0 {
		t.Fatalf("isolated focus = %+v", isolated)
	}
}

func TestGraphViewDirectoryAndConnectionFilters(t *testing.T) {
	graph := viewFixture()
	view := graph.View(GraphViewOptions{Breadth: 0, Search: true, MatchIDs: []int64{4, 1}, ConnectionQuery: "ALPHA"})
	if view.Directory.Rows[0].ID != 1 || view.Directory.Rows[1].ID != 4 {
		t.Fatalf("matching pages did not sort before neighbours: %+v", view.Directory)
	}
	if view.ConnectionGroups[0].Total != 1 || view.ConnectionGroups[1].Total != 2 {
		t.Fatalf("connection groups must use the full graph: %+v", view.ConnectionGroups)
	}
	for id := int64(7); id < 60; id++ {
		graph.Nodes = append(graph.Nodes, GraphNode{ID: id, Title: "Additional"})
		graph.Links = append(graph.Links, GraphLink{Source: 1, Target: id, Kind: "explicit"})
	}
	groups := graph.View(GraphViewOptions{Breadth: 0}).ConnectionGroups
	if groups[0].Total != 54 || len(groups[0].Rows) != 40 {
		t.Fatalf("connection rows were not bounded: %+v", groups[0])
	}
	filtered := graph.View(GraphViewOptions{Breadth: 0, ConnectionQuery: "does not exist"})
	if filtered.ConnectionGroups[0].Total != 0 || len(filtered.ConnectionGroups[1].Rows) != 0 {
		t.Fatal("connection filter did not apply")
	}
}

func TestGraphLinkDisplayPreservesSimilarityForces(t *testing.T) {
	for _, value := range []float64{.6, .8, .9} {
		link := GraphLink{Kind: "semantic", Similarity: &value}
		display := graphLinkDisplay(link, .6, .9)
		if display.Distance < 50 || display.Distance > 130 || display.Strength < .22 || display.Strength > .8 || math.IsNaN(display.Distance) || !strings.HasPrefix(display.Stroke, "rgb(") {
			t.Fatalf("invalid display for %g: %+v", value, display)
		}
	}
	similarity := .9
	equal := graphLinkDisplay(GraphLink{Kind: "semantic", Similarity: &similarity}, .9, .9)
	if equal.Distance != 90 || equal.Strength != .51 || equal.StrokeWidth != .75 {
		t.Fatalf("equal-similarity display = %+v", equal)
	}
	if explicit := graphLinkDisplay(GraphLink{Kind: "explicit"}, 0, 1); explicit.Distance != 105 || explicit.Strength != .08 {
		t.Fatalf("reviewed link display = %+v", explicit)
	}
}

func TestGraphBuildHonoursCancelledRequest(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := BuildGraphContext(ctx, []GraphSourceNote{{ID: 1, Title: "Unopened"}}, nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled graph error = %v", err)
	}
}
