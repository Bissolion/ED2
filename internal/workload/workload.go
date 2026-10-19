// Package workload generates reproducible operation streams (seeded) and
// provides the in-memory oracle used by the differential tests.
package workload

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"math/rand"
)

// Op is one workload operation.
type Op struct {
	Kind  string // "put", "get", "delete"
	Key   uint64
	Value string
}

// Config describes a workload. The same Config always yields the same ops.
type Config struct {
	Seed     int64
	Ops      int
	Keys     uint64 // key space size
	Dist     string // uniform | sequential | reverse | zipf | hotspot
	PutPct   int    // percentages; the remainder after put+delete is get
	DelPct   int
	ValSizes []int // value sizes picked uniformly per put
}

var Dists = []string{"uniform", "sequential", "reverse", "zipf", "hotspot"}

// Generate returns the ops for cfg.
func Generate(cfg Config) ([]Op, error) {
	if cfg.Keys == 0 {
		return nil, fmt.Errorf("workload: keys must be > 0")
	}
	if len(cfg.ValSizes) == 0 {
		cfg.ValSizes = []int{64}
	}
	rng := rand.New(rand.NewSource(cfg.Seed))
	var zipf *rand.Zipf
	if cfg.Dist == "zipf" {
		zipf = rand.NewZipf(rng, 1.1, 1, cfg.Keys-1)
	}
	pick := func(i int) (uint64, error) {
		switch cfg.Dist {
		case "uniform", "":
			return uint64(rng.Int63n(int64(cfg.Keys))), nil
		case "sequential":
			return uint64(i) % cfg.Keys, nil
		case "reverse":
			return cfg.Keys - 1 - uint64(i)%cfg.Keys, nil
		case "zipf":
			return zipf.Uint64(), nil
		case "hotspot": // 90% of accesses hit 10% of the keys
			hot := cfg.Keys / 10
			if hot == 0 {
				hot = 1
			}
			if rng.Intn(100) < 90 {
				return uint64(rng.Int63n(int64(hot))), nil
			}
			return uint64(rng.Int63n(int64(cfg.Keys))), nil
		}
		return 0, fmt.Errorf("workload: unknown distribution %q", cfg.Dist)
	}
	ops := make([]Op, 0, cfg.Ops)
	for i := 0; i < cfg.Ops; i++ {
		k, err := pick(i)
		if err != nil {
			return nil, err
		}
		r := rng.Intn(100)
		switch {
		case r < cfg.PutPct:
			ops = append(ops, Op{"put", k, randString(rng, cfg.ValSizes[rng.Intn(len(cfg.ValSizes))])})
		case r < cfg.PutPct+cfg.DelPct:
			ops = append(ops, Op{"delete", k, ""})
		default:
			ops = append(ops, Op{"get", k, ""})
		}
	}
	return ops, nil
}

const alphabet = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789 "

func randString(rng *rand.Rand, n int) string {
	b := make([]byte, n)
	for i := range b {
		b[i] = alphabet[rng.Intn(len(alphabet))]
	}
	return string(b)
}

// WriteJSONL writes ops in the CLI's input format, numbering ids from 1.
func WriteJSONL(w io.Writer, ops []Op) error {
	bw := bufio.NewWriterSize(w, 1<<20)
	enc := json.NewEncoder(bw)
	for i, op := range ops {
		m := map[string]any{"id": i + 1, "op": op.Kind, "key": op.Key}
		if op.Kind == "put" {
			m["value"] = op.Value
		}
		if err := enc.Encode(m); err != nil {
			return err
		}
	}
	return bw.Flush()
}

// Oracle is the reference model: a plain map.
type Oracle struct{ M map[uint64]string }

func NewOracle() *Oracle { return &Oracle{M: map[uint64]string{}} }

// Apply executes op and returns the expected status and value.
// Delete of a missing key is "ok" (idempotent), matching docs/SPEC.md A1.
func (o *Oracle) Apply(op Op) (status, value string) {
	switch op.Kind {
	case "put":
		o.M[op.Key] = op.Value
		return "ok", ""
	case "delete":
		delete(o.M, op.Key)
		return "ok", ""
	default:
		v, ok := o.M[op.Key]
		if !ok {
			return "not_found", ""
		}
		return "ok", v
	}
}
