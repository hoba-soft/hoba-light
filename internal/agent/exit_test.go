package agent

import (
	"errors"
	"fmt"
	"testing"
)

func TestExitCode(t *testing.T) {
	partial := &partialBackupError{errors.New("incomplete")}
	for _, tc := range []struct {
		err  error
		want int
	}{
		{nil, 0}, {errors.New("failed"), 1}, {partial, 2},
		{fmt.Errorf("source: %w", partial), 2},
		{errors.Join(partial, partial), 2},
		{errors.Join(partial, errors.New("failed")), 1},
		{errors.Join(errors.New("failed"), partial), 1},
	} {
		if got := ExitCode(tc.err); got != tc.want {
			t.Fatalf("%v: got %d, want %d", tc.err, got, tc.want)
		}
	}
}
