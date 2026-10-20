package wiki

import (
	"errors"
	"fmt"
	"strings"
	"unicode/utf16"
)

type QueryPage struct {
	ID      int64  `json:"id"`
	Title   string `json:"title"`
	Content string `json:"content"`
}

type AnswerDraft struct {
	Answer        string  `json:"answer"`
	Citations     []int64 `json:"citations"`
	SuggestedPage struct {
		Title string   `json:"title"`
		Tags  []string `json:"tags"`
	} `json:"suggested_page"`
}

type Answer struct {
	Answer        string  `json:"answer"`
	Citations     []int64 `json:"citations"`
	SuggestedPage Page    `json:"suggestedPage"`
}

func queryText(value, label string, max int) (string, error) {
	text := strings.TrimSpace(value)
	if text == "" {
		return "", fmt.Errorf("%s must not be empty", label)
	}
	if len(utf16.Encode([]rune(text))) > max {
		return "", fmt.Errorf("%s exceeds %d characters", label, max)
	}
	return text, nil
}

func ValidateQueryContext(pages []QueryPage) ([]QueryPage, error) {
	if len(pages) < 1 || len(pages) > 12 {
		return nil, errors.New("Wiki query context must contain 1-12 pages")
	}
	seen := map[int64]bool{}
	validated := make([]QueryPage, len(pages))
	for index, page := range pages {
		if page.ID < 1 || page.ID > 9_007_199_254_740_991 || seen[page.ID] {
			return nil, fmt.Errorf("Wiki query context page %d has an invalid or duplicate ID", index)
		}
		seen[page.ID] = true
		title, err := queryText(page.Title, fmt.Sprintf("Wiki query context page %d title", index), 120)
		if err != nil {
			return nil, err
		}
		content, err := queryText(page.Content, fmt.Sprintf("Wiki query context page %d content", index), 12000)
		if err != nil {
			return nil, err
		}
		validated[index] = QueryPage{page.ID, title, content}
	}
	return validated, nil
}

func ValidateAnswer(input AnswerDraft, contextPages []QueryPage) (Answer, error) {
	pages, err := ValidateQueryContext(contextPages)
	if err != nil {
		return Answer{}, err
	}
	answer, err := queryText(input.Answer, "Wiki answer.answer", 12000)
	if err != nil {
		return Answer{}, err
	}
	if len(input.Citations) == 0 {
		return Answer{}, errors.New("Wiki answer.citations must be a non-empty array")
	}
	allowed := map[int64]QueryPage{}
	for _, page := range pages {
		allowed[page.ID] = page
	}
	seen := map[int64]bool{}
	citations := []int64{}
	links := []string{}
	for _, id := range input.Citations {
		page, found := allowed[id]
		if !found {
			return Answer{}, errors.New("Wiki answer cites a page that was not supplied")
		}
		if !seen[id] {
			seen[id] = true
			citations = append(citations, id)
			links = append(links, page.Title)
		}
	}
	if input.SuggestedPage.Tags == nil {
		return Answer{}, errors.New("Wiki answer.suggested_page.tags must be an array")
	}
	suggested, err := ValidatePage(Page{Title: input.SuggestedPage.Title, Type: "synthesis", Body: answer, Tags: input.SuggestedPage.Tags, Links: links})
	if err != nil {
		return Answer{}, err
	}
	return Answer{answer, citations, suggested}, nil
}
