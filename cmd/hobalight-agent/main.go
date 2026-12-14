package main

import (
	"fmt"
	"os"

	"github.com/hoba-soft/hoba-light/cmd/internal/client"
	"github.com/hoba-soft/hoba-light/internal/agent"
	"github.com/hoba-soft/hoba-light/internal/sourceplugin"
)

func main() {
	if err := agent.Run(os.Args[1:], "hobalight-agent", client.SelectTransport, sourceplugin.ExternalFS, ""); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(agent.ExitCode(err))
	}
}
