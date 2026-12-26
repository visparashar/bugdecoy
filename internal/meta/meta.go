// Package meta holds the project's identity. The tool's name lives here and
// nowhere else in the Go code, so renaming the project is a one-line change
// (plus the module path in go.mod and the cmd/ directory name).
package meta

import "runtime/debug"

// Name is the command name shown to users and used for the state directory.
const Name = "catchcheck"

// StateDir is the directory, relative to the project root, where reports and
// the baseline for the re-check loop are written.
const StateDir = "." + Name

// AcceptedFile lists, relative to the project root, the mutants a person has
// accepted that no test can catch. Unlike StateDir it is meant to be committed.
const AcceptedFile = "." + Name + "-accepted"

// Version is overwritten at build time with -ldflags "-X ...meta.Version=v1.2.3".
// Builds without it, such as `go install ...@v1.2.3`, use what Go recorded.
var Version = "dev"

func init() {
	info, _ := debug.ReadBuildInfo()
	Version = version(Version, info)
}

func version(set string, info *debug.BuildInfo) string {
	if set != "dev" || info == nil || info.Main.Version == "" || info.Main.Version == "(devel)" {
		return set
	}
	return info.Main.Version
}
