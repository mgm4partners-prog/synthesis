package provider

import "testing"

func TestProviderBasesKeepTransportBoundary(t *testing.T) {
	for _, input := range []string{
		"http://example.com/v1", "https://name:secret@example.com/v1",
		"https://example.com/v1?q=1", "http://localhost/v2",
	} {
		if _, err := ValidateAPIBase(input, "apiBase"); err == nil {
			t.Errorf("accepted unsafe base %q", input)
		}
	}
	for input, want := range map[string]string{
		"http://localhost:11434/v1/": "http://localhost:11434/v1",
		"https://example.com/v1":     "https://example.com/v1",
	} {
		got, err := ValidateAPIBase(input, "apiBase")
		if err != nil || got != want {
			t.Errorf("base %q = %q, %v; want %q", input, got, err, want)
		}
	}
}
