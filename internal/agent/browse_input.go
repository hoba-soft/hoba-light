package agent

import (
	"bufio"
	"context"
	"strings"
	"unicode/utf8"

	"golang.org/x/term"
)

type browseKey struct {
	key string
	err error
}

// Request only one key at a time. While an action is active the terminal
// can deliver interrupt signals without a competing read.
func browseKeys(ctx context.Context, reader *bufio.Reader) (<-chan browseKey, chan<- struct{}) {
	keys := make(chan browseKey)
	request := make(chan struct{}, 1)
	request <- struct{}{}
	go func() {
		for {
			select {
			case <-ctx.Done():
				return
			case <-request:
			}
			key, err := readBrowseKey(reader)
			select {
			case keys <- browseKey{key, err}:
			case <-ctx.Done():
				return
			}
			if err != nil {
				return
			}
		}
	}()

	return keys, request
}

// While synchronous work owns the UI, let the terminal deliver interrupts
// as signals because the keyboard reader is waiting for its next request.
func browseWithSignals(ctx context.Context, fd int, original *term.State, work func()) error {
	if original != nil {
		if err := browseSignalMode(fd, original); err != nil {
			return err
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	work()
	if err := ctx.Err(); err != nil {
		return err
	}
	if original != nil {
		_, err := term.MakeRaw(fd)
		return err
	}
	return nil
}

func readBrowseKey(reader *bufio.Reader) (string, error) {
	b, err := reader.ReadByte()
	if err != nil {
		return "", err
	}
	switch b {
	case 3:
		return "interrupt", nil
	case '\t':
		return "tree", nil
	case '\r', '\n':
		return "open", nil
	case 8, 127:
		return "backspace", nil
	case 21:
		return "clear", nil
	case 27:
		if reader.Buffered() >= 2 {
			prefix, _ := reader.Peek(1)
			if prefix[0] == '[' || prefix[0] == 'O' {
				reader.Discard(1)
				code, _ := reader.ReadByte()
				switch code {
				case '<':
					return readBrowseMouse(reader)
				case '5', '6':
					end, err := reader.ReadByte()
					if err != nil {
						return "", err
					}
					if end != '~' {
						return "", nil
					}
					if code == '5' {
						return "pageup", nil
					}
					return "pagedown", nil
				case 'A':
					return "up", nil
				case 'B':
					return "down", nil
				case 'C':
					return "open", nil
				case 'D':
					return "back", nil
				}
				return "", nil
			}
		}
		return "escape", nil
	default:
		if b >= utf8.RuneSelf {
			if err := reader.UnreadByte(); err != nil {
				return "", err
			}
			r, _, err := reader.ReadRune()
			return string(r), err
		}
		return string(b), nil
	}
}

// SGR mouse reports contain the button code and cursor coordinates. Ignore
// click and release events so only the wheel acts on the preview.
func readBrowseMouse(reader *bufio.Reader) (string, error) {
	var report [32]byte
	for i := range report {
		b, err := reader.ReadByte()
		if err != nil {
			return "", err
		}
		if b == 'M' || b == 'm' {
			code, _, _ := strings.Cut(string(report[:i]), ";")
			if b == 'M' {
				switch code {
				case "64":
					return "wheel-up", nil
				case "65":
					return "wheel-down", nil
				}
			}
			return "", nil
		}
		report[i] = b
	}
	return "", nil
}
