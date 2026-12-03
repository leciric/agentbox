package diffcheck

import (
	"path"
	"slices"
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
// next (a block comment, a Go raw string, a Python triple-quoted string, a
// template literal or its ${…} still open, and where JavaScript's last token
// leaves a /) is lexState, which Parse threads through each hunk's lines, one
// per side.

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

// lexState is what a line leaves open for the next: a comment or a literal
// still open, and for JavaScript the context a / is read in.
type lexState struct {
	block   bool   // inside a /* */ comment
	raw     bool   // inside a Go raw string
	pyQuote string // inside a Python triple-quoted string: its delimiter
	// frames is JavaScript's open template literals, innermost last: -1 for
	// a template's text, n >= 0 for the code of one of its ${…}, n braces
	// deep inside it.
	frames []int
	// For JavaScript's regex-or-division: whether the last token was a value
	// (a / after one divides), whether the last word began a control
	// statement (after whose ) an expression starts), and the open
	// parentheses, each marked when it is a control statement's.
	value, control bool
	parens         []bool
}

// lexed is a line's two views, and whether it starts inside a literal (no
// declaration can be read from it).
type lexed struct {
	code, kept string
	inLiteral  bool
}

// lexLine scans one line of a file in lg, starting in st.
func lexLine(lg lang, line string, st lexState) (lexed, lexState) {
	if lg == langOther {
		return lexed{code: line, kept: line}, lexState{}
	}
	st.frames, st.parens = slices.Clone(st.frames), slices.Clone(st.parens) // the caller's stay as they were
	s := &scanner{lg: lg, line: line, st: st}
	out := lexed{inLiteral: st.raw || st.pyQuote != "" || s.inTemplate()}
	s.run()
	out.code, out.kept = s.code.String(), s.kept.String()
	return out, s.st
}

type scanner struct {
	lg         lang
	line       string
	i          int
	st         lexState
	code, kept strings.Builder
}

func (s *scanner) both(t string) { s.code.WriteString(t); s.kept.WriteString(t) }

// literal stands for a string, regex or literal's text in both views.
func (s *scanner) literal() { s.both(`""`) }

// comment keeps text in the kept view only.
func (s *scanner) comment(t string) { s.kept.WriteString(t); s.code.WriteByte(' ') }

// inTemplate says whether the scanner is in a template literal's text.
func (s *scanner) inTemplate() bool {
	n := len(s.st.frames)
	return n > 0 && s.st.frames[n-1] < 0
}

// inInterpolation says whether the scanner is in the code of a ${…}.
func (s *scanner) inInterpolation() bool {
	n := len(s.st.frames)
	return n > 0 && s.st.frames[n-1] >= 0
}

// run scans the line from what the last one left open.
func (s *scanner) run() {
	line := s.line
	switch {
	case s.st.block:
		j := strings.Index(line, "*/")
		if j < 0 {
			s.comment(line)
			return
		}
		s.comment(line[:j+2])
		s.i = j + 2
		s.st.block = false
	case s.st.raw:
		if !s.closeRaw() {
			return
		}
	case s.st.pyQuote != "":
		if !s.closeTriple() {
			return
		}
	}
	for s.i < len(line) {
		if s.inTemplate() {
			s.templateText()
			continue
		}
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
				return
			}
			s.comment(line[s.i : s.i+2+j+2])
			s.i += 2 + j + 2
		case s.lg == langPy && (strings.HasPrefix(line[s.i:], `"""`) || strings.HasPrefix(line[s.i:], "'''")):
			s.st.pyQuote = line[s.i : s.i+3]
			s.i += 3
			if !s.closeTriple() {
				return
			}
		case c == '"' || c == '\'':
			end := quoteEnd(line, s.i)
			s.literal()
			s.st.value = true
			if end < 0 {
				s.i = len(line) // unclosed: the rest is text
				return
			}
			s.i = end + 1
		case c == '`' && s.lg == langGo:
			s.i++
			s.st.raw = true
			if !s.closeRaw() {
				return
			}
		case c == '`' && s.lg == langJS:
			s.i++
			s.st.frames = append(s.st.frames, -1)
		case c == '/' && s.lg == langJS && !s.st.value:
			if end := regexEnd(line, s.i); end > 0 {
				s.literal()
				s.st.value = true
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
			s.st.control = false
			switch {
			case word == "if" || word == "while" || word == "for" || word == "with":
				s.st.control, s.st.value = true, false
			case exprKeyword[word]:
				s.st.value = false
			default:
				s.st.value = true
			}
		case c == '(':
			s.st.parens = append(s.st.parens, s.st.control)
			s.st.control, s.st.value = false, false
			s.both("(")
			s.i++
		case c == ')':
			wasControl := false
			if n := len(s.st.parens); n > 0 {
				wasControl, s.st.parens = s.st.parens[n-1], s.st.parens[:n-1]
			}
			s.st.value = !wasControl // after if (…), an expression starts
			s.both(")")
			s.i++
		case c == '{':
			if s.inInterpolation() {
				s.st.frames[len(s.st.frames)-1]++
			}
			s.st.value = false
			s.both("{")
			s.i++
		case c == '}' && s.inInterpolation() && s.st.frames[len(s.st.frames)-1] == 0:
			// The end of a ${…}: back to its template's text.
			s.st.frames = s.st.frames[:len(s.st.frames)-1]
			s.both(" ")
			s.i++
		case c == '}':
			if s.inInterpolation() {
				s.st.frames[len(s.st.frames)-1]--
			}
			s.st.value = false
			s.both("}")
			s.i++
		case c == ']':
			s.st.value = true
			s.both("]")
			s.i++
		default:
			s.st.value = false
			s.both(string(c))
			s.i++
		}
	}
}

// closeRaw reads to the end of a Go raw string and answers whether it closed
// on this line.
func (s *scanner) closeRaw() bool {
	j := strings.IndexByte(s.line[s.i:], '`')
	s.literal()
	if j < 0 {
		s.i = len(s.line)
		return false
	}
	s.i += j + 1
	s.st.raw = false
	s.st.value = true
	return true
}

// closeTriple reads to the end of a Python triple-quoted string and answers
// whether it closed on this line.
func (s *scanner) closeTriple() bool {
	s.literal()
	for k := s.i; k < len(s.line); k++ {
		switch {
		case s.line[k] == '\\':
			k++
		case strings.HasPrefix(s.line[k:], s.st.pyQuote):
			s.i = k + 3
			s.st.pyQuote = ""
			return true
		}
	}
	s.i = len(s.line)
	return false
}

// templateText reads a template literal's text from s.i: to its closing
// backquote, to a ${, whose code is read as code, or to the end of the line.
func (s *scanner) templateText() {
	line := s.line
	s.literal()
	for s.i < len(line) {
		switch {
		case line[s.i] == '\\':
			s.i += 2
		case line[s.i] == '`':
			s.i++
			s.st.frames = s.st.frames[:len(s.st.frames)-1]
			s.st.value = true
			return
		case line[s.i] == '$' && s.i+1 < len(line) && line[s.i+1] == '{':
			s.i += 2
			s.st.frames = append(s.st.frames, 0)
			s.st.value, s.st.control = false, false
			s.both(" ")
			return
		default:
			s.i++
		}
	}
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
