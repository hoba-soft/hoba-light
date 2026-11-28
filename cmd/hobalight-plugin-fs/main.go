package main

import (
	"os"

	"github.com/hoba-soft/hoba-light/internal/sourceplugin"
)

type stdio struct{}

func (stdio) Read(p []byte) (int, error)  { return os.Stdin.Read(p) }
func (stdio) Write(p []byte) (int, error) { return os.Stdout.Write(p) }
func (stdio) Close() error                { return os.Stdin.Close() }

func main() { sourceplugin.ServeFS(stdio{}) }
