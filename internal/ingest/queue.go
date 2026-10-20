package ingest

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

func ValidateManualQueueJSON(content []byte, maxItems int) ([]string, error) {
	if maxItems < 1 {
		return nil, errors.New("Source queue limit must be positive")
	}
	var object map[string]json.RawMessage
	if err := json.Unmarshal(content, &object); err != nil || object == nil {
		return nil, errors.New("Source queue request must be an object")
	}
	var mode string
	if err := json.Unmarshal(object["reviewMode"], &mode); err != nil || mode != "manual" {
		return nil, errors.New("Source queue reviewMode must be 'manual'")
	}
	var raw []json.RawMessage
	if len(object["urls"]) == 0 || object["urls"][0] != '[' || json.Unmarshal(object["urls"], &raw) != nil || len(raw) < 1 || len(raw) > maxItems {
		return nil, fmt.Errorf("Source queue must contain 1-%d video URLs", maxItems)
	}
	seen := map[string]bool{}
	urls := make([]string, 0, len(raw))
	for index, item := range raw {
		var value string
		label := fmt.Sprintf("Source queue urls[%d] must be a valid YouTube video URL or ID", index)
		if json.Unmarshal(item, &value) != nil || strings.TrimSpace(value) == "" || utf16Length(value) > 2048 {
			return nil, errors.New(label)
		}
		canonical, err := NormaliseYouTubeVideoInput(value)
		if err != nil {
			return nil, errors.New(label)
		}
		if seen[canonical] {
			return nil, errors.New("Source queue video URLs must be unique")
		}
		seen[canonical] = true
		urls = append(urls, canonical)
	}
	return urls, nil
}
