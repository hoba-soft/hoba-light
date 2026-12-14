package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/hoba-soft/hoba-light/cmd/internal/client"
	"github.com/hoba-soft/hoba-light/internal/agent"
	"github.com/hoba-soft/hoba-light/internal/sourceplugin"
	"github.com/hoba-soft/hoba-light/internal/storage"
)

func main() {
	if code := run(os.Args[1:]); code != 0 {
		os.Exit(code)
	}
}

func run(args []string) int {
	line, err := splitCommandLine(args)
	if err == nil {
		if line.showHelp || line.showVersion {
			return runAgent(line.agentFlags)
		}
		if len(line.command) == 0 {
			return runAgent(args)
		}
		switch line.command[0] {
		case "serve", "delete", "verify", "gc", "reencrypt", "storage-info":
			err = runMaintenance(line)
		default:
			return runAgent(args)
		}
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return storage.ExitCode(err)
	}
	return 0
}

type commandLine struct {
	command                  []string
	agentFlags, storageFlags []string
	showHelp, showVersion    bool
}

// splitCommandLine locates the command and separates its global options.
func splitCommandLine(args []string) (commandLine, error) {
	var line commandLine
	for len(args) > 0 {
		arg := args[0]
		if arg == "--" {
			line.command = args[1:]
			return line, nil
		}
		if arg == "-" || !strings.HasPrefix(arg, "-") {
			line.command = args
			return line, nil
		}

		name, value, attached := strings.Cut(arg, "=")
		agentOption := true
		takesValue := false
		switch name {
		case "--config":
			takesValue = true
		case "--storage", "--trash-retention-days", "--retention-days", "--retention-sessions":
			agentOption = false
			takesValue = true
		case "--exclude", "--comment", "-c", "--c":
			takesValue = true
		case "--help", "--version":
			enabled := true
			if attached {
				var err error
				enabled, err = strconv.ParseBool(value)
				if err != nil {
					return line, fmt.Errorf("invalid boolean value %q for %s: %w", value, name, err)
				}
			}
			if name == "--help" {
				line.showHelp = enabled
			} else {
				line.showVersion = enabled
			}
		}

		count := 1
		if takesValue && !attached {
			if len(args) < 2 {
				return line, fmt.Errorf("flag needs an argument: %s", name)
			}
			count = 2
		}
		if agentOption {
			line.agentFlags = append(line.agentFlags, args[:count]...)
		}
		line.storageFlags = append(line.storageFlags, args[:count]...)
		args = args[count:]
	}
	return line, nil
}

func programName() string {
	if name := filepath.Base(os.Args[0]); strings.EqualFold(name, "hl.exe") || name == "hl" {
		return "hl"
	}
	return "hobalight"
}

func runAgent(args []string) int {
	if err := agent.Run(args, programName(), client.SelectTransport, sourceplugin.Embedded, storage.CombinedHelp); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return agent.ExitCode(err)
	}
	return 0
}

func runMaintenance(line commandLine) error {
	if storage.PrintCommandHelp(os.Stdout, programName(), line.command) {
		return nil
	}
	command := line.command[0]
	if command == "storage-info" {
		command = "info"
	}
	storageArgs := append(line.storageFlags, command)
	storageArgs = append(storageArgs, line.command[1:]...)
	return storage.RunAs(storageArgs, programName())
}
