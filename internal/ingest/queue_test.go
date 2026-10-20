package ingest

import "testing"

func TestManualQueueRequiresExactReviewModeAndUniqueVideoURLs(t *testing.T) {
	value := []byte(`{"reviewMode":"manual","urls":["dQw4w9WgXcQ"]}`)
	urls, err := ValidateManualQueueJSON(value, 20)
	if err != nil || len(urls) != 1 || urls[0] != "https://www.youtube.com/watch?v=dQw4w9WgXcQ" {
		t.Fatalf("validated URLs=%v err=%v", urls, err)
	}
	for _, invalid := range []string{
		`{"reviewMode":"automatic","urls":["dQw4w9WgXcQ"]}`,
		`{"reviewMode":"manual","urls":[]}`,
		`{"reviewMode":"manual","urls":["dQw4w9WgXcQ","https://youtu.be/dQw4w9WgXcQ"]}`,
		`{"reviewMode":"manual","urls":["https://youtube.com.evil.test/watch?v=dQw4w9WgXcQ"]}`,
	} {
		if _, err := ValidateManualQueueJSON([]byte(invalid), 20); err == nil {
			t.Fatalf("accepted invalid queue %s", invalid)
		}
	}
}
