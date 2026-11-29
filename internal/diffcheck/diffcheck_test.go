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
