package loop_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/visparashar/catchcheck/internal/engine"
	"github.com/visparashar/catchcheck/internal/engine/enginetest"
	"github.com/visparashar/catchcheck/internal/loop"
	"github.com/visparashar/catchcheck/internal/meta"
	"github.com/visparashar/catchcheck/internal/mutant"
)

func accept(t *testing.T, root, content string) {
	enginetest.WriteFile(t, filepath.Join(root, meta.AcceptedFile), []byte(content))
}

func TestAccept(t *testing.T) {
	root := t.TempDir()
	ms := []mutant.Mutant{
		{Key: "aaaaaaaaaaaa", Status: mutant.Survived, Accepted: "from an older run"},
		{Key: "bbbbbbbbbbbb", Status: mutant.NoCoverage},
		{Key: "cccccccccccc", Status: mutant.Killed},
	}
	if err := loop.Accept(root, ms); err != nil {
		t.Fatalf("without a file: %v", err)
	}
	if ms[0].Accepted != "" {
		t.Error("a reason that is no longer in the file still counts")
	}
	accept(t, root, "# why\r\n\r\n  bbbbbbbbbbbb \t dead code, see #12  \r\ncccccccccccc old entry\n")
	if err := loop.Accept(root, ms); err != nil {
		t.Fatal(err)
	}
	if ms[0].Accepted != "" || ms[1].Accepted != "dead code, see #12" || ms[2].Accepted != "" {
		t.Errorf("accepted = %q, %q, %q", ms[0].Accepted, ms[1].Accepted, ms[2].Accepted)
	}
	for _, bad := range []string{"bbbbbbbbbbbb", "bbbbbbbbbbbb   ", "short reason", "- bbbbbbbbbbbb reason"} {
		accept(t, root, "\n"+bad+"\n")
		if err := loop.Accept(root, ms); err == nil || !strings.Contains(err.Error(), meta.AcceptedFile+":2:") {
			t.Errorf("%q: err = %v", bad, err)
		}
	}
	if err := os.Remove(filepath.Join(root, meta.AcceptedFile)); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(root, meta.AcceptedFile), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := loop.Accept(root, ms); err == nil {
		t.Error("an unreadable file was ignored")
	}
}

func TestAcceptedMutantsPassRunAndVerify(t *testing.T) {
	root := repo(t)
	e := &fakeEngine{results: func(engine.Request) ([]mutant.Mutant, error) {
		return []mutant.Mutant{survivedAt(6, "`>=` became `>`")}, nil
	}}
	ctx := context.Background()
	first, err := loop.Run(ctx, options(root, e))
	if err != nil {
		t.Fatal(err)
	}
	accept(t, root, first.Mutants[0].Key+" cannot matter\n")
	v, err := loop.Verify(ctx, options(root, e))
	if err != nil {
		t.Fatal(err)
	}
	if !v.Passed() || len(v.Accepted) != 1 || v.Accepted[0].Accepted != "cannot matter" {
		t.Errorf("verify = %+v", v)
	}
	again, err := loop.Run(ctx, options(root, e))
	if err != nil {
		t.Fatal(err)
	}
	if len(again.Escaped()) != 0 || again.Summary.Accepted != 1 {
		t.Errorf("run = %+v", again.Summary)
	}
	// Taking the entry back makes the mutant count again.
	accept(t, root, "")
	if v, err = loop.Verify(ctx, options(root, e)); err != nil || v.Passed() || len(v.StillEscaped) != 1 {
		t.Errorf("verify after removing the entry = %+v, %v", v, err)
	}
	accept(t, root, "nonsense\n")
	if _, err := loop.Run(ctx, options(root, e)); err == nil {
		t.Error("run ignored a malformed file")
	}
	if _, err := loop.Verify(ctx, options(root, e)); err == nil {
		t.Error("verify ignored a malformed file")
	}
}
