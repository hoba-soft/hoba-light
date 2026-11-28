package main

import (
	"fmt"
	"os"

	"github.com/hoba-soft/hoba-light/internal/storage"
)

func main() {
	if err := storage.Run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(storage.ExitCode(err))
	}
}
