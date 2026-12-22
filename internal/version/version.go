package version

import (
	"runtime"
	"runtime/debug"
	"strings"
)

var Version = "dev"
var Commit = "unknown"

func Resolve() (string, string, string) {
	info, _ := debug.ReadBuildInfo()
	return resolve(Version, Commit, info, runtime.GOOS, runtime.GOARCH)
}

func resolve(versionVar, commitVar string, info *debug.BuildInfo, goos, goarch string) (string, string, string) {
	version := strings.TrimSpace(versionVar)
	if version == "" || version == "dev" {
		version = ""
		if info != nil && info.Main.Version != "" && info.Main.Version != "(devel)" {
			version = info.Main.Version
		}
		if version == "" {
			version = "dev"
		}
	}
	commit := strings.TrimSpace(commitVar)
	if commit == "" || commit == "unknown" {
		commit = ""
		if info != nil {
			revision := ""
			modified := false
			for _, setting := range info.Settings {
				if setting.Key == "vcs.revision" {
					revision = setting.Value
				}
				if setting.Key == "vcs.modified" {
					modified = setting.Value == "true"
				}
			}
			if revision != "" {
				commit = revision
				if modified {
					commit += "-dirty"
				}
			}
		}
		if commit == "" {
			commit = "unknown"
		}
	}
	return version, commit, goos + "/" + goarch
}
