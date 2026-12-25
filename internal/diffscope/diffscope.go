// Package diffscope works out which lines a change touched. The result scopes
// every engine run, so mutation testing covers the change and nothing else.
package diffscope

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// LineSet is a set of 1-based line numbers.
type LineSet map[int]struct{}

// Add puts lines from..to (inclusive) in the set.
func (s LineSet) Add(from, to int) {
	for l := from; l <= to; l++ {
		s[l] = struct{}{}
	}
}

// Has reports whether line is in the set.
func (s LineSet) Has(line int) bool {
	_, ok := s[line]
	return ok
}

// Range is an inclusive span of lines.
type Range struct{ Start, End int }

// Ranges returns the set as sorted, merged ranges.
func (s LineSet) Ranges() []Range {
	lines := make([]int, 0, len(s))
	for l := range s {
		lines = append(lines, l)
	}
	sort.Ints(lines)
	var out []Range
	for _, l := range lines {
		if n := len(out); n > 0 && out[n-1].End+1 == l {
			out[n-1].End = l
			continue
		}
		out = append(out, Range{l, l})
	}
	return out
}

// Scope is the set of changed lines per file, relative to the project root.
type Scope struct {
	Root      string             // absolute project root
	Base      string             // the ref the user asked to compare against
	MergeBase string             // the commit the diff was taken from
	Files     map[string]LineSet // slash-separated paths relative to Root
}

// Contains reports whether file:line is part of the change.
func (s *Scope) Contains(file string, line int) bool {
	ls, ok := s.Files[file]
	return ok && ls.Has(line)
}

// Paths returns the changed files that keep(path) accepts, sorted.
func (s *Scope) Paths(keep func(string) bool) []string {
	var out []string
	for p := range s.Files {
		if keep == nil || keep(p) {
			out = append(out, p)
		}
	}
	sort.Strings(out)
	return out
}

// LineCount is the total number of changed lines.
func (s *Scope) LineCount() int {
	n := 0
	for _, ls := range s.Files {
		n += len(ls)
	}
	return n
}

// Git runs git commands. It exists so tests can replace git.
type Git interface {
	Run(ctx context.Context, dir string, args ...string) (string, error)
}

// ExecGit runs the git binary found on PATH.
type ExecGit struct{}

// Run executes git in dir and returns its standard output. Paths are printed
// as they are: git would otherwise write "\303\251" for an "é" in a name.
func (ExecGit) Run(ctx context.Context, dir string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", append([]string{"-c", "core.quotePath=false"}, args...)...)
	cmd.Dir = dir
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		var exitErr *exec.ExitError
		// git diff --no-index exits 1 when the files differ; that is a result.
		if errors.As(err, &exitErr) && exitErr.ExitCode() == 1 && len(args) > 1 && args[0] == "diff" && contains(args, "--no-index") {
			return stdout.String(), nil
		}
		return "", fmt.Errorf("git %s: %w: %s", strings.Join(args, " "), err, strings.TrimSpace(stderr.String()))
	}
	return stdout.String(), nil
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// diffArgs starts every git diff whose paths are read back. The prefixes are
// spelled out because diff.mnemonicPrefix and diff.noprefix in a user's git
// config change them, and a path that is misread is a change nobody checks.
func diffArgs(args ...string) []string {
	return append([]string{"diff", "--no-color", "--no-ext-diff", "--src-prefix=a/", "--dst-prefix=b/"}, args...)
}

// untracked lists the files git does not know yet, limited to paths if any
// are given. NUL separators keep names with quotes or newlines intact.
func untracked(ctx context.Context, git Git, root string, paths ...string) ([]string, error) {
	out, err := git.Run(ctx, root, append([]string{"ls-files", "-z", "--others", "--exclude-standard", "--"}, paths...)...)
	if err != nil {
		return nil, err
	}
	return strings.FieldsFunc(out, func(r rune) bool { return r == 0 }), nil
}

// Compute finds the lines that differ between base and the working tree of
// the project at root. Committed, staged, unstaged and untracked changes all
// count, so the same command works in CI and while an agent is still editing.
func Compute(ctx context.Context, git Git, root, base string) (*Scope, error) {
	abs, err := filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	if _, err := git.Run(ctx, abs, "rev-parse", "--verify", "--quiet", base+"^{commit}"); err != nil {
		return nil, fmt.Errorf("base %q is not a commit in this repository (in CI, fetch it first, e.g. actions/checkout with fetch-depth: 0): %w", base, err)
	}
	mergeBase := base
	if out, err := git.Run(ctx, abs, "merge-base", base, "HEAD"); err == nil && strings.TrimSpace(out) != "" {
		mergeBase = strings.TrimSpace(out)
	}
	out, err := git.Run(ctx, abs, diffArgs("--relative", "-U0", "-M", mergeBase, "--")...)
	if err != nil {
		return nil, err
	}
	files, err := ParseUnifiedDiff(strings.NewReader(out))
	if err != nil {
		return nil, err
	}
	added, err := untracked(ctx, git, abs)
	if err != nil {
		return nil, err
	}
	for _, p := range added {
		n, err := countLines(filepath.Join(abs, filepath.FromSlash(p)))
		if err != nil || n == 0 {
			continue // unreadable or empty files cannot hold mutants
		}
		ls := LineSet{}
		ls.Add(1, n)
		files[p] = ls
	}
	return &Scope{Root: abs, Base: base, MergeBase: mergeBase, Files: files}, nil
}

// Patch returns a unified diff of the given paths from the merge base to the
// working tree, including untracked files, for engines that read a diff.
func (s *Scope) Patch(ctx context.Context, git Git, paths []string) (string, error) {
	if len(paths) == 0 {
		return "", nil
	}
	tracked, err := git.Run(ctx, s.Root, diffArgs(append([]string{"--relative", s.MergeBase, "--"}, paths...)...)...)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	b.WriteString(tracked)
	added, err := untracked(ctx, git, s.Root, paths...)
	if err != nil {
		return "", err
	}
	for _, p := range added {
		d, err := git.Run(ctx, s.Root, diffArgs("--no-index", "--", "/dev/null", p)...)
		if err != nil {
			return "", err
		}
		b.WriteString(d)
	}
	return b.String(), nil
}

// ParseUnifiedDiff reads a unified diff and returns the added or changed
// lines of each file on the new side. Deleted files and pure deletions
// contribute nothing, since removed code cannot be mutated.
func ParseUnifiedDiff(r io.Reader) (map[string]LineSet, error) {
	files := map[string]LineSet{}
	var current string
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 1024*1024), 64*1024*1024)
	for sc.Scan() {
		line := sc.Text()
		switch {
		case strings.HasPrefix(line, "+++ "):
			current = diffPath(strings.TrimPrefix(line, "+++ "))
		case strings.HasPrefix(line, "@@ ") && current != "":
			start, count, err := parseHunkNew(line)
			if err != nil {
				return nil, err
			}
			if count == 0 {
				continue
			}
			ls, ok := files[current]
			if !ok {
				ls = LineSet{}
				files[current] = ls
			}
			ls.Add(start, start+count-1)
		}
	}
	return files, sc.Err()
}

// diffPath turns "b/src/a.go", "\"b/odd name.go\"" or "/dev/null" into a
// repository path, or "" for a deleted file.
func diffPath(raw string) string {
	raw = strings.TrimSpace(raw)
	if i := strings.IndexByte(raw, '\t'); i >= 0 {
		raw = raw[:i]
	}
	if strings.HasPrefix(raw, `"`) {
		if unq, err := strconv.Unquote(raw); err == nil {
			raw = unq
		}
	}
	if raw == "/dev/null" {
		return ""
	}
	return strings.TrimPrefix(raw, "b/")
}

// parseHunkNew reads the new-file side of "@@ -a,b +c,d @@".
func parseHunkNew(header string) (start, count int, err error) {
	fields := strings.Fields(header)
	if len(fields) < 3 || !strings.HasPrefix(fields[2], "+") {
		return 0, 0, fmt.Errorf("malformed hunk header %q", header)
	}
	spec := strings.TrimPrefix(fields[2], "+")
	count = 1
	if i := strings.IndexByte(spec, ','); i >= 0 {
		if count, err = strconv.Atoi(spec[i+1:]); err != nil {
			return 0, 0, fmt.Errorf("malformed hunk header %q: %w", header, err)
		}
		spec = spec[:i]
	}
	if start, err = strconv.Atoi(spec); err != nil {
		return 0, 0, fmt.Errorf("malformed hunk header %q: %w", header, err)
	}
	return start, count, nil
}

func countLines(path string) (int, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return 0, err
	}
	if len(data) == 0 {
		return 0, nil
	}
	n := bytes.Count(data, []byte{'\n'})
	if data[len(data)-1] != '\n' {
		n++
	}
	return n, nil
}
