package ingest

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/The-Strategy-Unit/synthesis/internal/wiki"
)

func TestIntegrationDecisionsRequireSuppliedIDsAndExactIndexes(t *testing.T) {
	supplied := map[int64]bool{7: true}
	valid := json.RawMessage(`[{"incoming_index":1,"action":"merge","existing_id":7},{"incoming_index":0,"action":"new"}]`)
	decisions, err := parseIntegrationDecisions(valid, 2, supplied, false)
	if err != nil || decisions[0].Action != "new" || decisions[1].ExistingID != 7 {
		t.Fatalf("decisions=%v err=%v", decisions, err)
	}
	for _, value := range []string{
		`[{"incoming_index":0,"action":"merge","existing_id":8}]`,
		`[{"incoming_index":0,"action":"new"},{"incoming_index":0,"action":"new"}]`,
		`[{"incoming_index":0,"action":"new"}]`,
	} {
		if _, err := parseIntegrationDecisions(json.RawMessage(value), 2, supplied, false); err == nil {
			t.Fatalf("accepted invalid decisions %s", value)
		}
	}
}

func TestIntegrationSafeguardMergesStrongDuplicateAndPreservesChangedNumber(t *testing.T) {
	incoming := []DistilNote{{Page: wiki.Page{Title: "Research finding", Body: "The measured rate was corrected to 42%."}}}
	existing := []IntegrationCandidate{{ID: 7, Title: "Research finding", Body: "The measured rate was 35%."}}
	decision := safeguardDecisions(incoming, existing, []IntegrationDecision{{Action: "new"}})
	if decision[0].Action != "contradict" || decision[0].ExistingID != 7 {
		t.Fatalf("safeguarded decision = %v", decision)
	}
	if !strings.Contains(integratePrompt, "incoming_index") {
		t.Fatal("integration prompt omitted stable indexes")
	}
}
