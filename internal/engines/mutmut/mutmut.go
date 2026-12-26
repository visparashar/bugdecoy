// Package mutmut adapts mutmut 3, the mutation testing tool for Python.
//
// mutmut selects mutants by name, and names are per module and function. The
// adapter asks mutmut for the mutants of each changed module only, then keeps
// those whose source span lies on a changed line, using the spans mutmut
// records in mutants/<file>.meta.
package mutmut

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/visparashar/catchcheck/internal/engine"
	"github.com/visparashar/catchcheck/internal/mutant"
)

// Engine drives mutmut from the project root.
type Engine struct{}

// Name implements engine.Engine.
func (Engine) Name() string { return "mutmut" }

// Language implements engine.Engine.
func (Engine) Language() string { return "Python" }

// Tool implements engine.Engine.
func (Engine) Tool() string { return "mutmut" }

// Owns accepts Python modules that are not tests or packaging scripts.
func (Engine) Owns(path string) bool {
	if !strings.HasSuffix(path, ".py") {
		return false
	}
	base := filepath.Base(path)
	if strings.HasPrefix(base, "test_") || strings.HasSuffix(base, "_test.py") ||
		base == "conftest.py" || base == "setup.py" || base == "noxfile.py" {
		return false
	}
	return !engine.InDir(path, "tests", "test", "mutants", "docs", ".venv", "venv")
}

// ModuleName turns a project path into the dotted module name mutmut uses,
// following mutmut's own rule: drop ".py", drop a leading "src.", and let a
// package's __init__ stand for the package.
func ModuleName(path string) string {
	name := strings.TrimSuffix(path, ".py")
	name = strings.ReplaceAll(name, "/", ".")
	name = strings.TrimPrefix(name, "src.")
	name = strings.TrimSuffix(name, ".__init__")
	return name
}

// Run implements engine.Engine.
func (e Engine) Run(ctx context.Context, req engine.Request) ([]mutant.Mutant, error) {
	bin, err := req.Exec.LookPath("mutmut")
	if err != nil {
		return nil, &engine.Failure{Engine: e.Name(), Reason: "the mutmut command was not found",
			Hint: "install it in the project's environment with: pip install mutmut (version 3 or newer)"}
	}
	args := append([]string{"run"}, req.Args...)
	for _, f := range req.Files {
		args = append(args, Patterns(ModuleName(f), readLines(req.Root, f), changedLines(req, f))...)
	}
	res, err := req.Exec.Run(ctx, engine.Command{Dir: req.Root, Name: bin, Args: args}, req.Log)
	ignoreResults(filepath.Join(req.Root, "mutants"))
	if err != nil {
		return nil, err
	}
	if res.ExitCode != 0 {
		return nil, &engine.Failure{Engine: e.Name(), Reason: fmt.Sprintf("mutmut exited with code %d", res.ExitCode),
			Hint: "the tests must pass under `pytest` and [tool.mutmut] must point at the code (source_paths)",
			Log:  engine.Tail(res.Output, 30)}
	}
	show := func(name string) string {
		out, err := req.Exec.Run(ctx, engine.Command{Dir: req.Root, Name: bin, Args: []string{"show", name}}, nil)
		if err != nil || out.ExitCode != 0 {
			return ""
		}
		return out.Output
	}
	ms, err := Load(req.Root, req.Files, show)
	if err != nil {
		return nil, err
	}
	if skipped := unseen(req.Root, req.Files); len(skipped) > 0 {
		return ms, &engine.Failure{Engine: e.Name(), Reason: "mutmut did not look at " + strings.Join(skipped, ", "), Files: skipped,
			Hint: "add the code to source_paths under [tool.mutmut]; to skip a file there on purpose, list it in do_not_mutate"}
	}
	return ms, nil
}

// ignoreResults keeps mutmut's working copy out of git, as mutmut writes it
// into the project. It matters only for tidiness, so errors are ignored.
func ignoreResults(dir string) {
	ignore := filepath.Join(dir, ".gitignore")
	if exists(dir) && !exists(ignore) {
		_ = os.WriteFile(ignore, []byte("# mutmut's results are not source.\n*\n"), 0o644)
	}
}

// unseen returns the files mutmut never looked at because they are outside
// its source_paths. It copies every other file into mutants/, including the
// ones do_not_mutate excludes, and adds a .meta file to those it mutates.
func unseen(root string, files []string) []string {
	var out []string
	for _, f := range files {
		copied := filepath.Join(root, "mutants", filepath.FromSlash(f))
		if !exists(copied) && !exists(copied+".meta") {
			out = append(out, f)
		}
	}
	return out
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// Import implements engine.Importer. reportPath is the project's mutants/
// directory, which holds mutmut's results.
func (Engine) Import(root, reportPath string) ([]mutant.Mutant, error) {
	var files []string
	err := filepath.WalkDir(reportPath, func(p string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() && strings.HasSuffix(p, ".py.meta") {
			rel, _ := filepath.Rel(reportPath, p)
			files = append(files, filepath.ToSlash(strings.TrimSuffix(rel, ".meta")))
		}
		return err
	})
	if err != nil {
		return nil, err
	}
	sort.Strings(files)
	return loadFrom(root, reportPath, files, nil)
}

// meta mirrors mutants/<file>.meta.
type meta struct {
	ExitCodeByKey   map[string]*int  `json:"exit_code_by_key"`
	SourceSpanByKey map[string][]int `json:"source_span_by_key"`
}

// stats mirrors mutants/mutmut-stats.json.
type stats struct {
	TestsByFunction map[string][]string `json:"tests_by_mangled_function_name"`
}

// Load reads mutmut's results for files from root/mutants. show, if not nil,
// returns `mutmut show <name>` output for a mutant.
func Load(root string, files []string, show func(name string) string) ([]mutant.Mutant, error) {
	return loadFrom(root, filepath.Join(root, "mutants"), files, show)
}

func loadFrom(root, mutantsDir string, files []string, show func(string) string) ([]mutant.Mutant, error) {
	var st stats
	if data, err := os.ReadFile(filepath.Join(mutantsDir, "mutmut-stats.json")); err == nil {
		_ = json.Unmarshal(data, &st) // coverage names are optional extras
	}
	src := &engine.SourceLines{Root: root}
	var out []mutant.Mutant
	for _, f := range files {
		data, err := os.ReadFile(filepath.Join(mutantsDir, filepath.FromSlash(f)+".meta"))
		if os.IsNotExist(err) {
			continue // excluded by do_not_mutate, or unseen
		}
		if err != nil {
			return nil, err
		}
		var m meta
		if err := json.Unmarshal(data, &m); err != nil {
			return nil, fmt.Errorf("reading mutmut results for %s: %w", f, err)
		}
		for _, name := range sortedNames(m.ExitCodeByKey) {
			code := m.ExitCodeByKey[name]
			if code == nil {
				continue // not run in this session
			}
			span := m.SourceSpanByKey[name]
			if len(span) < 2 {
				continue
			}
			mu := mutant.Mutant{
				Engine:    "mutmut",
				File:      f,
				Line:      span[0],
				Column:    span[1] + 1,
				Function:  functionName(name),
				Mutator:   "mutmut",
				Original:  src.Line(f, span[0]),
				Status:    Status(*code),
				CoveredBy: st.TestsByFunction[mangled(name)],
			}
			known := false
			if show != nil {
				if before, after := ShowLines(show(name)); after != "" || before != "" {
					mu.Original, mu.Mutated, known = before, after, true
				}
			}
			if known {
				mu.Kind = mutant.ClassifyChange(mu.Original, mu.Mutated)
				mu.Description = describe(mu.Original, mu.Mutated)
			} else {
				mu.Kind = mutant.KindOther
				mu.Description = fmt.Sprintf("a mutation on this line (`mutmut show %s` shows it)", name)
			}
			out = append(out, mu)
		}
	}
	return out, nil
}

func sortedNames(m map[string]*int) []string {
	names := make([]string, 0, len(m))
	for k := range m {
		names = append(names, k)
	}
	sort.Strings(names)
	return names
}

// mangled strips the "__mutmut_N" suffix: "pkg.mod.x_f__mutmut_3" -> "pkg.mod.x_f".
func mangled(name string) string {
	if i := strings.Index(name, "__mutmut_"); i >= 0 {
		return name[:i]
	}
	return name
}

// functionName recovers "f" or "Class.f" from a mutant name.
func functionName(name string) string {
	m := mangled(name)
	last := m[strings.LastIndex(m, ".")+1:]
	if strings.HasPrefix(last, "xǁ") {
		parts := strings.Split(strings.TrimPrefix(last, "xǁ"), "ǁ")
		return strings.Join(parts, ".")
	}
	return strings.TrimPrefix(last, "x_")
}

// ShowLines extracts the changed line before and after from the unified diff
// that `mutmut show` prints.
func ShowLines(diff string) (before, after string) {
	for _, l := range strings.Split(diff, "\n") {
		switch {
		case strings.HasPrefix(l, "---") || strings.HasPrefix(l, "+++"):
		case strings.HasPrefix(l, "-") && before == "":
			before = strings.TrimSpace(l[1:])
		case strings.HasPrefix(l, "+") && after == "":
			after = strings.TrimSpace(l[1:])
		}
	}
	return before, after
}

func describe(before, after string) string {
	if before == "" && after == "" {
		return "mutated this line"
	}
	from, to := mutant.DiffCore(before, after)
	from, to = strings.TrimSpace(from), strings.TrimSpace(to)
	switch {
	case from == "" && to == "":
		return "mutated this line"
	case to == "":
		return fmt.Sprintf("removed `%s`", from)
	case from == "":
		return fmt.Sprintf("inserted `%s`", to)
	default:
		return fmt.Sprintf("`%s` became `%s`", from, to)
	}
}

// Status maps mutmut's exit-code verdicts (mutmut/stats.py) onto statuses.
func Status(code int) mutant.Status {
	switch code {
	case 1, 3:
		return mutant.Killed
	case 0:
		return mutant.Survived
	case 5, 33:
		return mutant.NoCoverage
	case 34:
		return mutant.Skipped
	case 36, 24, -24, 152, 255:
		return mutant.Timeout
	case 37: // caught by the type checker: the change could not even type-check
		return mutant.NotViable
	default: // segfaults, interrupts, suspicious results
		return mutant.Error
	}
}

func readLines(root, path string) []string {
	data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(path)))
	if err != nil {
		return nil
	}
	return strings.Split(string(data), "\n")
}

func changedLines(req engine.Request, path string) []int {
	if req.Scope == nil {
		return nil
	}
	var lines []int
	for _, r := range req.Scope.Files[path].Ranges() {
		for l := r.Start; l <= r.End; l++ {
			lines = append(lines, l)
		}
	}
	return lines
}
