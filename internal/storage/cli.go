package storage

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"

	cfg "github.com/hoba-soft/hoba-light/internal/config"
	"github.com/hoba-soft/hoba-light/internal/objectapi"
)

func Run(args []string) error { return RunAs(args, "hobalight-storage") }

// RunAs shares configuration and command handling with the combined CLI.
func RunAs(args []string, name string) error {
	flags := flag.NewFlagSet(name, flag.ContinueOnError)
	configPath := flags.String("config", os.Getenv("HOBALIGHT_CONFIG"), "Shared hobalight.conf path")
	path := flags.String("storage", "", "Local repository path (HOBALIGHT_STORAGE)")
	trashDays := flags.Int("trash-retention-days", defaultTrashRetentionDays, "Days to keep objects in trash")
	days := flags.Int("retention-days", 0, "Days of session history to keep")
	sessions := flags.Int("retention-sessions", 0, "Newest sessions to keep per status")
	askPassword := flags.Bool("ask-password", false, "Read encryption password without echo")
	help := flags.Bool("help", false, "Show help")
	version := flags.Bool("version", false, "Show version")
	flags.Usage = func() {
		fmt.Fprintln(flags.Output(), "Usage:", name, "[--config file] [--storage path] [--trash-retention-days n] [--retention-days n] [--retention-sessions n] <serve|info|delete|verify|gc|reencrypt>\nserve [--listen 127.0.0.1:port]")
	}
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if *help {
		flags.Usage()
		return nil
	}
	if *version {
		fmt.Println(name, Version(), Platform())
		return nil
	}
	args = flags.Args()
	if len(args) == 0 {
		flags.Usage()
		return nil
	}
	if PrintCommandHelp(os.Stdout, name, args) {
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
	explicit := map[string]bool{}
	flags.Visit(func(f *flag.Flag) { explicit[f.Name] = true })
	if explicit["config"] && *configPath == "" {
		return errors.New("config path must not be empty")
	}
	c, err := cfg.Load(*configPath)
	if err != nil {
		return err
	}
	if !explicit["storage"] {
		*path = c.Storage
	}
	if !explicit["trash-retention-days"] {
		*trashDays = c.TrashRetentionDays
	}

	endpoint, endpointErr := objectapi.StorageURL(*path)
	if *path == "" || endpoint != nil || endpointErr != nil {
		return errors.New("storage requires a local repository path in hobalight.conf, --storage or HOBALIGHT_STORAGE")
	}
	root, err := filepath.Abs(*path)
	if err != nil {
		return err
	}
	if *trashDays < 1 || *trashDays > 365000 {
		return errors.New("trash_retention_days must be between 1 and 365000")
	}
	retention := c.Retention
	if explicit["retention-days"] {
		retention.Days = *days
	}
	if explicit["retention-sessions"] {
		retention.Sessions = *sessions
	}
	if err := retention.Validate(); err != nil {
		return err
	}
	c.Storage, c.TrashRetentionDays, c.Retention = root, *trashDays, retention
	if args[0] == "info" {
		if len(args) != 1 {
			return errors.New("usage: info")
		}
		return printInfo(name, c, os.Stdout)
	}
	var s *Storage
	if args[0] == "serve" {
		s, err = openStore(root)
	} else {
		s, err = readStore(root)
	}
	if err != nil {
		return err
	}
	if args[0] == "reencrypt" {
		ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer cancel()
		return s.reencryptCommand(ctx, args[1:], *askPassword, os.Stdout)
	}
	if args[0] != "serve" {
		var passwords []string
		if *askPassword {
			password, e := cfg.ReadPassword()
			if e != nil {
				return e
			}
			passwords = append(passwords, password)
		}
		s.crypto, err = cfg.EncryptionRing(passwords, nil)
		if err != nil {
			return err
		}
	}
	s.crypto.SetPrompt(cfg.ReadObjectPassword)
	s.retention = retention
	s.trashRetentionDays = *trashDays
	s.progress = progressPrinter(os.Stderr)
	switch args[0] {
	case "serve":
		repo := &repositoryAPI{store: s}
		defer repo.close()
		ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer cancel()
		err = objectapi.ServeHTTP(ctx, repo, serve.listen, os.Stdout)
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

const CombinedHelp = `Storage commands: storage-info, delete, verify, gc, reencrypt, serve
Storage options (before the command):
  --storage path           Local repository path (overrides hobalight.conf)
  --trash-retention-days n Days to keep objects in trash
  --retention-days n      Days of session history to keep (0 disables)
  --retention-sessions n  Keep this many newest sessions per status (0 disables)`

// PrintCommandHelp reports maintenance usage without opening the repository.
func PrintCommandHelp(out io.Writer, binary string, args []string) bool {
	if len(args) < 2 {
		return false
	}
	command := args[0]
	var syntax, description string
	switch command {
	case "serve":
		syntax = " [--listen 127.0.0.1:port]"
		description = "Serve local storage over the loopback HTTP API."
	case "info", "storage-info":
		description = "Show local repository settings and storage statistics."
	case "delete":
		syntax = " [--force] <session-or-file-hash> [relative/path]"
		description = `  <session-hash>                  Delete the entire session.
  <session-hash> <relative/path>  Remove a file or directory from that session only.
  <file-hash>                     Remove that file object from all sessions that reference it.
Run gc to collect objects that no session references.`
	case "verify":
		syntax = " [--repair] [session-hash]"
		description = "Check saved data. Repair uses valid copies in storage trash."
	case "gc":
		syntax = " [--dry-run] [--verbose]"
		description = "Apply retention, collect unused objects and expire trash."
	case "reencrypt":
		syntax = " [--fingerprint value]"
		description = "Encrypt active objects or rotate their key. Reuse the target fingerprint to resume."
	default:
		return false
	}
	for i := 1; i < len(args); i++ {
		switch args[i] {
		case "--":
			return false
		case "--fingerprint":
			if command == "reencrypt" {
				i++
			}
		case "--help", "--help=true", "-h":
			fmt.Fprintf(out, "Usage: %s [storage options] %s%s\n%s\n", binary, command, syntax, description)
			return true
		}
	}
	return false
}

type serveOptions struct {
	listen string
}

func parseServeOptions(args []string) (serveOptions, error) {
	var options serveOptions
	flags := flag.NewFlagSet("serve", flag.ContinueOnError)
	listen := os.Getenv("HOBALIGHT_LISTEN")
	if listen == "" {
		listen = "127.0.0.1:0"
	}
	flags.StringVar(&options.listen, "listen", listen, "Loopback address (HOBALIGHT_LISTEN)")
	if err := flags.Parse(args); err != nil {
		return serveOptions{}, err
	}
	if flags.NArg() != 0 {
		return serveOptions{}, errors.New("unexpected serve arguments")
	}
	return options, objectapi.ValidateListenAddress(options.listen)
}
