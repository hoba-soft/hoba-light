//go:build !unix

package agent

import "os"

func openForInspection(name string) (*os.File, error) {
	return os.Open(name)
}
