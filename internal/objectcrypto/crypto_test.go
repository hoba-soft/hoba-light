package objectcrypto

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"os"
	"strings"
	"sync"
	"testing"
)

func testRing(t *testing.T, password string) (*Ring, Profile) {
	t.Helper()
	p := Profile{Salt: strings.Repeat("01", 16), Iterations: 10000}
	key, err := derive(password, p)
	if err != nil {
		t.Fatal(err)
	}
	p.Fingerprint = fingerprint(key)
	r, e := New([]string{password}, nil, &p)
	if e != nil {
		t.Fatal(e)
	}
	return r, p
}
func TestEnvelopeRoundTripAndFailures(t *testing.T) {
	r, p := testRing(t, "пароль 🔑")
	reader, _ := New([]string{"wrong", "пароль 🔑"}, nil, nil)
	for _, kind := range "BFS" {
		for _, size := range []int{0, 1, 16383, 16384, 16385, 100000} {
			id := strings.Repeat("a", 64) + string(kind)
			plain := bytes.Repeat([]byte{42}, size)
			enc, e := r.Encode(id, plain)
			if e != nil {
				t.Fatal(e)
			}
			if string(enc[:4]) != "HE"+string(kind)+"2" {
				t.Fatal("signature")
			}
			got, e := reader.Decode(id, enc)
			if e != nil || !bytes.Equal(got, plain) {
				t.Fatal(size, e)
			}
			again, _ := r.Encode(id, plain)
			if bytes.Equal(again, enc) {
				t.Fatal("nonce reused")
			}
			for _, offset := range []int{2, 3, 4, 20, 24, 28, 29, 61, HeaderSize, len(enc) - 1} {
				bad := bytes.Clone(enc)
				bad[offset] ^= 1
				if _, e = reader.Decode(id, bad); e == nil {
					t.Fatalf("accepted tampering at %d", offset)
				}
			}
			for _, n := range []int{2, 4, HeaderSize - 1, HeaderSize, len(enc) - 1} {
				if _, e = reader.Decode(id, enc[:n]); e == nil {
					t.Fatalf("accepted truncation %d", n)
				}
			}
			if _, e = reader.Decode(id, append(bytes.Clone(enc), 0)); e == nil {
				t.Fatal("accepted trailing data")
			}
		}
	}
	wrong, _ := New([]string{"wrong"}, nil, &p)
	if wrong.CheckWrite() == nil {
		t.Fatal("wrong write key")
	}
	id := strings.Repeat("a", 64) + "B"
	enc, _ := r.Encode(id, []byte("data"))
	var nilRing *Ring
	if _, e := nilRing.Decode(id, enc); !errors.Is(e, ErrKey) {
		t.Fatal(e)
	}
	key, err := derive("пароль 🔑", p)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := New(nil, [][]byte{key}, nil)
	if _, e := raw.Decode(id, enc); e != nil {
		t.Fatal(e)
	}
	for _, plain := range [][]byte{[]byte("path: test\n"), {}, []byte("PK\x03\x04")} {
		got, e := nilRing.Decode(id, plain)
		if e != nil || !bytes.Equal(plain, got) {
			t.Fatal("legacy", e)
		}
	}
	bad := bytes.Clone(enc)
	binary.BigEndian.PutUint32(bad[20:24], 0xffffffff)
	if _, e := reader.Decode(id, bad); !errors.Is(e, ErrFormat) {
		t.Fatal(e)
	}
}
func TestTempCleanupAndCancellation(t *testing.T) {
	r, _ := testRing(t, "test")
	id := strings.Repeat("b", 64) + "B"
	plain := bytes.Repeat([]byte("blob"), 100000)
	enc, _ := r.Encode(id, plain)
	open := func(data []byte) *temporary {
		f, e := os.CreateTemp(t.TempDir(), "source")
		if e != nil {
			t.Fatal(e)
		}
		f.Write(data)
		f.Seek(0, 0)
		return &temporary{f, int64(len(data))}
	}
	decoded, e := r.Open(context.Background(), id, open(enc))
	if e != nil {
		t.Fatal(e)
	}
	f := decoded.(*temporary)
	name := f.Name()
	got, e := io.ReadAll(decoded)
	if e != nil || !bytes.Equal(got, plain) {
		t.Fatal(e)
	}
	if e = decoded.Close(); e != nil {
		t.Fatal(e)
	}
	if _, e = os.Stat(name); !os.IsNotExist(e) {
		t.Fatal("temporary retained")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, e = r.Open(ctx, id, open(enc)); !errors.Is(e, context.Canceled) {
		t.Fatal(e)
	}
	enc[len(enc)-1] ^= 1
	if _, e = r.Open(context.Background(), id, open(enc)); !errors.Is(e, ErrAuth) {
		t.Fatal(e)
	}
}
func TestConcurrentKeySelection(t *testing.T) {
	r, _ := testRing(t, "password")
	id := strings.Repeat("c", 64) + "F"
	data, _ := r.Encode(id, []byte("metadata"))
	reader, _ := New([]string{"password"}, nil, nil)
	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, e := reader.Decode(id, data); e != nil {
				t.Error(e)
			}
		}()
	}
	wg.Wait()
}

func TestStreamOrderAndProfileLimits(t *testing.T) {
	r, _ := testRing(t, "stream")
	id := strings.Repeat("d", 64) + "B"
	data := bytes.Repeat([]byte("a"), 16384)
	data = append(data, bytes.Repeat([]byte("b"), 16384)...)
	data = append(data, bytes.Repeat([]byte("c"), 16384)...)
	enc, e := r.Encode(id, data)
	if e != nil {
		t.Fatal(e)
	}
	const fragment = 4 + recordSize + 28
	swapped := bytes.Clone(enc)
	copy(swapped[HeaderSize:HeaderSize+fragment], enc[HeaderSize+fragment:HeaderSize+2*fragment])
	copy(swapped[HeaderSize+fragment:HeaderSize+2*fragment], enc[HeaderSize:HeaderSize+fragment])
	for _, bad := range [][]byte{swapped, enc[:HeaderSize+fragment], enc[:HeaderSize+2*fragment]} {
		if _, e = r.Decode(id, bad); e == nil {
			t.Fatal("accepted reordered/truncated stream")
		}
	}
	// Too many hostile salts cannot cause unbounded KDF work in one invocation.
	reader, _ := New(nil, nil, nil)
	for i := 0; i < 65; i++ {
		bad := bytes.Clone(enc)
		bad[4] = byte(i)
		_, e = reader.Decode(id, bad)
		if i == 64 && !errors.Is(e, ErrBudget) {
			t.Fatal(e)
		}
	}
}
func FuzzEnvelopeDecoder(f *testing.F) {
	f.Add([]byte("HEB1"))
	f.Add([]byte("path: old.yaml\n"))
	f.Add(make([]byte, HeaderSize))
	f.Fuzz(func(t *testing.T, data []byte) { var ring *Ring; _, _ = ring.Decode(strings.Repeat("a", 64)+"B", data) })
}

func TestInteractiveKeyPoolSharedAcrossProfiles(t *testing.T) {
	a, pa := testRing(t, "alpha")
	b, pb := testRing(t, "beta")
	id := strings.Repeat("e", 64) + "F"
	encA, _ := a.Encode(id, []byte("A"))
	encB, _ := b.Encode(id, []byte("B"))
	ring, _ := New(nil, nil, nil)
	calls := map[string]int{}
	ring.SetPrompt(func(p Profile, attempt int) (string, error) {
		calls[p.Fingerprint]++
		if p.Fingerprint == pa.Fingerprint {
			return "alpha", nil
		}
		return "beta", nil
	})
	view, e := ring.WithProfile(&pb)
	if e != nil {
		t.Fatal(e)
	}
	if e = view.CheckWrite(); e != nil {
		t.Fatal(e)
	}
	for i := 0; i < 3; i++ {
		for _, enc := range [][]byte{encA, encB} {
			if _, e = ring.Decode(id, enc); e != nil {
				t.Fatal(e)
			}
		}
	}
	if calls[pa.Fingerprint] != 1 || calls[pb.Fingerprint] != 1 {
		t.Fatal(calls)
	}
	// A valid key plus corrupt ciphertext is not a reason to ask for another password.
	bad := bytes.Clone(encA)
	bad[len(bad)-1] ^= 1
	if _, e = ring.Decode(id, bad); !errors.Is(e, ErrAuth) {
		t.Fatal(e)
	}
	if calls[pa.Fingerprint] != 1 {
		t.Fatal("prompted for corrupt authenticated ciphertext")
	}
}

func TestSkippedKeyDoesNotBlockOtherObjects(t *testing.T) {
	a, pa := testRing(t, "missing")
	b, _ := testRing(t, "available")
	id := strings.Repeat("f", 64) + "B"
	encA, _ := a.Encode(id, []byte("A"))
	encB, _ := b.Encode(id, []byte("B"))
	ring, _ := New(nil, nil, nil)
	calls := 0
	ring.SetPrompt(func(p Profile, _ int) (string, error) {
		calls++
		if p.Fingerprint == pa.Fingerprint {
			return "", nil
		}
		return "available", nil
	})
	for i := 0; i < 2; i++ {
		if _, e := ring.Decode(id, encA); !errors.Is(e, ErrKey) {
			t.Fatal(e)
		}
	}
	if _, e := ring.Decode(id, encB); e != nil {
		t.Fatal(e)
	}
	if calls != 2 {
		t.Fatal(calls)
	}
}
