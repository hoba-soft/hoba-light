package storage

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"syscall"

	cfg "github.com/hoba-soft/hoba-light/internal/config"
	"github.com/hoba-soft/hoba-light/internal/objectapi"
)

func Run(args []string) error {
	flags := flag.NewFlagSet("hobalight-storage", flag.ContinueOnError)
	config := flags.String("config", os.Getenv("HOBALIGHT_CONFIG"), "Configuration file")
	var excludes []string
	flags.Func("exclude", "Display exclusion configuration", func(value string) error { excludes = append(excludes, value); return nil })
	askPassword := flags.Bool("ask-password", false, "Read encryption password without echo")
	version := flags.Bool("version", false, "Show version")
	flags.Usage = func() {
		fmt.Fprintln(flags.Output(), "Usage: hobalight-storage [--config file] <serve|info|delete|verify|gc>\nserve --transport pipe|tcp [--listen 127.0.0.1:port]")
	}
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if *version {
		fmt.Println("hobalight-storage", Version(), Platform())
		return nil
	}
	args = flags.Args()
	if len(args) == 0 {
		flags.Usage()
		return nil
	}
	var serve serveOptions
	if args[0] == "serve" {
		var err error
		serve, err = parseServeOptions(args[1:])
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		if err != nil {
			return err
		}
	}
	explicitConfig := false
	flags.Visit(func(f *flag.Flag) {
		if f.Name == "config" {
			explicitConfig = true
		}
	})
	if explicitConfig && *config == "" {
		return errors.New("config path must not be empty")
	}
	c, err := loadConfig(*config)
	if err != nil {
		return err
	}
	if len(excludes) > 0 {
		c.Exclude = excludes
		c.Sources["exclude"] = "--exclude"
	}
	if strings.Contains(c.Storage, "://") {
		return errors.New("storage requires a local repository path")
	}
	if args[0] == "info" {
		if len(args) != 1 {
			return errors.New("usage: info")
		}
		return printInfo(c, os.Stdout)
	}
	var s *Storage
	if args[0] == "serve" {
		s, err = openStore(c.Storage)
	} else {
		s, err = readStore(c.Storage)
	}
	if err != nil {
		return err
	}
	if args[0] != "serve" {
		if *askPassword {
			password, e := cfg.ReadPassword()
			if e != nil {
				return e
			}
			c.Passwords = append(c.Passwords, password)
		}
		s.crypto, err = c.EncryptionRing()
		if err != nil {
			return err
		}
	}
	s.crypto.SetPrompt(cfg.ReadObjectPassword)
	s.retention = c.Retention
	s.trashRetentionDays = c.TrashRetentionDays
	s.progress = progressPrinter(os.Stderr)
	switch args[0] {
	case "serve":
		repo := &repositoryAPI{store: s}
		defer repo.close()
		ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer cancel()
		err = objectapi.Serve(ctx, repo, serve.transport, serve.listen, os.Stdin, os.Stdout, serve.parent)
		return err
	case "delete":
		return s.deleteCommand(args[1:], os.Stdin, os.Stdout)
	case "verify":
		return s.verify(args[1:], os.Stdout)
	case "gc":
		dry, verbose := false, false
		for _, arg := range args[1:] {
			switch arg {
			case "--dry-run":
				dry = true
			case "--verbose":
				verbose = true
			default:
				return errors.New("usage: gc [--dry-run] [--verbose]")
			}
		}
		return s.gcOptions(os.Stdout, dry, verbose)
	default:
		return fmt.Errorf("unknown storage command %q", args[0])
	}
}

type serveOptions struct {
	transport string
	listen    string
	parent    bool
}

func parseServeOptions(args []string) (serveOptions, error) {
	var options serveOptions
	flags := flag.NewFlagSet("serve", flag.ContinueOnError)
	flags.StringVar(&options.transport, "transport", "pipe", "pipe or tcp")
	flags.BoolVar(&options.parent, "parent", false, "Stop when parent closes stdin")
	flags.StringVar(&options.listen, "listen", "127.0.0.1:0", "Loopback address")
	if err := flags.Parse(args); err != nil {
		return serveOptions{}, err
	}
	if flags.NArg() != 0 {
		return serveOptions{}, errors.New("unexpected serve arguments")
	}
	return options, objectapi.ValidateServeOptions(options.transport, options.listen)
}
