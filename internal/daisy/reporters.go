package daisy

import (
	"regexp"
	"strings"
)

var (
	reporterEmail  = regexp.MustCompile(`(?i)\b[a-z0-9._%+\-]+@[a-z0-9.\-]+\.[a-z]{2,}\b`)
	reporterHandle = regexp.MustCompile(`(?:^|\s)@[a-zA-Z0-9_]+\b`)
	reporterPhone  = regexp.MustCompile(`(?:\+?1[-. ]?)?(?:\([0-9]{3}\)[-. ]?|[0-9]{3}[-. ])[0-9]{3}[-. ][0-9]{4}\b`)
	reporterName   = regexp.MustCompile(`^[\p{Lu}][\p{L}.'’\-]+(?: [\p{Lu}][\p{L}.'’\-]+){1,3}$`)
	// A name is one to four capitalized words, matching reporterName.
	reporterBio = regexp.MustCompile(`^[\p{Lu}][\p{L}.'’\-]+(?: [\p{Lu}][\p{L}.'’\-]+){1,3} (?i:is (?:an? |the )(?:[\p{L}\-]+ ){0,5}(?:reporter|columnist|journalist|correspondent|writer|editor|photographer|producer|contributor) (?:for|at|with) )`)
	// "Jane Example covers city hall for the Daily Example."
	reporterCovers = regexp.MustCompile(`^[\p{Lu}][\p{L}.'’\-]+(?: [\p{Lu}][\p{L}.'’\-]+){1,3} (?i:covers|reports on|writes about) .{1,100}? (?i:for|at|with) (?:the )?[\p{Lu}]`)
	// "Jane Example contributed to this report." / "Jane Example and John Sample contributed reporting."
	reporterContributed = regexp.MustCompile(`^[\p{Lu}][\p{L}.'’\-]+(?: [\p{Lu}][\p{L}.'’\-]+){1,3}(?: (?i:and) [\p{Lu}][\p{L}.'’\-]+(?: [\p{Lu}][\p{L}.'’\-]+){1,3})? (?i:contributed) (?:(?i:to this) (?:(?i:report|story|article))|(?i:reporting))\.?$`)
	// "Contact Jane Example at ...", "Reach her at ...", "Email us at ..."
	reporterContact = regexp.MustCompile(`^(?i:contact|reach|call|email|write to) (?:[\p{Lu}][\p{L}.'’\-]+(?: [\p{Lu}][\p{L}.'’\-]+){1,3}|(?i:her|him|them|us|the reporter|the newsroom)) (?i:at) `)
	// "Jane Example can be reached at ..." / "She may be reached at ..."
	reporterReached = regexp.MustCompile(`(?i)(?:can|may) be reached at `)
	// "Follow Jane Example on X" / "Follow her on Facebook" / "Follow @jane on ..."
	reporterFollow = regexp.MustCompile(`^(?i:follow) (?:[\p{Lu}][\p{L}.'’\-]+(?: [\p{Lu}][\p{L}.'’\-]+){1,3}|(?i:her|him|them|us)|@[\p{L}\p{N}_]+) (?i:on) (?:(?i:x|twitter|facebook|instagram|bluesky|mastodon|threads|tiktok|youtube))\b`)
	// "Send news tips to ..." / "News tips can be sent to ..."
	reporterTips = regexp.MustCompile(`(?i)^(send (?:news )?tips to|(?:news )?tips can be sent to) `)
)

// SectionBlocks supplies the same text to preview and export.
func (b *Book) SectionBlocks(index int, skipReporterDetails bool) []Block {
	section := b.Sections[index]
	if !skipReporterDetails || !b.Newspaper || !section.article {
		return section.Blocks
	}
	return withoutReporterFooter(section.Blocks)
}

func withoutReporterFooter(blocks []Block) []Block {
	end := len(blocks)
	if end > 0 && blocks[end-1].Level == 0 {
		// NEWSLINE may append a short category marker after the reporter footer.
		label, found := strings.CutSuffix(blocks[end-1].Text, " .")
		if found && len(label) <= 30 {
			end--
		}
	}

	start := end
	for start > 0 && end-start < 4 && blocks[start-1].Level == 0 && isReporterFooter(blocks[start-1].Text) {
		start--
	}
	// Some articles use a separate name and role, optionally followed by
	// an uppercase publication affiliation.
	roleEnd := start
	if roleEnd > 0 {
		text := blocks[roleEnd-1].Text
		if blocks[roleEnd-1].Level == 0 && len(text) <= 70 && text == strings.ToUpper(text) &&
			(strings.Contains(text, " NETWORK") || strings.Contains(text, " NEWSROOM")) {
			roleEnd--
		}
	}
	if roleEnd >= 2 && blocks[roleEnd-1].Level == 0 && blocks[roleEnd-2].Level == 0 {
		role := strings.ToLower(strings.TrimSuffix(blocks[roleEnd-1].Text, "."))
		switch role {
		case "guest columnist", "staff reporter", "staff writer", "columnist", "correspondent":
			if reporterName.MatchString(blocks[roleEnd-2].Text) {
				start = roleEnd - 2
			}
		}
	}
	if start == end {
		return blocks
	}
	result := append([]Block(nil), blocks[:start]...)
	return append(result, blocks[end:]...)
}

func isReporterFooter(text string) bool {
	if len(text) > 500 {
		return false
	}
	// Credit lines that are the whole block, optionally dashed or punctuated.
	switch strings.Trim(strings.ToLower(text), " .—–-") {
	case "staff reports", "staff report", "from staff reports",
		"compiled from staff reports", "wire reports", "from wire reports":
		return true
	}
	if reporterBio.MatchString(text) || reporterCovers.MatchString(text) ||
		reporterContributed.MatchString(text) {
		return true
	}
	hasContact := reporterEmail.MatchString(text) || reporterPhone.MatchString(text)
	if hasContact && (reporterContact.MatchString(text) || reporterReached.MatchString(text) ||
		reporterTips.MatchString(text)) {
		return true
	}
	lower := strings.ToLower(text)
	if strings.HasPrefix(lower, "email ") && reporterEmail.MatchString(text) {
		return true
	}
	if reporterFollow.MatchString(text) ||
		(strings.HasPrefix(lower, "follow ") && reporterHandle.MatchString(text) &&
			!strings.HasPrefix(lower, "follow the ")) {
		return true
	}
	// A short name-and-contact line, such as "Jane Example, jane@example.com"
	// or "Jane Example | @janeexample".
	if len(text) <= 120 && (hasContact || reporterHandle.MatchString(text)) {
		if name, _, found := strings.Cut(text, ","); found && reporterName.MatchString(strings.TrimSpace(name)) {
			return true
		}
		if name, _, found := strings.Cut(text, "|"); found && reporterName.MatchString(strings.TrimSpace(name)) {
			return true
		}
	}
	// A block that is only an email address or phone number.
	trimmed := strings.Trim(text, " .")
	return reporterEmail.MatchString(trimmed) && len(trimmed) <= 60 && !strings.Contains(trimmed, " ") ||
		reporterPhone.MatchString(trimmed) && len(trimmed) <= 20
}
