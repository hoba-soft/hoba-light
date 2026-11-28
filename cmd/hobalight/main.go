package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/hoba-soft/hoba-light/internal/agent"
	"github.com/hoba-soft/hoba-light/internal/config"
	"github.com/hoba-soft/hoba-light/internal/objectapi"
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
		case "serve":
			err = errors.New("serve belongs to hobalight-storage")
		case "delete", "verify", "gc", "reencrypt", "storage-info":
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
	configName               string
	configSet                bool
	showHelp, showVersion    bool
}

// splitCommandLine locates the command and separates its global options.
func splitCommandLine(args []string) (commandLine, error) {
	line := commandLine{configName: os.Getenv("HOBALIGHT_CONFIG")}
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
		agentOption, storageOption := true, true
		takesValue := false
		switch name {
		case "--config":
			storageOption = false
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
			value = args[1]
		}
		if name == "--config" {
			line.configName, line.configSet = value, true
		}
		if agentOption {
			line.agentFlags = append(line.agentFlags, args[:count]...)
		}
		if storageOption {
			line.storageFlags = append(line.storageFlags, args[:count]...)
		}
		args = args[count:]
	}
	return line, nil
}

func runAgent(args []string) int {
	if err := agent.Run(args, "hobalight", selectTransport, sourceplugin.Embedded, storage.CombinedHelp); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return agent.ExitCode(err)
	}
	return 0
}

func selectTransport(endpoint string) (agent.Transport, error) {
	address, err := objectapi.StorageURL(endpoint)
	if err != nil {
		return agent.Transport{}, err
	}
	if address != nil {
		return agent.HTTPTransport(endpoint)
	}
	return agent.Transport{Name: "pipe", Connect: connectEmbedded}, nil
}

func connectEmbedded(ctx context.Context, endpoint string) (*objectapi.Client, string, func() error, error) {
	client, closeStorage, err := storage.OpenEmbedded(ctx, endpoint)
	return client, endpoint, closeStorage, err
}

func runMaintenance(line commandLine) error {
	if storage.PrintCommandHelp(os.Stdout, "hobalight", line.command) {
		return nil
	}
	if line.configSet && line.configName == "" {
		return errors.New("config path must not be empty")
	}
	c, err := config.Load(line.configName)
	if err != nil {
		return err
	}
	command := line.command[0]
	if command == "storage-info" {
		command = "info"
	}
	storageArgs := append(line.storageFlags, command)
	storageArgs = append(storageArgs, line.command[1:]...)
	return storage.RunWithDefaults(storageArgs, storage.Options{
		Path: c.Storage, Retention: c.Retention, TrashRetentionDays: c.TrashRetentionDays,
	})
}
