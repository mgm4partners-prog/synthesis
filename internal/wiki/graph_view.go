package wiki

import (
	"cmp"
	"fmt"
	"math"
	"slices"
	"strings"

	"golang.org/x/text/collate"
	"golang.org/x/text/language"
)

type GraphViewOptions struct {
	Breadth         int
	Search          bool
	MatchIDs        []int64
	FocusID         int64
	PageQuery       string
	ConnectionQuery string
}

type GraphNodeDisplay struct {
	ReviewedConnections  int     `json:"reviewedConnections"`
	SuggestedConnections int     `json:"suggestedConnections"`
	Radius               float64 `json:"radius"`
	HaloRadius           float64 `json:"haloRadius"`
	HaloOpacity          float64 `json:"haloOpacity"`
}

type GraphViewNode struct {
	GraphNode
	VisibleNeighbours []GraphNeighbour `json:"visibleNeighbours"`
	Display           GraphNodeDisplay `json:"display"`
}

type GraphLinkDisplay struct {
	Distance      float64 `json:"distance"`
	Strength      float64 `json:"strength"`
	Stroke        string  `json:"stroke"`
	StrokeWidth   float64 `json:"strokeWidth"`
	StrokeOpacity float64 `json:"strokeOpacity"`
}

type GraphViewLink struct {
	GraphLink
	Display GraphLinkDisplay `json:"display"`
}

type GraphDirectoryRow struct {
	ID    int64    `json:"id"`
	Title string   `json:"title"`
	Kinds []string `json:"kinds,omitempty"`
}

type GraphDirectory struct {
	Rows  []GraphDirectoryRow `json:"rows"`
	Total int                 `json:"total"`
}

type GraphConnectionRow struct {
	Pages       []GraphDirectoryRow `json:"pages"`
	Explanation string              `json:"explanation"`
}

type GraphConnectionGroup struct {
	Heading string               `json:"heading"`
	State   string               `json:"state"`
	Empty   string               `json:"empty"`
	Total   int                  `json:"total"`
	Rows    []GraphConnectionRow `json:"rows"`
}

type GraphView struct {
	Nodes            []GraphViewNode        `json:"nodes"`
	Links            []GraphViewLink        `json:"links"`
	MatchedIDs       []int64                `json:"matchedIds"`
	FocusID          *int64                 `json:"focusId"`
	FocusConnections int                    `json:"focusConnections"`
	Directory        GraphDirectory         `json:"directory"`
	ConnectionGroups []GraphConnectionGroup `json:"connectionGroups"`
}

// View derives a browser view without changing full-graph counts or ranks.
// Search expands exactly one hop after breadth filtering, including links
// between those neighbours. Explicit links are painted last, above suggestions.
func (graph Graph) View(options GraphViewOptions) GraphView {
	view := GraphView{Nodes: []GraphViewNode{}, Links: []GraphViewLink{}, MatchedIDs: []int64{}}
	pages := make(map[int64]GraphNode, len(graph.Nodes))
	for _, node := range graph.Nodes {
		pages[node.ID] = node
	}
	matches := make(map[int64]bool, len(options.MatchIDs))
	included := make(map[int64]bool, len(pages))
	for _, id := range options.MatchIDs {
		if _, found := pages[id]; found && !matches[id] {
			matches[id], included[id] = true, true
			view.MatchedIDs = append(view.MatchedIDs, id)
		}
	}
	slices.Sort(view.MatchedIDs)
	links := make([]GraphLink, 0, len(graph.Links))
	for _, link := range graph.Links {
		_, sourceOK := pages[link.Source]
		_, targetOK := pages[link.Target]
		if !sourceOK || !targetOK || link.Source == link.Target {
			continue
		}
		if link.Kind != "explicit" && !(link.Kind == "semantic" &&
			((link.SourceRank > 0 && link.SourceRank <= options.Breadth) ||
				(link.TargetRank > 0 && link.TargetRank <= options.Breadth))) {
			continue
		}
		links = append(links, link)
		if matches[link.Source] || matches[link.Target] {
			included[link.Source], included[link.Target] = true, true
		}
	}
	if options.Search {
		links = slices.DeleteFunc(links, func(link GraphLink) bool { return !included[link.Source] || !included[link.Target] })
	}
	slices.SortFunc(links, func(a, b GraphLink) int {
		if a.Kind != b.Kind {
			if a.Kind == "explicit" {
				return 1
			}
			return -1
		}
		if order := cmp.Compare(a.Source, b.Source); order != 0 {
			return order
		}
		return cmp.Compare(a.Target, b.Target)
	})
	adjacent := make(map[int64]map[int64]string, len(pages))
	minSimilarity, maxSimilarity := math.Inf(1), math.Inf(-1)
	for _, link := range links {
		for _, pair := range [][2]int64{{link.Source, link.Target}, {link.Target, link.Source}} {
			if adjacent[pair[0]] == nil {
				adjacent[pair[0]] = make(map[int64]string)
			}
			// Reviewed links take precedence even if the input has both kinds.
			if adjacent[pair[0]][pair[1]] != "explicit" {
				adjacent[pair[0]][pair[1]] = link.Kind
			}
		}
		if link.Kind == "semantic" && link.Similarity != nil {
			minSimilarity = math.Min(minSimilarity, *link.Similarity)
			maxSimilarity = math.Max(maxSimilarity, *link.Similarity)
		}
	}
	for _, node := range graph.Nodes {
		if options.Search && !included[node.ID] {
			continue
		}
		visible := []GraphNeighbour{}
		suggested := 0
		for _, neighbour := range node.Neighbours {
			if kind, found := adjacent[node.ID][neighbour.ID]; found && kind == neighbour.Kind {
				visible = append(visible, neighbour)
				if kind == "semantic" {
					suggested++
				}
			}
		}
		radius := math.Min(15, 6+math.Sqrt(float64(node.ReviewedConnections))*2)
		display := GraphNodeDisplay{ReviewedConnections: node.ReviewedConnections, SuggestedConnections: suggested, Radius: radius, HaloRadius: radius}
		if suggested > 0 {
			display.HaloRadius += 3
			display.HaloOpacity = math.Min(.22, .08+math.Sqrt(float64(suggested))*.03)
		}
		view.Nodes = append(view.Nodes, GraphViewNode{GraphNode: node, VisibleNeighbours: visible, Display: display})
		if node.ID == options.FocusID {
			id := node.ID
			view.FocusID, view.FocusConnections = &id, len(visible)
		}
	}
	slices.SortFunc(view.Nodes, func(a, b GraphViewNode) int { return cmp.Compare(a.ID, b.ID) })
	for _, link := range links {
		view.Links = append(view.Links, GraphViewLink{link, graphLinkDisplay(link, minSimilarity, maxSimilarity)})
	}
	view.Directory = view.directory(pages, matches, options.PageQuery)
	view.ConnectionGroups = graph.connectionGroups(pages, options.ConnectionQuery)
	return view
}

func graphLinkDisplay(link GraphLink, minSimilarity, maxSimilarity float64) GraphLinkDisplay {
	if link.Kind == "explicit" {
		return GraphLinkDisplay{105, .08, "#7bb8ff", 1.15, .24}
	}
	normalised, colour := .5, 0.0
	if link.Similarity != nil && maxSimilarity > minSimilarity {
		colour = (*link.Similarity - minSimilarity) / (maxSimilarity - minSimilarity)
		if maxSimilarity-minSimilarity > math.Nextafter(1, 2)-1 {
			normalised = math.Max(0, math.Min(1, colour))
		}
	}
	return GraphLinkDisplay{
		Distance: 130 - 80*normalised, Strength: .22 + .58*normalised,
		Stroke:      fmt.Sprintf("rgb(%d, %d, %d)", int(math.Round(130-50*colour)), int(math.Round(140-50*colour)), int(math.Round(155+45*colour))),
		StrokeWidth: .75 + .65*colour, StrokeOpacity: .12 + .20*colour,
	}
}

func (view GraphView) directory(pages map[int64]GraphNode, matches map[int64]bool, query string) GraphDirectory {
	rows := []GraphDirectoryRow{}
	for _, node := range view.Nodes {
		if view.FocusID == nil {
			rows = append(rows, GraphDirectoryRow{ID: node.ID, Title: node.Title})
		} else if node.ID == *view.FocusID {
			for _, neighbour := range node.VisibleNeighbours {
				rows = append(rows, GraphDirectoryRow{ID: neighbour.ID, Title: pages[neighbour.ID].Title, Kinds: []string{neighbour.Kind}})
			}
		}
	}
	if view.FocusID == nil {
		collator := collate.New(language.BritishEnglish)
		slices.SortStableFunc(rows, func(a, b GraphDirectoryRow) int {
			if matches[a.ID] != matches[b.ID] {
				if matches[a.ID] {
					return -1
				}
				return 1
			}
			if order := collator.CompareString(a.Title, b.Title); order != 0 {
				return order
			}
			return cmp.Compare(a.ID, b.ID)
		})
	}
	total := len(rows)
	query = strings.ToLower(strings.TrimSpace(query))
	rows = slices.DeleteFunc(rows, func(row GraphDirectoryRow) bool { return !strings.Contains(strings.ToLower(row.Title), query) })
	return GraphDirectory{Rows: rows, Total: total}
}

func (graph Graph) connectionGroups(pages map[int64]GraphNode, query string) []GraphConnectionGroup {
	groups := []GraphConnectionGroup{
		{Heading: "Reviewed wiki links", State: "reviewed", Empty: "No reviewed links between pages yet.", Rows: []GraphConnectionRow{}},
		{Heading: "Similarity suggestions", State: "suggestion", Empty: "No similarity suggestions are indexed yet. Build the semantic index to look for them.", Rows: []GraphConnectionRow{}},
	}
	query = strings.ToLower(strings.TrimSpace(query))
	for _, link := range graph.Links {
		left, leftOK := pages[link.Source]
		right, rightOK := pages[link.Target]
		if !leftOK || !rightOK || left.ID == right.ID || (link.Kind != "explicit" && link.Kind != "semantic") {
			continue
		}
		group := 1
		explanation := "These pages have similar embeddings. This is a suggestion, not a reviewed relationship or evidence."
		if link.Kind == "explicit" {
			group = 0
			parts := []string{}
			for _, relationship := range link.Relationships {
				if relationship.Explanation != "" {
					parts = append(parts, relationship.Explanation)
				}
			}
			explanation = strings.Join(parts, " ")
			if explanation == "" {
				explanation = "These pages have a reviewed link in the wiki. Open either page to check its source evidence."
			}
		}
		if !strings.Contains(strings.ToLower(explanation+" "+left.Title+" "+right.Title), query) {
			continue
		}
		groups[group].Total++
		if len(groups[group].Rows) < 40 {
			groups[group].Rows = append(groups[group].Rows, GraphConnectionRow{
				Pages: []GraphDirectoryRow{{ID: left.ID, Title: left.Title}, {ID: right.ID, Title: right.Title}}, Explanation: explanation,
			})
		}
	}
	return groups
}
