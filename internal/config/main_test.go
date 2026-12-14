package config

import (
	"os"
	"strings"
	"testing"
)

func TestMain(m *testing.M) {
	// LoadAt distinguishes absent variables from explicitly empty overrides.
	for _, entry := range os.Environ() {
		key, _, _ := strings.Cut(entry, "=")
		if strings.HasPrefix(key, "HOBALIGHT_") {
			if err := os.Unsetenv(key); err != nil {
				panic(err)
			}
		}
	}
	os.Exit(m.Run())
}
