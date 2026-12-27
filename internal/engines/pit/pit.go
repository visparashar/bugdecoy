// Package pit adapts PIT (pitest), the mutation testing tool for the JVM, for
// Maven and Gradle builds.
//
// PIT selects code by class name. The adapter targets only the classes in the
// changed files (Foo.java becomes pkg.Foo*, which also covers inner and Kt
// classes) and the core then keeps only the mutants on changed lines. Results
// are read from PIT's XML report with the full mutation matrix, which names
// the tests that ran each mutant.
package pit

import (
	"context"
	"encoding/xml"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/visparashar/bugdecoy/internal/engine"
	"github.com/visparashar/bugdecoy/internal/mutant"
)

// sourceRoots are the conventional Maven/Gradle production source folders.
var sourceRoots = []string{"src/main/java/", "src/main/kotlin/"}

// testRoots are the conventional test source folders.
var testRoots = []string{"src/test/java", "src/test/kotlin"}

// Engine drives PIT through the project's own build tool.
type Engine struct{}

// Name implements engine.Engine.
func (Engine) Name() string { return "pit" }

// Language implements engine.Engine.
func (Engine) Language() string { return "Java/Kotlin" }

// Tool implements engine.Engine.
func (Engine) Tool() string { return "PIT" }

// Owns accepts .java and .kt files in a src/main source folder.
func (Engine) Owns(path string) bool {
	if !engine.HasExt(path, ".java", ".kt") || strings.HasSuffix(path, "package-info.java") ||
		strings.HasSuffix(path, "module-info.java") {
		return false
	}
	_, _, ok := splitSource(path)
	return ok
}

// splitSource splits "mod/src/main/java/com/x/Foo.java" into the module
// directory "mod" and the package-relative path "com/x/Foo.java".
func splitSource(path string) (module, rel string, ok bool) {
	for _, root := range sourceRoots {
		if path == root || strings.HasPrefix(path, root) {
			return ".", strings.TrimPrefix(path, root), true
		}
		if i := strings.Index(path, "/"+root); i >= 0 {
			return path[:i], path[i+len(root)+1:], true
		}
	}
	return "", "", false
}

// ClassGlob turns "com/x/Foo.java" into "com.x.Foo*".
func ClassGlob(rel string) string {
	rel = strings.TrimSuffix(strings.TrimSuffix(rel, ".java"), ".kt")
	return strings.ReplaceAll(rel, "/", ".") + "*"
}

// Run implements engine.Engine.
func (e Engine) Run(ctx context.Context, req engine.Request) ([]mutant.Mutant, error) {
	byModule := map[string][]string{}
	for _, f := range req.Files {
		mod, _, _ := splitSource(f)
		byModule[mod] = append(byModule[mod], f)
	}
	b, err := detectBuild(req.Root)
	if err != nil {
		return nil, &engine.Failure{Engine: e.Name(), Reason: err.Error()}
	}
	modules := engine.SortedKeys(byModule)
	for _, mod := range modules {
		_ = os.Remove(b.reportPath(req.Root, mod)) // never read a stale report
	}
	cmd, err := b.command(ctx, req, byModule)
	if err != nil {
		return nil, err
	}
	res, err := req.Exec.Run(ctx, cmd, req.Log)
	if err != nil {
		return nil, err
	}
	if res.ExitCode != 0 && staleClasses(res.Output) {
		// Classes compiled on another branch or commit are still in the
		// build directory and no longer match the sources. Build once from
		// clean, as a person would.
		if req.Note != nil {
			req.Note(b.cleanNote())
		}
		cmd = b.withClean(cmd)
		if res, err = req.Exec.Run(ctx, cmd, req.Log); err != nil {
			return nil, err
		}
	}
	if res.ExitCode != 0 {
		return nil, explain(e.Name(), b, cmd, res.Output)
	}
	var all []mutant.Mutant
	for _, mod := range modules {
		data, err := os.ReadFile(b.reportPath(req.Root, mod))
		if os.IsNotExist(err) {
			continue // PIT found no mutable code in this module's changed classes
		}
		if err != nil {
			return nil, err
		}
		ms, err := Parse(data, func(pkgPath string) string { return locate(req.Root, mod, pkgPath) })
		if err != nil {
			return nil, err
		}
		all = append(all, ms...)
	}
	return all, nil
}

// Import implements engine.Importer for a mutations.xml written by PIT.
func (Engine) Import(root, reportPath string) ([]mutant.Mutant, error) {
	data, err := os.ReadFile(reportPath)
	if err != nil {
		return nil, err
	}
	index := indexSources(root)
	return Parse(data, func(pkgPath string) string { return index[pkgPath] })
}

// locate finds the project path of a source file from its package path.
func locate(root, mod, pkgPath string) string {
	for _, sr := range sourceRoots {
		p := engine.Join(mod, sr+pkgPath)
		if _, err := os.Stat(filepath.Join(root, filepath.FromSlash(p))); err == nil {
			return p
		}
	}
	return engine.Join(mod, sourceRoots[0]+pkgPath)
}

// indexSources maps package paths ("com/x/Foo.java") to project paths for
// every production source file under root.
func indexSources(root string) map[string]string {
	index := map[string]string{}
	_ = filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return nil //nolint:nilerr // an unreadable entry is skipped, not fatal
		}
		if d.IsDir() && (d.Name() == ".git" || d.Name() == "node_modules" || d.Name() == "target" || d.Name() == "build") {
			return filepath.SkipDir
		}
		rel, _ := filepath.Rel(root, p)
		rel = filepath.ToSlash(rel)
		if _, pkgPath, ok := splitSource(rel); ok && !d.IsDir() {
			index[pkgPath] = rel
		}
		return nil
	})
	return index
}

// testGlobs lists the packages that hold tests, as "pkg.*" globs, so PIT
// considers every test that could cover the changed classes.
func testGlobs(dir string) []string {
	seen := map[string]bool{}
	for _, tr := range testRoots {
		base := filepath.Join(dir, filepath.FromSlash(tr))
		_ = filepath.WalkDir(base, func(p string, d os.DirEntry, err error) error {
			if err != nil || d.IsDir() || !engine.HasExt(p, ".java", ".kt") {
				return nil //nolint:nilerr // an unreadable entry is skipped, not fatal
			}
			rel, _ := filepath.Rel(base, filepath.Dir(p))
			pkg := strings.ReplaceAll(filepath.ToSlash(rel), "/", ".")
			if pkg == "." || pkg == "" {
				seen["*"] = true
			} else {
				seen[pkg+".*"] = true
			}
			return nil
		})
	}
	if seen["*"] || len(seen) == 0 {
		return []string{"*"}
	}
	globs := make([]string, 0, len(seen))
	for g := range seen {
		globs = append(globs, g)
	}
	sort.Strings(globs)
	return collapse(globs)
}

// collapse drops globs already covered by a broader one ("a.*" covers "a.b.*").
func collapse(globs []string) []string {
	var out []string
	for _, g := range globs {
		covered := false
		for _, o := range out {
			if strings.HasPrefix(g, strings.TrimSuffix(o, "*")) {
				covered = true
				break
			}
		}
		if !covered {
			out = append(out, g)
		}
	}
	return out
}

// report mirrors PIT's mutations.xml.
type report struct {
	Mutations []struct {
		Status           string `xml:"status,attr"`
		SourceFile       string `xml:"sourceFile"`
		MutatedClass     string `xml:"mutatedClass"`
		MutatedMethod    string `xml:"mutatedMethod"`
		LineNumber       int    `xml:"lineNumber"`
		Mutator          string `xml:"mutator"`
		KillingTests     string `xml:"killingTests"`
		SucceedingTests  string `xml:"succeedingTests"`
		CoveringTests    string `xml:"coveringTests"`
		KillingTestShort string `xml:"killingTest"`
		Description      string `xml:"description"`
	} `xml:"mutation"`
}

// Parse maps PIT's mutations.xml onto mutants. resolve turns a package path
// such as "com/x/Foo.java" into a project path.
func Parse(data []byte, resolve func(pkgPath string) string) ([]mutant.Mutant, error) {
	var r report
	if err := xml.Unmarshal(data, &r); err != nil {
		return nil, fmt.Errorf("reading PIT mutations.xml: %w", err)
	}
	var out []mutant.Mutant
	for _, m := range r.Mutations {
		pkg := ""
		if i := strings.LastIndex(m.MutatedClass, "."); i >= 0 {
			pkg = strings.ReplaceAll(m.MutatedClass[:i], ".", "/") + "/"
		}
		file := resolve(pkg + m.SourceFile)
		if file == "" {
			continue
		}
		mutator := m.Mutator[strings.LastIndex(m.Mutator, ".")+1:]
		killers := tests(m.KillingTests)
		if len(killers) == 0 {
			killers = tests(m.KillingTestShort)
		}
		covered := tests(m.CoveringTests)
		if len(covered) == 0 {
			covered = append(append([]string{}, killers...), tests(m.SucceedingTests)...)
		}
		out = append(out, mutant.Mutant{
			Engine:      "pit",
			File:        file,
			Line:        m.LineNumber,
			Function:    simpleClass(m.MutatedClass) + "." + m.MutatedMethod,
			Mutator:     mutator,
			Kind:        mutant.Classify(m.Mutator, m.Description),
			Description: m.Description,
			Status:      status(m.Status),
			CoveredBy:   covered,
			KilledBy:    killers,
		})
	}
	return out, nil
}

func simpleClass(fqcn string) string { return fqcn[strings.LastIndex(fqcn, ".")+1:] }

var junit5Re = regexp.MustCompile(`\[class:([^\]]+)\](?:/\[nested-class:([^\]]+)\])*/\[(?:method|test-template|test-factory):([^\]]+)\]`)

// tests splits PIT's "|"-separated test list into readable names, turning
// JUnit 5 unique ids into "FooTest.method()".
func tests(list string) []string {
	var out []string
	seen := map[string]bool{}
	for _, t := range strings.Split(list, "|") {
		t = strings.TrimSpace(t)
		if t == "" {
			continue
		}
		if m := junit5Re.FindStringSubmatch(t); m != nil {
			t = simpleClass(m[1]) + "." + m[3]
		} else if i := strings.Index(t, "("); i > 0 { // JUnit 4: method(com.x.FooTest)
			t = simpleClass(strings.TrimSuffix(t[i+1:], ")")) + "." + t[:i] + "()"
		}
		if !seen[t] {
			seen[t] = true
			out = append(out, t)
		}
	}
	return out
}

func status(s string) mutant.Status {
	switch s {
	case "KILLED":
		return mutant.Killed
	case "SURVIVED":
		return mutant.Survived
	case "NO_COVERAGE":
		return mutant.NoCoverage
	case "TIMED_OUT", "MEMORY_ERROR":
		return mutant.Timeout
	case "NON_VIABLE":
		return mutant.NotViable
	default: // RUN_ERROR, NOT_STARTED, STARTED
		return mutant.Error
	}
}
