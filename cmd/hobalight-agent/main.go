package main

import (
	"fmt"
	"os"

	"github.com/hoba-soft/hoba-light/internal/agent"
)

func main() {
	if err := agent.Run(os.Args[1:], "hobalight-agent", agent.HTTPTransport); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(agent.ExitCode(err))
	}
}
