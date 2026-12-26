// Package scripts_test tests the scripts that decide what a release contains.
package scripts_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// repo is a temporary repository with its own copy of next-version.sh.
type repo struct {
	t   *testing.T
	dir string
}

func newRepo(t *testing.T) repo {
	t.Helper()
	script, err := os.ReadFile("next-version.sh")
	if err != nil {
		t.Fatal(err)
	}
	r := repo{t, t.TempDir()}
	r.git("init", "-q", "-b", "main")
	r.write("scripts/next-version.sh", string(script))
	r.write("CHANGELOG.md", "# Changelog\n\n## Unreleased\n\n- Something.\n")
	r.commit("cmd/tool/main.go")
	return r
}

func (r repo) git(args ...string) {
	r.t.Helper()
	args = append([]string{"-c", "user.name=test", "-c", "user.email=test@example.invalid", "-c", "commit.gpgsign=false", "-c", "tag.gpgsign=false"}, args...)
	cmd := exec.Command("git", args...)
	cmd.Dir = r.dir
	if out, err := cmd.CombinedOutput(); err != nil {
		r.t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func (r repo) write(name, content string) {
	r.t.Helper()
	path := filepath.Join(r.dir, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		r.t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		r.t.Fatal(err)
	}
}

// commit changes each file and commits everything.
func (r repo) commit(files ...string) {
	r.t.Helper()
	for _, f := range files {
		old, _ := os.ReadFile(filepath.Join(r.dir, f))
		r.write(f, string(old)+"changed\n")
	}
	r.git("add", "-A")
	r.git("commit", "-q", "-m", "change")
}

// heading puts a heading above the older ones in CHANGELOG.md.
func (r repo) heading(h string) {
	r.t.Helper()
	old, err := os.ReadFile(filepath.Join(r.dir, "CHANGELOG.md"))
	if err != nil {
		r.t.Fatal(err)
	}
	r.write("CHANGELOG.md", strings.Replace(string(old), "\n## ", "\n"+h+"\n\n## ", 1))
	r.commit()
}

func (r repo) next() string {
	r.t.Helper()
	cmd := exec.Command("bash", filepath.Join(r.dir, "scripts", "next-version.sh"))
	var stderr strings.Builder
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		r.t.Fatalf("next-version.sh: %v\n%s", err, stderr.String())
	}
	if stderr.Len() == 0 {
		r.t.Error("next-version.sh gave no reason")
	}
	return strings.TrimSpace(string(out))
}

func TestNextVersion(t *testing.T) {
	released := func(r repo) { r.heading("## v0.1.0"); r.git("tag", "v0.1.0") }
	tests := []struct {
		name  string
		setup func(r repo)
		want  string
	}{
		{"no release and no heading", func(r repo) {}, ""},
		{"first release", func(r repo) { r.heading("## v0.1.0") }, "v0.1.0"},
		{"same commit again", released, ""},
		{"code changed", func(r repo) { released(r); r.commit("internal/a/a.go") }, "v0.1.1"},
		{"action changed", func(r repo) { released(r); r.commit("action.yml") }, "v0.1.1"},
		{"dependency changed", func(r repo) { released(r); r.commit("go.mod") }, "v0.1.1"},
		{"only things nobody runs", func(r repo) {
			released(r)
			r.commit("README.md", "docs/a.md", ".github/workflows/ci.yml", "scripts/demo.sh", "examples/go/base/a.go",
				"internal/a/a_test.go", "internal/a/testdata/x/a.json", "internal/engine/enginetest/enginetest.go")
		}, ""},
		{"code changed before docs", func(r repo) { released(r); r.commit("internal/a/a.go"); r.commit("README.md") }, "v0.1.1"},
		{"code changed and changed back", func(r repo) {
			released(r)
			r.commit("internal/a/a.go")
			r.git("rm", "-q", "internal/a/a.go")
			r.commit()
		}, ""},
		{"code removed", func(r repo) { released(r); r.git("rm", "-q", "cmd/tool/main.go"); r.commit() }, "v0.1.1"},
		{"numbers, not text", func(r repo) {
			released(r)
			r.git("tag", "v0.1.9")
			r.git("tag", "v0.1.10")
			r.commit("internal/a/a.go")
		}, "v0.1.11"},
		{"heading names a minor version", func(r repo) { released(r); r.commit("internal/a/a.go"); r.heading("## v0.2.0") }, "v0.2.0"},
		{"heading without a code change", func(r repo) { released(r); r.heading("## v0.2.0") }, "v0.2.0"},
		{"heading with brackets and a date", func(r repo) { released(r); r.heading("## [0.10.0] - 2027-01-31") }, "v0.10.0"},
		{"heading lower than the last release", func(r repo) {
			released(r)
			r.git("tag", "v1.0.0")
			r.heading("## v0.9.9")
			r.commit("internal/a/a.go")
		}, "v1.0.1"},
		{"major tag and pre-release are not releases", func(r repo) {
			released(r)
			r.git("tag", "v0")
			r.commit("internal/a/a.go")
			r.git("tag", "v0.2.0-rc.1")
		}, "v0.1.1"},
		{"older commit than the last release", func(r repo) {
			released(r)
			r.commit("internal/a/a.go")
			r.commit("internal/a/a.go")
			r.git("tag", "v0.1.1")
			r.git("checkout", "-q", "HEAD~1")
		}, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			r := newRepo(t)
			tt.setup(r)
			if got := r.next(); got != tt.want {
				t.Errorf("next version = %q, want %q", got, tt.want)
			}
		})
	}
}
