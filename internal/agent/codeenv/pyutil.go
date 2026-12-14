package codeenv

import (
	"math"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Small reimplementations of the Python builtins the episode code relies on.
// Each one follows CPython's definition, not Go's nearest equivalent, because
// the two differ at the edges (which characters count as whitespace, which
// line breaks splitlines honours, how json.dumps escapes text).

// pyIsSpace reports whether str.isspace() is true for r. CPython counts the
// characters with bidirectional class WS, B or S, or category Zs. Go's
// unicode.IsSpace misses U+001C..U+001F, which Python treats as whitespace.
func pyIsSpace(r rune) bool {
	if r >= 0x1c && r <= 0x1f {
		return true
	}
	return unicode.IsSpace(r)
}

// pyStrip is str.strip() with no arguments.
func pyStrip(s string) string { return strings.TrimFunc(s, pyIsSpace) }

// pyStripChars is str.strip(chars) for an ASCII set.
func pyStripChars(s, chars string) string { return strings.Trim(s, chars) }

// pySpaceClass is a regexp character class equal to Python's `\s` on str
// patterns (Go's `\s` is ASCII-only and lacks \v).
const pySpaceClass = `[\t\n\v\f\r \x1c-\x1f\x{85}\x{a0}\x{1680}\x{2000}-\x{200a}\x{2028}\x{2029}\x{202f}\x{205f}\x{3000}]`

// pySplitlines is str.splitlines() (no keepends). It splits on \n, \r,
// \r\n, \v, \f, \x1c, \x1d, \x1e, \x85, U+2028 and U+2029.
func pySplitlines(s string) []string {
	var out []string
	start := 0
	for i := 0; i < len(s); {
		r, size := utf8.DecodeRuneInString(s[i:])
		brk := false
		switch r {
		case '\n', '\v', '\f', 0x1c, 0x1d, 0x1e, 0x85, 0x2028, 0x2029:
			brk = true
		case '\r':
			brk = true
			if i+1 < len(s) && s[i+1] == '\n' {
				out = append(out, s[start:i])
				i += 2
				start = i
				continue
			}
		}
		if brk {
			out = append(out, s[start:i])
			i += size
			start = i
			continue
		}
		i += size
	}
	if start < len(s) {
		out = append(out, s[start:])
	}
	return out
}

// pyRuneLen is len(str): the number of code points.
func pyRuneLen(s string) int { return utf8.RuneCountInString(s) }

// pyPrefix is s[:n] in code points.
func pyPrefix(s string, n int) string {
	if n <= 0 {
		return ""
	}
	i := 0
	for j := range s {
		if i == n {
			return s[:j]
		}
		i++
	}
	return s
}

// pyJSONString appends s as json.dumps would write it with the defaults
// (ensure_ascii=True): everything outside printable ASCII (' '..'~'), DEL
// included, becomes a \uXXXX escape with lowercase hex, and astral
// characters become surrogate pairs.
func pyJSONString(b *strings.Builder, s string) {
	const hex = "0123456789abcdef"
	u := func(c rune) {
		b.WriteString(`\u`)
		b.WriteByte(hex[(c>>12)&0xf])
		b.WriteByte(hex[(c>>8)&0xf])
		b.WriteByte(hex[(c>>4)&0xf])
		b.WriteByte(hex[c&0xf])
	}
	b.WriteByte('"')
	for _, r := range s {
		switch r {
		case '"':
			b.WriteString(`\"`)
		case '\\':
			b.WriteString(`\\`)
		case '\n':
			b.WriteString(`\n`)
		case '\r':
			b.WriteString(`\r`)
		case '\t':
			b.WriteString(`\t`)
		case '\b':
			b.WriteString(`\b`)
		case '\f':
			b.WriteString(`\f`)
		default:
			switch {
			case r < 0x20:
				u(r)
			case r < 0x7f:
				b.WriteRune(r)
			case r >= 0x10000:
				r -= 0x10000
				u(0xd800 | (r>>10)&0x3ff)
				u(0xdc00 | r&0x3ff)
			default:
				u(r)
			}
		}
	}
	b.WriteByte('"')
}

// pyFloatRepr is repr(float), which json.dumps uses for floats: the shortest
// round-tripping digits, fixed notation for exponents in [-4, 16), scientific
// otherwise, and always a ".0" on integral values in fixed notation.
func pyFloatRepr(f float64) string {
	switch {
	case math.IsNaN(f):
		return "NaN"
	case math.IsInf(f, 1):
		return "Infinity"
	case math.IsInf(f, -1):
		return "-Infinity"
	}
	if f == 0 {
		if math.Signbit(f) {
			return "-0.0"
		}
		return "0.0"
	}
	e := strconv.FormatFloat(f, 'e', -1, 64) // e.g. "-1.25e+02"
	sign := ""
	if e[0] == '-' {
		sign, e = "-", e[1:]
	}
	mant, expS, _ := strings.Cut(e, "e")
	exp, _ := strconv.Atoi(expS)
	digits := strings.Replace(mant, ".", "", 1)
	if exp >= -4 && exp < 16 {
		var s string
		if exp >= 0 {
			if len(digits) <= exp+1 {
				s = digits + strings.Repeat("0", exp+1-len(digits)) + ".0"
			} else {
				s = digits[:exp+1] + "." + digits[exp+1:]
			}
		} else {
			s = "0." + strings.Repeat("0", -exp-1) + digits
		}
		return sign + s
	}
	m := digits[:1]
	if len(digits) > 1 {
		m += "." + digits[1:]
	}
	es := "+"
	if exp < 0 {
		es, exp = "-", -exp
	}
	x := strconv.Itoa(exp)
	if len(x) < 2 {
		x = "0" + x
	}
	return sign + m + "e" + es + x
}
