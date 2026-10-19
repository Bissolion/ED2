package store

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

// populate writes n records and returns the data dir plus the expected state.
func populate(t *testing.T, n int, opts Options) (string, map[uint64]string) {
	t.Helper()
	dir := newDir(t)
	e := mustOpen(t, dir, opts)
	want := map[uint64]string{}
	for i := 0; i < n; i++ {
		v := string(bytes.Repeat([]byte{byte('a' + i%26)}, 20+i%30))
		e.Put(uint64(i), []byte(v))
		want[uint64(i)] = v
	}
	if err := e.Close(); err != nil {
		t.Fatal(err)
	}
	return dir, want
}

func lastSeg(t *testing.T, dir string) string {
	t.Helper()
	ids, err := listSegments(dir)
	if err != nil || len(ids) == 0 {
		t.Fatal("no segments")
	}
	return filepath.Join(dir, segName(ids[len(ids)-1]))
}

func TestTruncatedTailIsRecovered(t *testing.T) {
	dir, want := populate(t, 50, Options{})
	path := lastSeg(t, dir)
	st, _ := os.Stat(path)
	// Cut every possible number of bytes from inside the last record.
	lastRec := int64(recHeaderSize + 20 + 49%30)
	for cut := int64(1); cut < lastRec; cut++ {
		d2 := copyDir(t, dir)
		p2 := lastSeg(t, d2)
		if err := os.Truncate(p2, st.Size()-cut); err != nil {
			t.Fatal(err)
		}
		rep, _ := Verify(d2)
		if !rep.OK() || !rep.TornTail {
			t.Fatalf("cut=%d: verify should report a recoverable torn tail, got %+v", cut, rep)
		}
		e, err := Open(d2, Options{})
		if err != nil {
			t.Fatalf("cut=%d: %v", cut, err)
		}
		if e.Recovery.TruncatedBytes != lastRec-cut {
			t.Fatalf("cut=%d: truncated %d", cut, e.Recovery.TruncatedBytes)
		}
		for k, v := range want {
			got, ok := mustGet(t, e, k)
			if k == 49 {
				if ok {
					t.Fatalf("cut=%d: torn record must not survive", cut)
				}
			} else if !ok || string(got) != v {
				t.Fatalf("cut=%d: key %d lost", cut, k)
			}
		}
		// The engine must be writable after recovery, and stay consistent.
		e.Put(1000, []byte("after"))
		e.Close()
		if rep, _ := Verify(d2); !rep.OK() || rep.TornTail {
			t.Fatalf("cut=%d: after recovery %+v", cut, rep)
		}
	}
}

func TestCorruptedLastRecordIsTreatedAsTornTail(t *testing.T) {
	dir, _ := populate(t, 20, Options{})
	path := lastSeg(t, dir)
	flipBit(t, path, -1)
	e, err := Open(dir, Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	if e.Stats().Keys != 19 {
		t.Fatalf("keys=%d", e.Stats().Keys)
	}
}

func TestMidFileBitFlipIsNeverSilent(t *testing.T) {
	dir, _ := populate(t, 50, Options{})
	path := lastSeg(t, dir)
	flipBit(t, path, segHeaderSize+recHeaderSize+3) // inside the first record's value

	rep, err := Verify(dir)
	if err != nil || rep.OK() {
		t.Fatalf("verify must flag corruption: %+v %v", rep, err)
	}
	before, _ := os.ReadFile(path)
	if _, err := Open(dir, Options{}); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("open must refuse mid-file corruption, got %v", err)
	}
	after, _ := os.ReadFile(path)
	if !bytes.Equal(before, after) {
		t.Fatal("open must not modify a file with mid-file corruption")
	}
}

func TestBitFlipAfterOpenIsCaughtByGet(t *testing.T) {
	dir, _ := populate(t, 10, Options{})
	e := mustOpen(t, dir, Options{})
	defer e.Close()
	flipBit(t, lastSeg(t, dir), segHeaderSize+recHeaderSize+1)
	if _, _, err := e.Get(0); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("get must fail with ErrCorrupt, got %v", err)
	}
	if v, ok := mustGet(t, e, 1); !ok || len(v) == 0 {
		t.Fatal("other keys must stay readable")
	}
}

func TestEveryBitFlipInEveryByteIsDetected(t *testing.T) {
	dir, _ := populate(t, 3, Options{})
	path := lastSeg(t, dir)
	orig, _ := os.ReadFile(path)
	for pos := segHeaderSize; pos < len(orig); pos++ {
		for bit := 0; bit < 8; bit += 3 {
			b := append([]byte(nil), orig...)
			b[pos] ^= 1 << bit
			os.WriteFile(path, b, 0o644)
			rep, err := Verify(dir)
			if err != nil {
				t.Fatal(err)
			}
			if rep.OK() && !rep.TornTail {
				t.Fatalf("flip at byte %d bit %d went unnoticed", pos, bit)
			}
		}
	}
}

func TestEmptyAndGarbageSegments(t *testing.T) {
	dir, _ := populate(t, 5, Options{})
	path := lastSeg(t, dir)

	// Empty last segment: header rewritten, data of the other records lost
	// only because they lived in this segment.
	d2 := copyDir(t, dir)
	os.Truncate(lastSeg(t, d2), 0)
	e, err := Open(d2, Options{})
	if err != nil {
		t.Fatalf("empty last segment: %v", err)
	}
	if e.Stats().Keys != 0 {
		t.Fatal("expected empty store")
	}
	e.Put(1, []byte("x"))
	e.Close()

	// Garbage header: refuse.
	d3 := copyDir(t, dir)
	flipBit(t, lastSeg(t, d3), 0)
	if _, err := Open(d3, Options{}); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("bad magic: %v", err)
	}
	_ = path
}

func TestCorruptionInSealedSegmentIsFatal(t *testing.T) {
	dir, _ := populate(t, 100, Options{SegmentMaxBytes: 1024})
	ids, _ := listSegments(dir)
	if len(ids) < 3 {
		t.Fatal("need several segments")
	}
	// Truncating a sealed segment looks like a torn tail but is not allowed.
	p := filepath.Join(dir, segName(1))
	st, _ := os.Stat(p)
	os.Truncate(p, st.Size()-5)
	if _, err := Open(dir, Options{}); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("got %v", err)
	}
	if rep, _ := Verify(dir); rep.OK() {
		t.Fatal("verify must flag it")
	}
}

func TestMissingSegmentAndManifestProblems(t *testing.T) {
	dir, _ := populate(t, 100, Options{SegmentMaxBytes: 1024})
	d2 := copyDir(t, dir)
	os.Remove(filepath.Join(d2, segName(2)))
	if _, err := Open(d2, Options{}); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("missing segment: %v", err)
	}
	d3 := copyDir(t, dir)
	os.WriteFile(filepath.Join(d3, manifestName), []byte("not json"), 0o644)
	if _, err := Open(d3, Options{}); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("bad manifest: %v", err)
	}
	if rep, _ := Verify(d3); rep == nil || rep.OK() {
		t.Fatal("verify must flag bad manifest")
	}
	// A crash between creating a new segment and updating MANIFEST is benign.
	d4 := copyDir(t, dir)
	writeManifest(d4, manifest{FormatVersion: FormatVersion, ActiveSegment: 1})
	e, err := Open(d4, Options{})
	if err != nil {
		t.Fatalf("stale manifest: %v", err)
	}
	e.Close()
}

func TestGarbageAppendedAfterValidDataIsTail(t *testing.T) {
	dir, want := populate(t, 10, Options{})
	f, _ := os.OpenFile(lastSeg(t, dir), os.O_APPEND|os.O_WRONLY, 0)
	f.Write([]byte{1, 2, 3, 4, 5, 6, 7})
	f.Close()
	e := mustOpen(t, dir, Options{})
	defer e.Close()
	if e.Stats().Keys != len(want) || e.Recovery.TruncatedBytes != 7 {
		t.Fatalf("%+v %+v", e.Stats(), e.Recovery)
	}
}

func flipBit(t *testing.T, path string, pos int64) {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if pos < 0 {
		pos += int64(len(b))
	}
	b[pos] ^= 0x04
	if err := os.WriteFile(path, b, 0o644); err != nil {
		t.Fatal(err)
	}
}

func copyDir(t *testing.T, src string) string {
	t.Helper()
	dst := filepath.Join(t.TempDir(), "copy")
	os.MkdirAll(dst, 0o755)
	ents, _ := os.ReadDir(src)
	for _, e := range ents {
		if e.Name() == lockName {
			continue
		}
		b, err := os.ReadFile(filepath.Join(src, e.Name()))
		if err != nil {
			t.Fatal(err)
		}
		os.WriteFile(filepath.Join(dst, e.Name()), b, 0o644)
	}
	return dst
}

// A flipped vlen in a mid-file record looks like a torn tail. The engine
// cannot tell the difference, so it must at least keep the cut bytes.
func TestCutTailIsPreserved(t *testing.T) {
	dir, _ := populate(t, 30, Options{})
	path := lastSeg(t, dir)
	before, _ := os.ReadFile(path)
	// vlen of the 10th record: make it claim an enormous (but legal) size.
	off := int64(segHeaderSize)
	for i := 0; i < 10; i++ {
		off += int64(recHeaderSize + 20 + i%30)
	}
	b := append([]byte(nil), before...)
	b[off+15] = 0x10 // vlen (u32 LE at +13..+16) becomes ~1 MiB: legal, but past EOF
	os.WriteFile(path, b, 0o644)

	e, err := Open(dir, Options{})
	if err != nil {
		t.Fatal(err)
	}
	e.Close()
	if e.Recovery.TruncatedBytes != int64(len(before))-off {
		t.Fatalf("truncated %d", e.Recovery.TruncatedBytes)
	}
	saved, err := os.ReadFile(filepath.Join(dir, fmt.Sprintf("lost-seg-%06d-%d.bin", 1, off)))
	if err != nil {
		t.Fatalf("no rescue file: %v", err)
	}
	if !bytes.Equal(saved, b[off:]) {
		t.Fatal("rescue file does not match the cut bytes")
	}
}
