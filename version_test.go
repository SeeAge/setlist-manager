package main

import (
	"runtime/debug"
	"testing"

	"github.com/SeeAge/setlist-manager/internal/server"
)

func TestVersionFrom(t *testing.T) {
	for _, c := range []struct {
		module, revision string
		want             server.Version
	}{
		{"v1.2.0", "abc", server.Version{Release: "v1.2.0", Commit: "abc"}},
		{"v1.2.0+dirty", "abc", server.Version{Commit: "abc"}},
		{"v1.2.1-0.20261225212740-ef026dfd072a", "abc", server.Version{Commit: "abc"}},
		{"(devel)", "", server.Version{}}, // go run
	} {
		info := &debug.BuildInfo{Main: debug.Module{Version: c.module}}
		if c.revision != "" {
			info.Settings = []debug.BuildSetting{{Key: "vcs.revision", Value: c.revision}}
		}
		if got := versionFrom(info); got != c.want {
			t.Errorf("%s: %+v, want %+v", c.module, got, c.want)
		}
	}
}
