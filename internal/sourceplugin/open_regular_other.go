//go:build !unix

package sourceplugin

import "os"

func openForInspection(name string) (*os.File, error) {
	return os.Open(name)
}
