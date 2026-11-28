package config

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/hoba-soft/hoba-light/internal/objectcrypto"
	"golang.org/x/term"
	"gopkg.in/yaml.v3"
)

// InitializeEncryption saves all newly approved profiles together before backup.
func (c *Config) InitializeEncryption(sources []int) error {
	type setup struct {
		profile **objectcrypto.Profile
		source  int
		label   string
	}
	var pending []setup
	if c.Encryption.Pending() {
		pending = append(pending, setup{&c.Encryption, -1, "session metadata and inherited sources"})
	}
	for _, i := range sources {
		if c.Directories[i].Encryption.Pending() {
			if c.Sources["directories"] == "HOBALIGHT_DIRECTORIES" {
				return errors.New("cannot save an encryption fingerprint for a source configured through HOBALIGHT_DIRECTORIES")
			}
			pending = append(pending, setup{&c.Directories[i].Encryption, i, c.Directories[i].Path})
		}
	}
	if len(pending) == 0 {
		return nil
	}
	if !term.IsTerminal(int(os.Stdin.Fd())) {
		return errors.New("initializing encryption requires an interactive backup to confirm saving the fingerprint")
	}
	var doc yaml.Node
	if err := yaml.Unmarshal(c.originalYAML, &doc); err != nil {
		return err
	}
	root := doc.Content[0]
	passwords := append([]string(nil), c.Passwords...)
	profiles := make([]objectcrypto.Profile, 0, len(pending))
	for _, item := range pending {
		parent := root
		if item.source >= 0 {
			dirs := mappingValue(root, "directories")
			if dirs == nil || dirs.Kind != yaml.SequenceNode || item.source >= len(dirs.Content) {
				return errors.New("cannot locate source encryption settings in config")
			}
			parent = dirs.Content[item.source]
		}
		node := mappingValue(parent, "encryption")
		if node == nil || node.Kind != yaml.MappingNode {
			return errors.New("encryption setup requires a profile mapping in the config file")
		}
		fmt.Fprintf(os.Stderr, "Set up encryption for %s.\n", item.label)
		password, err := ReadPassword()
		if err != nil {
			return err
		}
		fmt.Fprint(os.Stderr, "Repeat password: ")
		confirmation, err := term.ReadPassword(int(os.Stdin.Fd()))
		fmt.Fprintln(os.Stderr)
		if err != nil {
			return err
		}
		if password != string(confirmation) {
			return errors.New("passwords do not match")
		}
		fmt.Fprintf(os.Stderr, "Save the fingerprint to %s? [y/N] ", c.Path)
		answer, err := bufio.NewReader(os.Stdin).ReadString('\n')
		if err != nil {
			return err
		}
		if answer = strings.ToLower(strings.TrimSpace(answer)); answer != "y" && answer != "yes" {
			return errors.New("encryption setup canceled; backup not started")
		}
		profile, err := objectcrypto.NewProfile(password)
		if err != nil {
			return err
		}
		profile.Enabled = (*item.profile).Enabled
		var encoded yaml.Node
		if err := encoded.Encode(profile); err != nil {
			return err
		}
		fingerprint := mappingValue(&encoded, "fingerprint")
		if existing := mappingValue(node, "fingerprint"); existing != nil {
			existing.Tag, existing.Value = fingerprint.Tag, fingerprint.Value
		} else {
			node.Content = append(node.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: "fingerprint"}, fingerprint)
		}
		profiles = append(profiles, profile)
		passwords = append(passwords, password)
	}
	if err := c.saveEncryptionConfig(&doc); err != nil {
		return err
	}
	for i, item := range pending {
		*item.profile = &profiles[i]
	}
	c.Passwords = passwords
	return nil
}

func mappingValue(node *yaml.Node, name string) *yaml.Node {
	if node.Kind == yaml.MappingNode {
		for i := 0; i < len(node.Content); i += 2 {
			if node.Content[i].Value == name {
				return node.Content[i+1]
			}
		}
	}
	return nil
}

func (c *Config) saveEncryptionConfig(doc *yaml.Node) error {
	path, err := filepath.EvalSymlinks(c.Path)
	if err != nil {
		return err
	}
	lock := path + ".encryption.lock"
	if err := os.Mkdir(lock, 0700); err != nil {
		return fmt.Errorf("lock encryption config: %w", err)
	}
	defer os.Remove(lock)
	current, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	if !bytes.Equal(current, c.originalYAML) {
		return errors.New("config changed during encryption setup; retry the backup")
	}
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".encryption-config-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	encoder := yaml.NewEncoder(f)
	encoder.SetIndent(2)
	err = encoder.Encode(doc)
	err = errors.Join(err, encoder.Close(), f.Chmod(info.Mode().Perm()), f.Sync(), f.Close())
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}
