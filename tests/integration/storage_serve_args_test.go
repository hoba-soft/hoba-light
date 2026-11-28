package integration

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestStorageServeValidatesArgumentsWithoutOpeningRepository(t *testing.T) {
	for _, tc := range []struct {
		name string
		args []string
		code int
		want string
	}{
		{"help", []string{"serve", "--help"}, 0, "Usage"},
		{"unknown flag", []string{"serve", "--unknown"}, 1, "flag provided but not defined"},
		{"positional operand", []string{"serve", "extra"}, 1, "unexpected serve arguments"},
		{"invalid transport", []string{"serve", "--transport", "other"}, 1, "transport must be pipe or tcp"},
		{"invalid address", []string{"serve", "--transport", "tcp", "--listen", "0.0.0.0:0"}, 1, "loopback IP address"},
		{"invalid port", []string{"serve", "--transport", "tcp", "--listen", "127.0.0.1:70000"}, 1, "invalid port"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			home := filepath.Join(dir, "home")
			storage := filepath.Join(dir, "storage")
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, storageBinary, tc.args...)
			cmd.Dir = dir
			for _, entry := range os.Environ() {
				if !strings.HasPrefix(strings.ToUpper(entry), "HOBALIGHT_") {
					cmd.Env = append(cmd.Env, entry)
				}
			}
			cmd.Env = append(cmd.Env, "HOME="+home, "USERPROFILE="+home, "HOBALIGHT_STORAGE="+storage)
			out, err := cmd.CombinedOutput()
			var exit *exec.ExitError
			if tc.code == 0 && err != nil || tc.code != 0 && (!errors.As(err, &exit) || exit.ExitCode() != tc.code) {
				t.Fatalf("exit error = %v, want exit %d\n%s", err, tc.code, out)
			}
			requireOutput(t, string(out), tc.want)
			for _, path := range []string{home, storage} {
				if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
					t.Errorf("serve arguments created %q: stat returned %v", path, err)
				}
			}
		})
	}
}
