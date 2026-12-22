package version

import (
	"runtime"
	"runtime/debug"
	"testing"
)

func TestResolveOverrides(t *testing.T) {
	originalVersion, originalCommit := Version, Commit
	t.Cleanup(func() {
		Version, Commit = originalVersion, originalCommit
	})
	Version = "v1.2.3"
	Commit = "abc1234"
	v, c, p := Resolve()
	if v != "v1.2.3" {
		t.Fatalf("version = %q, want %q", v, "v1.2.3")
	}
	if c != "abc1234" {
		t.Fatalf("commit = %q, want %q", c, "abc1234")
	}
	if p != runtime.GOOS+"/"+runtime.GOARCH {
		t.Fatalf("platform = %q, want %q", p, runtime.GOOS+"/"+runtime.GOARCH)
	}
}

func TestResolveBuildInfoVersion(t *testing.T) {
	info := &debug.BuildInfo{Main: debug.Module{Version: "v0.9.0"}}
	v, c, p := resolve("dev", "unknown", info, "linux", "amd64")
	if v != "v0.9.0" {
		t.Fatalf("version = %q, want %q", v, "v0.9.0")
	}
	if c != "unknown" {
		t.Fatalf("commit = %q, want %q", c, "unknown")
	}
	if p != "linux/amd64" {
		t.Fatalf("platform = %q, want %q", p, "linux/amd64")
	}
}

func TestResolveBuildInfoDevelFallback(t *testing.T) {
	info := &debug.BuildInfo{Main: debug.Module{Version: "(devel)"}}
	v, c, _ := resolve("", "", info, "windows", "arm64")
	if v != "dev" {
		t.Fatalf("version = %q, want %q", v, "dev")
	}
	if c != "unknown" {
		t.Fatalf("commit = %q, want %q", c, "unknown")
	}
	info = &debug.BuildInfo{Main: debug.Module{Version: ""}}
	v, _, _ = resolve(" ", "unknown", info, "linux", "amd64")
	if v != "dev" {
		t.Fatalf("version = %q, want %q", v, "dev")
	}
	v, _, _ = resolve("dev", "unknown", nil, "linux", "amd64")
	if v != "dev" {
		t.Fatalf("version = %q, want %q", v, "dev")
	}
}

func TestResolveBuildInfoCommit(t *testing.T) {
	info := &debug.BuildInfo{
		Main: debug.Module{Version: "(devel)"},
		Settings: []debug.BuildSetting{
			{Key: "vcs.revision", Value: "deadbeef"},
		},
	}
	v, c, _ := resolve("dev", "unknown", info, "linux", "amd64")
	if v != "dev" {
		t.Fatalf("version = %q, want %q", v, "dev")
	}
	if c != "deadbeef" {
		t.Fatalf("commit = %q, want %q", c, "deadbeef")
	}
}

func TestResolveBuildInfoCommitDirty(t *testing.T) {
	info := &debug.BuildInfo{
		Settings: []debug.BuildSetting{
			{Key: "vcs.revision", Value: "deadbeef"},
			{Key: "vcs.modified", Value: "true"},
		},
	}
	_, c, _ := resolve("dev", "unknown", info, "linux", "amd64")
	if c != "deadbeef-dirty" {
		t.Fatalf("commit = %q, want %q", c, "deadbeef-dirty")
	}
	info.Settings[1].Value = "false"
	_, c, _ = resolve("dev", "unknown", info, "linux", "amd64")
	if c != "deadbeef" {
		t.Fatalf("commit = %q, want %q", c, "deadbeef")
	}
}

func TestResolveBuildInfoCommitMissing(t *testing.T) {
	info := &debug.BuildInfo{Settings: []debug.BuildSetting{{Key: "vcs.modified", Value: "true"}}}
	_, c, _ := resolve("dev", "unknown", info, "linux", "amd64")
	if c != "unknown" {
		t.Fatalf("commit = %q, want %q", c, "unknown")
	}
	info = &debug.BuildInfo{Settings: []debug.BuildSetting{{Key: "vcs.revision", Value: ""}}}
	_, c, _ = resolve("dev", "unknown", info, "linux", "amd64")
	if c != "unknown" {
		t.Fatalf("commit = %q, want %q", c, "unknown")
	}
}

func TestResolveWhitespaceVarFallsBack(t *testing.T) {
	info := &debug.BuildInfo{
		Main:     debug.Module{Version: "v2.0.0"},
		Settings: []debug.BuildSetting{{Key: "vcs.revision", Value: "cafebabe"}},
	}
	v, c, _ := resolve("  ", "  ", info, "linux", "amd64")
	if v != "v2.0.0" {
		t.Fatalf("version = %q, want %q", v, "v2.0.0")
	}
	if c != "cafebabe" {
		t.Fatalf("commit = %q, want %q", c, "cafebabe")
	}
}

func TestResolvePlatform(t *testing.T) {
	_, _, p := resolve("v1", "abc", nil, "darwin", "arm64")
	if p != "darwin/arm64" {
		t.Fatalf("platform = %q, want %q", p, "darwin/arm64")
	}
	_, _, p = Resolve()
	if p != runtime.GOOS+"/"+runtime.GOARCH {
		t.Fatalf("platform = %q, want %q", p, runtime.GOOS+"/"+runtime.GOARCH)
	}
}

func TestResolveVarsTakePrecedenceOverBuildInfo(t *testing.T) {
	info := &debug.BuildInfo{
		Main: debug.Module{Version: "v0.9.0"},
		Settings: []debug.BuildSetting{
			{Key: "vcs.revision", Value: "deadbeef"},
			{Key: "vcs.modified", Value: "true"},
		},
	}
	v, c, p := resolve("v3.1.4", "abc1234", info, "linux", "amd64")
	if v != "v3.1.4" {
		t.Fatalf("version = %q, want %q", v, "v3.1.4")
	}
	if c != "abc1234" {
		t.Fatalf("commit = %q, want %q", c, "abc1234")
	}
	if p != "linux/amd64" {
		t.Fatalf("platform = %q, want %q", p, "linux/amd64")
	}
}

func TestResolveDeterminism(t *testing.T) {
	originalVersion, originalCommit := Version, Commit
	t.Cleanup(func() {
		Version, Commit = originalVersion, originalCommit
	})
	Version = "v1.0.0"
	Commit = "abcdef"
	v1, c1, p1 := Resolve()
	v2, c2, p2 := Resolve()
	if v1 != v2 || c1 != c2 || p1 != p2 {
		t.Fatalf("non-deterministic result: (%q, %q, %q) vs (%q, %q, %q)", v1, c1, p1, v2, c2, p2)
	}
}
