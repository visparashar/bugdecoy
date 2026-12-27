package scripts_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestReleaseNotes(t *testing.T) {
	const changelog = "# Changelog\n\nIntro.\n\n## Unreleased\n\n- Next.\n\n## v0.2.0\n\nSecond.\n\n### Fixed\n\n- A bug.\n\n## [0.1.0] - 2026-12-27\n\nFirst.\n"
	script, err := os.ReadFile("release-notes.sh")
	if err != nil {
		t.Fatal(err)
	}
	r := repo{t, t.TempDir()}
	r.write("scripts/release-notes.sh", string(script))
	r.write("CHANGELOG.md", changelog)

	for version, want := range map[string]string{
		"v0.2.0":      "Second.\n\n### Fixed\n\n- A bug.\n\n",
		"v0.1.0":      "First.\n",
		"v0.2.1":      "", // a patch release has no heading
		"v0.2.0-rc.1": "",
	} {
		out, err := exec.Command("bash", filepath.Join(r.dir, "scripts/release-notes.sh"), version).Output()
		if err != nil {
			t.Fatalf("%s: %v", version, err)
		}
		if string(out) != want {
			t.Errorf("%s: got %q, want %q", version, out, want)
		}
	}
}
