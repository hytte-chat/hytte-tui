package render

import (
	"strings"
	"unicode/utf8"
)

// SanitizeText strips terminal control sequences from untrusted multi-line
// text (message bodies, poll questions, server strings) before it reaches the
// terminal. It removes complete CSI, OSC, DCS, SOS, PM, APC and two-byte ESC
// sequences (7-bit and 8-bit C1 introducers), then any remaining C0/C1
// control characters, DEL, invalid UTF-8 and Unicode bidi override/isolate
// marks. Newlines and tabs are kept.
func SanitizeText(s string) string { return sanitize(s, true) }

// SanitizeInline is SanitizeText for single-line contexts (names, topics,
// filenames, flashes): newlines and tabs become spaces and runs of
// whitespace collapse to a single space.
func SanitizeInline(s string) string {
	return strings.Join(strings.Fields(sanitize(s, false)), " ")
}

func isBidiControl(r rune) bool {
	switch {
	case r >= 0x202A && r <= 0x202E, // LRE, RLE, PDF, LRO, RLO
		r >= 0x2066 && r <= 0x2069, // LRI, RLI, FSI, PDI
		r == 0x200E, r == 0x200F,   // LRM, RLM
		r == 0x061C: // ALM
		return true
	}
	return false
}

// needsSanitize is a fast check so the common case allocates nothing.
func needsSanitize(s string, multiline bool) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c < 0x20 {
			if multiline && (c == '\n' || c == '\t') {
				continue
			}
			return true
		}
		if c == 0x7f || c >= 0x80 {
			// Non-ASCII: check runes properly below.
			goto slow
		}
	}
	return false
slow:
	for _, r := range s {
		if r == utf8.RuneError || r < 0x20 && !(multiline && (r == '\n' || r == '\t')) ||
			r == 0x7f || (r >= 0x80 && r <= 0x9f) || isBidiControl(r) {
			return true
		}
	}
	return false
}

func sanitize(s string, multiline bool) string {
	if !needsSanitize(s, multiline) {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	rs := []rune(strings.ToValidUTF8(s, ""))
	for i := 0; i < len(rs); i++ {
		r := rs[i]
		switch {
		case r == 0x1b: // ESC
			i = skipEscape(rs, i)
			continue
		case r == 0x9b: // 8-bit CSI
			i = skipCSI(rs, i+1)
			continue
		case r == 0x9d, r == 0x90, r == 0x98, r == 0x9e, r == 0x9f: // 8-bit OSC, DCS, SOS, PM, APC
			i = skipString(rs, i+1)
			continue
		case r == '\n' || r == '\t' || r == '\r':
			if multiline && r != '\r' {
				b.WriteRune(r)
			} else if !multiline {
				b.WriteByte(' ')
			}
			continue
		case r < 0x20, r == 0x7f, r >= 0x80 && r <= 0x9f, isBidiControl(r):
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

// skipEscape returns the index of the last rune of the escape sequence that
// starts with ESC at rs[i].
func skipEscape(rs []rune, i int) int {
	if i+1 >= len(rs) {
		return i
	}
	switch rs[i+1] {
	case '[':
		return skipCSI(rs, i+2)
	case ']', 'P', 'X', '^', '_':
		return skipString(rs, i+2)
	}
	// Two-byte (or nF: intermediates 0x20–0x2F then a final byte) escape.
	j := i + 1
	for j < len(rs) && rs[j] >= 0x20 && rs[j] <= 0x2f {
		j++
	}
	if j < len(rs) && rs[j] >= 0x30 && rs[j] <= 0x7e {
		return j
	}
	return j - 1
}

// skipCSI skips parameter/intermediate bytes and the final byte of a CSI
// sequence whose body starts at rs[j]; it returns the index of the final byte.
func skipCSI(rs []rune, j int) int {
	for j < len(rs) {
		r := rs[j]
		if r >= 0x40 && r <= 0x7e {
			return j
		}
		if r < 0x20 || r > 0x7e {
			// Malformed: stop before the offending rune so it is
			// filtered on its own.
			return j - 1
		}
		j++
	}
	return len(rs) - 1
}

// skipString skips an OSC/DCS/SOS/PM/APC string body starting at rs[j],
// terminated by BEL, ST (ESC \) or 8-bit ST (0x9c). Unterminated strings run
// to the end of input.
func skipString(rs []rune, j int) int {
	for j < len(rs) {
		switch rs[j] {
		case 0x07, 0x9c:
			return j
		case 0x1b:
			if j+1 < len(rs) && rs[j+1] == '\\' {
				return j + 1
			}
			// Another ESC: end the string here and let it be parsed.
			return j - 1
		}
		j++
	}
	return len(rs) - 1
}
