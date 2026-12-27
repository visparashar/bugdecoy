// Package engine defines the contract between the language-neutral core and
// the per-language adapters that drive an existing mutation testing tool.
//
// An adapter does three things: it says which changed files it is responsible
// for, it runs its tool scoped as tightly to those lines as the tool allows,
// and it maps the tool's own report into []mutant.Mutant. Everything else
// (diffing, filtering to changed lines, reporting, the re-check loop) is done
// once, in the core.
package engine

import (
	"context"
	"fmt"
	"io"
	"strings"

	"github.com/visparashar/bugdecoy/internal/diffscope"
	"github.com/visparashar/bugdecoy/internal/mutant"
)

// Engine is implemented by each language adapter.
type Engine interface {
	// Name is the short, stable identifier used on the command line ("pit").
	Name() string
	// Language is shown to users ("Java/Kotlin").
	Language() string
	// Tool names the mutation testing tool the adapter drives ("PIT").
	Tool() string
	// Owns reports whether a changed file (slash path relative to the project
	// root) is production code this engine can mutate. Test files must return
	// false: mutating tests is not the point.
	Owns(path string) bool
	// Run mutates req.Files and returns every mutant the tool reported. The
	// core drops mutants outside the changed lines, so adapters may return
	// more than were asked for when their tool cannot scope by line. A
	// *Failure means no result, or an incomplete one when mutants come with
	// it; a file that was not looked at must never pass for a clean one.
	Run(ctx context.Context, req Request) ([]mutant.Mutant, error)
}

// Importer is implemented by adapters that can read a report the user's own
// tool run produced, for setups the adapter cannot drive itself.
type Importer interface {
	Import(root, reportPath string) ([]mutant.Mutant, error)
}

// Request is the input to Engine.Run.
type Request struct {
	Root    string           // absolute project root
	Scope   *diffscope.Scope // the change being checked
	Files   []string         // changed files this engine owns, sorted
	WorkDir string           // a private, empty directory for this run
	Exec    Executor
	Git     diffscope.Git
	Log     io.Writer // receives the tool's output as it runs
	// Note, when set, tells the user something the adapter did to their
	// project beyond running the tool, such as deleting build output. It
	// reaches the terminal and the report, also with --quiet.
	Note func(string)
	// Args are extra arguments for the tool, given with --engine-arg. The
	// adapter appends them to the command that runs the mutations.
	Args []string
}

// Command is a process to start.
type Command struct {
	Dir  string
	Name string
	Args []string
	Env  []string // added to the current environment
}

func (c Command) String() string { return strings.TrimSpace(c.Name + " " + strings.Join(c.Args, " ")) }

// Outcome is how a command ended.
type Outcome struct {
	ExitCode int
	Output   string // combined stdout and stderr
}

// Executor starts processes. Tests replace it with a fake.
type Executor interface {
	// Run starts c and waits for it. A non-zero exit is reported in Outcome,
	// not as an error; err is for commands that could not start at all.
	Run(ctx context.Context, c Command, log io.Writer) (Outcome, error)
	// LookPath finds an executable on PATH.
	LookPath(name string) (string, error)
}

// Failure explains why an engine could not produce a result. The core shows
// it instead of a score, so a broken setup never reads as "0% caught".
type Failure struct {
	Engine string
	Reason string // what went wrong, in one sentence
	Hint   string // what the user can do about it
	Log    string // the tail of the tool's output
	// Files are the changed files left unchecked, when others were checked.
	Files []string
}

func (f *Failure) Error() string {
	msg := fmt.Sprintf("%s: %s", f.Engine, f.Reason)
	if f.Hint != "" {
		msg += " (" + f.Hint + ")"
	}
	return msg
}

// Tail returns the last n lines of s, for failure logs.
func Tail(s string, n int) string {
	lines := strings.Split(strings.TrimRight(s, "\n"), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, "\n")
}
