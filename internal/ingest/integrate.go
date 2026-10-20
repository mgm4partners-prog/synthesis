package ingest

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/The-Strategy-Unit/synthesis/internal/provider"
	"github.com/The-Strategy-Unit/synthesis/internal/wiki"
	"golang.org/x/text/unicode/norm"
)

type IntegrationCandidate struct {
	ID    int64  `json:"id"`
	Title string `json:"title"`
	Body  string `json:"body,omitempty"`
}

type IntegrationDecision struct {
	Action     string `json:"action"`
	ExistingID int64  `json:"existing_id,omitempty"`
}

var (
	integrationTokens = regexp.MustCompile(`[\p{L}\p{N}]+`)
	numberPattern     = regexp.MustCompile(`[-+]?\d[\d,]*(?:\.\d+)?%?`)
	correctionWords   = regexp.MustCompile(`(?i)\b(?:correct(?:ed|ion)?|revis(?:ed|ion)|updated?|supersed(?:e|es|ed|ing)|rather than|instead of|previously reported|no longer)\b`)
)

func normalisedTokens(value string) []string {
	return integrationTokens.FindAllString(strings.ToLower(norm.NFKC.String(value)), -1)
}

func tokenSimilarity(left, right []string) float64 {
	leftSet, rightSet := map[string]bool{}, map[string]bool{}
	for _, token := range left {
		leftSet[token] = true
	}
	for _, token := range right {
		rightSet[token] = true
	}
	if len(leftSet) == 0 || len(rightSet) == 0 {
		return 0
	}
	shared := 0
	for token := range leftSet {
		if rightSet[token] {
			shared++
		}
	}
	return float64(shared) / float64(len(leftSet)+len(rightSet)-shared)
}

func titleSimilarity(left, right string) float64 {
	leftKey := strings.Join(normalisedTokens(left), " ")
	rightKey := strings.Join(normalisedTokens(right), " ")
	if leftKey == rightKey {
		return 1
	}
	grams := func(value string) map[string]bool {
		result := map[string]bool{}
		runes := []rune(value)
		if len(runes) < 3 {
			if value != "" {
				result[value] = true
			}
			return result
		}
		for at := 0; at+3 <= len(runes); at++ {
			result[string(runes[at:at+3])] = true
		}
		return result
	}
	a, b := grams(leftKey), grams(rightKey)
	if len(a) == 0 || len(b) == 0 {
		return 0
	}
	shared := 0
	for gram := range a {
		if b[gram] {
			shared++
		}
	}
	return 2 * float64(shared) / float64(len(a)+len(b))
}

func normalisedNumbers(value string) map[string]bool {
	result := map[string]bool{}
	for _, raw := range numberPattern.FindAllString(value, -1) {
		percent := strings.HasSuffix(raw, "%")
		cleaned := strings.ReplaceAll(strings.TrimSuffix(raw, "%"), ",", "")
		parsed, err := strconv.ParseFloat(cleaned, 64)
		if err != nil || math.IsInf(parsed, 0) || math.IsNaN(parsed) {
			result[raw] = true
			continue
		}
		key := strconv.FormatFloat(parsed, 'f', -1, 64)
		if percent {
			key += "%"
		}
		result[key] = true
	}
	return result
}

func hasNumericConflict(existing, incoming string) bool {
	a, b := normalisedNumbers(existing), normalisedNumbers(incoming)
	if len(a) == 0 || len(b) == 0 {
		return false
	}
	changed := false
	for value := range b {
		if !a[value] {
			changed = true
		}
	}
	if !changed {
		return false
	}
	if correctionWords.MatchString(incoming) {
		return true
	}
	return tokenSimilarity(normalisedTokens(numberPattern.ReplaceAllString(existing, " number ")), normalisedTokens(numberPattern.ReplaceAllString(incoming, " number "))) >= 0.72
}

func strongestDuplicate(incoming DistilNote, existing []IntegrationCandidate) *IntegrationCandidate {
	type scored struct {
		candidate IntegrationCandidate
		score     float64
	}
	matches := []scored{}
	for _, candidate := range existing {
		titles := titleSimilarity(incoming.Title, candidate.Title)
		bodies := 0.0
		if candidate.Body != "" {
			bodies = tokenSimilarity(normalisedTokens(incoming.Body), normalisedTokens(candidate.Body))
		}
		score := 0.0
		if titles == 1 {
			score = 4
		} else if titles >= 0.88 {
			score = 3 + titles
		} else if bodies >= 0.88 {
			score = 2 + bodies
		}
		if score > 0 {
			matches = append(matches, scored{candidate, score})
		}
	}
	sort.Slice(matches, func(i, j int) bool {
		if matches[i].score == matches[j].score {
			return matches[i].candidate.ID < matches[j].candidate.ID
		}
		return matches[i].score > matches[j].score
	})
	if len(matches) == 0 || len(matches) > 1 && matches[0].score < 4 && matches[0].score-matches[1].score < 0.08 {
		return nil
	}
	return &matches[0].candidate
}

func safeguardDecisions(incoming []DistilNote, existing []IntegrationCandidate, decisions []IntegrationDecision) []IntegrationDecision {
	byID := map[int64]IntegrationCandidate{}
	for _, note := range existing {
		byID[note.ID] = note
	}
	for index, decision := range decisions {
		duplicate := strongestDuplicate(incoming[index], existing)
		target := duplicate
		if target == nil && decision.ExistingID != 0 {
			value := byID[decision.ExistingID]
			target = &value
		}
		if target == nil {
			continue
		}
		contradicts := target.Body != "" && hasNumericConflict(target.Body, incoming[index].Body)
		if duplicate != nil {
			action := "merge"
			if contradicts || decision.Action == "contradict" {
				action = "contradict"
			}
			decisions[index] = IntegrationDecision{Action: action, ExistingID: target.ID}
		} else if contradicts && decision.Action == "merge" {
			decisions[index].Action = "contradict"
		}
	}
	return decisions
}

func parseIntegrationDecisions(raw json.RawMessage, count int, supplied map[int64]bool, allowIncomplete bool) ([]IntegrationDecision, error) {
	if len(raw) == 0 || raw[0] != '[' {
		return nil, errors.New("Integration response.decisions must be an array")
	}
	var items []map[string]json.RawMessage
	if err := json.Unmarshal(raw, &items); err != nil {
		return nil, errors.New("Integration response.decisions must be an array")
	}
	parsed := make([]IntegrationDecision, len(items))
	indexes := make([]*int, len(items))
	withIndexes := false
	for position, item := range items {
		label := fmt.Sprintf("Integration response.decisions[%d]", position)
		if item == nil {
			return nil, fmt.Errorf("%s must be a JSON object", label)
		}
		if err := json.Unmarshal(item["action"], &parsed[position].Action); err != nil || parsed[position].Action != "new" && parsed[position].Action != "merge" && parsed[position].Action != "contradict" {
			return nil, fmt.Errorf("%s.action is invalid", label)
		}
		if parsed[position].Action == "new" {
			if _, found := item["existing_id"]; found {
				return nil, fmt.Errorf("%s must not include existing_id for action new", label)
			}
		} else if err := json.Unmarshal(item["existing_id"], &parsed[position].ExistingID); err != nil || !supplied[parsed[position].ExistingID] {
			return nil, fmt.Errorf("%s.existing_id is not a supplied note ID", label)
		}
		if rawIndex, found := item["incoming_index"]; found {
			withIndexes = true
			var index int
			if err := json.Unmarshal(rawIndex, &index); err != nil || index < 0 || index >= count {
				return nil, fmt.Errorf("%s.incoming_index is invalid", label)
			}
			indexes[position] = &index
		}
	}
	if !withIndexes {
		if len(parsed) == count {
			return parsed, nil
		}
		if !allowIncomplete || len(parsed) == 0 || len(parsed) > count {
			return nil, fmt.Errorf("Integration response returned %d decisions; expected %d", len(parsed), count)
		}
		fallback := make([]IntegrationDecision, count)
		for index := range fallback {
			fallback[index] = IntegrationDecision{Action: "new"}
		}
		return fallback, nil
	}
	ordered := make([]IntegrationDecision, count)
	seen := map[int]bool{}
	for position, value := range indexes {
		if value == nil {
			return nil, fmt.Errorf("Integration response.decisions[%d].incoming_index is invalid", position)
		}
		if seen[*value] {
			return nil, fmt.Errorf("Integration response contains duplicate incoming_index %d", *value)
		}
		seen[*value] = true
		ordered[*value] = parsed[position]
	}
	missing := []string{}
	for index := range ordered {
		if !seen[index] {
			missing = append(missing, strconv.Itoa(index))
			ordered[index] = IntegrationDecision{Action: "new"}
		}
	}
	if len(missing) > 0 && !allowIncomplete {
		return nil, fmt.Errorf("Integration response omitted incoming_index %s", strings.Join(missing, ", "))
	}
	return ordered, nil
}

func Integrate(ctx context.Context, client provider.Client, active provider.ActiveProviders, newNotes []DistilNote, existing []IntegrationCandidate, schema string) ([]IntegrationDecision, error) {
	if len(existing) == 0 {
		result := make([]IntegrationDecision, len(newNotes))
		for index := range result {
			result[index] = IntegrationDecision{Action: "new"}
		}
		return result, nil
	}
	prompt, err := wiki.PromptWithSchema(integratePrompt, schema)
	if err != nil {
		return nil, err
	}
	incoming := make([]map[string]any, 0, len(newNotes))
	for index, note := range newNotes {
		incoming = append(incoming, map[string]any{"incoming_index": index, "title": note.Title, "type": note.Type, "body": truncateRunes(note.Body, 1_200), "links": note.Links})
	}
	supplied := map[int64]bool{}
	current := make([]map[string]any, 0, len(existing))
	for _, note := range existing {
		supplied[note.ID] = true
		value := map[string]any{"id": note.ID, "title": note.Title}
		if note.Body != "" {
			value["body"] = truncateRunes(note.Body, 1_200)
		}
		current = append(current, value)
	}
	input, err := json.Marshal(map[string]any{"new_notes": incoming, "existing_notes": current})
	if err != nil {
		return nil, err
	}
	attempts := 0
	decisions, err := provider.StructuredChatCompletion(ctx, client, "Integration response", active.Chat.APIBase, active.Chat.APIKey, active.Chat.IntegrateModel, prompt, string(input), provider.ChatOptions{Temperature: 0.1, MaxTokens: 2_000, JSONMode: true}, func(content string) ([]IntegrationDecision, error) {
		attempts++
		var object map[string]json.RawMessage
		if err := provider.ParseJSONResponse(content, "Integration response", &object); err != nil {
			return nil, err
		}
		return parseIntegrationDecisions(object["decisions"], len(newNotes), supplied, attempts > 1)
	})
	if err != nil {
		return nil, err
	}
	return safeguardDecisions(newNotes, existing, decisions), nil
}

func truncateRunes(value string, limit int) string {
	runes := []rune(value)
	if len(runes) > limit {
		runes = runes[:limit]
	}
	return string(runes)
}
