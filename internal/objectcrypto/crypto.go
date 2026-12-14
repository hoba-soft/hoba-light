// Package objectcrypto implements the versioned HEB2/HEF2/HES2 envelope.
package objectcrypto

import (
	"bufio"
	"bytes"
	"context"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"sync"
)

const HeaderSize = 88
const defaultIterations = 600000

var (
	ErrKey    = errors.New("no matching key candidate; object not verified (header may be damaged)")
	ErrPrompt = errors.New("password prompt failed")
	ErrAuth   = errors.New("object authentication failed: wrong key or damaged data")
	ErrFormat = errors.New("unsupported or invalid encrypted object format")
	ErrBudget = errors.New("encryption KDF profile limit exceeded; object not verified")
)

// Unverified errors must never authorize destructive repair.
func Unverified(err error) bool {
	return errors.Is(err, ErrKey) || errors.Is(err, ErrPrompt) || errors.Is(err, ErrAuth) || errors.Is(err, ErrFormat) || errors.Is(err, ErrBudget)
}

type Profile struct {
	Enabled     *bool  `yaml:"enabled,omitempty"`
	Salt        string `yaml:"salt"`
	Iterations  uint32 `yaml:"iterations"`
	Fingerprint string `yaml:"fingerprint"`
}

func (p Profile) Validate() error {
	salt, e := hex.DecodeString(p.Salt)
	id, e2 := hex.DecodeString(p.Fingerprint)
	if e != nil || len(salt) != 16 || e2 != nil || len(id) != 32 || p.Iterations < 10000 || p.Iterations > 2000000 {
		return fmt.Errorf("%w: invalid key profile", ErrFormat)
	}
	return nil
}
func fingerprint(key []byte) string {
	sum := sha256.Sum256(append([]byte("hobalight-key-v2\x00"), key...))
	return hex.EncodeToString(sum[:])
}
func derive(password string, p Profile) ([]byte, error) {
	salt, _ := hex.DecodeString(p.Salt)
	return pbkdf2.Key(sha256.New, password, salt, int(p.Iterations), 32)
}

func NewProfile(password string) (Profile, error) {
	if password == "" {
		return Profile{}, errors.New("password must not be empty")
	}
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return Profile{}, err
	}
	p := Profile{Salt: hex.EncodeToString(salt), Iterations: defaultIterations}
	key, err := derive(password, p)
	if err != nil {
		return Profile{}, err
	}
	p.Fingerprint = fingerprint(key)
	return p, nil
}

type Ring struct {
	*keySet
	active *Profile
	silent bool
}
type keySet struct {
	mu           sync.Mutex
	passwords    []string
	keys         map[string][]byte
	profiles     map[string]bool
	derived      map[string]map[string][]byte
	derivedCount map[string]int
	prompt       func(Profile, int) (string, error)
	skipped      map[string]bool
}

// WithoutPrompt shares secrets and the derivation budget, but a missing
// key never calls the terminal callback or records a user skip.
func (r *Ring) WithoutPrompt() *Ring {
	if r == nil {
		return nil
	}
	return &Ring{keySet: r.keySet, active: r.active, silent: true}
}

// WithProfile changes only the write profile; all views share read secrets/cache.
func (r *Ring) WithProfile(p *Profile) (*Ring, error) {
	if r == nil {
		return New(nil, nil, p)
	}
	next := &Ring{keySet: r.keySet, silent: r.silent}
	if p != nil {
		if err := p.Validate(); err != nil {
			return nil, err
		}
		copy := *p
		next.active = &copy
	}
	return next, nil
}
func (r *Ring) WriteProfile() *Profile {
	if !r.Enabled() {
		return nil
	}
	p := *r.active
	return &p
}

func New(passwords []string, rawKeys [][]byte, active *Profile) (*Ring, error) {
	unique := make([]string, 0, len(passwords))
	seen := map[string]bool{}
	for _, p := range passwords {
		if p != "" && !seen[p] {
			unique = append(unique, p)
			seen[p] = true
		}
	}
	passwords = unique
	if len(passwords)+len(rawKeys) > 32 {
		return nil, errors.New("at most 32 encryption secrets are supported")
	}
	r := &Ring{keySet: &keySet{passwords: append([]string(nil), passwords...), keys: map[string][]byte{}, profiles: map[string]bool{}, derived: map[string]map[string][]byte{}, derivedCount: map[string]int{}, skipped: map[string]bool{}}}
	for _, k := range rawKeys {
		if len(k) != 32 {
			return nil, errors.New("encryption keys must have 32 bytes")
		}
		r.keys[fingerprint(k)] = append([]byte(nil), k...)
	}
	if active != nil {
		if err := active.Validate(); err != nil {
			return nil, err
		}
		p := *active
		r.active = &p
	}
	return r, nil
}
func (r *Ring) Enabled() bool { return r != nil && r.active != nil }
func (r *Ring) HasSecrets() bool {
	if r == nil {
		return false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.passwords) > 0 || len(r.keys) > 0
}
func (r *Ring) Sensitive() bool { return r.Enabled() || r.HasSecrets() }

// SetPrompt is only installed by terminal command entry points, never by servers.
// Blank input skips this key; callbacks run serially under the shared key lock.
func (r *Ring) SetPrompt(prompt func(Profile, int) (string, error)) {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.prompt = prompt
}
func (r *Ring) key(p Profile) ([]byte, error) {
	if err := p.Validate(); err != nil {
		return nil, err
	}
	if r == nil {
		return nil, ErrKey
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if k := r.keys[p.Fingerprint]; k != nil {
		return k, nil
	}
	cache := fmt.Sprintf("%s:%d", p.Salt, p.Iterations)
	keys, ok := r.derived[cache]
	if !ok {
		if len(r.profiles) >= 64 {
			return nil, ErrBudget
		}
		r.profiles[cache] = true
		keys = map[string][]byte{}
		r.derived[cache] = keys
	}
	evaluate := func() ([]byte, error) {
		for _, password := range r.passwords[r.derivedCount[cache]:] {
			k, err := derive(password, p)
			if err != nil {
				return nil, err
			}
			keys[fingerprint(k)] = k
		}
		r.derivedCount[cache] = len(r.passwords)
		return keys[p.Fingerprint], nil
	}
	if k, err := evaluate(); k != nil || err != nil {
		return k, err
	}
	if r.silent || r.prompt == nil || r.skipped[p.Fingerprint] {
		return nil, ErrKey
	}
	for attempt := 0; attempt < 3; attempt++ {
		password, err := r.prompt(p, attempt)
		if err != nil {
			// Input failures are retryable. Only a completed prompt can skip a key.
			return nil, fmt.Errorf("%w: %w", ErrPrompt, err)
		}
		if password == "" {
			r.skipped[p.Fingerprint] = true
			return nil, ErrKey
		}
		duplicate := false
		for _, old := range r.passwords {
			if password == old {
				duplicate = true
				break
			}
		}
		if !duplicate {
			if len(r.passwords)+len(r.keys) >= 32 {
				return nil, ErrBudget
			}
			r.passwords = append(r.passwords, password)
		}
		if k, err := evaluate(); k != nil || err != nil {
			return k, err
		}
	}
	r.skipped[p.Fingerprint] = true
	return nil, ErrKey
}

func (r *Ring) CheckWrite() error {
	if !r.Enabled() {
		return nil
	}
	_, err := r.key(*r.active)
	if err != nil {
		return fmt.Errorf("active encryption key: %w", err)
	}
	return nil
}

func (r *Ring) Encrypt(id string, input io.Reader) (io.Reader, error) {
	if !r.Enabled() {
		return input, nil
	}
	if len(id) != 65 || !bytes.ContainsRune([]byte("BFS"), rune(id[64])) {
		return nil, ErrFormat
	}
	p := *r.active
	key, err := r.key(p)
	if err != nil {
		return nil, err
	}
	header := make([]byte, HeaderSize)
	copy(header, []byte{'H', 'E', id[64], '2'})
	copy(header[4:56], p.profileBytes())
	if _, err := rand.Read(header[56:]); err != nil {
		return nil, err
	}
	stream, err := newRecordStream(input, key, header, id, true)
	if err != nil {
		return nil, err
	}
	return io.MultiReader(bytes.NewReader(header), stream), nil
}

func (r *Ring) decrypt(id string, input io.Reader) (io.Reader, bool, error) {
	b := bufio.NewReader(input)
	magic, err := b.Peek(2)
	if err != nil && err != io.EOF {
		return nil, false, err
	}
	if string(magic) != "HE" {
		return b, false, nil
	}
	header := make([]byte, HeaderSize)
	if _, err := io.ReadFull(b, header); err != nil {
		return nil, true, fmt.Errorf("%w: truncated header", ErrFormat)
	}
	p, err := parseHeader(id, header)
	if err != nil {
		return nil, true, err
	}
	key, err := r.key(p)
	if err != nil {
		return nil, true, err
	}
	stream, err := newRecordStream(b, key, header, id, false)
	return stream, true, err
}

func parseHeader(id string, header []byte) (Profile, error) {
	if len(header) != HeaderSize || len(id) != 65 || header[2] != id[64] ||
		!bytes.ContainsRune([]byte("BFS"), rune(id[64])) || header[3] != '2' {
		return Profile{}, ErrFormat
	}
	p := profileFromBytes(header[4:56])
	return p, p.Validate()
}

// HeaderProfile identifies the profile. The header is authenticated on decode.
func HeaderProfile(id string, input io.ReaderAt) (*Profile, error) {
	var header [HeaderSize]byte
	n, err := input.ReadAt(header[:], 0)
	if err != nil && err != io.EOF {
		return nil, err
	}
	if n < 2 || string(header[:2]) != "HE" {
		return nil, nil
	}
	p, err := parseHeader(id, header[:n])
	return &p, err
}

func (r *Ring) Decode(id string, data []byte) ([]byte, error) {
	reader, _, err := r.decrypt(id, bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	return io.ReadAll(reader)
}
func (r *Ring) Encode(id string, data []byte) ([]byte, error) {
	reader, err := r.Encrypt(id, bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	return io.ReadAll(reader)
}

// Reader is compatible with filesystem and object API readers.
type Reader interface {
	io.Reader
	io.ReaderAt
	io.Closer
	Size() int64
}
type temporary struct {
	*os.File
	size int64
}

func (t *temporary) Size() int64  { return t.size }
func (t *temporary) Close() error { return errors.Join(t.File.Close(), os.Remove(t.Name())) }

type contextual struct {
	ctx context.Context
	r   io.Reader
}

func (r contextual) Read(p []byte) (int, error) {
	if e := r.ctx.Err(); e != nil {
		return 0, e
	}
	return r.r.Read(p)
}

// Open consumes and authenticates an encrypted stream to a private temporary
// file before exposing random access. It always owns source, even on error.
func (r *Ring) Open(ctx context.Context, id string, source Reader) (Reader, error) {
	var magic [2]byte
	_, err := source.ReadAt(magic[:], 0)
	if err != nil && err != io.EOF {
		source.Close()
		return nil, err
	}
	if string(magic[:]) != "HE" {
		return source, nil
	}
	reader, _, err := r.decrypt(id, contextual{ctx, source})
	if err != nil {
		source.Close()
		return nil, err
	}
	f, err := os.CreateTemp("", "hobalight-decrypted-*")
	if err != nil {
		source.Close()
		return nil, err
	}
	n, err := io.Copy(f, reader)
	err = errors.Join(err, source.Close())
	if err == nil {
		_, err = f.Seek(0, io.SeekStart)
	}
	if err != nil {
		f.Close()
		os.Remove(f.Name())
		return nil, err
	}
	return &temporary{File: f, size: n}, nil
}
