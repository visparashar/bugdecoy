// Package cargomutants adapts cargo-mutants, the mutation testing tool for Rust.
//
// cargo-mutants scopes natively: --in-diff <patch> makes it generate mutants
// only inside the changed lines of the patch it is given.
package cargomutants

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/visparashar/catchcheck/internal/diffscope"
	"github.com/visparashar/catchcheck/internal/engine"
	"github.com/visparashar/catchcheck/internal/mutant"
)

// Engine drives cargo-mutants.
type Engine struct{}

// Name implements engine.Engine.
func (Engine) Name() string { return "cargo-mutants" }

// Language implements engine.Engine.
func (Engine) Language() string { return "Rust" }

// Tool implements engine.Engine.
func (Engine) Tool() string { return "cargo-mutants" }

// Owns accepts Rust sources outside integration-test, bench and example trees.
func (Engine) Owns(path string) bool {
	return strings.HasSuffix(path, ".rs") && !engine.InDir(path, "tests", "benches", "examples", "target") &&
		filepath.Base(path) != "build.rs"
}

// Run implements engine.Engine. It runs cargo-mutants once per Cargo workspace
// (a package outside any workspace counts as one), with a patch restricted to
// that workspace's files.
func (e Engine) Run(ctx context.Context, req engine.Request) ([]mutant.Mutant, error) {
	cargo, err := req.Exec.LookPath("cargo")
	if err != nil {
		return nil, &engine.Failure{Engine: e.Name(), Reason: "cargo was not found", Hint: "install Rust from https://rustup.rs"}
	}
	if _, err := req.Exec.LookPath("cargo-mutants"); err != nil {
		return nil, &engine.Failure{Engine: e.Name(), Reason: "cargo-mutants is not installed",
			Hint: "install it with: cargo install --locked cargo-mutants"}
	}
	// Cargo prints real paths, so compare them with the real project root.
	root, err := filepath.EvalSymlinks(req.Root)
	if err != nil {
		return nil, err
	}
	workspaces, orphans, err := byWorkspace(ctx, req, cargo, root)
	if err != nil {
		return nil, err
	}
	var all []mutant.Mutant
	for i, ws := range engine.SortedKeys(workspaces) {
		ms, err := e.runWorkspace(ctx, req, cargo, ws, workspaces[ws], filepath.Join(req.WorkDir, strconv.Itoa(i)))
		if err != nil {
			return nil, err
		}
		for _, m := range ms {
			m.File = relPath(root, filepath.Join(ws, filepath.FromSlash(m.File)))
			all = append(all, m)
		}
	}
	if len(orphans) > 0 {
		return all, &engine.Failure{Engine: e.Name(), Reason: "no Cargo.toml found above " + strings.Join(orphans, ", "), Files: orphans}
	}
	return all, nil
}

// runWorkspace mutates files, which are relative to the workspace directory
// ws, and returns mutants with paths relative to it too.
func (e Engine) runWorkspace(ctx context.Context, req engine.Request, cargo, ws string, files []string, out string) ([]mutant.Mutant, error) {
	scope := diffscope.Scope{Root: ws, MergeBase: req.Scope.MergeBase}
	patch, err := scope.Patch(ctx, req.Git, files)
	if err != nil {
		return nil, err
	}
	patchPath := out + ".diff"
	if err := os.WriteFile(patchPath, []byte(patch), 0o600); err != nil {
		return nil, err
	}
	cmd := engine.Command{
		Dir:  ws,
		Name: cargo,
		// Without --workspace, a workspace whose root is itself a package
		// would have only that package mutated.
		Args: []string{"mutants", "--workspace", "--in-diff", patchPath, "--output", out, "--no-shuffle", "--colors", "never"},
	}
	cmd.Args = append(cmd.Args, req.Args...)
	res, err := req.Exec.Run(ctx, cmd, req.Log)
	if err != nil {
		return nil, err
	}
	// 0: all caught, 2: some missed, 3: some timed out. 4 means the
	// unmutated tests failed, which makes every verdict meaningless.
	switch res.ExitCode {
	case 0, 2, 3:
	case 4:
		return nil, &engine.Failure{Engine: e.Name(), Reason: "the tests fail without any mutation",
			Hint: "make `cargo test` pass first", Log: engine.Tail(res.Output, 30)}
	default:
		return nil, &engine.Failure{Engine: e.Name(), Reason: fmt.Sprintf("cargo mutants exited with code %d", res.ExitCode),
			Hint: "run `" + cmd.String() + "` in " + ws + " to see the full error", Log: engine.Tail(res.Output, 30)}
	}
	return Load(filepath.Join(out, "mutants.out"))
}

// Import implements engine.Importer. reportPath is a mutants.out directory
// or the outcomes.json inside it.
func (Engine) Import(_ string, reportPath string) ([]mutant.Mutant, error) {
	dir := reportPath
	if filepath.Base(reportPath) == "outcomes.json" {
		dir = filepath.Dir(reportPath)
	}
	return Load(dir)
}

// byWorkspace groups the changed files by the workspace directory Cargo says
// they belong to, as paths relative to it. The workspace can be above the
// project root, when the project is one member of it. Files outside any
// package are returned in orphans.
func byWorkspace(ctx context.Context, req engine.Request, cargo, root string) (groups map[string][]string, orphans []string, err error) {
	packages, orphans := engine.GroupByModule(root, req.Files, "Cargo.toml")
	groups = map[string][]string{}
	for _, pkg := range engine.SortedKeys(packages) {
		ws, err := workspaceRoot(ctx, req.Exec, cargo, filepath.Join(root, filepath.FromSlash(pkg)))
		if err != nil {
			return nil, nil, err
		}
		for _, f := range packages[pkg] {
			groups[ws] = append(groups[ws], relPath(ws, filepath.Join(root, filepath.FromSlash(f))))
		}
	}
	return groups, orphans, nil
}

// workspaceRoot asks Cargo for the workspace directory of the package in dir.
// If Cargo cannot tell, it is dir itself, where cargo-mutants will then fail
// with Cargo's own explanation.
func workspaceRoot(ctx context.Context, exec engine.Executor, cargo, dir string) (string, error) {
	res, err := exec.Run(ctx, engine.Command{Dir: dir, Name: cargo,
		Args: []string{"locate-project", "--workspace", "--message-format", "plain"}}, nil)
	if err != nil {
		return "", err
	}
	for _, line := range strings.Split(res.Output, "\n") { // warnings may surround the path
		if line = strings.TrimSpace(line); filepath.IsAbs(line) && filepath.Base(line) == "Cargo.toml" {
			return filepath.Dir(line), nil
		}
	}
	return dir, nil
}

// relPath is path relative to dir, with slashes. Both are absolute.
func relPath(dir, path string) string {
	rel, err := filepath.Rel(dir, path)
	if err != nil { // different Windows drives
		rel = path
	}
	return filepath.ToSlash(rel)
}

type outcomes struct {
	Outcomes []struct {
		Scenario json.RawMessage `json:"scenario"`
		Summary  string          `json:"summary"`
		DiffPath *string         `json:"diff_path"`
	} `json:"outcomes"`
}

type scenario struct {
	Mutant *struct {
		Name     string `json:"name"`
		File     string `json:"file"`
		Function *struct {
			Name string `json:"function_name"`
		} `json:"function"`
		Span struct {
			Start struct {
				Line   int `json:"line"`
				Column int `json:"column"`
			} `json:"start"`
		} `json:"span"`
		Replacement string `json:"replacement"`
		Genre       string `json:"genre"`
	} `json:"Mutant"`
}

// Load reads outcomes.json from a mutants.out directory. The mutants' paths
// are relative to the workspace cargo-mutants ran in.
func Load(outDir string) ([]mutant.Mutant, error) {
	data, err := os.ReadFile(filepath.Join(outDir, "outcomes.json"))
	if os.IsNotExist(err) {
		return nil, nil // an empty diff produces no output directory
	}
	if err != nil {
		return nil, err
	}
	return Parse(data, func(rel string) string {
		return mutatedLine(filepath.Join(outDir, filepath.FromSlash(rel)))
	})
}

// Parse maps outcomes.json onto mutants. readDiff, if not nil, returns the
// mutated line from a mutant's diff file.
func Parse(data []byte, readDiff func(rel string) string) ([]mutant.Mutant, error) {
	var o outcomes
	if err := json.Unmarshal(data, &o); err != nil {
		return nil, fmt.Errorf("reading cargo-mutants outcomes: %w", err)
	}
	var out []mutant.Mutant
	for _, oc := range o.Outcomes {
		var sc scenario
		if json.Unmarshal(oc.Scenario, &sc) != nil || sc.Mutant == nil {
			continue // the baseline scenario is a plain string
		}
		m := sc.Mutant
		desc := m.Name
		if i := strings.Index(desc, ": "); i >= 0 {
			desc = desc[i+2:]
		}
		mu := mutant.Mutant{
			Engine:      "cargo-mutants",
			File:        filepath.ToSlash(m.File),
			Line:        m.Span.Start.Line,
			Column:      m.Span.Start.Column,
			Mutator:     m.Genre,
			Kind:        mutant.Classify(m.Genre, desc),
			Description: desc,
			Status:      status(oc.Summary),
		}
		if m.Function != nil {
			mu.Function = m.Function.Name
		}
		if oc.DiffPath != nil && readDiff != nil {
			mu.Mutated = readDiff(*oc.DiffPath)
		}
		out = append(out, mu)
	}
	return out, nil
}

// changeMarker is the comment cargo-mutants puts next to its edit.
const changeMarker = "/* ~ changed by cargo-mutants ~ */"

// mutatedLine returns the first added line of a unified diff file.
func mutatedLine(path string) string {
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	for _, l := range strings.Split(string(data), "\n") {
		if strings.HasPrefix(l, "+") && !strings.HasPrefix(l, "+++") {
			l = strings.ReplaceAll(l[1:], changeMarker, "")
			return strings.Join(strings.Fields(l), " ")
		}
	}
	return ""
}

func status(summary string) mutant.Status {
	switch summary {
	case "CaughtMutant":
		return mutant.Killed
	case "MissedMutant":
		return mutant.Survived
	case "Timeout":
		return mutant.Timeout
	case "Unviable":
		return mutant.NotViable
	default:
		return mutant.Error
	}
}
