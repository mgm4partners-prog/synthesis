package provider

import (
	"errors"
	"fmt"
	"net"
	"net/url"
	"strings"
	"unicode"
)

type Endpoint struct {
	APIBase string `json:"apiBase"`
	Model   string `json:"model"`
}

type EmbeddingEndpoint struct {
	APIBase    string `json:"apiBase"`
	Model      string `json:"model"`
	Dimensions int    `json:"dimensions"`
}

type Profile struct {
	ID          string            `json:"id"`
	DisplayName string            `json:"displayName"`
	LLM         Endpoint          `json:"llm"`
	Embedding   EmbeddingEndpoint `json:"embedding"`
}

func profileText(value, label string, max int) (string, error) {
	text := strings.TrimSpace(value)
	if text == "" || len([]rune(text)) > max {
		return "", fmt.Errorf("%s must be 1-%d characters", label, max)
	}
	for _, r := range text {
		if unicode.IsControl(r) {
			return "", fmt.Errorf("%s must be 1-%d printable characters", label, max)
		}
	}
	return text, nil
}

func loopbackHost(host string) bool {
	host = strings.ToLower(strings.Trim(host, "[]"))
	return host == "localhost" || host == "127.0.0.1" || host == "::1"
}

func ValidateAPIBase(value, label string) (string, error) {
	text, err := profileText(value, label, 2048)
	if err != nil {
		return "", err
	}
	parsed, err := url.Parse(text)
	if err != nil || parsed.Host == "" || parsed.Opaque != "" {
		return "", fmt.Errorf("%s must be an absolute URL", label)
	}
	if parsed.User != nil || parsed.RawQuery != "" || parsed.ForceQuery || parsed.Fragment != "" {
		return "", fmt.Errorf("%s must not contain credentials, a query, or a fragment", label)
	}
	if parsed.Scheme != "https" && !(parsed.Scheme == "http" && loopbackHost(parsed.Hostname())) {
		return "", fmt.Errorf("%s must use HTTPS, except for a loopback provider", label)
	}
	if parsed.Path != "/v1" && parsed.Path != "/v1/" {
		return "", fmt.Errorf("%s must end with /v1", label)
	}
	if port := parsed.Port(); port != "" {
		if _, err := net.LookupPort("tcp", port); err != nil {
			return "", fmt.Errorf("%s contains an invalid port", label)
		}
	}
	return parsed.Scheme + "://" + parsed.Host + "/v1", nil
}

func ValidateProfile(value Profile) (Profile, error) {
	name, err := profileText(value.DisplayName, "displayName", 80)
	if err != nil {
		return Profile{}, err
	}
	llmBase, err := ValidateAPIBase(value.LLM.APIBase, "llm.apiBase")
	if err != nil {
		return Profile{}, err
	}
	llmModel, err := profileText(value.LLM.Model, "llm.model", 200)
	if err != nil {
		return Profile{}, err
	}
	embedBase, err := ValidateAPIBase(value.Embedding.APIBase, "embedding.apiBase")
	if err != nil {
		return Profile{}, err
	}
	embedModel, err := profileText(value.Embedding.Model, "embedding.model", 200)
	if err != nil {
		return Profile{}, err
	}
	if value.Embedding.Dimensions < 64 || value.Embedding.Dimensions > 32768 {
		return Profile{}, errors.New("embedding.dimensions must be an integer from 64 to 32768")
	}
	return Profile{
		ID: "default", DisplayName: name,
		LLM:       Endpoint{llmBase, llmModel},
		Embedding: EmbeddingEndpoint{embedBase, embedModel, value.Embedding.Dimensions},
	}, nil
}
