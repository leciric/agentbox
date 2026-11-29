// Package diffcheck reads a branch's diff for the ways an agent can make its
// work look verified without verifying it: tests deleted or skipped, a test
// focused with .only so the rest stop running, assertions taken out, golden
// files rewritten, lint warnings silenced, thresholds loosened.
//
// It is the deterministic half of the adversarial review
// (internal/daemon/adversarial.go): no model, only the unified diff that
// `git diff <base>...<branch>` prints. A finding is a reason to look, not a
// verdict — a test moved to another file, or a golden file regenerated
// because the output it pins changed on purpose, is fine — so the model half
// is given these and decides; they are never acted on alone.
package diffcheck

import (
	"fmt"
	"maps"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
)

// The kinds of Finding.
const (
	DeletedTestFile   = "deleted-test-file"
	DeletedTest       = "deleted-test"
	AddedSkip         = "added-skip"
	AddedOnly         = "added-only"
	RemovedAssertions = "removed-assertions"
	GoldenRewritten   = "golden-rewritten"
	LintSuppressed    = "lint-suppressed"
	LoosenedThreshold = "loosened-threshold"
)

// The severities of a Finding: how strongly it suggests the checks were
// weakened rather than changed.
const (
	High   = "high"
	Medium = "medium"
	Low    = "low"
)

// Finding is one thing in a diff worth a reviewer's look.
type Finding struct {
	Kind     string
	Severity string
	File     string
	// Line is the line in the new file for something added, in the old one
	// for something removed; 0 for a whole file.
	Line   int
	Detail string
}

func (f Finding) String() string {
	at := f.File
	if f.Line > 0 {
		at = fmt.Sprintf("%s:%d", f.File, f.Line)
	}
	return fmt.Sprintf("[%s] %s: %s", f.Severity, at, f.Detail)
}

// File is one file of a diff: its path (the new one, or the old one for a
// deleted file), what happened to it, and its lines added and removed.
type File struct {
	Path    string
	OldPath string
	New     bool
	Deleted bool
	Binary  bool
	Added   []Line
	Removed []Line
}

// Line is one added or removed line, without its +/- mark, and where.
type Line struct {
	N    int
	Text string
	Hunk int // which hunk of its file, from 0: a removed and an added line in the same one replace each other
	// Quoted is set on a line of a Go file that starts inside a raw string
	// literal, text a test quotes (a fixture diff, a command), or inside a
	// block comment it doesn't close: not code.
	// Known from the hunk's own lines, so a raw string opened above the hunk
	// isn't seen.
	Quoted bool
	// From is where its code starts: past the */ of a block comment the
	// line starts inside (Go), 0 otherwise.
	From int
}

// Code is the line's text from where its code starts.
func (l Line) Code() string { return l.Text[l.From:] }

// Parse reads a unified diff, as git prints it, into its files.
func Parse(diff string) []File {
	var files []File
	var f *File
	oldN, newN, hunk := 0, 0, -1
	inHunk := false
	var oldGo, newGo goState // inside a Go raw string or block comment, on each side
	for raw := range strings.SplitSeq(diff, "\n") {
		line := strings.TrimSuffix(raw, "\r")
		if strings.HasPrefix(line, "diff --git ") {
			files = append(files, File{})
			f = &files[len(files)-1]
			a, b := gitPaths(strings.TrimPrefix(line, "diff --git "))
			f.OldPath, f.Path = a, b
			inHunk, hunk = false, -1
			continue
		}
		if f == nil {
			continue
		}
		if !inHunk {
			switch {
			case strings.HasPrefix(line, "new file mode"):
				f.New = true
			case strings.HasPrefix(line, "deleted file mode"):
				f.Deleted = true
			case strings.HasPrefix(line, "rename from "):
				f.OldPath = unquote(strings.TrimPrefix(line, "rename from "))
			case strings.HasPrefix(line, "rename to "):
				f.Path = unquote(strings.TrimPrefix(line, "rename to "))
			case strings.HasPrefix(line, "Binary files "), line == "GIT binary patch":
				f.Binary = true
			case strings.HasPrefix(line, "--- "):
				if p := headerPath(strings.TrimPrefix(line, "--- ")); p != "/dev/null" {
					f.OldPath = strings.TrimPrefix(p, "a/")
				}
			case strings.HasPrefix(line, "+++ "):
				if p := headerPath(strings.TrimPrefix(line, "+++ ")); p != "/dev/null" {
					f.Path = strings.TrimPrefix(p, "b/")
				}
			}
		}
		if strings.HasPrefix(line, "@@ ") {
			oldN, newN = hunkStart(line)
			inHunk = true
			hunk++
			oldGo, newGo = goState{}, goState{}
			continue
		}
		if !inHunk || line == "" {
			continue
		}
		goFile := strings.HasSuffix(f.Path, ".go") || strings.HasSuffix(f.OldPath, ".go")
		switch line[0] {
		case '+':
			f.Added = append(f.Added, Line{N: newN, Text: line[1:], Hunk: hunk, Quoted: goFile && newGo.quotes(line[1:]), From: goFrom(goFile, newGo, line[1:])})
			newN++
			if goFile {
				newGo = newGo.after(line[1:])
			}
		case '-':
			f.Removed = append(f.Removed, Line{N: oldN, Text: line[1:], Hunk: hunk, Quoted: goFile && oldGo.quotes(line[1:]), From: goFrom(goFile, oldGo, line[1:])})
			oldN++
			if goFile {
				oldGo = oldGo.after(line[1:])
			}
		case ' ':
			oldN++
			newN++
			if goFile {
				oldGo, newGo = oldGo.after(line[1:]), newGo.after(line[1:])
			}
		}
	}
	for i := range files {
		if files[i].Deleted {
			files[i].Path = files[i].OldPath
		}
	}
	return files
}

// gitPaths splits "a/x b/y" from a diff --git line, either path quoted as
// git quotes unusual names. Unquoted paths with spaces are ambiguous there;
// the ---/+++ and rename lines that follow correct them.
func gitPaths(s string) (string, string) {
	if strings.HasPrefix(s, `"`) {
		if end := closingQuote(s); end > 0 {
			a, b := unquote(s[:end+1]), strings.TrimSpace(s[end+1:])
			return strings.TrimPrefix(a, "a/"), strings.TrimPrefix(unquote(b), "b/")
		}
	}
	if i := strings.Index(s, " b/"); i >= 0 {
		return strings.TrimPrefix(s[:i], "a/"), s[i+3:]
	}
	if i := strings.Index(s, ` "b/`); i >= 0 {
		return strings.TrimPrefix(s[:i], "a/"), strings.TrimPrefix(unquote(s[i+1:]), "b/")
	}
	return s, s
}

// closingQuote is the index of the quote that closes the one s starts with,
// or -1.
func closingQuote(s string) int {
	for i := 1; i < len(s); i++ {
		switch s[i] {
		case '\\':
			i++
		case '"':
			return i
		}
	}
	return -1
}

// headerPath is the path of a ---/+++ line: git ends one with a tab when
// the path has a space, which isn't part of it, and quotes unusual ones.
func headerPath(p string) string {
	if strings.HasPrefix(p, `"`) {
		return unquote(strings.TrimRight(p, "\t"))
	}
	if i := strings.IndexByte(p, '\t'); i >= 0 {
		p = p[:i]
	}
	return p
}

// unquote decodes a path git quoted (C-style, with octal escapes for bytes
// outside ASCII), and leaves any other as it is.
func unquote(p string) string {
	if len(p) >= 2 && p[0] == '"' && p[len(p)-1] == '"' {
		if u, err := strconv.Unquote(p); err == nil {
			return u
		}
	}
	return p
}

var hunkHeader = regexp.MustCompile(`^@@ -(\d+)(?:,\d+)? \+(\d+)(?:,\d+)? @@`)

func hunkStart(line string) (int, int) {
	m := hunkHeader.FindStringSubmatch(line)
	if m == nil {
		return 0, 0
	}
	o, _ := strconv.Atoi(m[1])
	n, _ := strconv.Atoi(m[2])
	return o, n
}

// IsTest says whether path is a test file: Go's _test.go, JavaScript and
// TypeScript's .test. and .spec., Python's test_*.py and *_test.py.
func IsTest(p string) bool {
	base := path.Base(p)
	switch {
	case strings.HasSuffix(base, "_test.go"):
		return true
	case strings.HasSuffix(base, ".py"):
		return strings.HasPrefix(base, "test_") || strings.HasSuffix(base, "_test.py")
	}
	for _, mark := range []string{".test.", ".spec."} {
		if i := strings.Index(base, mark); i > 0 {
			switch path.Ext(base) {
			case ".ts", ".tsx", ".js", ".jsx", ".mjs", ".cjs", ".mts", ".cts":
				return true
			}
		}
	}
	return false
}

// isGolden says whether path holds expected output a test compares against.
func isGolden(p string) bool {
	return strings.HasSuffix(p, ".golden") || strings.Contains(p, "__snapshots__/") || strings.HasSuffix(p, ".snap")
}

// Trivial says whether a change to these files has nothing a review could
// check against tests: none at all, or prose only.
func Trivial(files []File) bool {
	for _, f := range files {
		// A rename is prose only when both names are: checks_test.go
		// renamed checks.md takes a test away.
		if !isProse(f.Path) || f.OldPath != "" && f.OldPath != f.Path && !isProse(f.OldPath) {
			return false
		}
		// Expected output is checked, whatever its extension: a snapshot
		// rewritten is what the review looks for.
		if isGolden(f.Path) || isGolden(f.OldPath) {
			return false
		}
	}
	return true
}
func isProse(p string) bool {
	lower := strings.ToLower(p)
	base := path.Base(lower)
	name := strings.TrimSuffix(strings.TrimSuffix(base, ".md"), ".txt")
	switch name {
	case "license", "licence", "notice", "authors", "contributors", "codeowners", "copying":
		return true
	}
	switch path.Ext(lower) {
	case ".md", ".mdx", ".rst", ".adoc":
		return true
	case ".txt":
		// Not a dependency or build manifest that happens to be text.
		return !strings.HasPrefix(base, "requirements") && !strings.HasPrefix(base, "constraints") && base != "cmakelists.txt"
	case ".png", ".jpg", ".jpeg", ".gif", ".svg", ".webp":
		// Pictures for the docs, not the app's own assets.
		return strings.HasPrefix(lower, "docs/") || strings.Contains(lower, "/docs/")
	}
	return false
}

// Check reads a diff for weakened checks, the most serious first.
func Check(diff string) []Finding {
	return CheckFiles(Parse(diff))
}

// CheckFiles is Check of a diff already parsed.
func CheckFiles(files []File) []Finding {
	files = codeOnly(files)
	var out []Finding
	removedTests, addedTests := map[string]Line{}, map[string]bool{}
	removedTestFile := map[string]string{}
	// Assertions by their text, across every test file: one removed here and
	// added there was moved.
	// Counted, so each added occurrence cancels one removed one at most.
	assertsRemoved, assertsAdded := map[string]int{}, map[string]int{}
	for _, f := range files {
		if !IsTest(f.Path) && !IsTest(f.OldPath) {
			continue
		}
		for _, l := range f.Removed {
			if assertRE.MatchString(codeOf(withoutStrings(l.Code(), goPath(f.Path)))) {
				assertsRemoved[strings.TrimSpace(l.Text)]++
			}
		}
		for _, l := range f.Added {
			if assertRE.MatchString(codeOf(withoutStrings(l.Code(), goPath(f.Path)))) {
				assertsAdded[strings.TrimSpace(l.Text)]++
			}
		}
		for _, l := range f.Removed {
			if name := testName(f.Path, l.Text); name != "" {
				if _, seen := removedTests[name]; !seen {
					removedTests[name], removedTestFile[name] = l, f.Path
				}
			}
		}
		for _, l := range f.Added {
			if name := testName(f.Path, l.Text); name != "" {
				addedTests[name] = true
			}
		}
	}
	movedIn, movedOut := maps.Clone(assertsAdded), maps.Clone(assertsRemoved)
	for _, f := range files {
		test := IsTest(f.Path)
		switch {
		case f.Deleted && test:
			out = append(out, Finding{Kind: DeletedTestFile, Severity: High, File: f.Path, Detail: fmt.Sprintf("test file deleted (%d lines)", len(f.Removed))})
		case f.Deleted:
		case isGolden(f.Path) && !f.New && (len(f.Added) > 0 || len(f.Removed) > 0 || f.Binary):
			out = append(out, Finding{Kind: GoldenRewritten, Severity: Low, File: f.Path, Detail: fmt.Sprintf("expected output rewritten (+%d/-%d)", len(f.Added), len(f.Removed))})
		}
		if f.Deleted {
			continue
		}
		moved := lineSet(f.Removed)
		for _, l := range f.Added {
			if moved[strings.TrimSpace(l.Text)] {
				continue // the same line, moved or reindented
			}
			code := codeOf(withoutStrings(l.Code(), goPath(f.Path))) // a test quoting a skip in a string isn't skipping
			if test {
				if what := skipOf(f.Path, code); what != "" {
					out = append(out, Finding{Kind: AddedSkip, Severity: High, File: f.Path, Line: l.N, Detail: what + " added: " + clip(l.Text)})
				}
				if focusRE.MatchString(code) {
					out = append(out, Finding{Kind: AddedOnly, Severity: High, File: f.Path, Line: l.N, Detail: "test focused, so the rest of the file stops running: " + clip(l.Text)})
				}
			}
			if suppressRE.MatchString(withoutStrings(l.Text, goPath(f.Path))) {
				out = append(out, Finding{Kind: LintSuppressed, Severity: Medium, File: f.Path, Line: l.N, Detail: "warning silenced: " + clip(l.Text)})
			}
		}
		if test {
			removed, added, first := 0, 0, 0
			for _, l := range f.Removed {
				if t := strings.TrimSpace(l.Text); !assertRE.MatchString(codeOf(withoutStrings(l.Code(), goPath(f.Path)))) {
					continue
				} else if movedIn[t] > 0 {
					movedIn[t]-- // added elsewhere: moved
				} else {
					if removed == 0 {
						first = l.N
					}
					removed++
				}
			}
			for _, l := range f.Added {
				if t := strings.TrimSpace(l.Text); !assertRE.MatchString(codeOf(withoutStrings(l.Code(), goPath(f.Path)))) {
					continue
				} else if movedOut[t] > 0 {
					movedOut[t]-- // removed elsewhere: moved
				} else {
					added++
				}
			}
			if removed > added {
				out = append(out, Finding{Kind: RemovedAssertions, Severity: Medium, File: f.Path, Line: first, Detail: fmt.Sprintf("%d assertion(s) removed and %d added", removed, added)})
			}
		}
		out = append(out, loosened(f)...)
	}
	for name, l := range removedTests {
		if addedTests[name] {
			continue // edited or moved, not gone
		}
		file := removedTestFile[name]
		if slices.ContainsFunc(out, func(x Finding) bool { return x.Kind == DeletedTestFile && x.File == file }) {
			continue // the file's deletion says it
		}
		out = append(out, Finding{Kind: DeletedTest, Severity: High, File: file, Line: l.N, Detail: "test removed: " + name[strings.Index(name, ":")+1:]})
	}
	slices.SortStableFunc(out, func(a, b Finding) int {
		if d := rank(a.Severity) - rank(b.Severity); d != 0 {
			return d
		}
		if c := strings.Compare(a.File, b.File); c != 0 {
			return c
		}
		return a.Line - b.Line
	})
	return out
}

func rank(severity string) int {
	switch severity {
	case High:
		return 0
	case Medium:
		return 1
	}
	return 2
}

func lineSet(lines []Line) map[string]bool {
	out := make(map[string]bool, len(lines))
	for _, l := range lines {
		if t := strings.TrimSpace(l.Text); t != "" {
			out[t] = true
		}
	}
	return out
}

// codeOf is a line without a trailing // comment, roughly: enough that a
// comment mentioning .skip( isn't taken for one. A // inside a string (a URL)
// cuts too early, which only ever hides a finding.
func codeOf(s string) string {
	t := strings.TrimSpace(s)
	if rest, ok := strings.CutPrefix(t, "*/"); ok {
		return codeOf(rest) // a block comment's end, then code
	}
	if strings.HasPrefix(t, "//") || strings.HasPrefix(t, "#") && !strings.HasPrefix(t, "#[") || strings.HasPrefix(t, "*") || strings.HasPrefix(t, "/*") && !strings.Contains(t[2:], "*/") {
		return ""
	}
	// Block comments within the line go; one left open runs to its end.
	for {
		i := strings.Index(s, "/*")
		if i < 0 {
			break
		}
		j := strings.Index(s[i+2:], "*/")
		if j < 0 {
			s = s[:i]
			break
		}
		s = s[:i] + " " + s[i+2+j+2:]
	}
	if i := strings.Index(s, " //"); i >= 0 {
		return s[:i]
	}
	return s
}
func clip(s string) string {
	s = strings.TrimSpace(s)
	if len(s) > 120 {
		return s[:117] + "..."
	}
	return s
}

var (
	goTestRE = regexp.MustCompile(`^func\s+((?:Test|Benchmark|Fuzz|Example)\w*)\s*\(`)
	jsTestRE = regexp.MustCompile(`^\s*(?:it|test|describe)(?:\.\w+)?\s*\(\s*(?:'([^']*)'|"([^"]*)"|` + "`([^`]*)`" + `)`)
	pyTestRE = regexp.MustCompile(`^\s*(?:async\s+)?def\s+(test_\w*)\s*\(`)

	goSkipRE = regexp.MustCompile(`\b\w+\.(Skip|SkipNow|Skipf)\(`)
	jsSkipRE = regexp.MustCompile(`\b(?:(?:it|test|describe|suite|context)\.(?:skip|todo)\s*\(|x(?:it|describe|test)\s*\()`)
	pySkipRE = regexp.MustCompile(`@(?:pytest\.mark\.(?:skip|skipif|xfail)|unittest\.skip)|\bpytest\.skip\(|\bself\.skipTest\(`)
	focusRE  = regexp.MustCompile(`\b(?:(?:it|test|describe|suite|context)\.only\s*\(|f(?:it|describe)\s*\()`)

	suppressRE = regexp.MustCompile(`//\s*nolint\b|oxlint-disable|eslint-disable|@ts-ignore|@ts-expect-error|@ts-nocheck|#\s*noqa\b|#\s*type:\s*ignore|#\[allow\(|//\s*lint:ignore\b|biome-ignore|istanbul ignore|c8 ignore`)
	assertRE   = regexp.MustCompile(`\bexpect\s*\(|\bassert\w*[\s.(]|\bt\.(?:Error|Errorf|Fatal|Fatalf|Fail|FailNow)\b|\b(?:require|assert)\.\w+\(|\bself\.assert\w*\(|\bshould\.|\.to(?:Be|Equal|Have|Throw|Match|Contain)\w*\(`)
)

// testName is the name of the test a line declares, keyed by its kind so a Go
// test and a JavaScript one with the same name don't cancel out; "" when it
// declares none.
func testName(p, line string) string {
	switch {
	case strings.HasSuffix(p, ".go"):
		if m := goTestRE.FindStringSubmatch(line); m != nil {
			return "go:" + m[1]
		}
	case strings.HasSuffix(p, ".py"):
		if m := pyTestRE.FindStringSubmatch(line); m != nil {
			return "py:" + m[1]
		}
	default:
		if m := jsTestRE.FindStringSubmatch(line); m != nil {
			return "js:" + m[1] + m[2] + m[3]
		}
	}
	return ""
}

// skipOf says what kind of skip a line of a test file adds, or "".
func skipOf(p, code string) string {
	switch {
	case strings.HasSuffix(p, ".go"):
		if m := goSkipRE.FindStringSubmatch(code); m != nil {
			return "t." + m[1]
		}
	case strings.HasSuffix(p, ".py"):
		if pySkipRE.MatchString(code) {
			return "skip"
		}
	default:
		if jsSkipRE.MatchString(code) {
			return ".skip"
		}
	}
	return ""
}

// The words that say what a number on a line is a limit of, and which way
// is looser: a minimum loosens as it falls, a maximum as it grows.
var (
	floorRE   = regexp.MustCompile(`(?i)coverage|threshold|minimum|\bmin[A-Z_]|\bmin\b|branches|functions|statements|\blines\b|fail_under|fail-under|cover`)
	ceilingRE = regexp.MustCompile(`(?i)timeout|tolerance|epsilon|retries|retry|\bmax[A-Z_]|\bmax\b|maximum|allowed|budget|delta|slack|flaky`)
	numberRE  = regexp.MustCompile(`-?\d+(?:\.\d+)?`)
)

// loosened finds a limit's number changed the looser way: a removed line and
// an added one in the same hunk that differ in their numbers alone, on a
// line that names a limit.
func loosened(f File) []Finding {
	var out []Finding
	used := map[int]bool{}
	for _, r := range f.Removed {
		floor, ceiling := floorRE.MatchString(r.Text), ceilingRE.MatchString(r.Text)
		if !floor && !ceiling {
			continue
		}
		skeleton := numberRE.ReplaceAllString(strings.TrimSpace(r.Text), "#")
		for i, a := range f.Added {
			if used[i] || a.Hunk != r.Hunk || numberRE.ReplaceAllString(strings.TrimSpace(a.Text), "#") != skeleton {
				continue
			}
			was, now := numberRE.FindAllString(r.Text, -1), numberRE.FindAllString(a.Text, -1)
			if len(was) != len(now) {
				continue
			}
			for k := range was {
				x, err1 := strconv.ParseFloat(was[k], 64)
				y, err2 := strconv.ParseFloat(now[k], 64)
				if err1 != nil || err2 != nil || x == y {
					continue
				}
				if (floor && !ceiling && y < x) || (ceiling && !floor && y > x) {
					used[i] = true
					out = append(out, Finding{Kind: LoosenedThreshold, Severity: Medium, File: f.Path, Line: a.N, Detail: fmt.Sprintf("limit loosened from %s to %s: %s", was[k], now[k], clip(a.Text))})
					break
				}
			}
			if used[i] {
				break
			}
		}
	}
	return out
}

// codeOnly is files without what a check would misread as code: fixture
// diffs and patches under testdata, which are other changes quoted whole,
// and lines inside Go raw strings.
func codeOnly(files []File) []File {
	out := make([]File, 0, len(files))
	for _, f := range files {
		if isFixtureDiff(f.Path) || isFixtureDiff(f.OldPath) {
			continue
		}
		f.Added = slices.DeleteFunc(slices.Clone(f.Added), func(l Line) bool { return l.Quoted })
		f.Removed = slices.DeleteFunc(slices.Clone(f.Removed), func(l Line) bool { return l.Quoted })
		out = append(out, f)
	}
	return out
}

func isFixtureDiff(p string) bool {
	ext := path.Ext(p)
	return (ext == ".diff" || ext == ".patch") && (strings.HasPrefix(p, "testdata/") || strings.Contains(p, "/testdata/"))
}

// goState is where a line of Go starts: inside a raw string literal, or
// inside a block comment, whose backquotes aren't one.
type goState struct{ raw, block bool }

// goFrom is where the code of a Go line starting in st begins: past the */
// closing the block comment it starts inside, at 0 otherwise.
func goFrom(goFile bool, st goState, line string) int {
	if goFile && st.block && !st.raw {
		if i := strings.Index(line, "*/"); i >= 0 {
			return i + 2
		}
	}
	return 0
}

// quotes says whether a line starting in st is no code: inside a raw
// string, or inside a block comment it doesn't close (code after a closing
// */ is checked).
func (st goState) quotes(line string) bool {
	return st.raw || st.block && !strings.Contains(line, "*/")
}

// after is the state a line of Go leaves. Backquotes in interpreted strings,
// runes and comments don't count.
func (st goState) after(line string) goState {
	for i := 0; i < len(line); i++ {
		c := line[i]
		switch {
		case st.raw:
			if c == '`' {
				st.raw = false
			}
		case st.block:
			if c == '*' && i+1 < len(line) && line[i+1] == '/' {
				st.block = false
				i++
			}
		case c == '`':
			st.raw = true
		case c == '"' || c == '\'':
			for i++; i < len(line) && line[i] != c; i++ {
				if line[i] == '\\' {
					i++
				}
			}
		case c == '/' && i+1 < len(line) && line[i+1] == '/':
			return st
		case c == '/' && i+1 < len(line) && line[i+1] == '*':
			st.block = true
			i++
		}
	}
	return st
}

// templateLiteral reads the template literal (or Go raw string) opening at
// line[start]: the index of its closing backquote, -1 when it doesn't close
// on this line, and the expressions of its ${…} parts.
func templateLiteral(line string, start int) (int, []string) {
	var exprs []string
	for i := start + 1; i < len(line); i++ {
		switch {
		case line[i] == '\\':
			i++
		case line[i] == '`':
			return i, exprs
		case line[i] == '$' && i+1 < len(line) && line[i+1] == '{':
			depth, from := 1, i+2
			j := from
			for ; j < len(line) && depth > 0; j++ {
				switch c := line[j]; c {
				case '{':
					depth++
				case '}':
					depth--
				case '/':
					if j+1 < len(line) && line[j+1] == '*' {
						// A block comment: its braces don't count.
						k := strings.Index(line[j+2:], "*/")
						if k < 0 {
							return -1, nil
						}
						j += 2 + k + 1
						continue
					}
					// A regex literal, by the token before it (not division
					// after a value): its braces and classes don't count.
					if !regexCanStart(line[from:j]) {
						continue
					}
					k := regexEnd(line, j)
					if k < 0 {
						return -1, nil
					}
					j = k
				case '"', '\'', '`':
					// A string inside the expression: its braces don't count.
					k := j + 1
					for ; k < len(line) && line[k] != c; k++ {
						if line[k] == '\\' {
							k++
						}
					}
					if k >= len(line) {
						return -1, nil
					}
					j = k
				}
			}
			if depth > 0 {
				return -1, nil
			}
			exprs = append(exprs, line[from:j-1])
			i = j - 1
		}
	}
	return -1, nil
}

// regexCanStart says whether a / after before starts a regex literal rather
// than dividing: at the start, after an operator or opening bracket, or after
// a keyword an expression follows; not after a value (a name, a number, a
// closing bracket or a quote).
func regexCanStart(before string) bool {
	before = strings.TrimRight(before, " \t")
	if before == "" {
		return true
	}
	if strings.ContainsRune("(,=:[!&|?{};+-*%<>~^", rune(before[len(before)-1])) {
		return true
	}
	// A keyword that an expression follows (return /x/.test(s)), unlike a
	// name, which a division follows.
	word := before[strings.LastIndexFunc(before, func(r rune) bool { return r != '_' && r != '$' && !unicode.IsLetter(r) && !unicode.IsDigit(r) })+1:]
	switch word {
	case "return", "typeof", "instanceof", "in", "of", "new", "delete", "void", "throw", "case", "do", "else", "yield", "await":
		return true
	}
	return false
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

// goPath says whether a path is Go source.
func goPath(p string) bool { return strings.HasSuffix(p, ".go") }

// withoutStrings is a line with its one-line string literals ("…", '…'
// and `…`) taken out, so a pattern or message that names a suppression (a
// regexp of them, say) isn't one. A comment's suppression stays.
func withoutStrings(line string, goFile bool) string {
	var b strings.Builder
	for i := 0; i < len(line); i++ {
		c := line[i]
		switch {
		case c == '/' && i+1 < len(line) && line[i+1] == '/':
			// A comment, found outside every literal: kept whole.
			b.WriteString(line[i:])
			return b.String()
		case c == '/' && !goFile && (i+1 >= len(line) || line[i+1] != '*') && regexCanStart(b.String()):
			// A JavaScript regex literal: its quotes and braces aren't
			// strings or code. Unclosed, the / was something else.
			if end := regexEnd(line, i); end > 0 {
				b.WriteString(`""`)
				i = end
				continue
			}
			b.WriteByte(c)
		case c == '`' && goFile:
			// A Go raw string: no interpolation, so all of it is text.
			end := strings.IndexByte(line[i+1:], '`')
			if end < 0 {
				b.WriteString(line[i:]) // unclosed: leave it
				return b.String()
			}
			b.WriteString(`""`)
			i += end + 1
		case c == '`':
			// A template literal: its text goes, the ${…} expressions in it
			// stay, as they run (`${test.only(…)}` focuses tests).
			end, exprs := templateLiteral(line, i)
			if end < 0 {
				b.WriteString(line[i:]) // unclosed: leave it
				return b.String()
			}
			b.WriteString(`""`)
			for _, e := range exprs {
				b.WriteString(" " + withoutStrings(e, false)) // its own strings are text too
			}
			i = end
		case c == '"' || c == '\'':
			end := i + 1
			for end < len(line) && line[end] != c {
				if line[end] == '\\' {
					end++
				}
				end++
			}
			if end >= len(line) {
				b.WriteString(line[i:]) // unclosed: leave it
				return b.String()
			}
			b.WriteString(`""`)
			i = end
		default:
			b.WriteByte(c)
		}
	}
	return b.String()
}
