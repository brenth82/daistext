package daisy

import (
	"strings"
	"testing"
)

func TestSectionWordCountCountsOwnBlocksOnly(t *testing.T) {
	book := &Book{Sections: []Section{
		{Title: "News", Depth: 0, Blocks: []Block{{"News", 1}, {"Two words", 0}}},
		{Title: "First story", Depth: 1, Blocks: []Block{{"First story", 2}, {"One two three four.", 0}}},
		{Title: "Second story", Depth: 1, Blocks: []Block{{"Second story", 2}}},
		{Title: "Sports", Depth: 0, Blocks: []Block{{"Sports", 1}}},
	}}

	if got := book.Sections[0].WordCount(); got != 3 {
		t.Fatalf("own word count = %d, want 3", got)
	}
	if got := book.SubtreeWordCount(0); got != 11 {
		t.Fatalf("subtree word count = %d, want 11", got)
	}
	if got := book.SubtreeWordCount(1); got != 6 {
		t.Fatalf("child subtree word count = %d, want 6", got)
	}
	if got := book.Sections[3].WordCount(); got != 1 {
		t.Fatalf("sibling word count = %d, want 1", got)
	}
}

func TestListeningMinutesUsesAssumedSpeed(t *testing.T) {
	section := Section{Blocks: []Block{{Text: strings.Repeat("word ", WordsPerMinute)}}}
	if got := section.ListeningMinutes(); got != 1 {
		t.Fatalf("listening minutes = %v, want 1", got)
	}
}
