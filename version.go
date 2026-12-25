package main

import (
	"regexp"
	"runtime/debug"

	"github.com/SeeAge/setlist-manager/internal/server"
)

// Set by the Dockerfile (-ldflags -X). The source code there has no Git history, so Go cannot find them out itself.
var (
	version string // tag of the release, e.g. v1.2.0; empty for a dev version
	commit  string // full commit hash
)

var releaseTag = regexp.MustCompile(`^v\d+\.\d+\.\d+$`)

// appVersion tells which release or commit is running. Both parts are empty with a plain "go run .".
func appVersion() server.Version {
	if version != "" || commit != "" {
		return server.Version{Release: version, Commit: commit}
	}
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return server.Version{}
	}
	return versionFrom(info)
}

// versionFrom reads what "go build" notes in a Git clone: the tag only if exactly that commit is built without changes.
func versionFrom(info *debug.BuildInfo) server.Version {
	var v server.Version
	for _, s := range info.Settings {
		if s.Key == "vcs.revision" {
			v.Commit = s.Value
		}
	}
	if v.Commit != "" && releaseTag.MatchString(info.Main.Version) {
		v.Release = info.Main.Version
	}
	return v
}
