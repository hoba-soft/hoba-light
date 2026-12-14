package buildinfo

import (
	"runtime"
	"runtime/debug"
)

func Version(version, commit string) string {
	if commit == "" {
		if info, ok := debug.ReadBuildInfo(); ok {
			for _, setting := range info.Settings {
				if setting.Key == "vcs.revision" {
					commit = setting.Value
				}
			}
		}
	}
	if len(commit) < 8 {
		commit = "00000000"
	}
	return version + "-" + commit[:8]
}

func Platform() string { return runtime.GOOS + "/" + runtime.GOARCH }
