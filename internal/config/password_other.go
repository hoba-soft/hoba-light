//go:build !darwin && !linux

package config

import (
	"context"
	"fmt"
	"os"

	"golang.org/x/term"
)

func readTerminalPassword(ctx context.Context, fd int, prompt string) ([]byte, error) {
	fmt.Fprint(os.Stderr, prompt)
	b, err := term.ReadPassword(fd)
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	return b, err
}
