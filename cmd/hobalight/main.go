package main

import (
	"context"
	"errors"
	"fmt"
	"os"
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
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--config", "--exclude", "--comment", "-c", "--storage", "--trash-retention-days", "--retention-days", "--retention-sessions":
			i++
			continue
		case "--help", "--version":
			return runAgent(args)
		case "--":
			if i+1 == len(args) {
				return runAgent(args)
			}
			i++
		default:
			if strings.HasPrefix(args[i], "-") {
				continue
			}
		}
		switch args[i] {
		case "serve":
			fmt.Fprintln(os.Stderr, "serve belongs to hobalight-storage")
			return 1
		case "delete", "verify", "gc", "reencrypt", "storage-info":
			if err := runMaintenance(args, i); err != nil {
				fmt.Fprintln(os.Stderr, err)
				return storage.ExitCode(err)
			}
			return 0
		}
		break
	}
	return runAgent(args)
}

func runAgent(args []string) int {
	if err := agent.Run(args, "hobalight", selectTransport, sourceplugin.Embedded); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return agent.ExitCode(err)
	}
	return 0
}

func selectTransport(endpoint string) (agent.Transport, error) {
	if strings.Contains(endpoint, "://") {
		return agent.HTTPTransport(endpoint)
	}
	return agent.Transport{Name: "pipe", Connect: connectEmbedded}, nil
}

func connectEmbedded(ctx context.Context, endpoint string) (*objectapi.Client, string, func() error, error) {
	client, closeStorage, err := storage.OpenEmbedded(ctx, endpoint)
	return client, endpoint, closeStorage, err
}

func runMaintenance(args []string, commandIndex int) error {
	name := os.Getenv("HOBALIGHT_CONFIG")
	storageArgs := make([]string, 0, len(args))
	for i := 0; i < commandIndex; i++ {
		arg := args[i]
		switch {
		case arg == "--config":
			i++
			name = args[i]
		case strings.HasPrefix(arg, "--config="):
			name = strings.TrimPrefix(arg, "--config=")
		default:
			storageArgs = append(storageArgs, arg)
			continue
		}
		if name == "" {
			return errors.New("config path must not be empty")
		}
	}
	c, err := config.Load(name)
	if err != nil {
		return err
	}
	command := args[commandIndex]
	if command == "storage-info" {
		command = "info"
	}
	storageArgs = append(storageArgs, command)
	storageArgs = append(storageArgs, args[commandIndex+1:]...)
	return storage.RunWithDefaults(storageArgs, storage.Options{
		Path: c.Storage, Retention: c.Retention, TrashRetentionDays: c.TrashRetentionDays,
	})
}
