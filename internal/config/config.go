package config

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/hoba-soft/hoba-light/internal/model"
	"github.com/hoba-soft/hoba-light/internal/objectapi"
	"github.com/hoba-soft/hoba-light/internal/objectcrypto"
	"gopkg.in/yaml.v3"
)

func Load(name string) (Config, error) {
	executable, err := os.Executable()
	if err != nil {
		return Config{}, fmt.Errorf("locate executable: %w", err)
	}
	return LoadAt(name, filepath.Dir(executable))
}

// DefaultPath prefers the adjacent config, then creates the home config if needed.
func DefaultPath(binaryDirectory string) (string, error) {
	name := filepath.Join(binaryDirectory, "hobalight.conf")
	if _, err := os.Stat(name); !errors.Is(err, os.ErrNotExist) {
		return name, err
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	name = filepath.Join(home, ".hobalight", "hobalight.conf")
	if _, err := os.Stat(name); !errors.Is(err, os.ErrNotExist) {
		return name, err
	}
	if err := os.MkdirAll(filepath.Dir(name), 0700); err != nil {
		return "", err
	}
	f, err := os.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if errors.Is(err, os.ErrExist) {
		return name, nil
	}
	if err != nil {
		return "", err
	}
	_, writeErr := fmt.Fprintf(f, `# Backup storage. Relative paths use this configuration file's directory.
# "." stores backups beside this file; absolute paths and http(s) URLs are supported.
storage: .

# Both transports carry HTTP; tcp uses loopback, pipe uses child stdin/stdout.
transport: pipe

# Source files or directories. Relative paths use this configuration file's directory.
# An empty list requires an explicit source: hobalight-agent backup <path>.
# Entries can be plain paths or have their own additional exclusions.
# directories:
#   - ./photos
#   - path: ./projects
#     exclude: ["node_modules/", "/build/"]
directories: []

# Number of files processed concurrently; must be a positive integer.
workers: %d

# New uploads: whole (default), fixed, or cdc. Sizes are bytes.
# fixed defaults to size: 4194304.
# cdc defaults to min: 1048576, average: 4194304, max: 16777216.
chunking:
  mode: whole

# Exclusions applied relative to each source root. Use / even on Windows.
# Example: exclude: ["*.log", "cache/", "/temp/"]
# An empty list disables global exclusions.
exclude: []

# gc permanently deletes objects after this many days in trash (positive integer).
trash_retention_days: %d

# Applied by gc per source. Keep sessions matching either rule.
# 0 disables a rule; both 0 disable session retention.
retention:
  days: 0
  sessions: 0
`, DefaultWorkers, DefaultTrashRetentionDays)
	return name, errors.Join(writeErr, f.Close())
}

// Relative storage and source paths use the selected configuration directory.
func LoadAt(name, binaryDirectory string) (Config, error) {
	if name == "" {
		var err error
		name, err = DefaultPath(binaryDirectory)
		if err != nil {
			return Config{}, err
		}
	}
	name, err := filepath.Abs(name)
	if err != nil {
		return Config{}, err
	}
	c := Config{TrashRetentionDays: DefaultTrashRetentionDays, Storage: ".", Workers: DefaultWorkers, Path: name, Sources: map[string]string{}}
	b, err := os.ReadFile(name)
	if err != nil {
		return c, err
	}
	// Reject unknown keys so a typo cannot silently drop a setting.
	if err := decodeYAMLDocument(bytes.NewReader(b), &c, true); err != nil && !errors.Is(err, io.EOF) {
		return c, fmt.Errorf("%s: %w", name, err)
	}
	var fields map[string]yaml.Node
	if err := yaml.Unmarshal(b, &fields); err != nil {
		return c, err
	}
	for _, key := range []string{"storage", "directories", "workers", "chunking", "exclude", "trash_retention_days", "retention"} {
		c.Sources[key] = "default"
		if node, ok := fields[key]; ok && node.Tag != "!!null" {
			c.Sources[key] = "config"
		}
		if _, ok := os.LookupEnv("HOBALIGHT_" + strings.ToUpper(key)); ok {
			c.Sources[key] = "HOBALIGHT_" + strings.ToUpper(key)
		}
	}
	if v, ok := os.LookupEnv("HOBALIGHT_STORAGE"); ok {
		c.Storage = v
	}
	if v, ok := os.LookupEnv("HOBALIGHT_DIRECTORIES"); ok {
		if err := decodeYAMLDocument(strings.NewReader(v), &c.Directories, false); err != nil && !errors.Is(err, io.EOF) {
			return c, fmt.Errorf("HOBALIGHT_DIRECTORIES must be a YAML list: %w", err)
		}
	}
	if value, ok := os.LookupEnv("HOBALIGHT_WORKERS"); ok {
		c.Workers, err = strconv.Atoi(value)
		if err != nil {
			return c, fmt.Errorf("HOBALIGHT_WORKERS must be a positive integer: %w", err)
		}
	}
	if value, ok := os.LookupEnv("HOBALIGHT_TRASH_RETENTION_DAYS"); ok {
		c.TrashRetentionDays, err = strconv.Atoi(value)
		if err != nil {
			return c, fmt.Errorf("HOBALIGHT_TRASH_RETENTION_DAYS must be a positive integer: %w", err)
		}
	}
	if value, ok := os.LookupEnv("HOBALIGHT_RETENTION"); ok {
		c.Retention = model.Retention{}
		if err := decodeYAMLDocument(strings.NewReader(value), &c.Retention, true); err != nil {
			return c, fmt.Errorf("HOBALIGHT_RETENTION: %w", err)
		}
	}
	if value, ok := os.LookupEnv("HOBALIGHT_CHUNKING"); ok {
		c.Chunking = Chunking{}
		if err := decodeYAMLDocument(strings.NewReader(value), &c.Chunking, true); err != nil {
			return c, fmt.Errorf("HOBALIGHT_CHUNKING: %w", err)
		}
	}
	if c.Encryption != nil {
		if err := c.Encryption.Validate(); err != nil {
			return c, err
		}
	}
	c.Chunking, err = c.Chunking.Resolve()
	if err != nil {
		return c, err
	}
	if err := c.Retention.Validate(); err != nil {
		return c, err
	}
	if c.TrashRetentionDays < 1 || c.TrashRetentionDays > 365000 {
		return c, errors.New("trash_retention_days must be between 1 and 365000")
	}
	if value, ok := os.LookupEnv("HOBALIGHT_EXCLUDE"); ok {
		if err := decodeYAMLDocument(strings.NewReader(value), &c.Exclude, false); err != nil && !errors.Is(err, io.EOF) {
			return c, fmt.Errorf("HOBALIGHT_EXCLUDE must be a YAML list: %w", err)
		}
	}
	if _, err := CompileExcludes(c.Exclude); err != nil {
		return c, err
	}
	if c.Workers < 1 {
		return c, errors.New("workers must be a positive integer")
	}
	if value, ok := os.LookupEnv("HOBALIGHT_TRANSPORT"); ok {
		c.Transport = value
	}
	if value, ok := os.LookupEnv("HOBALIGHT_STORAGE_BINARY"); ok {
		c.StorageBinary = value
	}
	if c.Transport == "" {
		c.Transport = "pipe"
	}
	if c.Transport != "pipe" && c.Transport != "tcp" {
		return c, errors.New("transport must be pipe or tcp")
	}
	if c.StorageBinary != "" && !filepath.IsAbs(c.StorageBinary) {
		c.StorageBinary = filepath.Join(filepath.Dir(name), c.StorageBinary)
	}
	if c.Storage == "" {
		c.Storage = "."
	}
	if c.Storage == "~" || strings.HasPrefix(c.Storage, "~/") || strings.HasPrefix(c.Storage, "~"+string(filepath.Separator)) {
		home, homeErr := os.UserHomeDir()
		if homeErr != nil {
			return c, fmt.Errorf("resolve storage home directory: %w", homeErr)
		}
		c.Storage = filepath.Join(home, filepath.FromSlash(c.Storage[1:]))
	}
	remote := strings.Contains(c.Storage, "://")
	if remote {
		if _, e := objectapi.New(c.Storage); e != nil {
			return c, e
		}
	}
	if !remote && !filepath.IsAbs(c.Storage) {
		c.Storage = filepath.Join(filepath.Dir(name), c.Storage)
	}
	for i := range c.Directories {
		source := &c.Directories[i]
		if source.Path == "" {
			return c, fmt.Errorf("directories entry %d requires a non-empty path", i+1)
		}
		if _, err := CompileExcludes(source.Exclude); err != nil {
			return c, fmt.Errorf("directories entry %d (%q): %w", i+1, source.Path, err)
		}
		if !filepath.IsAbs(source.Path) {
			source.Path = filepath.Join(filepath.Dir(name), source.Path)
		}
	}
	if !remote {
		c.Storage, err = filepath.Abs(c.Storage)
	}
	return c, err
}

func decodeYAMLDocument(input io.Reader, target any, knownFields bool) error {
	decoder := yaml.NewDecoder(input)
	decoder.KnownFields(knownFields)
	if err := decoder.Decode(target); err != nil {
		return err
	}
	var trailing yaml.Node
	err := decoder.Decode(&trailing)
	if errors.Is(err, io.EOF) {
		return nil
	}
	if err == nil {
		return errors.New("expected a single YAML document")
	}
	return err
}

const DefaultWorkers = 4
const DefaultTrashRetentionDays = 30

type Config struct {
	Encryption         *objectcrypto.Profile `yaml:"encryption,omitempty"`
	Passwords          []string              `yaml:"-" json:"-"`
	Chunking           Chunking              `yaml:"chunking,omitempty"`
	Transport          string                `yaml:"transport,omitempty"`
	StorageBinary      string                `yaml:"storage_binary,omitempty"`
	Retention          model.Retention       `yaml:"retention,omitempty"`
	TrashRetentionDays int                   `yaml:"trash_retention_days,omitempty"`
	Path               string                `yaml:"-"`
	Sources            map[string]string     `yaml:"-"`
	Exclude            []string              `yaml:"exclude,omitempty"`
	Workers            int                   `yaml:"workers,omitempty"`
	Storage            string                `yaml:"storage"`
	Directories        []Source              `yaml:"directories"`
}
