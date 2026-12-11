package daisy

import (
	"reflect"
	"strings"
	"testing"
)

func TestReporterCleanupOnNewspaperArticles(t *testing.T) {
	for _, newspaper := range []bool{false, true} {
		files := synthetic()
		files["book.ncx"] = strings.Replace(files["book.ncx"], "<navPoint><navLabel><text>First", `<navPoint class="article"><navLabel><text>First`, 1)
		files["book.xml"] = strings.Replace(files["book.xml"], "Alpha &amp; omega.</p>",
			`Alpha &amp; omega.</p><p id="correction">Correction: The original article misstated the date.</p><p id="bio">Jane Example is a staff reporter for The Daily Example. She can be reached at jane@example.com.</p><p id="label">Local .</p>`, 1)
		files["book.smil"] = strings.Replace(files["book.smil"], `<par id="two">`, `<par><text src="book.xml#correction"/></par><par><text src="book.xml#bio"/></par><par><text src="book.xml#label"/></par><par id="two">`, 1)
		if newspaper {
			files["book.xml"] = strings.Replace(files["book.xml"], "<dtbook>", `<dtbook><head><meta name="Publication.Type" content="Newspaper"/></head>`, 1)
		}
		book, err := Open(fixture(t, files))
		if err != nil {
			t.Fatal(err)
		}
		original, err := book.Selected([]int{1})
		if err != nil {
			t.Fatal(err)
		}
		cleaned, err := book.SelectedForExport([]int{1}, true)
		if err != nil {
			t.Fatal(err)
		}
		want := original
		if newspaper {
			want = []Block{{"First", 2}, {"Alpha & omega.", 0}, {"Correction: The original article misstated the date.", 0}, {"Local .", 0}}
		}
		if !reflect.DeepEqual(cleaned, want) || !reflect.DeepEqual(cleaned, book.SectionBlocks(1, true)) {
			t.Fatalf("newspaper=%v: got %+v, want %+v", newspaper, cleaned, want)
		}
		if !reflect.DeepEqual(original, book.SectionBlocks(1, false)) {
			t.Fatal("cleanup changed the original section")
		}
	}
}

func TestReporterCleanupOnlyRemovesTrailingDetails(t *testing.T) {
	blocks := []Block{
		{"Contact Jane Example at jane@example.com.", 0},
		{"The story continues here.", 0},
		{"Jane Example", 0},
		{"Guest columnist", 0},
		{"DAILY EXAMPLE NETWORK", 0},
		{"Local .", 0},
	}
	want := []Block{blocks[0], blocks[1], blocks[5]}
	if got := withoutReporterFooter(blocks); !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v, want %+v", got, want)
	}
}

func TestReporterFooterPatterns(t *testing.T) {
	strip := []string{
		"Jane Example is a staff writer for The Daily Example. She covers city hall.",
		"Jane Example covers city hall for the Daily Example.",
		"Jane Example reports on schools and housing for The Daily Example.",
		"Jane Example writes about disability issues at the Daily Example.",
		"Contact Jane Example at jane@example.com or 920-555-0100.",
		"Reach Jane Example at 920-555-0100.",
		"Call Jane Example at (920) 555-0100 with tips.",
		"Jane Example can be reached at jane@example.com.",
		"She may be reached at 920-555-0100.",
		"Send news tips to tips@example.com.",
		"Follow Jane Example on Facebook for updates.",
		"Follow her on X at @janeexample.",
		"Follow @janeexample for school board coverage.",
		"Jane Example, jane@example.com",
		"Jane Example | @janeexample",
		"jane@example.com",
		"Jane Example contributed to this report.",
		"Jane Example and John Sample contributed reporting.",
		"Staff reports",
		"— Compiled from staff reports.",
		"From wire reports",
	}
	for _, footer := range strip {
		blocks := []Block{{"The story ends here.", 0}, {footer, 0}}
		if got := withoutReporterFooter(blocks); len(got) != 1 {
			t.Errorf("footer %q was not stripped: %+v", footer, got)
		}
	}

	keep := []string{
		"Jane Example covers the city council meetings every Tuesday.",
		"Jane Example is a nurse for the county clinic.",
		"Residents can contact the city clerk at clerk@example.org about permits.",
		"The mayor said residents should call 920-555-0100 to report potholes.",
		"Follow the trail markers to the overlook, the guide said.",
		"The memo was sent to jane@example.com on Monday.",
		"Staff members reported that the building had reopened.",
		"The committee contributed to this report on housing.",
		"Jane Example joined the council in 2019 and now leads it.",
		"Tickets cost $10. Contact the box office for group rates.",
	}
	for _, body := range keep {
		blocks := []Block{{"The story ends here.", 0}, {body, 0}}
		if got := withoutReporterFooter(blocks); len(got) != 2 {
			t.Errorf("body text %q was stripped: %+v", body, got)
		}
	}
}
