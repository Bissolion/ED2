// Command ed2 is the CLI of the ED2 storage engine (Delivery 1).
package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"runtime"

	"ed2/internal/protocol"
	"ed2/internal/store"
)

const version = "0.1.0"

func main() { os.Exit(run(os.Args[1:], os.Stdin, os.Stdout, os.Stderr)) }

func usage(w io.Writer) {
	fmt.Fprint(w, `usage: ed2 <command> [flags]

commands:
  init      --data-dir DIR [--force]            create an empty data dir
  run       --data-dir DIR [--input F] [--output F] [--fsync N] [--segment-bytes N]
            execute a JSONL workload (stdin/stdout by default)
  verify    --data-dir DIR                      check checksums and consistency
  describe                                      print engine metadata as JSON
`)
}

func run(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		usage(stderr)
		return 2
	}
	cmd, rest := args[0], args[1:]
	fs := flag.NewFlagSet(cmd, flag.ContinueOnError)
	fs.SetOutput(stderr)
	dir := fs.String("data-dir", "", "data directory")
	force := fs.Bool("force", false, "init: wipe an existing engine in the directory")
	input := fs.String("input", "", "run: read requests from this file instead of stdin")
	output := fs.String("output", "", "run: write responses to this file instead of stdout")
	fsync := fs.Int("fsync", 1000, "run: fsync every N writes (1 = every write, 0 = only on exit)")
	segBytes := fs.Int64("segment-bytes", store.DefaultSegmentMaxBytes, "run: roll segments at this size")

	switch cmd {
	case "-h", "--help", "help":
		usage(stdout)
		return 0
	case "describe":
		return describe(stdout)
	case "init", "run", "verify":
	default:
		fmt.Fprintf(stderr, "ed2: unknown command %q\n", cmd)
		usage(stderr)
		return 2
	}
	if err := fs.Parse(rest); err != nil {
		return 2
	}
	if *dir == "" {
		fmt.Fprintln(stderr, "ed2: --data-dir is required")
		return 2
	}

	switch cmd {
	case "init":
		if err := store.Init(*dir, *force); err != nil {
			fmt.Fprintln(stderr, "ed2:", err)
			return 1
		}
		return 0
	case "verify":
		rep, err := store.Verify(*dir)
		if err != nil {
			fmt.Fprintln(stderr, "ed2:", err)
			return 1
		}
		b, _ := json.MarshalIndent(rep, "", "  ")
		fmt.Fprintln(stdout, string(b))
		if !rep.OK() {
			return 3
		}
		return 0
	}

	// run
	in, out := stdin, stdout
	if *input != "" {
		f, err := os.Open(*input)
		if err != nil {
			fmt.Fprintln(stderr, "ed2:", err)
			return 1
		}
		defer f.Close()
		in = f
	}
	if *output != "" {
		f, err := os.Create(*output)
		if err != nil {
			fmt.Fprintln(stderr, "ed2:", err)
			return 1
		}
		defer f.Close()
		out = f
	}
	eng, err := store.Open(*dir, store.Options{SegmentMaxBytes: *segBytes, SyncEvery: *fsync})
	if err != nil {
		fmt.Fprintln(stderr, "ed2:", err)
		if errors.Is(err, store.ErrCorrupt) {
			fmt.Fprintln(stderr, "ed2: run `ed2 verify` for details")
			return 3
		}
		return 1
	}
	if eng.Recovery.TruncatedBytes > 0 {
		fmt.Fprintf(stderr, "ed2: recovered: cut %d bytes of torn tail\n", eng.Recovery.TruncatedBytes)
	}
	_, runErr := protocol.Run(eng, in, out)
	closeErr := eng.Close()
	for _, err := range []error{runErr, closeErr} {
		if err != nil {
			fmt.Fprintln(stderr, "ed2:", err)
			return 1
		}
	}
	return 0
}

func describe(w io.Writer) int {
	d := map[string]any{
		"name":           "ed2",
		"version":        version,
		"delivery":       1,
		"architecture":   "append-only segmented log + in-memory hash index (Bitcask style)",
		"format_version": store.FormatVersion,
		"checksum":       "crc32c per record",
		"commands":       []string{"init", "run", "verify", "describe"},
		"operations":     []string{"put", "get", "delete"},
		"unsupported":    []string{"scan"},
		"key_type":       "unsigned 64-bit integer (JSON number or decimal string)",
		"value_type":     "UTF-8 string, 0 B up to 1 GiB",
		"durability": map[string]any{
			"acknowledged_write": "written to the OS before the response is emitted (survives process kill)",
			"fsync":              "configurable via run --fsync N (default 1000); fsync also on exit and segment roll",
		},
		"memory":       "index only (key -> segment, offset, length); values are never cached",
		"language":     "go " + runtime.Version(),
		"dependencies": "Go standard library only; no embedded DBMS",
	}
	b, _ := json.MarshalIndent(d, "", "  ")
	fmt.Fprintln(w, string(b))
	return 0
}
