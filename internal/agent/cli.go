package agent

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
	"github.com/hoba-soft/hoba-light/internal/sourceplugin"
	"golang.org/x/term"
)

// Run executes the command-line interface using the supplied storage and file source connections.
func Run(args []string, name string, selectTransport func(Config) Transport, source sourceplugin.Connect, extraHelp string) (result error) {
	// Go's flag parser accepts single-dash long names and implicit -h; reject
	// those spellings while leaving option values and command operands intact.
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--" || !strings.HasPrefix(arg, "-") {
			break
		}
		if (!strings.HasPrefix(arg, "--") && arg != "-c" && !strings.HasPrefix(arg, "-c=")) || arg == "--h" {
			return fmt.Errorf("unknown option %q: use long options beginning with --", arg)
		}
		if arg == "--config" || arg == "--exclude" || arg == "-c" || arg == "--comment" {
			i++
		}
	}

	global := flag.NewFlagSet(name, flag.ContinueOnError)
	configName := os.Getenv("HOBALIGHT_CONFIG")
	showHelp := global.Bool("help", false, "Show help")
	showVersion := global.Bool("version", false, "Print binary version and platform")
	askPassword := global.Bool("ask-password", false, "Read encryption password without echo")
	comment := global.String("comment", "", "Session comment for backup")
	global.StringVar(comment, "c", "", "Session comment for backup")
	config := global.String("config", configName, "YAML configuration file (overrides HOBALIGHT_CONFIG; relative to working directory)")
	var excludes []string
	excludesSet := false
	global.Func("exclude", "Exclude pattern (repeatable; replaces environment/config list; empty value clears the list)", func(value string) error {
		excludesSet = true
		if value == "" {
			excludes = nil
		} else {
			excludes = append(excludes, value)
		}
		return nil
	})
	global.Usage = func() {
		fmt.Fprintln(global.Output(), strings.Replace(commandHelp, "hobalight-agent", name, 1))
		if extraHelp != "" {
			fmt.Fprintln(global.Output(), extraHelp)
		}
		fmt.Fprintln(global.Output(), "  --ask-password     Read encryption password without echo\n  --help             Show help\n  --version          Show version and platform\n  --config file      Configuration file (overrides HOBALIGHT_CONFIG)\n  --exclude pattern  Repeatable exclusion; replaces environment/config list\n  -c, --comment text Session comment for backup")
	}
	if err := global.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	args = global.Args()
	commentSet := false
	global.Visit(func(f *flag.Flag) {
		if f.Name == "c" || f.Name == "comment" {
			commentSet = true
		}
	})
	if *showHelp {
		global.Usage()
		return nil
	}
	if *showVersion {
		fmt.Printf("%s %s %s\n", name, Version(), Platform())
		return nil
	}
	if len(args) == 0 {
		global.SetOutput(os.Stdout)
		global.Usage()
		return nil
	}
	explicit := configName != ""
	global.Visit(func(f *flag.Flag) {
		if f.Name == "config" {
			explicit = true
		}
	})
	if explicit && *config == "" {
		return errors.New("config path must not be empty")
	}
	if commentSet && args[0] != "backup" {
		if len(args) != 1 {
			return errors.New("--comment/-c is only available for backup")
		}
		for _, command := range []string{"info", "restore", "restore-to", "delete", "verify", "gc", "reencrypt", "refresh", "history", "find", "list", "browse", "view", "diff", "mcp"} {
			if args[0] == command {
				return errors.New("--comment/-c is only available for backup")
			}
		}
	}
	var backupSource, backupComment string
	switch args[0] {
	case "backup":
		var err error
		backupSource, backupComment, err = parseBackupArgs(args[1:], *comment)
		if err != nil {
			return err
		}
	case "refresh":
		if len(args) != 1 {
			return errors.New("usage: refresh")
		}
	}
	c, err := loadConfig(*config)
	if err != nil {
		return err
	}
	transport := selectTransport(c)
	transport.Source = source
	transport.Client = name
	ctx := context.Background()
	restoring := args[0] == "restore" || args[0] == "restore-to"
	if restoring {
		var stop context.CancelFunc
		ctx, stop = signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
		defer stop()
		defer func() { result = restoreCLIResult(ctx, result) }()
	}
	if *askPassword {
		password, e := cfg.ReadPasswordContext(ctx)
		if e != nil {
			return e
		}
		c.Passwords = append(c.Passwords, password)
	}
	if excludesSet {
		c.Exclude = excludes
		c.Sources["exclude"] = "--exclude"
		if _, err := compileExcludes(c.Exclude); err != nil {
			return err
		}
	}
	if args[0] == "info" {
		if len(args) != 1 {
			return errors.New("usage: info")
		}
		return printInfo(c, name, transport.Name, os.Stdout)
	}

	if args[0] == "mcp" {
		if len(args) != 1 {
			return errors.New("usage: mcp")
		}
		return runMCP(c, transport)
	}

	date := ""
	switch args[0] {
	case "list", "find", "history", "browse":
		var positional []string
		positional, date, err = sessionDateArgs(args[1:])
		if err != nil {
			return err
		}
		args = append([]string{args[0]}, positional...)
	}
	for _, command := range []string{"delete", "gc", "verify", "reencrypt"} {
		if args[0] == command {
			return fmt.Errorf("%s belongs to hobalight-storage", command)
		}
	}
	if args[0] == "browse" {
		if len(args) > 2 || len(args) == 2 && (date != "" || args[1] == "") {
			return errors.New(browseUsage)
		}
		start := ""
		if len(args) == 2 {
			start = args[1]
		}
		return runBrowse(c, date, start, transport)
	}

	backupPath := isBackupPath(args)
	if args[0] == "backup" {
		if err := initializeBackupEncryption(&c, backupSource); err != nil {
			return err
		}
	} else if backupPath {
		if err := initializeBackupEncryption(&c, args[0]); err != nil {
			return err
		}
	}
	if args[0] == "backup" || backupPath {
		var stop context.CancelFunc
		ctx, stop = signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
		defer stop()
	}
	s, closeClient, err := openConfiguredAgent(ctx, c, transport)
	if err != nil {
		return err
	}
	defer func() { result = errors.Join(result, closeClient()) }()
	s.crypto.SetPrompt(cfg.ObjectPasswordPrompt(ctx))
	s.sessionDate = date
	s.progress = progressPrinter(os.Stderr)
	switch args[0] {
	case "refresh":
		return s.refresh(os.Stdout)
	case "backup":
		_, err := s.runBackup(c.Directories, backupSource, backupComment, os.Stdout, os.Stderr, nil)
		return err
	case "restore", "restore-to":
		return s.restoreCommand(args[1:], args[0] == "restore-to", os.Stdout)
	case "history":
		return s.history(args[1:], os.Stdout)
	case "find":
		return s.find(args[1:], os.Stdout)
	case "list":
		return s.list(args[1:], os.Stdout)
	case "view":
		return s.viewCommand(args[1:], os.Stdout)
	case "diff":
		return s.diffCommand(args[1:], os.Stdout)
	default:
		if backupPath {
			_, err := s.runBackup(c.Directories, args[0], *comment, os.Stdout, os.Stderr, nil)
			return err
		}
		return fmt.Errorf("unknown command %q", args[0])
	}
}

func restoreCLIResult(ctx context.Context, result error) error {
	if ctx.Err() == nil {
		return result
	}
	return fmt.Errorf("restore interrupted: %w", restoreError(ctx, result))
}

func isBackupPath(args []string) bool {
	if len(args) != 1 {
		return false
	}
	switch args[0] {
	case "refresh", "restore", "restore-to", "history", "find", "list", "view", "diff":
		return false
	}
	_, err := os.Stat(args[0])
	return err == nil || args[0] == "." || args[0] == ".." || strings.ContainsAny(args[0], `/\`)
}

func initializeBackupEncryption(c *Config, explicit string) error {
	var selected []int
	if explicit == "" {
		if len(c.Directories) == 0 {
			return nil
		}
		for i := range c.Directories {
			selected = append(selected, i)
		}
	} else {
		_, nearest, err := explicitBackupSource(c.Directories, explicit, c.Encryption)
		if err != nil {
			return err
		}
		if nearest >= 0 {
			selected = append(selected, nearest)
		}
	}
	return c.InitializeEncryption(selected)
}

func runBrowse(c Config, date, start string, transport Transport) (result error) {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	s, closeClient, err := openConfiguredAgent(ctx, c, transport)
	defer func() {
		stop()
		if closeClient != nil {
			result = errors.Join(result, closeClient())
		}
	}()
	if err == nil {
		// Piped navigation has no password prompt. Missing keys remain skippable.
		if term.IsTerminal(int(os.Stdin.Fd())) {
			s.crypto.SetPrompt(cfg.ReadObjectPassword)
		}
		s.sessionDate = date
		s.progress = progressPrinter(os.Stderr)
		err = s.browse(ctx, os.Stdin, os.Stdout, start)
	}
	if ctx.Err() != nil && errors.Is(err, context.Canceled) {
		return nil
	}
	return err
}
