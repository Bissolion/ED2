package store

import (
	"runtime"
	"testing"
)

// TestMemoryDoesNotGrowWithValueSize writes far more value data than the
// heap budget and checks the live heap stays small (R8): only the index is
// kept in RAM.
func TestMemoryDoesNotGrowWithValueSize(t *testing.T) {
	totalMB, budgetMB := 400, 48
	if testing.Short() {
		totalMB = 100
	}
	dir := newDir(t)
	e := mustOpen(t, dir, Options{SegmentMaxBytes: 32 << 20, SyncEvery: 0})
	defer e.Close()
	val := make([]byte, 1<<20)
	for i := range val {
		val[i] = byte(i)
	}
	for i := 0; i < totalMB; i++ {
		val[0] = byte(i)
		if err := e.Put(uint64(i), val); err != nil {
			t.Fatal(err)
		}
	}
	runtime.GC()
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	t.Logf("wrote %d MB of values, live heap %.1f MB", totalMB, float64(m.HeapAlloc)/(1<<20))
	if m.HeapAlloc > uint64(budgetMB)<<20 {
		t.Fatalf("live heap %d MB exceeds %d MB budget", m.HeapAlloc>>20, budgetMB)
	}
	// Reopening (index rebuild) must not load values either.
	e.Close()
	e = mustOpen(t, dir, Options{})
	runtime.GC()
	runtime.ReadMemStats(&m)
	if m.HeapAlloc > uint64(budgetMB)<<20 {
		t.Fatalf("after reopen: live heap %d MB exceeds budget", m.HeapAlloc>>20)
	}
	if v, ok := mustGet(t, e, 7); !ok || len(v) != 1<<20 || v[0] != 7 {
		t.Fatal("read back mismatch")
	}
}
