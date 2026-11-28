package agent

import (
	"os"

	"github.com/hoba-soft/hoba-light/internal/sourceplugin"
)

var errNotRegularFile = sourceplugin.ErrNotRegularFile

func openRegularFile(name string) (*os.File, os.FileInfo, error) {
	return sourceplugin.OpenRegularFile(name)
}

func creationTime(name string, info os.FileInfo) *string {
	return sourceplugin.CreationTime(name, info)
}
