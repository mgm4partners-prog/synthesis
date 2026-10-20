package ingest

import "testing"

func TestYouTubeInputNormalisationKeepsExactHostAndVideoID(t *testing.T) {
	const canonical = "https://www.youtube.com/watch?v=dQw4w9WgXcQ"
	for _, value := range []string{"dQw4w9WgXcQ", "https://youtu.be/dQw4w9WgXcQ?t=2", "https://www.youtube.com/shorts/dQw4w9WgXcQ"} {
		result, err := NormaliseYouTubeVideoInput(value)
		if err != nil || result != canonical {
			t.Fatalf("normalise %q = %q, %v", value, result, err)
		}
	}
	for _, value := range []string{"http://youtube.com/watch?v=dQw4w9WgXcQ", "https://youtube.com.evil.test/watch?v=dQw4w9WgXcQ", "https://user@youtube.com/watch?v=dQw4w9WgXcQ", "https://youtube.com:443/watch?v=dQw4w9WgXcQ", "https://youtube.com/watch?v=short"} {
		if _, err := NormaliseYouTubeVideoInput(value); err == nil {
			t.Fatalf("accepted unsafe input %q", value)
		}
	}
}

func TestVTTParsingRemovesCuesAndAdjacentDuplicates(t *testing.T) {
	value := "WEBVTT\n\n00:00:01.000 --> 00:00:02.000\n<c>First finding</c>\n\n00:00:02.000 --> 00:00:03.000\nFirst finding\n\n00:00:03.000 --> 00:00:04.000\nSecond finding\n"
	if result := ParseVTT(value); result != "First finding Second finding" {
		t.Fatalf("transcript = %q", result)
	}
}
