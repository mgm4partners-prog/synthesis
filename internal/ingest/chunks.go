package ingest

import (
	"fmt"
	"math"
	"regexp"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"
)

var (
	paragraphBoundary = regexp.MustCompile(`\n[ \t]*\n+`)
	sentenceBoundary  = regexp.MustCompile(`[.!?]["')\]]*\s+`)
	lineBoundary      = regexp.MustCompile(`\n+`)
	pdfPageHeader     = regexp.MustCompile(`(?m)^## PDF page (\d+)$`)
	pdfPageStart      = regexp.MustCompile(`^## PDF page \d+\n\n`)
	pdfPageLine       = regexp.MustCompile(`^## PDF page \d+(?: \(continued\))?$`)
)

type transcriptIndex struct {
	text        string
	runes       []rune
	byteOffsets []int
	units       []int
}

func indexTranscript(text string) transcriptIndex {
	indexed := transcriptIndex{text: text, byteOffsets: []int{}, units: []int{0}}
	for offset, value := range text {
		indexed.runes = append(indexed.runes, value)
		indexed.byteOffsets = append(indexed.byteOffsets, offset)
		width := 1
		if value > 0xffff {
			width = 2
		}
		indexed.units = append(indexed.units, indexed.units[len(indexed.units)-1]+width)
	}
	indexed.byteOffsets = append(indexed.byteOffsets, len(text))
	return indexed
}

func (index transcriptIndex) runeAtByte(offset int) int {
	return sort.SearchInts(index.byteOffsets, offset)
}

func (index transcriptIndex) runeAtUnit(unit int) int {
	return sort.Search(len(index.units), func(i int) bool { return index.units[i] >= unit })
}

func (index transcriptIndex) boundaries() []int {
	result := map[int]bool{}
	for _, pattern := range []*regexp.Regexp{paragraphBoundary, sentenceBoundary, lineBoundary} {
		for _, match := range pattern.FindAllStringIndex(index.text, -1) {
			if index.text[match[0]] == '\n' {
				before := index.text[:match[0]]
				line := before[strings.LastIndex(before, "\n")+1:]
				if pdfPageLine.MatchString(strings.TrimSpace(line)) {
					continue
				}
			}
			at := index.runeAtByte(match[1])
			if at > 0 && at < len(index.runes) {
				result[at] = true
			}
		}
	}
	boundaries := make([]int, 0, len(result))
	for boundary := range result {
		boundaries = append(boundaries, boundary)
	}
	sort.Ints(boundaries)
	return boundaries
}

func (index transcriptIndex) nearestWhitespace(ideal, minimum, maximum int) int {
	centre := index.runeAtUnit(int(math.Round(float64(ideal))))
	if centre < minimum {
		centre = minimum
	}
	if centre > maximum {
		centre = maximum
	}
	radius := max(centre-minimum, maximum-centre)
	for offset := 0; offset <= radius; offset++ {
		if after := centre + offset; after <= maximum && after > 0 && unicode.IsSpace(index.runes[after-1]) {
			return after
		}
		if before := centre - offset; before >= minimum && before > 0 && unicode.IsSpace(index.runes[before-1]) {
			return before
		}
	}
	return centre
}

func (index transcriptIndex) balancedBoundary(boundaries []int, start, currentBudget, coreBudget, remainingChunks int) int {
	total := index.units[len(index.runes)]
	startUnit := index.units[start]
	ideal := startUnit + (total-startUnit)/remainingChunks
	minimumUnit := max(startUnit+1, total-(remainingChunks-1)*coreBudget)
	maximumUnit := min(startUnit+currentBudget, total-(remainingChunks-1))
	minimum := index.runeAtUnit(minimumUnit)
	maximum := sort.Search(len(index.units), func(i int) bool { return index.units[i] > maximumUnit }) - 1
	if minimum > maximum {
		return minimum
	}
	selected := -1
	distance := math.MaxInt
	for _, boundary := range boundaries {
		if boundary < minimum {
			continue
		}
		if boundary > maximum {
			break
		}
		if candidate := int(math.Abs(float64(index.units[boundary] - ideal))); candidate < distance {
			selected, distance = boundary, candidate
		}
	}
	if selected >= 0 {
		return selected
	}
	return index.nearestWhitespace(ideal, minimum, maximum)
}

func (index transcriptIndex) overlapStart(boundaries []int, coreStart, overlap int) int {
	if overlap == 0 {
		return coreStart
	}
	minimum := index.units[coreStart] - overlap
	for _, boundary := range boundaries {
		if index.units[boundary] >= minimum && boundary < coreStart {
			return boundary
		}
	}
	return coreStart
}

// SplitTranscript preserves the source's semantic boundaries and PDF page
// markers while keeping every model call within the configured context size.
func SplitTranscript(text string, maxChars, overlap int) ([]string, error) {
	if maxChars < 1 || overlap < 0 {
		return nil, fmt.Errorf("invalid transcript chunk settings")
	}
	index := indexTranscript(text)
	total := index.units[len(index.runes)]
	if total <= maxChars {
		return []string{text}, nil
	}
	effectiveOverlap := min(overlap, maxChars/2)
	coreBudget := maxChars - effectiveOverlap
	chunkCount := int(math.Ceil(float64(total-effectiveOverlap) / float64(coreBudget)))
	if chunkCount > 32 {
		return nil, fmt.Errorf("Transcript requires %d chunks; maximum is 32", chunkCount)
	}
	boundaries := index.boundaries()
	chunks := make([]string, 0, chunkCount)
	coreStart := 0
	for position := 0; position < chunkCount; position++ {
		remaining := chunkCount - position
		coreEnd := len(index.runes)
		if remaining > 1 {
			budget := coreBudget
			if position == 0 {
				budget = maxChars
			}
			coreEnd = index.balancedBoundary(boundaries, coreStart, budget, coreBudget, remaining)
		}
		chunkStart := 0
		if position > 0 {
			chunkStart = index.overlapStart(boundaries, coreStart, effectiveOverlap)
		}
		chunk := text[index.byteOffsets[chunkStart]:index.byteOffsets[coreEnd]]
		if chunkStart > 0 && pdfPageStart.MatchString(text) {
			preceding := text[:index.byteOffsets[chunkStart]]
			matches := pdfPageHeader.FindAllStringSubmatch(preceding, -1)
			if len(matches) > 0 && !strings.HasPrefix(chunk, "## PDF page ") {
				chunk = fmt.Sprintf("## PDF page %s (continued)\n\n%s", matches[len(matches)-1][1], chunk)
			}
		}
		chunks = append(chunks, chunk)
		coreStart = coreEnd
	}
	return chunks, nil
}

func utf16Length(value string) int {
	count := 0
	for len(value) > 0 {
		r, width := utf8.DecodeRuneInString(value)
		if r > 0xffff {
			count += 2
		} else {
			count++
		}
		value = value[width:]
	}
	return count
}
