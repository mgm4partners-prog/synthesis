package wiki

import (
	"context"
	"fmt"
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
	ID                   int64            `json:"id"`
	Title                string           `json:"title"`
	ReviewedConnections  int              `json:"reviewedConnections"`
	SuggestedConnections int              `json:"suggestedConnections"`
	Neighbours           []GraphNeighbour `json:"neighbours,omitempty"`
}

type GraphNeighbour struct {
	ID   int64  `json:"id"`
	Kind string `json:"kind"`
}

type GraphLink struct {
	Source        int64          `json:"source"`
	Target        int64          `json:"target"`
	Kind          string         `json:"kind"`
	Similarity    *float64       `json:"similarity,omitempty"`
	Relationships []Relationship `json:"relationships,omitempty"`
	SourceRank    int            `json:"sourceRank,omitempty"`
	TargetRank    int            `json:"targetRank,omitempty"`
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

func graphLinkKey(link GraphLink) string {
	return fmt.Sprintf("%d:%d", link.Source, link.Target)
}

// BuildGraph includes only links to one unambiguous catalogue title. An
// unreadable page remains a node but cannot introduce unreviewed edges.
func BuildGraph(notes []GraphSourceNote, semanticLinks []GraphSemanticLink) Graph {
	graph, _ := BuildGraphContext(context.Background(), notes, semanticLinks)
	return graph
}

// BuildGraphContext lets superseded browser requests stop between page reads.
func BuildGraphContext(ctx context.Context, notes []GraphSourceNote, semanticLinks []GraphSemanticLink) (Graph, error) {
	if err := ctx.Err(); err != nil {
		return Graph{}, err
	}
	graph := Graph{Nodes: make([]GraphNode, 0, len(notes)), Links: []GraphLink{}}
	idsByTitle := make(map[string][]int64, len(notes))
	for _, note := range notes {
		graph.Nodes = append(graph.Nodes, GraphNode{ID: note.ID, Title: note.Title})
		key := strings.ToLower(note.Title)
		idsByTitle[key] = append(idsByTitle[key], note.ID)
	}
	explicit := map[[2]int64]GraphLink{}
	for _, note := range notes {
		if err := ctx.Err(); err != nil {
			return Graph{}, err
		}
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
	graph.addMetadata()
	return graph, ctx.Err()
}

// addMetadata gives each endpoint its own semantic rank. An edge is visible
// when either endpoint ranks it within the chosen browser breadth.
func (graph *Graph) addMetadata() {
	positions := make(map[int64]int, len(graph.Nodes))
	for i, node := range graph.Nodes {
		positions[node.ID] = i
	}
	semanticByNode := make(map[int64][]int, len(graph.Nodes))
	for i, link := range graph.Links {
		source, sourceOK := positions[link.Source]
		target, targetOK := positions[link.Target]
		if !sourceOK || !targetOK || source == target {
			continue
		}
		graph.Nodes[source].Neighbours = append(graph.Nodes[source].Neighbours, GraphNeighbour{ID: link.Target, Kind: link.Kind})
		graph.Nodes[target].Neighbours = append(graph.Nodes[target].Neighbours, GraphNeighbour{ID: link.Source, Kind: link.Kind})
		switch link.Kind {
		case "explicit":
			graph.Nodes[source].ReviewedConnections++
			graph.Nodes[target].ReviewedConnections++
		case "semantic":
			graph.Nodes[source].SuggestedConnections++
			graph.Nodes[target].SuggestedConnections++
			semanticByNode[link.Source] = append(semanticByNode[link.Source], i)
			semanticByNode[link.Target] = append(semanticByNode[link.Target], i)
		}
	}
	for id, indices := range semanticByNode {
		slices.SortFunc(indices, func(left, right int) int {
			first, second := graph.Links[left], graph.Links[right]
			if *first.Similarity > *second.Similarity {
				return -1
			}
			if *first.Similarity < *second.Similarity {
				return 1
			}
			return strings.Compare(graphLinkKey(first), graphLinkKey(second))
		})
		for rank, index := range indices {
			if graph.Links[index].Source == id {
				graph.Links[index].SourceRank = rank + 1
			} else {
				graph.Links[index].TargetRank = rank + 1
			}
		}
	}
	for i := range graph.Nodes {
		slices.SortFunc(graph.Nodes[i].Neighbours, func(left, right GraphNeighbour) int {
			if left.Kind != right.Kind {
				if left.Kind == "explicit" {
					return -1
				}
				return 1
			}
			leftTitle := graph.Nodes[positions[left.ID]].Title
			rightTitle := graph.Nodes[positions[right.ID]].Title
			if order := strings.Compare(strings.ToLower(leftTitle), strings.ToLower(rightTitle)); order != 0 {
				return order
			}
			if left.ID < right.ID {
				return -1
			}
			if left.ID > right.ID {
				return 1
			}
			return 0
		})
	}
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
