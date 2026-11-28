package config

import (
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"sort"
	"strconv"
	"strings"

	"github.com/hoba-soft/hoba-light/internal/objectcrypto"
	"golang.org/x/term"
)

func ReadPassword() (string, error) {
	if !term.IsTerminal(int(os.Stdin.Fd())) {
		return "", errors.New("password input requires a terminal; use HOBALIGHT_PASSWORD for unattended operation")
	}
	fmt.Fprint(os.Stderr, "Encryption password: ")
	b, err := term.ReadPassword(int(os.Stdin.Fd()))
	fmt.Fprintln(os.Stderr)
	if err == nil && len(b) == 0 {
		return "", errors.New("password must not be empty")
	}
	return string(b), err
}
func environmentPasswords(environment []string) []string {
	values := map[int]string{}
	primary := ""
	for _, entry := range environment {
		name, value, ok := strings.Cut(entry, "=")
		if !ok {
			continue
		}
		if name == "HOBALIGHT_PASSWORD" {
			primary = value
			continue
		}
		suffix, ok := strings.CutPrefix(name, "HOBALIGHT_PASSWORD_")
		if !ok {
			continue
		}
		index, err := strconv.Atoi(suffix)
		// Only canonical positive decimal suffixes are password slots.
		if err == nil && index >= 1 && strconv.Itoa(index) == suffix {
			values[index] = value
		}
	}
	var passwords []string
	if primary != "" {
		passwords = append(passwords, primary)
	}
	var indices []int
	for index := range values {
		if index >= 1 {
			indices = append(indices, index)
		}
	}
	sort.Ints(indices)
	for _, index := range indices {
		if values[index] != "" {
			passwords = append(passwords, values[index])
		}
	}
	return passwords
}

func (c Config) EncryptionRing() (*objectcrypto.Ring, error) {
	profile := c.Encryption
	if profile.Disabled() || profile.Pending() {
		profile = nil
	}
	return EncryptionRing(c.Passwords, profile)
}

// EncryptionRing combines provided and environment secrets without loading a file.
func EncryptionRing(provided []string, profile *objectcrypto.Profile) (*objectcrypto.Ring, error) {
	passwords := append([]string(nil), provided...)
	passwords = append(passwords, environmentPasswords(os.Environ())...)

	if raw := os.Getenv("HOBALIGHT_PASSWORDS"); raw != "" {
		var more []string
		if json.Unmarshal([]byte(raw), &more) != nil {
			return nil, errors.New("HOBALIGHT_PASSWORDS must be a JSON array of strings")
		}
		passwords = append(passwords, more...)
	}
	var keys [][]byte
	if raw := os.Getenv("HOBALIGHT_KEYS"); raw != "" {
		var encoded []string
		if json.Unmarshal([]byte(raw), &encoded) != nil {
			return nil, errors.New("HOBALIGHT_KEYS must be a JSON array of hex keys")
		}
		for _, v := range encoded {
			k, err := hex.DecodeString(v)
			if err != nil || len(k) != 32 {
				return nil, errors.New("HOBALIGHT_KEYS entries must be 32-byte hex keys")
			}
			keys = append(keys, k)
		}
	}
	return objectcrypto.New(passwords, keys, profile)
}

// ReadObjectPassword allows skipping an unavailable key during partial recovery.
func ReadObjectPassword(profile objectcrypto.Profile, attempt int) (string, error) {
	if !term.IsTerminal(int(os.Stdin.Fd())) {
		return "", errors.New("password input requires a terminal; supply HOBALIGHT_PASSWORD or numbered password variables")
	}
	if attempt > 0 {
		fmt.Fprintln(os.Stderr, "Password did not match this key.")
	}
	fmt.Fprintf(os.Stderr, "Password for key %s (empty to skip): ", profile.Fingerprint)
	b, err := term.ReadPassword(int(os.Stdin.Fd()))
	fmt.Fprintln(os.Stderr)
	return string(b), err
}
