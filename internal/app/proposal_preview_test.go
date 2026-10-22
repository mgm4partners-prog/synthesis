package app

import (
	"reflect"
	"strings"
	"testing"
)

func TestReviewTextDiff(t *testing.T) {
	for _, test := range []struct {
		name, before, after string
		want                []ReviewDiffLine
	}{
		{"same", "Evidence", "Evidence", []ReviewDiffLine{{"same", "Evidence"}}},
		{"edit", "Old\nKept", "New\nKept", []ReviewDiffLine{{"add", "New"}, {"remove", "Old"}, {"same", "Kept"}}},
		{"line endings", "First\r\nSecond\rThird", "First\nSecond\nThird", []ReviewDiffLine{{"same", "First"}, {"same", "Second"}, {"same", "Third"}}},
		{"unicode", "患者\n🙂", "患者\n🙃", []ReviewDiffLine{{"same", "患者"}, {"add", "🙃"}, {"remove", "🙂"}}},
		{"blank", "", "", []ReviewDiffLine{{"same", ""}}},
	} {
		t.Run(test.name, func(t *testing.T) {
			if got := ReviewTextDiff(test.before, test.after); !reflect.DeepEqual(got, test.want) {
				t.Fatalf("diff = %+v; want %+v", got, test.want)
			}
		})
	}
}

func TestReviewTextDiffBoundsWorkAndPreservesBothVersions(t *testing.T) {
	for _, count := range []int{159, 160, 161, 500} {
		before := strings.Repeat("before\n", count)
		after := strings.Repeat("after\n", count)
		diff := ReviewTextDiff(before, after)
		left, right := []string{}, []string{}
		for _, line := range diff {
			if line.Kind != "add" {
				left = append(left, line.Text)
			}
			if line.Kind != "remove" {
				right = append(right, line.Text)
			}
		}
		if strings.Join(left, "\n") != before || strings.Join(right, "\n") != after {
			t.Fatal("diff lost source lines")
		}
		if count >= 160 && (diff[0].Kind != "remove" || diff[len(diff)-1].Kind != "add") {
			t.Fatal("large diff did not fall back to bounded removal/addition")
		}
	}
}
