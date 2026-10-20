package wiki

import "testing"

func TestWikiAnswerRequiresKnownCitationsAndDerivesSuggestedPage(t *testing.T) {
	context := []QueryPage{{ID: 7, Title: "Known page", Content: "Evidence"}}
	var draft AnswerDraft
	draft.Answer = "A supported finding."
	draft.Citations = []int64{7, 7}
	draft.SuggestedPage.Title = "Synthesis of finding"
	draft.SuggestedPage.Tags = []string{"research"}
	result, err := ValidateAnswer(draft, context)
	if err != nil || len(result.Citations) != 1 || result.SuggestedPage.Type != "synthesis" || len(result.SuggestedPage.Links) != 1 || result.SuggestedPage.Links[0] != "Known page" {
		t.Fatalf("answer=%+v err=%v", result, err)
	}
	draft.Citations = []int64{8}
	if _, err := ValidateAnswer(draft, context); err == nil {
		t.Fatal("invented citation accepted")
	}
	draft.Citations = []int64{7}
	draft.SuggestedPage.Tags = nil
	if _, err := ValidateAnswer(draft, context); err == nil {
		t.Fatal("missing tags accepted")
	}
}
