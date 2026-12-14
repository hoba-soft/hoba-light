package storage

import "github.com/hoba-soft/hoba-light/internal/buildinfo"

// BuildVersion and BuildCommit are set by the build task.
var BuildVersion = "0.0.0"
var BuildCommit string

func Version() string  { return buildinfo.Version(BuildVersion, BuildCommit) }
func Platform() string { return buildinfo.Platform() }
