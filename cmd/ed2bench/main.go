// Command ed2bench runs the Delivery 1 experiments and prints a Markdown
// report. Every number is reproducible from the printed seed and command.
package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"ed2/internal/store"
	"ed2/internal/workload"
)

var (
	seed  = flag.Int64("seed", 42, "workload seed")
	scale = flag.Float64("scale", 1, "multiply all workload sizes")
	tmp   = flag.String("tmp", "", "directory for scratch data (default: system temp)")
)

func n(v int) int { return int(float64(v) * *scale) }

func must(err error) {
	if err != nil {
		fmt.Fprintln(os.Stderr, "ed2bench:", err)
		os.Exit(1)
	}
}

func scratch() string {
	d, err := os.MkdirTemp(*tmp, "ed2bench")
	must(err)
	return d
}

func heapMB() float64 {
	runtime.GC()
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	return float64(m.HeapAlloc) / (1 << 20)
}

func main() {
	flag.Parse()
	fmt.Printf("# ED2 Delivery 1 — experiment results\n\n")
	fmt.Printf("- command: `ed2bench %s`\n- seed: %d, scale: %g\n- go: %s, %s/%s, %d CPUs\n- date: %s\n\n",
		strings.Join(os.Args[1:], " "), *seed, *scale, runtime.Version(), runtime.GOOS, runtime.GOARCH,
		runtime.NumCPU(), time.Now().UTC().Format("2006-01-02"))
	throughput()
	fsyncPolicy()
	recovery()
	memoryAndGrowth()
}

// 1. Throughput per key distribution.
func throughput() {
	keys, ops := uint64(n(50_000)), n(200_000)
	fmt.Printf("## 1. Throughput by key distribution\n\n")
	fmt.Printf("%d keys, %d PUTs then %d GETs per distribution, values 256 B, fsync every 1000 writes.\n\n", keys, ops, ops)
	fmt.Println("| distribution | PUT ops/s | GET ops/s |")
	fmt.Println("|---|---:|---:|")
	for _, dist := range workload.Dists {
		puts, err := workload.Generate(workload.Config{Seed: *seed, Ops: ops, Keys: keys, Dist: dist, PutPct: 100, ValSizes: []int{256}})
		must(err)
		gets, err := workload.Generate(workload.Config{Seed: *seed + 1, Ops: ops, Keys: keys, Dist: dist, ValSizes: []int{256}})
		must(err)
		d := scratch()
		dir := filepath.Join(d, "db")
		must(store.Init(dir, false))
		e, err := store.Open(dir, store.Options{SyncEvery: 1000})
		must(err)
		t0 := time.Now()
		for _, op := range puts {
			must(e.Put(op.Key, []byte(op.Value)))
		}
		must(e.Sync())
		putRate := float64(ops) / time.Since(t0).Seconds()
		t0 = time.Now()
		for _, op := range gets {
			if _, _, err := e.Get(op.Key); err != nil {
				must(err)
			}
		}
		getRate := float64(ops) / time.Since(t0).Seconds()
		e.Close()
		os.RemoveAll(d)
		fmt.Printf("| %s | %.0f | %.0f |\n", dist, putRate, getRate)
	}
	fmt.Println()
}

// 2. Cost of the fsync policy.
func fsyncPolicy() {
	fmt.Printf("## 2. fsync policy (ADR 0002)\n\n")
	fmt.Println("| fsync policy | PUT ops/s |")
	fmt.Println("|---|---:|")
	for _, c := range []struct {
		every int
		label string
		ops   int
	}{{1, "every write", n(2000)}, {100, "every 100 writes", n(20_000)}, {1000, "every 1000 writes", n(100_000)}, {0, "only on close", n(100_000)}} {
		d := scratch()
		dir := filepath.Join(d, "db")
		must(store.Init(dir, false))
		e, err := store.Open(dir, store.Options{SyncEvery: c.every})
		must(err)
		val := []byte(strings.Repeat("v", 256))
		t0 := time.Now()
		for i := 0; i < c.ops; i++ {
			must(e.Put(uint64(i%10_000), val))
		}
		must(e.Close())
		fmt.Printf("| %s | %.0f |\n", c.label, float64(c.ops)/time.Since(t0).Seconds())
		os.RemoveAll(d)
	}
	fmt.Println()
}

// 3. Recovery time as a function of log size.
func recovery() {
	fmt.Printf("## 3. Recovery time vs. log size\n\n")
	fmt.Println("1 KiB values over 100k keys; time for `Open` to scan the log and rebuild the index.")
	fmt.Println()
	fmt.Println("| log size | records | recovery time | MB/s |")
	fmt.Println("|---:|---:|---:|---:|")
	for _, mb := range []int{n(64), n(256), n(1024)} {
		if mb < 1 {
			continue
		}
		d := scratch()
		dir := filepath.Join(d, "db")
		must(store.Init(dir, false))
		e, err := store.Open(dir, store.Options{SyncEvery: 0})
		must(err)
		val := []byte(strings.Repeat("v", 1024))
		records := mb * 1024 // 1 KiB per record ≈ 1 MiB per 1024 records
		for i := 0; i < records; i++ {
			must(e.Put(uint64(i%100_000), val))
		}
		disk := e.Stats().DiskBytes
		must(e.Close())
		t0 := time.Now()
		e, err = store.Open(dir, store.Options{})
		must(err)
		el := time.Since(t0)
		e.Close()
		fmt.Printf("| %d MiB | %d | %.2f s | %.0f |\n", disk>>20, records, el.Seconds(), float64(disk)/(1<<20)/el.Seconds())
		os.RemoveAll(d)
	}
	fmt.Println()
}

// 4. RAM and disk usage, and log growth under updates/deletes.
func memoryAndGrowth() {
	fmt.Printf("## 4. RAM and disk\n\n")
	fmt.Println("| scenario | keys live | values written | disk | live heap |")
	fmt.Println("|---|---:|---:|---:|---:|")
	type sc struct {
		label  string
		keys   int
		writes int
		vsize  int
		del    bool
	}
	for _, s := range []sc{
		{"load only, 128 B values", n(1_000_000), n(1_000_000), 128, false},
		{"load only, 64 KiB values", n(4_000), n(4_000), 64 << 10, false},
		{"100x overwrite of 10k keys", 10_000, n(1_000_000), 128, false},
		{"overwrite + delete all", 0, n(1_000_000), 128, true},
	} {
		d := scratch()
		dir := filepath.Join(d, "db")
		must(store.Init(dir, false))
		e, err := store.Open(dir, store.Options{SyncEvery: 0})
		must(err)
		val := []byte(strings.Repeat("v", s.vsize))
		space := s.keys
		if space == 0 {
			space = 10_000
		}
		for i := 0; i < s.writes; i++ {
			must(e.Put(uint64(i%space), val))
		}
		if s.del {
			for k := 0; k < space; k++ {
				_, err := e.Delete(uint64(k))
				must(err)
			}
		}
		st := e.Stats()
		fmt.Printf("| %s | %d | %d | %d MiB | %.1f MiB |\n", s.label, st.Keys, s.writes, st.DiskBytes>>20, heapMB())
		e.Close()
		os.RemoveAll(d)
	}
	fmt.Println()
	fmt.Println("The last two rows show the known limitation: without compaction the log keeps every overwritten value and tombstone (see docs/REPORT.md).")
}
