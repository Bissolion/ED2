package store

import (
	"bytes"
	"errors"
	"math/rand"
	"path/filepath"
	"testing"
)

func newDir(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "d")
	if err := Init(dir, false); err != nil {
		t.Fatal(err)
	}
	return dir
}

func mustOpen(t *testing.T, dir string, o Options) *Engine {
	t.Helper()
	e, err := Open(dir, o)
	if err != nil {
		t.Fatal(err)
	}
	return e
}

func mustGet(t *testing.T, e *Engine, k uint64) ([]byte, bool) {
	t.Helper()
	v, ok, err := e.Get(k)
	if err != nil {
		t.Fatal(err)
	}
	return v, ok
}

func TestCodecRoundTrip(t *testing.T) {
	for _, n := range []int{0, 1, 100, 4096} {
		v := bytes.Repeat([]byte{0xAB}, n)
		rec := encodeRecord(nil, typePut, 42, v)
		if len(rec) != recHeaderSize+n || !recordValid(rec) {
			t.Fatalf("n=%d: bad record", n)
		}
		h := parseRecHeader(rec)
		if h.key != 42 || h.typ != typePut || int(h.vlen) != n {
			t.Fatalf("n=%d: bad header %+v", n, h)
		}
		rec[len(rec)-1] ^= 1
		if n > 0 && recordValid(rec) {
			t.Fatal("bit flip in value not detected")
		}
	}
}

func TestPutGetDeleteOverwrite(t *testing.T) {
	e := mustOpen(t, newDir(t), Options{})
	defer e.Close()
	if _, ok := mustGet(t, e, 1); ok {
		t.Fatal("unexpected key")
	}
	e.Put(1, []byte("a"))
	e.Put(1, []byte("b"))
	if v, ok := mustGet(t, e, 1); !ok || string(v) != "b" {
		t.Fatalf("got %q %v", v, ok)
	}
	if existed, _ := e.Delete(1); !existed {
		t.Fatal("delete should report existing key")
	}
	if _, ok := mustGet(t, e, 1); ok {
		t.Fatal("key survives delete")
	}
	if existed, err := e.Delete(1); existed || err != nil {
		t.Fatal("delete of missing key must be a no-op")
	}
}

func TestValueSizes(t *testing.T) {
	dir := newDir(t)
	e := mustOpen(t, dir, Options{})
	sizes := []int{0, 1, 4 << 10, 1 << 20, 8 << 20}
	rng := rand.New(rand.NewSource(1))
	vals := map[uint64][]byte{}
	for i, n := range sizes {
		v := make([]byte, n)
		rng.Read(v)
		vals[uint64(i)] = v
		if err := e.Put(uint64(i), v); err != nil {
			t.Fatal(err)
		}
	}
	check := func(e *Engine) {
		for k, want := range vals {
			if got, ok := mustGet(t, e, k); !ok || !bytes.Equal(got, want) {
				t.Fatalf("key %d (len %d) mismatch", k, len(want))
			}
		}
	}
	check(e)
	e.Close()
	e = mustOpen(t, dir, Options{})
	defer e.Close()
	check(e)
}

func TestPersistenceAcrossReopenWithSegmentRolls(t *testing.T) {
	dir := newDir(t)
	opts := Options{SegmentMaxBytes: 4096}
	e := mustOpen(t, dir, opts)
	want := map[uint64]string{}
	for i := 0; i < 500; i++ {
		k := uint64(i % 97)
		if i%7 == 0 {
			e.Delete(k)
			delete(want, k)
		} else {
			v := string(bytes.Repeat([]byte{byte('a' + i%26)}, i%200))
			e.Put(k, []byte(v))
			want[k] = v
		}
	}
	if e.Stats().Segments < 5 {
		t.Fatalf("expected several segments, got %d", e.Stats().Segments)
	}
	e.Close()
	e = mustOpen(t, dir, opts)
	if e.Stats().Keys != len(want) {
		t.Fatalf("keys: got %d want %d", e.Stats().Keys, len(want))
	}
	for k, v := range want {
		if got, ok := mustGet(t, e, k); !ok || string(got) != v {
			t.Fatalf("key %d mismatch", k)
		}
	}
	e.Close()
	rep, err := Verify(dir)
	if err != nil || !rep.OK() {
		t.Fatalf("verify: %+v %v", rep, err)
	}
}

func TestOpenRequiresInit(t *testing.T) {
	if _, err := Open(t.TempDir(), Options{}); !errors.Is(err, ErrNotInitialized) {
		t.Fatalf("got %v", err)
	}
}

func TestInitRefusesExistingWithoutForce(t *testing.T) {
	dir := newDir(t)
	if err := Init(dir, false); err == nil {
		t.Fatal("expected error")
	}
	if err := Init(dir, true); err != nil {
		t.Fatal(err)
	}
}

func TestSingleWriterLock(t *testing.T) {
	dir := newDir(t)
	e := mustOpen(t, dir, Options{})
	defer e.Close()
	if _, err := Open(dir, Options{}); err == nil {
		t.Fatal("second open must fail while the dir is locked")
	}
}

func TestSyncPolicies(t *testing.T) {
	for _, n := range []int{0, 1, 3} {
		e := mustOpen(t, newDir(t), Options{SyncEvery: n})
		for i := 0; i < 10; i++ {
			if err := e.Put(uint64(i), []byte("x")); err != nil {
				t.Fatal(err)
			}
		}
		if err := e.Close(); err != nil {
			t.Fatal(err)
		}
	}
}
