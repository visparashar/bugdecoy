package diffscope_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"

	"github.com/visparashar/catchcheck/internal/diffscope"
	"github.com/visparashar/catchcheck/internal/engine/enginetest"
)

func lines(ls diffscope.LineSet) []int {
	var out []int
	for _, r := range ls.Ranges() {
		for l := r.Start; l <= r.End; l++ {
			out = append(out, l)
		}
	}
	return out
}

func TestParseUnifiedDiff(t *testing.T) {
	diff := `diff --git a/src/a.go b/src/a.go
index 1..2 100644
--- a/src/a.go
+++ b/src/a.go
@@ -3,0 +4,2 @@ func a() {
+	x := 1
+	y := 2
@@ -10 +12 @@
-old
+new
@@ -20,3 +22,0 @@
-gone
-gone
-gone
diff --git a/deleted.go b/deleted.go
--- a/deleted.go
+++ /dev/null
@@ -1,2 +0,0 @@
-a
-b
diff --git a/new.py b/new.py
--- /dev/null
+++ b/new.py
@@ -0,0 +1,3 @@
+a
+b
+c
diff --git "a/odd name.js" "b/odd name.js"
--- "a/odd name.js"
+++ "b/odd name.js"
@@ -1 +1 @@
-x
+y
`
	got, err := diffscope.ParseUnifiedDiff(strings.NewReader(diff))
	if err != nil {
		t.Fatal(err)
	}
	want := map[string][]int{
		"src/a.go":    {4, 5, 12},
		"new.py":      {1, 2, 3},
		"odd name.js": {1},
	}
	if len(got) != len(want) {
		t.Fatalf("files = %v, want %v", keys(got), keys(want))
	}
	for f, w := range want {
		if g := lines(got[f]); !reflect.DeepEqual(g, w) {
			t.Errorf("%s: lines %v, want %v", f, g, w)
		}
	}
}

func TestParseUnifiedDiffRejectsMalformedHunk(t *testing.T) {
	for _, h := range []string{"@@ -1 x @@", "@@ -1 +a,2 @@", "@@ -1 +3,b @@", "@@ -1", "@@ -1 2 @@", "@@ -1,z +2 @@"} {
		_, err := diffscope.ParseUnifiedDiff(strings.NewReader("+++ b/a.go\n" + h + "\n"))
		if err == nil {
			t.Errorf("no error for %q", h)
		}
	}
}

func keys(m any) []string {
	var out []string
	switch v := m.(type) {
	case map[string]diffscope.LineSet:
		for k := range v {
			out = append(out, k)
		}
	case map[string][]int:
		for k := range v {
			out = append(out, k)
		}
	}
	return out
}

func TestRangesMergesAdjacentLines(t *testing.T) {
	ls := diffscope.LineSet{}
	ls.Add(5, 7)
	ls.Add(8, 8)
	ls.Add(10, 10)
	ls.Add(1, 1)
	want := []diffscope.Range{{1, 1}, {5, 8}, {10, 10}}
	if got := ls.Ranges(); !reflect.DeepEqual(got, want) {
		t.Errorf("Ranges = %v, want %v", got, want)
	}
	if !ls.Has(6) || ls.Has(9) {
		t.Error("Has is wrong")
	}
}

func TestScopeHelpers(t *testing.T) {
	a, b := diffscope.LineSet{}, diffscope.LineSet{}
	a.Add(1, 3)
	b.Add(7, 7)
	s := &diffscope.Scope{Files: map[string]diffscope.LineSet{"b.go": b, "a.go": a, "c.txt": {}}}
	if !s.Contains("a.go", 2) || s.Contains("a.go", 4) || s.Contains("x.go", 1) {
		t.Error("Contains is wrong")
	}
	if got := s.Paths(func(p string) bool { return strings.HasSuffix(p, ".go") }); !reflect.DeepEqual(got, []string{"a.go", "b.go"}) {
		t.Errorf("Paths = %v", got)
	}
	if got := s.Paths(nil); len(got) != 3 {
		t.Errorf("Paths(nil) = %v", got)
	}
	if s.LineCount() != 4 {
		t.Errorf("LineCount = %d, want 4", s.LineCount())
	}
}

func TestComputeAgainstRealRepository(t *testing.T) {
	root := enginetest.Repo(t,
		map[string]string{"a.go": "package a\n\nfunc A() {}\n", "keep.go": "package a\n"},
		map[string]string{"a.go": "package a\n\nfunc A() {}\n\nfunc B() int { return 1 }\n", "new.go": "package a\nvar X = 1", "empty.go": ""})
	enginetest.Git(t, root, "checkout", "-q", "-b", "feature")
	enginetest.WriteFile(t, filepath.Join(root, "committed.go"), []byte("package a\nvar C = 3\n"))
	enginetest.Git(t, root, "add", "committed.go")
	enginetest.Git(t, root, "commit", "-q", "-m", "feature work")

	s, err := diffscope.Compute(context.Background(), diffscope.ExecGit{}, root, "main")
	if err != nil {
		t.Fatal(err)
	}
	want := map[string][]int{
		"a.go":         {4, 5},
		"new.go":       {1, 2},
		"committed.go": {1, 2},
	}
	if len(s.Files) != len(want) {
		t.Fatalf("files = %v", keys(s.Files))
	}
	for f, w := range want {
		if g := lines(s.Files[f]); !reflect.DeepEqual(g, w) {
			t.Errorf("%s: lines %v, want %v", f, g, w)
		}
	}
	if s.Base != "main" || len(s.MergeBase) != 40 {
		t.Errorf("base %q, merge base %q", s.Base, s.MergeBase)
	}

	patch, err := s.Patch(context.Background(), diffscope.ExecGit{}, []string{"a.go", "new.go"})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"+++ b/a.go", "+func B() int { return 1 }", "+++ b/new.go", "+var X = 1"} {
		if !strings.Contains(patch, want) {
			t.Errorf("patch lacks %q:\n%s", want, patch)
		}
	}
	if p, _ := s.Patch(context.Background(), diffscope.ExecGit{}, nil); p != "" {
		t.Error("patch of no paths is not empty")
	}
}

// Paths must come out right whatever the user's git config says and whatever
// the files are called: a misread path is a change that nobody checks.
func TestPathsSurviveGitConfigAndOddNames(t *testing.T) {
	names := []string{"b/prix_été.go", "with space.go", "tab\there.go"}
	if runtime.GOOS == "windows" {
		names = names[:2]
	}
	for _, setting := range []string{"", "diff.mnemonicPrefix", "diff.noprefix"} {
		base, head := map[string]string{}, map[string]string{}
		for _, n := range names {
			base[n] = "a\n"
			head[n] = "a\nb\n"
			head["new "+n] = "x\n"
		}
		root := enginetest.Repo(t, base, head)
		if setting != "" {
			enginetest.Git(t, root, "config", setting, "true")
		}
		s, err := diffscope.Compute(context.Background(), diffscope.ExecGit{}, root, "main")
		if err != nil {
			t.Fatal(err)
		}
		if len(s.Files) != 2*len(names) {
			t.Errorf("%q: files = %q", setting, keys(s.Files))
		}
		for _, n := range names {
			if !s.Contains(n, 2) || s.Contains(n, 1) || !s.Contains("new "+n, 1) {
				t.Errorf("%q: the change to %q was lost: %q", setting, n, keys(s.Files))
			}
		}
		patch, err := s.Patch(context.Background(), diffscope.ExecGit{}, []string{"b/prix_été.go", "new b/prix_été.go"})
		if err != nil {
			t.Fatal(err)
		}
		for _, want := range []string{"--- a/b/prix_été.go\n", "+++ b/b/prix_été.go\n", "+++ b/new b/prix_été.go"} {
			if !strings.Contains(patch, want) {
				t.Errorf("%q: patch lacks %q:\n%s", setting, want, patch)
			}
		}
	}
}

func TestComputeRejectsUnknownBase(t *testing.T) {
	root := enginetest.Repo(t, map[string]string{"a": "a"}, nil)
	_, err := diffscope.Compute(context.Background(), diffscope.ExecGit{}, root, "no-such-branch")
	if err == nil || !strings.Contains(err.Error(), "no-such-branch") {
		t.Fatalf("err = %v", err)
	}
}

type fakeGit struct {
	responses map[string]string
	fail      map[string]bool
}

func (f fakeGit) Run(_ context.Context, _ string, args ...string) (string, error) {
	key := args[0]
	if f.fail[key] {
		return "", errors.New(key + " failed")
	}
	return f.responses[key], nil
}

func TestComputeReportsGitFailures(t *testing.T) {
	for _, step := range []string{"diff", "ls-files"} {
		g := fakeGit{responses: map[string]string{"merge-base": "abc\n"}, fail: map[string]bool{step: true}}
		if _, err := diffscope.Compute(context.Background(), g, t.TempDir(), "main"); err == nil {
			t.Errorf("no error when git %s fails", step)
		}
	}
}

func TestComputeFallsBackWhenNoMergeBase(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "u.go"), []byte("a\nb\nc"), 0o644); err != nil {
		t.Fatal(err)
	}
	g := fakeGit{
		responses: map[string]string{"diff": "+++ b/x.go\n@@ -0,0 +1 @@\n+x\n", "ls-files": "u.go\x00missing.go\x00"},
		fail:      map[string]bool{"merge-base": true},
	}
	s, err := diffscope.Compute(context.Background(), g, dir, "v1.0")
	if err != nil {
		t.Fatal(err)
	}
	if s.MergeBase != "v1.0" {
		t.Errorf("merge base = %q, want the base itself", s.MergeBase)
	}
	if got := lines(s.Files["u.go"]); !reflect.DeepEqual(got, []int{1, 2, 3}) {
		t.Errorf("untracked file without trailing newline: lines %v", got)
	}
	if _, ok := s.Files["missing.go"]; ok {
		t.Error("an unreadable untracked file was included")
	}
}

func TestExecGitReportsStderr(t *testing.T) {
	_, err := diffscope.ExecGit{}.Run(context.Background(), t.TempDir(), "rev-parse", "--verify", "nope")
	if err == nil {
		t.Fatal("expected an error outside a repository")
	}
}

func TestExecGitTreatsExitOneAsFailureExceptNoIndexDiff(t *testing.T) {
	root := enginetest.Repo(t, map[string]string{"a.txt": "a\n"}, map[string]string{"a.txt": "b\n"})
	ctx := context.Background()
	// Both commands exit 1; only diff --no-index means "files differ".
	if _, err := (diffscope.ExecGit{}).Run(ctx, root, "rev-parse", "--verify", "--quiet", "nope"); err == nil {
		t.Error("rev-parse exit 1 was treated as success")
	}
	if _, err := (diffscope.ExecGit{}).Run(ctx, root, "diff", "--quiet"); err == nil {
		t.Error("diff --quiet exit 1 was treated as success")
	}
	out, err := diffscope.ExecGit{}.Run(ctx, root, "diff", "--no-index", "--", "/dev/null", "a.txt")
	if err != nil || !strings.Contains(out, "+b") {
		t.Errorf("diff --no-index: %q, %v", out, err)
	}
}

func TestComputeIgnoresEmptyMergeBase(t *testing.T) {
	g := fakeGit{responses: map[string]string{"merge-base": "  \n"}}
	s, err := diffscope.Compute(context.Background(), g, t.TempDir(), "v2")
	if err != nil {
		t.Fatal(err)
	}
	if s.MergeBase != "v2" {
		t.Errorf("merge base = %q, want the base", s.MergeBase)
	}
}

func TestParseUnifiedDiffHandlesLongLines(t *testing.T) {
	long := strings.Repeat("x", 200*1024)
	diff := "+++ b/big.js\n@@ -0,0 +1,2 @@\n+" + long + "\n+y\n"
	got, err := diffscope.ParseUnifiedDiff(strings.NewReader(diff))
	if err != nil {
		t.Fatal(err)
	}
	if g := lines(got["big.js"]); !reflect.DeepEqual(g, []int{1, 2}) {
		t.Errorf("lines = %v", g)
	}
}

func TestParseUnifiedDiffHeaders(t *testing.T) {
	diff := "+++ b/a.go\t2026-01-01\n@@ -1 +7 @@\n+x\n+++ \"b/q\\\"uote.go\"\n@@ -1 +2,1 @@ ctx\n+y\n"
	got, err := diffscope.ParseUnifiedDiff(strings.NewReader(diff))
	if err != nil {
		t.Fatal(err)
	}
	if g := lines(got["a.go"]); !reflect.DeepEqual(g, []int{7}) {
		t.Errorf("a.go lines = %v", g)
	}
	if g := lines(got[`q"uote.go`]); !reflect.DeepEqual(g, []int{2}) {
		t.Errorf("quoted path lines = %v (files %v)", g, keys(got))
	}
	// A hunk before any file header is ignored, not attributed to a file.
	if got, _ := diffscope.ParseUnifiedDiff(strings.NewReader("@@ -1 +1 @@\n+x\n")); len(got) != 0 {
		t.Errorf("orphan hunk produced %v", keys(got))
	}
}

func TestComputeCountsWhatWasRemoved(t *testing.T) {
	root := enginetest.Repo(t, map[string]string{
		"guard.go":   "package a\n\nfunc A(x int) int {\n\tif x < 0 {\n\t\treturn 0\n\t}\n\treturn x\n}\n",
		"edit.go":    "package a\n\nvar X = 1\nvar Y = 2\n",
		"grown.go":   "package a\n\nvar K = 1\nvar L = 1\n",
		"comment.go": "package a\n\n// B is b.\n/* more */\n\nvar B = 1\n",
		"dashes.lua": "-- one\n-- two\nx = 1\ny = 2\nz = 3\n",
		"gone.go":    "package a\n\nvar Z = 1\n",
	}, map[string]string{
		"guard.go":   "package a\n\nfunc A(x int) int {\n\treturn x\n}\n",
		"edit.go":    "package a\n\nvar X = 3\n",
		"grown.go":   "package a\n\nvar J = 1\nvar J2 = 1\nvar K = 1\n",
		"comment.go": "package a\n\nvar B = 1\n",
		"dashes.lua": "x = 1\n++ y\nz = 4\n",
	})
	if err := os.Remove(filepath.Join(root, "gone.go")); err != nil {
		t.Fatal(err)
	}
	s, err := diffscope.Compute(context.Background(), diffscope.ExecGit{}, root, "main")
	if err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]diffscope.Removal{
		"guard.go":   {Net: 2, Pure: 2},
		"edit.go":    {Net: 1},
		"grown.go":   {Net: -1, Pure: 1},
		"comment.go": {},
		"gone.go":    {Net: 2, Pure: 2},
	} {
		if got := s.Removed[path]; got != want {
			t.Errorf("Removed[%s] = %+v, want %+v", path, got, want)
		}
	}
	// "-- one" and "++ y" look like file headers in a diff and are not.
	if got := lines(s.Files["dashes.lua"]); len(got) != 2 || got[0] != 2 || got[1] != 3 || len(s.Files) != 3 {
		t.Errorf("dashes.lua lines = %v, files = %v", got, keys(s.Files))
	}
}

// Adding a file or a comment removes nothing, and context lines do not make
// the parser lose its place before the next file.
func TestComputeReadsContextAndNewFiles(t *testing.T) {
	diff := "--- a/a.go\n+++ b/a.go\n@@ -1,3 +1,3 @@\n var a\n-var b\n+var c\n var d\n" +
		"--- a/b.go\n+++ b/b.go\n@@ -4 +3,0 @@\n-var x\n" +
		"--- /dev/null\n+++ b/new.go\n@@ -0,0 +1 @@\n+var y\n" +
		"--- a/c.go\n+++ b/c.go\n@@ -1,0 +2 @@\n+// note\n"
	git := fakeGit{responses: map[string]string{"diff": diff}}
	s, err := diffscope.Compute(context.Background(), git, t.TempDir(), "main")
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]diffscope.Removal{"a.go": {}, "b.go": {Net: 1, Pure: 1}}
	if !reflect.DeepEqual(s.Removed, want) {
		t.Errorf("Removed = %+v, want %+v", s.Removed, want)
	}
	if got := s.Paths(nil); !reflect.DeepEqual(got, []string{"a.go", "c.go", "new.go"}) {
		t.Errorf("files = %q", got)
	}
}
