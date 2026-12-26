package meta

import (
	"runtime/debug"
	"testing"
)

func TestVersion(t *testing.T) {
	built := func(v string) *debug.BuildInfo { return &debug.BuildInfo{Main: debug.Module{Version: v}} }
	for _, tt := range []struct {
		set  string
		info *debug.BuildInfo
		want string
	}{
		{"v1.2.3", built("v9.9.9"), "v1.2.3"},
		{"dev", built("v1.2.3"), "v1.2.3"},
		{"dev", built("(devel)"), "dev"},
		{"dev", built(""), "dev"},
		{"dev", nil, "dev"},
	} {
		if got := version(tt.set, tt.info); got != tt.want {
			t.Errorf("version(%q, %+v) = %q, want %q", tt.set, tt.info, got, tt.want)
		}
	}
}
