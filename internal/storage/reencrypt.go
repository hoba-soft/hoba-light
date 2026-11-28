package storage

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"

	cfg "github.com/hoba-soft/hoba-light/internal/config"
	"github.com/hoba-soft/hoba-light/internal/objectcrypto"
	"golang.org/x/term"
)

func (s *Storage) reencryptCommand(ctx context.Context, args []string, askOld bool, out io.Writer) error {
	flags := flag.NewFlagSet("reencrypt", flag.ContinueOnError)
	fingerprint := flags.String("fingerprint", os.Getenv("HOBALIGHT_NEW_FINGERPRINT"), "Target profile fingerprint (reuse to resume)")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if flags.NArg() != 0 {
		return errors.New("usage: reencrypt [--fingerprint value]")
	}
	var profile objectcrypto.Profile
	var err error
	if *fingerprint != "" {
		profile, err = objectcrypto.ParseConfigFingerprint(*fingerprint)
		if err != nil {
			return err
		}
	}
	newPassword := os.Getenv("HOBALIGHT_NEW_PASSWORD")
	if newPassword == "" {
		if !term.IsTerminal(int(os.Stdin.Fd())) {
			return errors.New("new encryption password requires a terminal or HOBALIGHT_NEW_PASSWORD")
		}
		fmt.Fprint(os.Stderr, "New encryption password: ")
		first, e := term.ReadPassword(int(os.Stdin.Fd()))
		fmt.Fprintln(os.Stderr)
		if e != nil {
			return e
		}
		newPassword = string(first)
		if newPassword == "" {
			return errors.New("new encryption password must not be empty")
		}
		if *fingerprint == "" {
			fmt.Fprint(os.Stderr, "Repeat new encryption password: ")
			second, e := term.ReadPassword(int(os.Stdin.Fd()))
			fmt.Fprintln(os.Stderr)
			if e != nil {
				return e
			}
			if newPassword != string(second) {
				return errors.New("passwords do not match")
			}
		}
	}
	if *fingerprint == "" {
		profile, err = objectcrypto.NewProfile(newPassword)
		if err != nil {
			return err
		}
	}
	target, err := objectcrypto.New([]string{newPassword}, nil, &profile)
	if err != nil {
		return err
	}
	if err := target.CheckWrite(); err != nil {
		return fmt.Errorf("new password does not match target fingerprint: %w", err)
	}
	passwords := []string{newPassword}
	if askOld {
		password, err := cfg.ReadPassword()
		if err != nil {
			return err
		}
		passwords = append(passwords, password)
	}
	s.crypto, err = cfg.EncryptionRing(passwords, nil)
	if err != nil {
		return err
	}
	s.crypto.SetPrompt(cfg.ReadObjectPassword)
	return s.reencrypt(ctx, profile, target, out)
}

func (s *Storage) reencrypt(ctx context.Context, profile objectcrypto.Profile, target *objectcrypto.Ring, out io.Writer) error {
	release, err := s.beginMaintenance("reencrypt")
	if err != nil {
		return err
	}
	defer release()
	fingerprint, err := profile.ConfigFingerprint()
	if err != nil {
		return err
	}
	if _, err := fmt.Fprintf(out, "Target fingerprint: %s\n", fingerprint); err != nil {
		return err
	}
	converted, skipped := 0, 0
	err = s.walkObjects(func(id string, walkErr error) error {
		if err := errors.Join(ctx.Err(), walkErr); err != nil {
			return err
		}
		changed, err := s.reencryptObject(ctx, id, profile, target)
		if err != nil {
			return fmt.Errorf("object %s: %w", id, err)
		}
		if changed {
			converted++
		} else {
			skipped++
		}
		return nil
	})
	_, reportErr := fmt.Fprintf(out, "Re-encrypted: %d, already on target: %d\n", converted, skipped)
	return errors.Join(err, reportErr)
}

func (s *Storage) reencryptObject(ctx context.Context, id string, profile objectcrypto.Profile, target *objectcrypto.Ring) (bool, error) {
	key := objectKey(id)
	source, err := s.backend.Open(key)
	if err != nil {
		return false, err
	}
	old, err := objectcrypto.HeaderProfile(id, source)
	if err != nil {
		return false, errors.Join(err, source.Close())
	}
	plain, err := s.crypto.Open(ctx, id, source)
	if err != nil {
		return false, err
	}
	// Stage encrypted bytes before closing all readers and replacing the object.
	stage, err := func() (string, error) {
		defer plain.Close()
		if err := checkPlainRecovery(id, plain, nil); err != nil {
			return "", err
		}
		if old != nil && *old == profile {
			return "", nil
		}
		encrypted, err := target.Encrypt(id, io.NewSectionReader(plain, 0, plain.Size()))
		if err != nil {
			return "", err
		}
		f, err := newStorageStage(s.backend, ".reencrypt-*")
		if err != nil {
			return "", err
		}
		_, err = io.Copy(f, reencryptReader{ctx, encrypted})
		if err = errors.Join(err, f.Sync(), f.Close()); err != nil {
			os.Remove(f.Name())
			return "", err
		}
		return f.Name(), nil
	}()
	if err != nil || stage == "" {
		return false, err
	}
	defer os.Remove(stage)
	if err := ctx.Err(); err != nil {
		return false, err
	}
	if err := publishStorageStage(s.backend, key, stage, true); err != nil {
		return false, err
	}
	return true, nil
}

type reencryptReader struct {
	ctx context.Context
	io.Reader
}

func (r reencryptReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.Reader.Read(p)
}
