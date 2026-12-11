package speech

import "testing"

func TestNormalize(t *testing.T) {
	cases := []struct {
		name, input, want string
	}{
		{"punctuation", "“ＦＯＲＥＷＯＲＤ” — soft\u00adhyphen!! Wait …", `"Foreword", softhyphen! Wait...`},
		{"addresses", "See https://example.org/news. Email first.last+3@ex-ample.org or @news; #Updates!", "See link. Email first dot last plus three at ex dash ample dot org or at news; Updates!"},
		{"abbreviations", "Dr. Lee & Prof. Fox wrote FAQ w/o notes, e.g. ASAP.", "Doctor Lee and Professor Fox wrote F A Q without notes, for example as soon as possible."},
		{"headings and acronyms", "CHAPTER XVIII: NASA, NFB, HTML AND PDF", "Chapter eighteenth: NASA, N F B, H T M L AND P D F"},
		{"phone", "Call +1 (312) 555-0102.", "Call plus one, three, one, two, five, five, five, zero, one, zero, two."},
		{"fractions", "1/2, 3/4, 2/7, 2½, and 3/0.", "one half, three quarters, two sevenths, two and one half, and 3/0."},
		{"units", "1 m/s, 12km/h, 0.5 μs, 5–7%, 1 ft and 86℉.", "one meter per second, twelve kilometers per hour, zero point five microseconds, five to seven percent, one foot and eighty-six degrees Fahrenheit."},
		{"currency", "$1.50, $0.02, £0.01, €1,234.05 and −¥5.", "one dollar and fifty cents, two cents, one penny, one thousand, two hundred and thirty-four euros and five cents and minus five yen."},
		{"numbers", "-12.30, 004, 21st, 40th, 5–7 and 2,345.", "minus twelve point three zero, zero zero four, twenty-first, fortieth, five to seven and two thousand, three hundred and forty-five."},
		{"dates", "Jan. 2, 2026, 11/23/2026, May 1st and 2024-02-29.", "January second, twenty twenty-six, November twenty-third, twenty twenty-six, May first and February twenty-ninth, twenty twenty-four."},
		{"scale currency", "The project costs $5 million, up from $1.5 million and $250 thousand. Grants totaled €2 billion and £3.25 trillion.", "The project costs five million dollars, up from one point five million dollars and two hundred and fifty thousand dollars. Grants totaled two billion euros and three point two five trillion pounds."},
		{"years", "In 2026 the hall opened, years after it was built in 1905. Since 2019, by 2030, from 2024 to 2026, between 1998 and 2001, the 2024-2026 seasons and January 2027. The mill closed in 2000 and reopened in 1900.", "In twenty twenty-six the hall opened, years after it was built in nineteen oh five. Since twenty nineteen, by twenty thirty, from twenty twenty-four to twenty twenty-six, between nineteen ninety-eight and two thousand one, the twenty twenty-four to twenty twenty-six seasons and January twenty twenty-seven. The mill closed in two thousand and reopened in nineteen hundred."},
		{"year quantities stay quantities", "Some 2,026 people attended and 2026 people signed the petition. The room holds 1905 chairs.", "Some two thousand and twenty-six people attended and two thousand and twenty-six people signed the petition. The room holds one thousand, nine hundred and five chairs."},
		{"times", "At 7:05 p.m., 9 am, 12:00 or 16:30.", "At seven oh five PM, nine o'clock AM, twelve o'clock or sixteen thirty."},
		{"homographs", "I have read it. Tear apart the box. Wind the clock. Minute details. Live music and bass guitar.", "I have red it. Tare apart the box. Wynd the clock. Mynoot details. Lyve music and base guitar."},
		{"ambiguity", "Read about a tear, high wind, a minute, live fish and sea bass. There were 5 in the room.", "Read about a tear, high wind, a minute, live fish and sea bass. There were five in the room."},
		{"nonmatches", "ÉPDF, H2O, v1.2.3, 1.2.3, 15:99, 02/30/2026 and March 99.", "ÉPDF, H2O, v1.2.3, 1.2.3, 15:99, 02/30/2026 and March 99."},
		{"literal markup and breaks", "2 < 3\n\nUse <tag> and [text].", "two < three\n\nUse <tag> and [text]."},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := Normalize(tc.input); got != tc.want {
				t.Fatalf("Normalize(%q) = %q, want %q", tc.input, got, tc.want)
			}
		})
	}
}

func TestSupportsLanguage(t *testing.T) {
	for _, tag := range []string{"", "en", "eng", "en-US", "en_GB", "English"} {
		if !SupportsLanguage(tag) {
			t.Errorf("should support %q", tag)
		}
	}
	for _, tag := range []string{"fr", "es-MX", "und", "invalid"} {
		if SupportsLanguage(tag) {
			t.Errorf("should skip %q", tag)
		}
	}
}
