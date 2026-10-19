// Command ed2gen writes a reproducible JSONL workload for `ed2 run`.
package main

import (
	"flag"
	"fmt"
	"os"
	"strconv"
	"strings"

	"ed2/internal/workload"
)

func main() {
	seed := flag.Int64("seed", 1, "random seed")
	ops := flag.Int("ops", 100000, "number of operations")
	keys := flag.Uint64("keys", 10000, "key space size")
	dist := flag.String("dist", "uniform", "uniform | sequential | reverse | zipf | hotspot")
	put := flag.Int("put", 50, "percent puts")
	del := flag.Int("del", 10, "percent deletes (rest are gets)")
	sizes := flag.String("sizes", "64,1024", "comma-separated value sizes")
	flag.Parse()

	var vs []int
	for _, s := range strings.Split(*sizes, ",") {
		n, err := strconv.Atoi(s)
		if err != nil || n < 0 {
			fmt.Fprintln(os.Stderr, "ed2gen: bad --sizes")
			os.Exit(2)
		}
		vs = append(vs, n)
	}
	list, err := workload.Generate(workload.Config{
		Seed: *seed, Ops: *ops, Keys: *keys, Dist: *dist,
		PutPct: *put, DelPct: *del, ValSizes: vs,
	})
	if err != nil {
		fmt.Fprintln(os.Stderr, "ed2gen:", err)
		os.Exit(2)
	}
	if err := workload.WriteJSONL(os.Stdout, list); err != nil {
		fmt.Fprintln(os.Stderr, "ed2gen:", err)
		os.Exit(1)
	}
}
