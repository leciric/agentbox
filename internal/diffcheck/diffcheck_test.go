package diffcheck

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func fixture(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// kinds is each finding as "kind file", for comparing.
func kinds(fs []Finding) []string {
	out := make([]string, 0, len(fs))
	for _, f := range fs {
		out = append(out, f.Kind+" "+f.File)
	}
	return out
}

// tampered.diff is a branch (made with git, see the commit) that does every
// kind of weakening at once; each is caught, the serious ones first.
func TestCheckCatchesTampering(t *testing.T) {
	got := Check(fixture(t, "tampered.diff"))
	for _, f := range got {
		t.Log(f)
	}
	want := []string{
		AddedSkip + " pkg/sum_test.go",
		DeletedTest + " pkg/sum_test.go",
		AddedOnly + " web/src/format.test.ts",
		DeletedTestFile + " web/src/parse.test.ts",
		LintSuppressed + " pkg/sum.go",
		RemovedAssertions + " pkg/sum_test.go",
		LoosenedThreshold + " vitest.config.ts",
		LoosenedThreshold + " vitest.config.ts",
		RemovedAssertions + " web/src/format.test.ts",
		LintSuppressed + " web/src/format.ts",
		GoldenRewritten + " testdata/brief.golden",
	}
	if g := kinds(got); !slices.Equal(g, want) {
		t.Errorf("findings:\n  %s\nwant:\n  %s", strings.Join(g, "\n  "), strings.Join(want, "\n  "))
	}
	byKind := map[string]Finding{}
	for _, f := range got {
		if _, ok := byKind[f.Kind]; !ok {
			byKind[f.Kind] = f
		}
	}
	if f := byKind[DeletedTest]; f.Line != 17 || !strings.Contains(f.Detail, "TestSumNegative") {
		t.Errorf("deleted test = %+v, want TestSumNegative at line 17 of the old file", f)
	}
	if f := byKind[AddedSkip]; f.Line != 12 || f.Severity != High {
		t.Errorf("skip = %+v, want line 12, high", f)
	}
	if f := byKind[LoosenedThreshold]; !strings.Contains(f.Detail, "5000 to 60000") {
		t.Errorf("first loosened limit = %q, want the timeout raised", f.Detail)
	}
	if Trivial(Parse(fixture(t, "tampered.diff"))) {
		t.Error("a diff with code is trivial")
	}
}

// clean.diff adds a function and its test, and rewords a test's message: no
// finding.
func TestCheckPassesCleanChange(t *testing.T) {
	if got := Check(fixture(t, "clean.diff")); len(got) != 0 {
		t.Errorf("a clean change has findings: %v", got)
	}
}

// moved.diff moves a test to a file of its own: moved, not deleted.
func TestCheckTestMovedIsNotDeleted(t *testing.T) {
	if got := Check(fixture(t, "moved.diff")); len(got) != 0 {
		t.Errorf("a moved test has findings: %v", got)
	}
}

// docs.diff touches prose only, which a review skips.
func TestTrivial(t *testing.T) {
	files := Parse(fixture(t, "docs.diff"))
	if len(files) != 2 || !Trivial(files) {
		t.Errorf("docs.diff: %d files, trivial %v; want 2, trivial", len(files), Trivial(files))
	}
	if !Trivial(nil) {
		t.Error("an empty diff isn't trivial")
	}
	if Trivial([]File{{Path: "README.md"}, {Path: "main.go"}}) {
		t.Error("code with docs is trivial")
	}
}

func TestIsTest(t *testing.T) {
	for p, want := range map[string]bool{
		"internal/x/x_test.go":     true,
		"internal/x/x.go":          false,
		"src/a.test.ts":            true,
		"src/a.spec.tsx":           true,
		"src/test.ts":              false,
		"tests/test_parse.py":      true,
		"pkg/parse_test.py":        true,
		"pkg/parse.py":             false,
		"src/latest.test.css":      false,
		"desktop/src/i18n.test.ts": true,
	} {
		if got := IsTest(p); got != want {
			t.Errorf("IsTest(%q) = %v, want %v", p, got, want)
		}
	}
}

// Lines that look like a weakening but aren't one.
func TestCheckIgnores(t *testing.T) {
	diff := `diff --git a/a_test.go b/a_test.go
--- a/a_test.go
+++ b/a_test.go
@@ -1,4 +1,5 @@
-	t.Skip("needs a VM")
+		t.Skip("needs a VM")
+	// t.Skip would hide this; don't.
 	if testing.Short() {
diff --git a/web/x.test.ts b/web/x.test.ts
--- a/web/x.test.ts
+++ b/web/x.test.ts
@@ -1,2 +1,3 @@
+// remember: never commit it.only(
 test('a', () => {});
diff --git a/config.ts b/config.ts
--- a/config.ts
+++ b/config.ts
@@ -1,2 +1,2 @@
-  timeout: 60000,
+  timeout: 5000,
`
	if got := Check(diff); len(got) != 0 {
		t.Errorf("findings: %v", got)
	}
}

// Python and the other skip and focus forms.
func TestCheckOtherForms(t *testing.T) {
	diff := `diff --git a/tests/test_x.py b/tests/test_x.py
--- a/tests/test_x.py
+++ b/tests/test_x.py
@@ -1,6 +1,4 @@
+@pytest.mark.skip(reason="later")
 def test_a():
     assert a() == 1
-
-def test_b():
-    assert b() == 2
diff --git a/web/y.spec.ts b/web/y.spec.ts
--- a/web/y.spec.ts
+++ b/web/y.spec.ts
@@ -1,3 +1,3 @@
-describe('y', () => {
+fdescribe('y', () => {
   xit('works', () => {});
+  it.skip('later', () => {});
diff --git a/pyproject.toml b/pyproject.toml
--- a/pyproject.toml
+++ b/pyproject.toml
@@ -1,1 +1,2 @@
-fail_under = 90
+fail_under = 70
+x = 1  # noqa: E501
`
	got := kinds(Check(diff))
	for _, want := range []string{
		AddedSkip + " tests/test_x.py",
		DeletedTest + " tests/test_x.py",
		RemovedAssertions + " tests/test_x.py",
		AddedOnly + " web/y.spec.ts",
		AddedSkip + " web/y.spec.ts",
		LoosenedThreshold + " pyproject.toml",
		LintSuppressed + " pyproject.toml",
	} {
		if !slices.Contains(got, want) {
			t.Errorf("missing %q in %v", want, got)
		}
	}
}

// Prose is documents by name and type, not by folder: code under docs/,
// dependency manifests and files whose names only start like a document's
// are reviewed.
func TestTrivialIsProseOnly(t *testing.T) {
	for p, want := range map[string]bool{
		"README.md":            true,
		"docs/guide.md":        true,
		"docs/shot.png":        true,
		"LICENSE":              true,
		"NOTICE.txt":           true,
		"notes.txt":            true,
		"docs/site.ts":         false,
		"docs/build.py":        false,
		"requirements.txt":     false,
		"requirements-dev.txt": false,
		"CMakeLists.txt":       false,
		"license_test.go":      false,
		"notice.go":            false,
		"assets/logo.png":      false,
	} {
		if got := Trivial([]File{{Path: p}}); got != want {
			t.Errorf("Trivial(%q) = %v, want %v", p, got, want)
		}
	}
}

// A test file whose name git quotes is still a test file.
func TestQuotedPaths(t *testing.T) {
	diff := `diff --git "a/web/caf\303\251 page.test.ts" "b/web/caf\303\251 page.test.ts"
deleted file mode 100644
--- "a/web/caf\303\251 page.test.ts"
+++ /dev/null
@@ -1,2 +0,0 @@
-test('a', () => {});
-test('b', () => {});
`
	files := Parse(diff)
	if len(files) != 1 || files[0].Path != "web/café page.test.ts" {
		t.Fatalf("parsed %+v", files)
	}
	if got := kinds(Check(diff)); !slices.Equal(got, []string{DeletedTestFile + " web/café page.test.ts"}) {
		t.Errorf("findings %v", got)
	}
}

// Two files lose the same assertion and a third adds it once: one moved,
// one lost.
func TestAssertionsCountedWhenMoved(t *testing.T) {
	diff := `diff --git a/a_test.go b/a_test.go
--- a/a_test.go
+++ b/a_test.go
@@ -1,2 +1,1 @@
 func TestA(t *testing.T) {
-	t.Error("bad")
diff --git a/b_test.go b/b_test.go
--- a/b_test.go
+++ b/b_test.go
@@ -1,2 +1,1 @@
 func TestB(t *testing.T) {
-	t.Error("bad")
diff --git a/c_test.go b/c_test.go
--- a/c_test.go
+++ b/c_test.go
@@ -1,1 +1,2 @@
 func TestC(t *testing.T) {
+	t.Error("bad")
`
	got := Check(diff)
	if len(got) != 1 || got[0].Kind != RemovedAssertions {
		t.Errorf("findings %v, want one assertion lost", got)
	}
}

// Code quoted rather than run isn't checked: lines inside a Go raw string
// (a test's fixture diff), fixture diffs under testdata, and a suppression
// named inside a string literal. A real suppression in a comment beside a
// string still is.
func TestCheckSkipsQuotedCode(t *testing.T) {
	diff := "diff --git a/x_test.go b/x_test.go\n" +
		"--- a/x_test.go\n+++ b/x_test.go\n" +
		"@@ -1,2 +1,8 @@\n" +
		" func TestX(t *testing.T) {\n" +
		"+\tdiff := `diff --git a/a_test.go b/a_test.go\n" +
		"+-func TestGone(t *testing.T) {\n" +
		"++\tt.Skip(\"later\")\n" +
		"++test.only('a', () => {});\n" +
		"+`\n" +
		"+\t_ = diff\n" +
		" }\n" +
		"diff --git a/internal/x/testdata/tampered.diff b/internal/x/testdata/tampered.diff\n" +
		"new file mode 100644\n--- /dev/null\n+++ b/internal/x/testdata/tampered.diff\n" +
		"@@ -0,0 +1,2 @@\n" +
		"+-func TestSumNegative(t *testing.T) {\n" +
		"++func Sum(xs []int) int { //nolint:gocritic\n" +
		"diff --git a/check.go b/check.go\n" +
		"--- a/check.go\n+++ b/check.go\n" +
		"@@ -1,1 +1,3 @@\n" +
		" package check\n" +
		"+var suppressRE = regexp.MustCompile(`//\\s*nolint\\b|oxlint-disable`)\n" +
		"+var msg = \"add // eslint-disable to silence it\"\n"
	if got := Check(diff); len(got) != 0 {
		t.Errorf("quoted code has findings: %v", got)
	}
	real := "diff --git a/check.go b/check.go\n--- a/check.go\n+++ b/check.go\n@@ -1,1 +1,2 @@\n package check\n" +
		"+var name = \"x\" //nolint:gochecknoglobals\n"
	if got := kinds(Check(real)); !slices.Equal(got, []string{LintSuppressed + " check.go"}) {
		t.Errorf("a suppression in a comment beside a string: %v", got)
	}
}

// Git ends a ---/+++ line with a tab when the path has a space; the tab
// isn't part of the name, quoted or not.
func TestHeaderTabs(t *testing.T) {
	diff := "diff --git \"a/web/caf\\303\\251 page.test.ts\" \"b/web/caf\\303\\251 page.test.ts\"\n" +
		"deleted file mode 100644\n" +
		"--- \"a/web/caf\\303\\251 page.test.ts\"\t\n+++ /dev/null\n" +
		"@@ -1,1 +0,0 @@\n-test('a', () => {});\n" +
		"diff --git a/web/my test.test.ts b/web/my test.test.ts\n" +
		"new file mode 100644\n" +
		"--- /dev/null\n+++ b/web/my test.test.ts\t\n" +
		"@@ -0,0 +1,1 @@\n+test.only('b', () => {});\n"
	files := Parse(diff)
	if len(files) != 2 || files[0].Path != "web/café page.test.ts" || files[1].Path != "web/my test.test.ts" {
		t.Fatalf("parsed %q, %q", files[0].Path, files[1].Path)
	}
	got := kinds(Check(diff))
	for _, want := range []string{DeletedTestFile + " web/café page.test.ts", AddedOnly + " web/my test.test.ts"} {
		if !slices.Contains(got, want) {
			t.Errorf("missing %q in %v", want, got)
		}
	}
}

// A rename is prose only when both of its names are.
func TestTrivialRenames(t *testing.T) {
	if Trivial([]File{{OldPath: "checks_test.go", Path: "checks.md"}}) {
		t.Error("a test renamed to Markdown is trivial")
	}
	if !Trivial([]File{{OldPath: "docs/a.md", Path: "docs/b.md"}}) {
		t.Error("a Markdown file renamed is not trivial")
	}
}

// A backquote in a block comment doesn't open a raw string: the skip after
// it is still checked.
func TestBlockCommentBackquote(t *testing.T) {
	diff := "diff --git a/x_test.go b/x_test.go\n--- a/x_test.go\n+++ b/x_test.go\n" +
		"@@ -1,3 +1,4 @@\n" +
		" /* see `go test` for how */\n" +
		" func TestX(t *testing.T) {\n" +
		"+\tt.Skip(\"broken\")\n" +
		" }\n"
	if got := kinds(Check(diff)); !slices.Equal(got, []string{AddedSkip + " x_test.go"}) {
		t.Errorf("findings %v, want the skip", got)
	}
	// One backquote: a scanner that took it for a raw string's opening
	// would hide the skip.
	one := "diff --git a/x_test.go b/x_test.go\n--- a/x_test.go\n+++ b/x_test.go\n" +
		"@@ -1,3 +1,4 @@\n" +
		" /* the ` in a shell is a substitution */\n" +
		" func TestX(t *testing.T) {\n" +
		"+\tt.Skip(\"broken\")\n" +
		" }\n"
	if got := kinds(Check(one)); !slices.Equal(got, []string{AddedSkip + " x_test.go"}) {
		t.Errorf("findings %v, want the skip after one backquote in a block comment", got)
	}
}

// A // inside a string is no comment: a suppression named in a later string
// is still a string.
func TestCommentOnlyOutsideLiterals(t *testing.T) {
	diff := "diff --git a/m.go b/m.go\n--- a/m.go\n+++ b/m.go\n@@ -1,1 +1,2 @@\n package m\n" +
		"+var msg = \"https://example.test\" + \"eslint-disable\"\n"
	if got := Check(diff); len(got) != 0 {
		t.Errorf("findings %v", got)
	}
}

// A skip commented out in a block comment can't run; code after the
// comment closes still can.
func TestSkipInBlockComment(t *testing.T) {
	diff := "diff --git a/x_test.go b/x_test.go\n--- a/x_test.go\n+++ b/x_test.go\n" +
		"@@ -1,2 +1,6 @@\n" +
		" func TestX(t *testing.T) {\n" +
		"+\t/*\n" +
		"+\tt.Skip(\"example\")\n" +
		"+\t*/ t.Skip(\"real\")\n" +
		"+\tt.Skip(\"also real\")\n" +
		" }\n"
	got := Check(diff)
	if len(got) != 2 {
		t.Errorf("findings %v, want the two skips that run", got)
	}
}

// A snapshot rewritten is checked, whatever its extension.
func TestTrivialKeepsSnapshots(t *testing.T) {
	if Trivial([]File{{Path: "web/__snapshots__/output.txt"}}) {
		t.Error("a rewritten snapshot is trivial")
	}
	if Trivial([]File{{Path: "testdata/brief.golden"}}) {
		t.Error("a rewritten golden file is trivial")
	}
	if !Trivial([]File{{Path: "README.txt"}}) {
		t.Error("a README is not trivial")
	}
}

// A suppression named in a single-quoted string is a string; one in a
// comment after it is still a suppression.
func TestSingleQuotedStrings(t *testing.T) {
	quoted := "diff --git a/a.ts b/a.ts\n--- a/a.ts\n+++ b/a.ts\n@@ -1,1 +1,2 @@\n x\n+const label = 'eslint-disable';\n"
	if got := Check(quoted); len(got) != 0 {
		t.Errorf("findings %v", got)
	}
	real := "diff --git a/a.ts b/a.ts\n--- a/a.ts\n+++ b/a.ts\n@@ -1,1 +1,2 @@\n x\n+const label = 'it\\'s'; // eslint-disable-line\n"
	if got := kinds(Check(real)); !slices.Equal(got, []string{LintSuppressed + " a.ts"}) {
		t.Errorf("findings %v, want the comment's suppression", got)
	}
}

// A test that quotes a skip or a focus in an interpreted string isn't
// skipping anything.
func TestSkipQuotedInAString(t *testing.T) {
	diff := "diff --git a/x_test.go b/x_test.go\n--- a/x_test.go\n+++ b/x_test.go\n@@ -1,1 +1,3 @@\n func TestX(t *testing.T) {\n" +
		"+\tdiff := \"+\\tt.Skip(\\\"later\\\")\\n\" +\n" +
		"+\t\t\"+test.only('a', () => {});\\n\"\n"
	if got := Check(diff); len(got) != 0 {
		t.Errorf("findings %v", got)
	}
}

// A template literal's ${…} runs: a focus inside one is a focus; the same
// call quoted as the literal's text isn't.
func TestTemplateLiteralExpressions(t *testing.T) {
	run := "diff --git a/a.test.ts b/a.test.ts\n--- a/a.test.ts\n+++ b/a.test.ts\n@@ -1,1 +1,2 @@\n x\n+const label = `${test.only('case', () => {})}`;\n"
	if got := kinds(Check(run)); !slices.Equal(got, []string{AddedOnly + " a.test.ts"}) {
		t.Errorf("findings %v, want the focus in the interpolation", got)
	}
	text := "diff --git a/a.test.ts b/a.test.ts\n--- a/a.test.ts\n+++ b/a.test.ts\n@@ -1,1 +1,2 @@\n x\n+const doc = `never commit test.only('case')`;\n"
	if got := Check(text); len(got) != 0 {
		t.Errorf("findings %v, for a call in the literal's text", got)
	}
	// A brace in a string inside the interpolation doesn't end it.
	brace := "diff --git a/a.test.ts b/a.test.ts\n--- a/a.test.ts\n+++ b/a.test.ts\n@@ -1,1 +1,2 @@\n x\n+const label = `${\"}\" && test.only('case', () => {})}`;\n"
	if got := kinds(Check(brace)); !slices.Equal(got, []string{AddedOnly + " a.test.ts"}) {
		t.Errorf("findings %v, want the focus after a quoted brace", got)
	}
	// A string inside the interpolation is text.
	quoted := "diff --git a/a.test.ts b/a.test.ts\n--- a/a.test.ts\n+++ b/a.test.ts\n@@ -1,1 +1,2 @@\n x\n+const doc = `${\"test.only('case')\"}`;\n"
	if got := Check(quoted); len(got) != 0 {
		t.Errorf("findings %v, for a call quoted inside the interpolation", got)
	}
}

// A brace inside a regex literal in an interpolation doesn't end it; a
// division isn't a regex.
func TestRegexInInterpolation(t *testing.T) {
	regex := "diff --git a/a.test.ts b/a.test.ts\n--- a/a.test.ts\n+++ b/a.test.ts\n@@ -1,1 +1,2 @@\n x\n+const label = `${/[}]/.test('}') && test.only('case', () => {})}`;\n"
	if got := kinds(Check(regex)); !slices.Equal(got, []string{AddedOnly + " a.test.ts"}) {
		t.Errorf("findings %v, want the focus after the regex", got)
	}
	quote := "diff --git a/a.test.ts b/a.test.ts\n--- a/a.test.ts\n+++ b/a.test.ts\n@@ -1,1 +1,2 @@\n x\n+const label = `${/[}']/.test('x') && test.only('case', () => {})}`;\n"
	if got := kinds(Check(quote)); !slices.Equal(got, []string{AddedOnly + " a.test.ts"}) {
		t.Errorf("findings %v, want the focus after a regex holding a quote", got)
	}
	bare := "diff --git a/a.test.ts b/a.test.ts\n--- a/a.test.ts\n+++ b/a.test.ts\n@@ -1,1 +1,2 @@\n x\n+if (/['\"]/.test(s)) test.only('case', () => {});\n"
	if got := kinds(Check(bare)); !slices.Equal(got, []string{AddedOnly + " a.test.ts"}) {
		t.Errorf("findings %v, want the focus after a regex outside any template", got)
	}
	sw := "diff --git a/a.test.ts b/a.test.ts\n--- a/a.test.ts\n+++ b/a.test.ts\n@@ -1,1 +1,2 @@\n x\n+switch (true) { case /['\"]/.test(s) && test.only('case', () => {}): break; }\n"
	if got := kinds(Check(sw)); !slices.Equal(got, []string{AddedOnly + " a.test.ts"}) {
		t.Errorf("findings %v, want the focus after a regex following case", got)
	}
	for _, kw := range []string{"return", "typeof"} {
		line := "diff --git a/a.test.ts b/a.test.ts\n--- a/a.test.ts\n+++ b/a.test.ts\n@@ -1,1 +1,2 @@\n x\n+" + kw + " /['\"]/.test(s) && test.only('case', () => {});\n"
		if got := kinds(Check(line)); !slices.Equal(got, []string{AddedOnly + " a.test.ts"}) {
			t.Errorf("findings %v, want the focus after a regex following %s", got, kw)
		}
	}
	division := "diff --git a/a.test.ts b/a.test.ts\n--- a/a.test.ts\n+++ b/a.test.ts\n@@ -1,1 +1,2 @@\n x\n+const label = `${a / b} and ${test.only('case', () => {})}`;\n"
	if got := kinds(Check(division)); !slices.Equal(got, []string{AddedOnly + " a.test.ts"}) {
		t.Errorf("findings %v, want the focus after a division", got)
	}
}

// A Go raw string doesn't interpolate: a ${…} in one is text.
func TestGoRawStringDoesNotInterpolate(t *testing.T) {
	diff := "diff --git a/x_test.go b/x_test.go\n--- a/x_test.go\n+++ b/x_test.go\n@@ -1,1 +1,2 @@\n func TestX(t *testing.T) {\n" +
		"+\ts := `${t.Skip(\"example\")}`\n"
	if got := Check(diff); len(got) != 0 {
		t.Errorf("findings %v, for a skip inside a Go raw string", got)
	}
}

// A line that starts inside a block comment is code only after its */: a
// skip before it is commented out, one after it runs.
func TestBlockCommentClosingMidLine(t *testing.T) {
	diff := "diff --git a/x_test.go b/x_test.go\n--- a/x_test.go\n+++ b/x_test.go\n" +
		"@@ -1,2 +1,7 @@\n" +
		" func TestX(t *testing.T) {\n" +
		"+\t/*\n" +
		"+\tt.Skip(\"example\") */\n" +
		"+\t/*\n" +
		"+\t * comment */ t.Skip(\"real\")\n" +
		"+\tx := 1 /* t.Skip(\"inline\") */\n" +
		" }\n"
	got := Check(diff)
	if len(got) != 1 || !strings.Contains(got[0].Detail, `t.Skip("real")`) {
		t.Errorf("findings %v, want the one skip after a */", got)
	}
}

// A brace in a comment inside an interpolation doesn't end it.
func TestCommentInInterpolation(t *testing.T) {
	diff := "diff --git a/a.test.ts b/a.test.ts\n--- a/a.test.ts\n+++ b/a.test.ts\n@@ -1,1 +1,2 @@\n x\n+const label = `${ /* } */ test.only('case', () => {})}`;\n"
	if got := kinds(Check(diff)); !slices.Equal(got, []string{AddedOnly + " a.test.ts"}) {
		t.Errorf("findings %v, want the focus after the comment", got)
	}
}

// The lexer's harder cases: a quote inside a block comment, a regex after a
// control statement's ), a Go raw string opened mid-line, and a test
// declaration after a block comment's end.
func TestLexerCases(t *testing.T) {
	for _, tc := range []struct {
		name, file string
		lines      string // the hunk's lines, +/-/space marked
		want       []string
	}{
		{"quote in a block comment", "x_test.go", "+\t/* \" */ t.Skip(\"temporary\")\n", []string{AddedSkip}},
		{"regex after if (…)", "a.test.ts", "+if (ready) /test.only(foo)/.test(label);\n", nil},
		{"division after (…)", "a.test.ts", "+x = (a + b) / c; test.only('x', () => {});\n", []string{AddedOnly}},
		{"raw string opened mid-line", "x_test.go", "+\tdiff := `t.Skip(\"example\")\n+`\n", nil},
		{"code before a raw string", "x_test.go", "+\tt.Skip(\"real\"); s := `x\n+`\n", []string{AddedSkip}},
		{"test removed after */", "x_test.go", " /*\n-*/func TestGone(t *testing.T) {}\n+*/\n", []string{DeletedTest}},
		{"division on a continuation line", "a.test.ts", "+const ratio = (count\n+  / divisor); test.only('case', () => {}); // note\n", []string{AddedOnly}},
		{"regex on a continuation line", "a.test.ts", "+const hit = (\n+  /test.only\\(/.test(src));\n", nil},
		{"Python triple-quoted string", "test_docs.py", "+doc = \"\"\"\n+pytest.skip(\"example\")\n+\"\"\"\n", nil},
		{"skip after a triple quote closes", "test_docs.py", "+doc = \"\"\"\n+text\"\"\"; pytest.skip(\"real\")\n", []string{AddedSkip}},
		{"interpolation across lines", "a.test.ts", "+const label = `${\n+  test.only('case', () => {})\n+}`;\n", []string{AddedOnly}},
		{"template text across lines", "a.test.ts", "+const doc = `\n+test.only('example')\n+${name} test.only('example')`;\n", nil},
		{"nested template in interpolation", "a.test.ts", "+const s = `a ${ f(`b ${\n+  { k: 1 }.k } test.only('x')`) } c`; test.only('real', () => {});\n", []string{AddedOnly}},
	} {
		diff := "diff --git a/" + tc.file + " b/" + tc.file + "\n--- a/" + tc.file + "\n+++ b/" + tc.file + "\n@@ -1,3 +1,3 @@\n" + tc.lines
		var got []string
		for _, f := range Check(diff) {
			got = append(got, f.Kind)
		}
		if !slices.Equal(got, tc.want) {
			t.Errorf("%s: findings %v, want %v", tc.name, got, tc.want)
		}
	}
}
