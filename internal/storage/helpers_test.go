package storage

import (
	"os"
	"path/filepath"
	"testing"
)

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func makeDir(t *testing.T, p string) { t.Helper(); must(t, os.MkdirAll(p, 0700)) }

func writeFile(t *testing.T, p string, b []byte) {
	t.Helper()
	makeDir(t, filepath.Dir(p))
	must(t, os.WriteFile(p, b, 0600))
}

func readFile(t *testing.T, p string) []byte {
	t.Helper()
	b, err := os.ReadFile(p)
	must(t, err)
	return b
}

func changeWorkingDirectory(t *testing.T, directory string) {
	t.Helper()
	previous, err := os.Getwd()
	must(t, err)
	must(t, os.Chdir(directory))
	t.Cleanup(func() { must(t, os.Chdir(previous)) })
}
