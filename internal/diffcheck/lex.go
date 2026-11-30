package diffcheck

import (
	"path"
	"strings"
	"unicode"
)

// A small lexer for the lines of a diff: enough of Go, JavaScript and
// TypeScript, and Python to tell code from what only looks like it, so a
// skip or a focus quoted in a string, written in a comment, or matched by a
// regex isn't taken for one, and one after a comment closes is.
//
// Each line is scanned into two views: code, with string, regex and comment
// contents taken out (what the skip, focus and assertion checks read), and
// kept, with literals taken out but comments left (what the suppression
// check reads: //nolint lives in a comment). A template literal's ${…}
// expressions run, so they stay in both. What carries from one line to the
// next (a block comment, a Go raw string, a template literal still open) is
// lexState, which Parse threads through each hunk's lines, one per side.

type lang int

const (
	langOther lang = iota
	langGo
	langJS
	langPy
)

func langOf(p string) lang {
	switch path.Ext(p) {
	case ".go":
		return langGo
	case ".js", ".jsx", ".mjs", ".cjs", ".ts", ".tsx", ".mts", ".cts":
		return langJS
	case ".py":
		return langPy
	}
	return langOther
}

// lexState is what a line leaves open for the next.
type lexState struct {
	block bool // inside a /* */ comment
	raw   bool // inside a Go raw string, or a JavaScript template literal
}

// lexed is a line's two views, and whether it starts inside a literal (no
// declaration can be read from it).
type lexed struct {
	code, kept string
	inLiteral  bool
}

// lexLine scans one line of a file in lg, starting in st.
func lexLine(lg lang, line string, st lexState) (lexed, lexState) {
	out := lexed{inLiteral: st.raw}
	s := &scanner{lg: lg, line: line, st: st}
	switch lg {
	case langOther:
		return lexed{code: line, kept: line}, lexState{}
	}
	s.run(false)
	out.code, out.kept = s.code.String(), s.kept.String()
	return out, s.st
}

type scanner struct {
	lg         lang
	line       string
	i          int
	st         lexState
	code, kept strings.Builder
	// For JavaScript's regex-or-division: whether the last token was a
	// value (a / after one divides), the open parentheses and whether each
	// belongs to a control statement (after whose ) an expression starts),
	// and whether the last word was one.
	value   bool
	parens  []bool
	control bool
}

func (s *scanner) both(t string) { s.code.WriteString(t); s.kept.WriteString(t) }

// literal stands for a string, regex or literal's text in both views.
func (s *scanner) literal() { s.both(`""`) }

// comment keeps text in the kept view only.
func (s *scanner) comment(t string) { s.kept.WriteString(t); s.code.WriteByte(' ') }

// run scans from s.i; with stopAtBrace, it stops at the } that closes a
// template literal's ${ and answers whether it found it.
func (s *scanner) run(stopAtBrace bool) bool {
	line := s.line
	if s.st.block {
		j := strings.Index(line[s.i:], "*/")
		if j < 0 {
			s.comment(line[s.i:])
			s.i = len(line)
			return false
		}
		s.comment(line[s.i : s.i+j+2])
		s.i += j + 2
		s.st.block = false
	}
	if s.st.raw {
		if !s.closeRaw() {
			return false
		}
	}
	depth := 0
	for s.i < len(line) {
		c := line[s.i]
		next := byte(0)
		if s.i+1 < len(line) {
			next = line[s.i+1]
		}
		switch {
		case c == ' ' || c == '\t':
			s.both(string(c))
			s.i++
		case s.lg == langPy && c == '#', s.lg != langPy && c == '/' && next == '/':
			s.comment(line[s.i:])
			s.i = len(line)
		case s.lg != langPy && c == '/' && next == '*':
			j := strings.Index(line[s.i+2:], "*/")
			if j < 0 {
				s.comment(line[s.i:])
				s.i = len(line)
				s.st.block = true
				return false
			}
			s.comment(line[s.i : s.i+2+j+2])
			s.i += 2 + j + 2
		case c == '"' || c == '\'':
			end := quoteEnd(line, s.i)
			s.literal()
			s.value = true
			if end < 0 {
				s.i = len(line) // unclosed (a Python triple quote, say): the rest is text
				return false
			}
			s.i = end + 1
		case c == '`' && s.lg == langGo:
			s.i++
			s.st.raw = true
			if !s.closeRaw() {
				return false
			}
		case c == '`' && s.lg == langJS:
			s.i++
			s.st.raw = true
			if !s.template() {
				return false
			}
		case c == '/' && s.lg == langJS && !s.value:
			if end := regexEnd(line, s.i); end > 0 {
				s.literal()
				s.value = true
				s.i = end + 1
				continue
			}
			s.both("/")
			s.i++
		case isWordByte(c):
			j := s.i
			for j < len(line) && isWordByte(line[j]) {
				j++
			}
			word := line[s.i:j]
			s.both(word)
			s.i = j
			s.control = false
			switch {
			case word == "if" || word == "while" || word == "for" || word == "with":
				s.control, s.value = true, false
			case exprKeyword[word]:
				s.value = false
			default:
				s.value = true
			}
		case c == '(':
			s.parens = append(s.parens, s.control)
			s.control, s.value = false, false
			s.both("(")
			s.i++
		case c == ')':
			wasControl := false
			if n := len(s.parens); n > 0 {
				wasControl, s.parens = s.parens[n-1], s.parens[:n-1]
			}
			s.value = !wasControl // after if (…), an expression starts
			s.both(")")
			s.i++
		case c == '{':
			depth++
			s.value = false
			s.both("{")
			s.i++
		case c == '}':
			if stopAtBrace && depth == 0 {
				return true
			}
			depth--
			s.value = false
			s.both("}")
			s.i++
		case c == ']':
			s.value = true
			s.both("]")
			s.i++
		default:
			s.value = false
			s.both(string(c))
			s.i++
		}
	}
	return !stopAtBrace
}

// closeRaw reads to the end of a Go raw string, or of the text of a
// template literal continued from an earlier line, and answers whether it
// closed on this line.
func (s *scanner) closeRaw() bool {
	if s.lg == langJS {
		return s.template()
	}
	j := strings.IndexByte(s.line[s.i:], '`')
	s.literal()
	if j < 0 {
		s.i = len(s.line)
		return false
	}
	s.i += j + 1
	s.st.raw = false
	s.value = true
	return true
}

// template reads a template literal's text from s.i, keeping its ${…}
// expressions, and answers whether it closed on this line.
func (s *scanner) template() bool {
	line := s.line
	s.literal()
	for s.i < len(line) {
		switch {
		case line[s.i] == '\\':
			s.i += 2
		case line[s.i] == '`':
			s.i++
			s.st.raw = false
			s.value = true
			return true
		case line[s.i] == '$' && s.i+1 < len(line) && line[s.i+1] == '{':
			sub := &scanner{lg: langJS, line: line, i: s.i + 2}
			closed := sub.run(true)
			s.code.WriteString(" " + sub.code.String() + " ")
			s.kept.WriteString(" " + sub.kept.String() + " ")
			if !closed {
				s.i = len(line)
				return false
			}
			s.i = sub.i + 1
		default:
			s.i++
		}
	}
	return false
}

// quoteEnd is the index of the quote closing the one at line[start], escapes
// read through, or -1.
func quoteEnd(line string, start int) int {
	q := line[start]
	for k := start + 1; k < len(line); k++ {
		switch line[k] {
		case '\\':
			k++
		case q:
			return k
		}
	}
	return -1
}

// regexEnd is the index of the / that closes the regex literal opening at
// line[start], escapes and character classes ([/'"}]) read through, or -1
// when it doesn't close on this line.
func regexEnd(line string, start int) int {
	inClass := false
	for k := start + 1; k < len(line); k++ {
		switch c := line[k]; {
		case c == '\\':
			k++
		case inClass:
			inClass = c != ']'
		case c == '[':
			inClass = true
		case c == '/':
			return k
		}
	}
	return -1
}

func isWordByte(c byte) bool {
	return c == '_' || c == '$' || c >= 0x80 || unicode.IsLetter(rune(c)) || unicode.IsDigit(rune(c))
}

// exprKeyword is the JavaScript keywords an expression follows: a / after
// one starts a regex (return /x/.test(s)), unlike after a name.
var exprKeyword = map[string]bool{
	"return": true, "typeof": true, "instanceof": true, "in": true, "of": true, "new": true, "delete": true,
	"void": true, "throw": true, "case": true, "do": true, "else": true, "yield": true, "await": true,
}

// blockEnd is where the code of a line starting in st begins: past the */
// closing the block comment it starts inside, 0 otherwise.
func blockEnd(st lexState, line string) int {
	if st.block {
		if i := strings.Index(line, "*/"); i >= 0 {
			return i + 2
		}
		return len(line)
	}
	return 0
}
