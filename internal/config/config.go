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
	_, writeErr := fmt.Fprintf(f, `# Local path or HTTP(S) URL. Relative paths use this file's directory.
storage: .

# Files and directories. An empty list requires a path on the command line.
# directories:
#   - ./photos
#   - path: ./projects
#     exclude: ["node_modules/", "/build/"]
#     encryption:
#       enabled: true
#       fingerprint: <projects fingerprint>
#   - path: ./documents/contract.pdf
#     encryption:
#       enabled: false
directories: []

# Optional. Sources inherit this profile unless overridden.
# With enabled: true, omit fingerprint to set it on the first interactive backup.
# encryption:
#   enabled: true
#   fingerprint: <global fingerprint>

# Concurrent file workers (positive integer).
workers: %d

# whole: no size fields. fixed: size 1–1073741824 (default 4194304).
# cdc: 1 <= min <= average <= max <= 1073741824; average is a power of two.
# CDC defaults: min 1048576, average 4194304, max 16777216 bytes.
chunking:
  mode: whole

# Patterns relative to each source, e.g. ["*.log", "cache/", "/temp/"].
exclude: []

# Zero keeps all sessions. Trash expires only when gc runs.
retention:
  days: 0
  sessions: 0
  trash_days: %d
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
	c := Config{Storage: ".", Workers: DefaultWorkers, Path: name, Sources: map[string]string{}}
	b, err := os.ReadFile(name)
	if err != nil {
		return c, err
	}
	if err := c.decodeSettings(b); err != nil {
		return c, err
	}
	c.originalYAML = b
	var fields map[string]yaml.Node
	if err := yaml.Unmarshal(b, &fields); err != nil {
		return c, err
	}
	for _, key := range []string{"storage", "directories", "workers", "chunking", "exclude", "retention"} {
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
	if value, ok := os.LookupEnv("HOBALIGHT_RETENTION"); ok {
		var override model.Retention
		if err := decodeYAMLDocument(strings.NewReader(value), &override, true); err != nil {
			return c, fmt.Errorf("HOBALIGHT_RETENTION: %w", err)
		}
		if override.TrashDays == 0 {
			override.TrashDays = c.Retention.TrashDays
		}
		c.Retention = override
	}
	if value, ok := os.LookupEnv("HOBALIGHT_TRASH_RETENTION_DAYS"); ok {
		c.Retention.TrashDays, err = strconv.Atoi(value)
		if err != nil {
			return c, fmt.Errorf("HOBALIGHT_TRASH_RETENTION_DAYS must be a positive integer: %w", err)
		}
	}
	if value, ok := os.LookupEnv("HOBALIGHT_CHUNKING"); ok {
		c.Chunking = Chunking{}
		if err := decodeYAMLDocument(strings.NewReader(value), &c.Chunking, true); err != nil {
			return c, fmt.Errorf("HOBALIGHT_CHUNKING: %w", err)
		}
	}
	if c.Encryption != nil {
		if err := c.Encryption.ValidateConfig(); err != nil {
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
	if c.Retention.TrashDays < 1 || c.Retention.TrashDays > 365000 {
		return c, errors.New("retention.trash_days must be between 1 and 365000")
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
	endpoint, err := objectapi.StorageURL(c.Storage)
	if err != nil {
		return c, err
	}
	if endpoint == nil && !filepath.IsAbs(c.Storage) {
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
	if endpoint == nil {
		c.Storage, err = filepath.Abs(c.Storage)
	}
	return c, err
}

func (c *Config) decodeSettings(b []byte) error {
	// Reject unknown keys so a typo cannot silently drop a setting.
	// Version 1.8 wrote this header into shared configs. It is not a user setting.
	document := struct {
		*Config         `yaml:",inline"`
		LegacyTrashDays *int      `yaml:"trash_retention_days"`
		IgnoredHeader   yaml.Node `yaml:"store_format"`
	}{Config: c}
	if err := decodeYAMLDocument(bytes.NewReader(b), &document, true); err != nil && !errors.Is(err, io.EOF) {
		return fmt.Errorf("%s: %w", c.Path, err)
	}
	if document.LegacyTrashDays != nil {
		if c.Retention.TrashDays != 0 {
			return errors.New("use only retention.trash_days or trash_retention_days")
		}
		c.Retention.TrashDays = *document.LegacyTrashDays
	} else if c.Retention.TrashDays == 0 {
		c.Retention.TrashDays = DefaultTrashRetentionDays
	}
	return nil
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
	originalYAML []byte
	Encryption   *objectcrypto.Profile `yaml:"encryption,omitempty"`
	Passwords    []string              `yaml:"-" json:"-"`
	Chunking     Chunking              `yaml:"chunking,omitempty"`
	Retention    model.Retention       `yaml:"retention,omitempty"`
	Path         string                `yaml:"-"`
	Sources      map[string]string     `yaml:"-"`
	Exclude      []string              `yaml:"exclude,omitempty"`
	Workers      int                   `yaml:"workers,omitempty"`
	Storage      string                `yaml:"storage"`
	Directories  []Source              `yaml:"directories"`
}
