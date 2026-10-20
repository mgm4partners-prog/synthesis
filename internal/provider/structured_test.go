package provider

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"
)

func TestStructuredCompletionCorrectsInvalidModelOutputOnce(t *testing.T) {
	requests := 0
	client := clientWithHandler(func(w http.ResponseWriter, r *http.Request) {
		requests++
		content := `{"value":0}`
		if requests == 2 {
			content = `{"value":2}`
		}
		fmt.Fprintf(w, `{"choices":[{"message":{"content":%q}}]}`, content)
	})
	parse := func(content string) (int, error) {
		var value struct {
			Value int `json:"value"`
		}
		if err := ParseJSONResponse(content, "Example", &value); err != nil {
			return 0, err
		}
		if value.Value < 1 {
			return 0, errors.New("value must be positive")
		}
		return value.Value, nil
	}
	result, err := StructuredChatCompletion(context.Background(), client, "Example", "http://localhost:11434/v1", "key", "model", "System", "User", ChatOptions{MaxTokens: 800}, parse)
	if err != nil || result != 2 || requests != 2 {
		t.Fatalf("result=%d err=%v requests=%d", result, err, requests)
	}
	var parsed struct {
		Value int `json:"value"`
	}
	if err := ParseJSONResponse("```json\n{\"value\":3}\n```", "Example", &parsed); err != nil || parsed.Value != 3 {
		t.Fatalf("fenced JSON=%+v err=%v", parsed, err)
	}
	if err := ParseJSONResponse("private text without JSON", "Example", &parsed); err == nil || !strings.Contains(err.Error(), "valid JSON") {
		t.Fatalf("unparseable output: %v", err)
	}
}
