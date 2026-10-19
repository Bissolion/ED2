package store

import (
	"fmt"
	"math/rand"
	"testing"

	"ed2/internal/workload"
)

// TestDifferentialAgainstOracle replays seeded workloads against the engine
// and the in-memory oracle, reopening the engine at random points.
func TestDifferentialAgainstOracle(t *testing.T) {
	seeds := []int64{1, 2, 3, 4, 5}
	ops := 4000
	if testing.Short() {
		seeds, ops = seeds[:2], 1000
	}
	for _, dist := range workload.Dists {
		for _, seed := range seeds {
			t.Run(fmt.Sprintf("%s/seed%d", dist, seed), func(t *testing.T) {
				list, err := workload.Generate(workload.Config{
					Seed: seed, Ops: ops, Keys: 300, Dist: dist,
					PutPct: 45, DelPct: 15, ValSizes: []int{0, 1, 17, 300, 4096},
				})
				if err != nil {
					t.Fatal(err)
				}
				dir := newDir(t)
				opts := Options{SegmentMaxBytes: 64 << 10, SyncEvery: 100}
				e := mustOpen(t, dir, opts)
				oracle := workload.NewOracle()
				rng := rand.New(rand.NewSource(seed * 7919))
				for i, op := range list {
					wantStatus, wantVal := oracle.Apply(op)
					switch op.Kind {
					case "put":
						if err := e.Put(op.Key, []byte(op.Value)); err != nil {
							t.Fatal(err)
						}
					case "delete":
						if _, err := e.Delete(op.Key); err != nil {
							t.Fatal(err)
						}
					case "get":
						v, ok, err := e.Get(op.Key)
						if err != nil {
							t.Fatal(err)
						}
						gotStatus := "not_found"
						if ok {
							gotStatus = "ok"
						}
						if gotStatus != wantStatus || (ok && string(v) != wantVal) {
							t.Fatalf("op %d %+v: got %s %q want %s %q", i, op, gotStatus, v, wantStatus, wantVal)
						}
					}
					if rng.Intn(200) == 0 {
						if err := e.Close(); err != nil {
							t.Fatal(err)
						}
						e = mustOpen(t, dir, opts)
					}
				}
				// Final full comparison after a reopen.
				e.Close()
				e = mustOpen(t, dir, opts)
				if e.Stats().Keys != len(oracle.M) {
					t.Fatalf("keys: got %d want %d", e.Stats().Keys, len(oracle.M))
				}
				for k, want := range oracle.M {
					if got, ok := mustGet(t, e, k); !ok || string(got) != want {
						t.Fatalf("key %d mismatch", k)
					}
				}
				e.Close()
				if rep, err := Verify(dir); err != nil || !rep.OK() {
					t.Fatalf("verify: %+v %v", rep, err)
				}
			})
		}
	}
}
