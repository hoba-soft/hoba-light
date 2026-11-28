package agent

import (
	"bytes"
	"errors"
	"io"
	"math/rand"
	"testing"
	"testing/iotest"

	"github.com/hoba-soft/hoba-light/internal/config"
)

func collectChunks(t *testing.T, r io.Reader, c config.Chunking) [][]byte {
	t.Helper()
	var chunks [][]byte
	must(t, splitContent(r, c, func(r io.Reader) error { b, e := io.ReadAll(r); chunks = append(chunks, b); return e }))
	return chunks
}
func TestChunkBoundariesAndReaderIndependence(t *testing.T) {
	random := make([]byte, 1<<20)
	_, _ = rand.New(rand.NewSource(3)).Read(random)
	for _, c := range []config.Chunking{{Mode: "whole"}, {Mode: "fixed", Size: 1024}, {Mode: "cdc", Min: 256, Average: 1024, Max: 4096}} {
		t.Run(c.Mode, func(t *testing.T) {
			for _, data := range [][]byte{nil, {1}, make([]byte, 1023), make([]byte, 1024), make([]byte, 1025), make([]byte, 10000), bytes.Repeat([]byte{255}, 10000), random} {
				chunks := collectChunks(t, bytes.NewReader(data), c)
				if !bytes.Equal(bytes.Join(chunks, nil), data) {
					t.Fatal("bytes changed")
				}
				if len(chunks) == 0 {
					t.Fatal("missing empty chunk")
				}
				for i, chunk := range chunks {
					if c.Mode == "fixed" && (len(chunk) > 1024 || i < len(chunks)-1 && len(chunk) != 1024) {
						t.Fatal("fixed boundary")
					}
					if c.Mode == "cdc" && (len(chunk) > 4096 || i < len(chunks)-1 && len(chunk) < 256) {
						t.Fatal("CDC bounds")
					}
				}
				fragmented := collectChunks(t, iotest.OneByteReader(bytes.NewReader(data)), c)
				if len(fragmented) != len(chunks) {
					t.Fatal("boundaries depend on reader")
				}
				for i := range chunks {
					if !bytes.Equal(chunks[i], fragmented[i]) {
						t.Fatal("boundary changed")
					}
				}
			}
		})
	}
}
func TestCDCResynchronizesAfterInsertion(t *testing.T) {
	data := make([]byte, 1<<20)
	_, _ = rand.New(rand.NewSource(17)).Read(data)
	c := config.Chunking{Mode: "cdc", Min: 256, Average: 1024, Max: 4096}
	old := collectChunks(t, bytes.NewReader(data), c)
	modified := append([]byte(nil), data[:13000]...)
	modified = append(modified, []byte("inserted bytes")...)
	modified = append(modified, data[13000:]...)
	next := collectChunks(t, bytes.NewReader(modified), c)
	seen := map[string]bool{}
	for _, b := range old {
		seen[hash(b)] = true
	}
	reused := 0
	for _, b := range next {
		if seen[hash(b)] {
			reused++
		}
	}
	if reused < len(old)*95/100 {
		t.Fatalf("only %d/%d chunks reused", reused, len(old))
	}
}
func TestChunkingPropagatesErrors(t *testing.T) {
	sentinel := errors.New("source unavailable")
	for _, c := range []config.Chunking{{Mode: "whole"}, {Mode: "fixed", Size: 8}, {Mode: "cdc", Min: 2, Average: 4, Max: 8}} {
		err := splitContent(io.MultiReader(bytes.NewReader([]byte("abcdef")), iotest.ErrReader(sentinel)), c, func(r io.Reader) error { _, e := io.Copy(io.Discard, r); return e })
		if !errors.Is(err, sentinel) {
			t.Fatal(err)
		}
		err = splitContent(bytes.NewReader([]byte("abcdef")), c, func(io.Reader) error { return sentinel })
		if !errors.Is(err, sentinel) {
			t.Fatal(err)
		}
	}
}
