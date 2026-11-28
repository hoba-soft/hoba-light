package agent

import (
	"bufio"
	"io"

	"github.com/hoba-soft/hoba-light/internal/config"
)

// splitContent streams one chunk at a time. The callback must consume its reader.
// Empty files have one empty chunk, in every mode.
func splitContent(input io.Reader, options config.Chunking, emit func(io.Reader) error) error {
	c, err := options.Resolve()
	if err != nil {
		return err
	}
	if c.Mode == "whole" {
		return emit(input)
	}
	r := bufio.NewReaderSize(input, 64*1024)
	first := true
	for {
		_, err := r.Peek(1)
		if err == io.EOF {
			if first {
				return emit(r)
			}
			return nil
		}
		if err != nil {
			return err
		}
		first = false
		var chunk io.Reader
		if c.Mode == "fixed" {
			chunk = io.LimitReader(r, c.Size)
		} else {
			chunk = &cdcReader{source: r, options: c}
		}
		if err := emit(chunk); err != nil {
			return err
		}
	}
}

// Gear hashing forgets old bytes after 64 shifts. Boundaries depend on content,
// not absolute offsets, so an insertion only affects nearby chunks. The fixed
// table and reset at each boundary make uploads deterministic across platforms.
var gear = func() (table [256]uint64) {
	var x uint64 = 0x243f6a8885a308d3
	for i := range table {
		x += 0x9e3779b97f4a7c15
		z := x
		z = (z ^ (z >> 30)) * 0xbf58476d1ce4e5b9
		z = (z ^ (z >> 27)) * 0x94d049bb133111eb
		table[i] = z ^ (z >> 31)
	}
	return
}()

type cdcReader struct {
	source  *bufio.Reader
	options config.Chunking
	count   int64
	sum     uint64
	done    bool
}

func (r *cdcReader) Read(p []byte) (int, error) {
	if r.done {
		return 0, io.EOF
	}
	for i := range p {
		b, err := r.source.ReadByte()
		if err != nil {
			return i, err
		}
		p[i] = b
		r.count++
		r.sum = (r.sum << 1) + gear[b]
		if r.count >= r.options.Max || r.count >= r.options.Min && r.sum&uint64(r.options.Average-1) == 0 {
			r.done = true
			return i + 1, io.EOF
		}
	}
	return len(p), nil
}
