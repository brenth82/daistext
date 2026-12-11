package daisy

import "strings"

// WordsPerMinute is the assumed listening speed for section length estimates.
const WordsPerMinute = 160

// WordCount counts the words in the section's own blocks only. Child
// sections own their blocks separately, so they are not included here.
func (s Section) WordCount() int {
	words := 0
	for _, block := range s.Blocks {
		words += len(strings.Fields(block.Text))
	}
	return words
}

// ListeningMinutes estimates how long the section's own blocks take to hear
// at WordsPerMinute.
func (s Section) ListeningMinutes() float64 {
	return float64(s.WordCount()) / WordsPerMinute
}

// SubtreeWordCount counts the words in a section and all of its descendant
// sections, identified by their greater depth in reading order.
func (b *Book) SubtreeWordCount(index int) int {
	words := b.Sections[index].WordCount()
	for _, section := range b.Sections[index+1:] {
		if section.Depth <= b.Sections[index].Depth {
			break
		}
		words += section.WordCount()
	}
	return words
}

// SubtreeListeningMinutes estimates how long a section and its descendants
// take to hear at WordsPerMinute.
func (b *Book) SubtreeListeningMinutes(index int) float64 {
	return float64(b.SubtreeWordCount(index)) / WordsPerMinute
}
