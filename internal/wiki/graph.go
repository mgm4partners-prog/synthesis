package wiki

import (
	"os"
	"slices"
	"sort"
	"strings"
)

type GraphSourceNote struct {
	ID       int64
	Title    string
	FilePath string
}

type GraphSemanticLink struct {
	Source     int64
	Target     int64
	Similarity float64
}

type GraphNode struct {
	ID    int64  `json:"id"`
	Title string `json:"title"`
}

type GraphLink struct {
	Source        int64          `json:"source"`
	Target        int64          `json:"target"`
	Kind          string         `json:"kind"`
	Similarity    *float64       `json:"similarity,omitempty"`
	Relationships []Relationship `json:"relationships,omitempty"`
}

type Graph struct {
	Nodes []GraphNode `json:"nodes"`
	Links []GraphLink `json:"links"`
}

type RelatedPage struct {
	ID            int64          `json:"id"`
	Title         string         `json:"title"`
	Kind          string         `json:"kind"`
	Similarity    *float64       `json:"similarity,omitempty"`
	Relationships []Relationship `json:"relationships,omitempty"`
}

func edgePair(left, right int64) [2]int64 {
	if left > right {
		left, right = right, left
	}
	return [2]int64{left, right}
}

// BuildGraph includes only links to one unambiguous catalogue title. An
// unreadable page remains a node but cannot introduce unreviewed edges.
func BuildGraph(notes []GraphSourceNote, semanticLinks []GraphSemanticLink) Graph {
	graph := Graph{Nodes: make([]GraphNode, 0, len(notes)), Links: []GraphLink{}}
	idsByTitle := make(map[string][]int64, len(notes))
	for _, note := range notes {
		graph.Nodes = append(graph.Nodes, GraphNode{note.ID, note.Title})
		key := strings.ToLower(note.Title)
		idsByTitle[key] = append(idsByTitle[key], note.ID)
	}
	explicit := map[[2]int64]GraphLink{}
	for _, note := range notes {
		content, err := os.ReadFile(note.FilePath)
		if err != nil {
			continue
		}
		page, err := ParsePage(string(content))
		if err != nil {
			continue
		}
		for _, title := range page.Links {
			ids := idsByTitle[strings.ToLower(title)]
			if len(ids) != 1 || ids[0] == note.ID {
				continue
			}
			pair := edgePair(note.ID, ids[0])
			edge, exists := explicit[pair]
			if !exists {
				edge = GraphLink{Source: pair[0], Target: pair[1], Kind: "explicit"}
			}
			for _, relation := range page.Relationships {
				if strings.EqualFold(relation.Target, title) {
					edge.Relationships = append(edge.Relationships, relation)
				}
			}
			explicit[pair] = edge
		}
	}
	for _, edge := range explicit {
		graph.Links = append(graph.Links, edge)
	}
	sort.Slice(graph.Links, func(i, j int) bool {
		if graph.Links[i].Source != graph.Links[j].Source {
			return graph.Links[i].Source < graph.Links[j].Source
		}
		return graph.Links[i].Target < graph.Links[j].Target
	})
	semantic := map[[2]int64]GraphLink{}
	for _, link := range semanticLinks {
		pair := edgePair(link.Source, link.Target)
		if _, found := explicit[pair]; found {
			continue
		}
		similarity := link.Similarity
		semantic[pair] = GraphLink{Source: pair[0], Target: pair[1], Kind: "semantic", Similarity: &similarity}
	}
	semanticEdges := make([]GraphLink, 0, len(semantic))
	for _, edge := range semantic {
		semanticEdges = append(semanticEdges, edge)
	}
	sort.Slice(semanticEdges, func(i, j int) bool {
		if semanticEdges[i].Source != semanticEdges[j].Source {
			return semanticEdges[i].Source < semanticEdges[j].Source
		}
		return semanticEdges[i].Target < semanticEdges[j].Target
	})
	graph.Links = append(graph.Links, semanticEdges...)
	return graph
}

func (graph Graph) Related(id int64) []RelatedPage {
	titles := map[int64]string{}
	for _, node := range graph.Nodes {
		titles[node.ID] = node.Title
	}
	related := []RelatedPage{}
	for _, edge := range graph.Links {
		other := int64(0)
		if edge.Source == id {
			other = edge.Target
		} else if edge.Target == id {
			other = edge.Source
		}
		title, found := titles[other]
		if !found {
			continue
		}
		related = append(related, RelatedPage{ID: other, Title: title, Kind: edge.Kind, Similarity: edge.Similarity, Relationships: edge.Relationships})
	}
	slices.SortStableFunc(related, func(left, right RelatedPage) int {
		if left.Kind != right.Kind {
			if left.Kind == "explicit" {
				return -1
			}
			if right.Kind == "explicit" {
				return 1
			}
			return 0
		}
		ls, rs := 1.0, 1.0
		if left.Similarity != nil {
			ls = *left.Similarity
		}
		if right.Similarity != nil {
			rs = *right.Similarity
		}
		if ls != rs {
			if ls > rs {
				return -1
			}
			if ls < rs {
				return 1
			}
			return 0
		}
		return strings.Compare(strings.ToLower(left.Title), strings.ToLower(right.Title))
	})
	return related
}
