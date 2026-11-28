package agent

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"unicode/utf8"
)

// content streams one blob to the command output without diff markers.
func (s *Agent) content(ctx context.Context, id, mode string, w io.Writer) error {
	f, err := s.diffReadFile(id)
	if err != nil {
		return err
	}
	header := []string{fmt.Sprintf("File: %.8s  %s", id, f.Path), "Size: " + displaySize(f.Size)}
	_, err = fmt.Fprintln(w, strings.Join(header, "\n"))
	if err != nil {
		return err
	}
	input, err := s.openContent(ctx, f)
	if err != nil {
		return err
	}
	defer input.Close()
	r := bufio.NewReaderSize(input, diffChunk)
	if mode == "auto" {
		if looksText(r) {
			mode = "text"
		} else {
			mode = "hex"
		}
	}
	header = append(header, fmt.Sprintf("Content (%s):", mode))
	_, err = fmt.Fprintln(w, header[len(header)-1])
	if err != nil {
		return err
	}
	records := 0
	for offset := int64(0); ; {
		if err = ctx.Err(); err != nil {
			return err
		}
		if mode == "hex" {
			var b [16]byte
			n, e := io.ReadFull(r, b[:])
			if e != nil && e != io.EOF && e != io.ErrUnexpectedEOF {
				return e
			}
			if n == 0 {
				break
			}
			if err = hexRecord(w, "", offset, b[:n]); err != nil {
				return err
			}
			offset += int64(n)
		} else {
			record, e := nextContentRecord(r)
			if e == io.EOF {
				break
			}
			if e != nil {
				return e
			}
			err = writeContentRecord(w, record)
			if err != nil {
				return err
			}
		}
		records++
	}
	if records == 0 {
		_, err = fmt.Fprintln(w, "(empty file)")
	}
	return err
}
func (s *Agent) viewCommand(args []string, output io.Writer) error {
	mode := "auto"
	var paths []string
	for i := 0; i < len(args); i++ {
		if args[i] == "--mode" {
			i++
			if i == len(args) {
				return errors.New("usage: view [--mode auto|text|hex] <file-hash> | <session> <file-path>")
			}
			mode = args[i]
		} else if strings.HasPrefix(args[i], "--mode=") {
			mode = strings.TrimPrefix(args[i], "--mode=")
		} else {
			paths = append(paths, args[i])
		}
	}
	if mode != "auto" && mode != "text" && mode != "hex" {
		return errors.New("view mode must be auto, text or hex")
	}
	if len(paths) < 1 || len(paths) > 2 {
		return errors.New("usage: view [--mode auto|text|hex] <file-hash> | <session> <file-path>")
	}
	target := diffTarget{id: paths[0]}
	if len(paths) == 2 {
		target.path = paths[1]
	}
	index, err := s.buildDiffIndex(context.Background(), target)
	if err != nil {
		return err
	}
	defer index.close()
	if index.file == nil {
		return errors.New("view requires a file, not a session or directory")
	}
	return s.content(context.Background(), index.target.id, mode, output)
}

// Leave room for formatting and keep a UTF-8 code point within one output record.
func nextContentRecord(r *bufio.Reader) (diffRecord, error) {
	b, err := r.Peek(diffChunk - 16)
	if err != nil && err != io.EOF {
		return diffRecord{}, err
	}
	if len(b) == 0 {
		return diffRecord{}, io.EOF
	}
	n := len(b)
	fragment := err == nil
	if i := bytes.IndexByte(b, '\n'); i >= 0 {
		n = i + 1
		fragment = false
	} else if fragment {
		start := n - 1
		for start > 0 && n-start < 4 && !utf8.RuneStart(b[start]) {
			start--
		}
		if !utf8.FullRune(b[start:n]) {
			n = start
		}
	}
	record := diffRecord{data: string(b[:n]), fragment: fragment}
	_, err = r.Discard(n)
	return record, err
}
func writeContentRecord(w io.Writer, r diffRecord) error {
	if _, err := fmt.Fprintln(w, strings.TrimSuffix(r.data, "\n")); err != nil {
		return err
	}
	if r.fragment {
		_, err := fmt.Fprintln(w, "\\ Line continues (text fragment)")
		return err
	}
	if !strings.HasSuffix(r.data, "\n") {
		_, err := fmt.Fprintln(w, "\\ No newline at end of file")
		return err
	}
	return nil
}
