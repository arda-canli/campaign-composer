package service

import (
	"log/slog"
	"runtime/debug"
	"testing"
)

func attrMap(attrs []slog.Attr) map[string]string {
	m := map[string]string{}
	for _, a := range attrs {
		m[a.Key] = a.Value.String()
	}
	return m
}

func TestBuildAttrs_WithVCSInfo(t *testing.T) {
	info := &debug.BuildInfo{
		GoVersion: "go1.27.4",
		Main:      debug.Module{Version: "v1.2.3"},
		Settings: []debug.BuildSetting{
			{Key: "vcs.revision", Value: "abc123"},
			{Key: "vcs.modified", Value: "true"},
		},
	}

	got := attrMap(buildAttrs(info, true))

	want := map[string]string{"go_version": "go1.27.4", "version": "v1.2.3", "revision": "abc123", "dirty": "true"}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s = %q, want %q (all: %v)", k, got[k], v, got)
		}
	}
}

func TestBuildAttrs_WithoutVCSInfo(t *testing.T) {
	// A Docker build has no .git directory, so no revision is stamped.
	got := attrMap(buildAttrs(&debug.BuildInfo{GoVersion: "go1.27.4", Main: debug.Module{Version: "(devel)"}}, true))

	if _, ok := got["revision"]; ok {
		t.Errorf("revision should be omitted when unknown, got %v", got)
	}
	if got["version"] != "(devel)" {
		t.Errorf("version = %q", got["version"])
	}
}

func TestBuildAttrs_NoBuildInfo(t *testing.T) {
	got := attrMap(buildAttrs(nil, false))
	if got["version"] != "unknown" {
		t.Errorf("version = %q, want unknown", got["version"])
	}
}
