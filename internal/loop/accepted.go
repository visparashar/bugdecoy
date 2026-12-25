package loop

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/visparashar/catchcheck/internal/meta"
	"github.com/visparashar/catchcheck/internal/mutant"
)

var acceptedLine = regexp.MustCompile(`^([0-9a-f]{12})\s+(\S.*)$`)

// Accept marks the escaped mutants that the project's accepted file lists as
// ones no test can catch. Each line of the file is a mutant's key and the
// reason, so that every exception can be reviewed like code:
//
//	3f2a9c41d07e  the clause before it already rules this value out
//
// Blank lines and lines starting with # are ignored.
func Accept(root string, ms []mutant.Mutant) error {
	data, err := os.ReadFile(filepath.Join(root, meta.AcceptedFile))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	reasons := map[string]string{}
	for i, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		m := acceptedLine.FindStringSubmatch(line)
		if m == nil {
			return fmt.Errorf("%s:%d: want a mutant's 12-character key and the reason no test can catch it, got %q", meta.AcceptedFile, i+1, line)
		}
		reasons[m[1]] = m[2]
	}
	for i := range ms {
		ms[i].Accepted = ""
		if ms[i].Status.Escaped() {
			ms[i].Accepted = reasons[ms[i].Key]
		}
	}
	return nil
}
