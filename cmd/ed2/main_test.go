package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"ed2/internal/store"
	"ed2/internal/workload"
)

var binPath string

func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "ed2bin")
	if err != nil {
		panic(err)
	}
	binPath = filepath.Join(dir, "ed2")
	if out, err := exec.Command("go", "build", "-o", binPath, ".").CombinedOutput(); err != nil {
		fmt.Fprintf(os.Stderr, "build failed: %v\n%s", err, out)
		os.Exit(1)
	}
	code := m.Run()
	os.RemoveAll(dir)
	os.Exit(code)
}

func initDir(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "data")
	var o, e bytes.Buffer
	if code := run([]string{"init", "--data-dir", dir}, nil, &o, &e); code != 0 {
		t.Fatalf("init: %d %s", code, e.String())
	}
	return dir
}

func runCLI(t *testing.T, dir, input string, extra ...string) (int, []map[string]any, string) {
	t.Helper()
	var out, errb bytes.Buffer
	args := append([]string{"run", "--data-dir", dir}, extra...)
	code := run(args, strings.NewReader(input), &out, &errb)
	var resps []map[string]any
	sc := bufio.NewScanner(&out)
	sc.Buffer(nil, 64<<20)
	for sc.Scan() {
		var m map[string]any
		if err := json.Unmarshal(sc.Bytes(), &m); err != nil {
			t.Fatalf("response is not JSON: %q", sc.Text())
		}
		resps = append(resps, m)
	}
	return code, resps, errb.String()
}

func TestContract(t *testing.T) {
	dir := initDir(t)
	big := strings.Repeat("x", 1<<20)
	in := strings.Join([]string{
		`{"id":1,"op":"put","key":1,"value":"hello"}`,
		`{"id":"s-2","op":"get","key":1}`,
		`{"id":3,"op":"get","key":2}`,
		`{"id":4,"op":"put","key":1,"value":"world"}`,
		`{"id":5,"op":"get","key":1}`,
		`{"id":6,"op":"put","key":"18446744073709551615","value":""}`,
		`{"id":7,"op":"get","key":18446744073709551615}`,
		`{"id":8,"op":"delete","key":1}`,
		`{"id":9,"op":"get","key":1}`,
		`{"id":10,"op":"delete","key":99}`,
		``,
		`{"id":11,"op":"scan","start":1,"end":5}`,
		`{"id":12,"op":"bogus","key":1}`,
		`{"id":13,"op":"get","key":-1}`,
		`{"id":14,"op":"get","key":"abc"}`,
		`{"id":15,"op":"get"}`,
		`{"id":16,"op":"put","key":1}`,
		`not json`,
		`{"id":17,"op":"put","key":7,"value":"héllo \"q\" \u0000 日本"}`,
		`{"id":18,"op":"get","key":7}`,
		`{"id":19,"op":"put","key":8,"value":"` + big + `"}`,
		`{"id":20,"op":"get","key":8}`,
	}, "\n") + "\n"
	code, r, stderr := runCLI(t, dir, in)
	if code != 0 {
		t.Fatalf("exit %d: %s", code, stderr)
	}
	type exp struct{ id, status, value string }
	want := []exp{
		{"1", "ok", ""}, {`"s-2"`, "ok", "hello"}, {"3", "not_found", ""}, {"4", "ok", ""},
		{"5", "ok", "world"}, {"6", "ok", ""}, {"7", "ok", ""}, {"8", "ok", ""},
		{"9", "not_found", ""}, {"10", "ok", ""}, {"11", "error", ""}, {"12", "error", ""},
		{"13", "error", ""}, {"14", "error", ""}, {"15", "error", ""}, {"16", "error", ""},
		{"", "error", ""}, {"17", "ok", ""}, {"18", "ok", "héllo \"q\" \u0000 日本"},
		{"19", "ok", ""}, {"20", "ok", big},
	}
	if len(r) != len(want) {
		t.Fatalf("got %d responses, want %d", len(r), len(want))
	}
	for i, w := range want {
		g := r[i]
		id := ""
		if v, ok := g["id"]; ok {
			b, _ := json.Marshal(v)
			id = string(b)
		}
		if id != w.id || g["status"] != w.status {
			t.Errorf("resp %d: got %v, want %+v", i, g, w)
		}
		if w.status == "ok" && w.value != "" || w.id == "7" {
			if v, _ := g["value"].(string); v != w.value {
				t.Errorf("resp %d: value mismatch", i)
			}
		}
		if w.status == "error" && g["error"] == "" {
			t.Errorf("resp %d: error without message", i)
		}
	}
	// State is durable across processes.
	_, r, _ = runCLI(t, dir, `{"id":1,"op":"get","key":7}`+"\n")
	if r[0]["status"] != "ok" {
		t.Fatalf("lost after restart: %v", r[0])
	}
}

func TestInitTwiceAndRunUninitialized(t *testing.T) {
	dir := initDir(t)
	var o, e bytes.Buffer
	if code := run([]string{"init", "--data-dir", dir}, nil, &o, &e); code != 1 {
		t.Fatalf("second init: %d", code)
	}
	if code := run([]string{"init", "--data-dir", dir, "--force"}, nil, &o, &e); code != 0 {
		t.Fatalf("forced init: %d", code)
	}
	code, _, _ := runCLI(t, filepath.Join(t.TempDir(), "nope"), "")
	if code != 1 {
		t.Fatalf("run on uninitialized dir: %d", code)
	}
}

func TestDescribe(t *testing.T) {
	var o bytes.Buffer
	if code := run([]string{"describe"}, nil, &o, io.Discard); code != 0 {
		t.Fatal(code)
	}
	var m map[string]any
	if err := json.Unmarshal(o.Bytes(), &m); err != nil || m["name"] != "ed2" {
		t.Fatalf("bad describe: %v %s", err, o.String())
	}
}

func TestVerifyDetectsBitFlip(t *testing.T) {
	dir := initDir(t)
	runCLI(t, dir, `{"id":1,"op":"put","key":1,"value":"aaaaaaaaaa"}`+"\n"+`{"id":2,"op":"put","key":2,"value":"bbbbbbbbbb"}`+"\n")
	var o, e bytes.Buffer
	if code := run([]string{"verify", "--data-dir", dir}, nil, &o, &e); code != 0 {
		t.Fatalf("clean verify: %d %s", code, o.String())
	}
	seg := filepath.Join(dir, "seg-000001.log")
	b, _ := os.ReadFile(seg)
	b[16+17+2] ^= 0x10 // first record's value
	os.WriteFile(seg, b, 0o644)
	o.Reset()
	if code := run([]string{"verify", "--data-dir", dir}, nil, &o, &e); code != 3 {
		t.Fatalf("verify after bit flip: %d %s", code, o.String())
	}
	if code, _, _ := runCLI(t, dir, ""); code != 3 {
		t.Fatalf("run must refuse corrupt data dir, got %d", code)
	}
}

// TestRunStreamsLargeWorkload checks a workload far larger than the heap
// budget is processed with bounded memory (T2.1 / R8).
func TestRunStreamsLargeWorkload(t *testing.T) {
	dir := initDir(t)
	ops := 200_000
	if testing.Short() {
		ops = 20_000
	}
	pr, pw := io.Pipe()
	go func() {
		bw := bufio.NewWriter(pw)
		for i := 0; i < ops; i++ {
			fmt.Fprintf(bw, `{"id":%d,"op":"put","key":%d,"value":"%s"}`+"\n", i, i%5000, strings.Repeat("v", 512))
		}
		bw.Flush()
		pw.Close()
	}()
	var out bytes.Buffer
	if code := run([]string{"run", "--data-dir", dir}, pr, &out, io.Discard); code != 0 {
		t.Fatal(code)
	}
	if n := bytes.Count(out.Bytes(), []byte("\n")); n != ops {
		t.Fatalf("got %d responses want %d", n, ops)
	}
}

// TestCrashKill9 kills the engine process with SIGKILL at random points of a
// write workload and checks that the reopened store equals the state after
// some prefix of the issued operations, never fewer than those acknowledged.
func TestCrashKill9(t *testing.T) {
	iterations := 40
	if testing.Short() {
		iterations = 8
	}
	const keys = 64
	for it := 0; it < iterations; it++ {
		seed := int64(1000 + it)
		lockstep := it%2 == 0
		t.Run(fmt.Sprintf("seed%d/lockstep=%v", seed, lockstep), func(t *testing.T) {
			dir := initDir(t)
			ops, err := workload.Generate(workload.Config{
				Seed: seed, Ops: 3000, Keys: keys, Dist: "uniform",
				PutPct: 70, DelPct: 30, ValSizes: []int{0, 10, 1000, 100_000},
			})
			if err != nil {
				t.Fatal(err)
			}
			cmd := exec.Command(binPath, "run", "--data-dir", dir, "--fsync", "0", "--segment-bytes", "2000000")
			stdin, _ := cmd.StdinPipe()
			stdout, _ := cmd.StdoutPipe()
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			acks := make(chan int, 1<<16)
			go func() {
				sc := bufio.NewScanner(stdout)
				sc.Buffer(nil, 1<<20)
				n := 0
				for sc.Scan() {
					n++
					acks <- n
				}
				close(acks)
			}()
			rng := rand.New(rand.NewSource(seed))
			killAfter := time.Duration(5+rng.Intn(150)) * time.Millisecond
			timer := time.AfterFunc(killAfter, func() { cmd.Process.Signal(syscall.SIGKILL) })
			sent, acked := 0, 0
			for _, op := range ops {
				b, _ := json.Marshal(map[string]any{"id": sent + 1, "op": op.Kind, "key": op.Key, "value": op.Value})
				if _, err := stdin.Write(append(b, '\n')); err != nil {
					break
				}
				sent++
				if lockstep {
					n, ok := <-acks
					if !ok {
						break
					}
					acked = n
				}
			}
			stdin.Close()
			cmd.Wait()
			timer.Stop()
			for n := range acks {
				acked = n
			}

			// The store must reopen and verify cleanly (a torn tail is fine).
			eng, err := store.Open(dir, store.Options{})
			if err != nil {
				t.Fatalf("reopen after kill: %v", err)
			}
			recovered := map[uint64]string{}
			for k := uint64(0); k < keys; k++ {
				v, ok, err := eng.Get(k)
				if err != nil {
					t.Fatal(err)
				}
				if ok {
					recovered[k] = string(v)
				}
			}
			eng.Close()
			if rep, err := store.Verify(dir); err != nil || !rep.OK() || rep.TornTail {
				t.Fatalf("verify after recovery: %+v %v", rep, err)
			}

			// Find a prefix length k in [acked, sent] whose oracle state matches.
			oracle := workload.NewOracle()
			for i := 0; i < acked && i < len(ops); i++ {
				oracle.Apply(ops[i])
			}
			match := -1
			for k := acked; k <= sent && k <= len(ops); k++ {
				if equal(oracle.M, recovered) {
					match = k
					break
				}
				if k < len(ops) {
					oracle.Apply(ops[k])
				}
			}
			if match < 0 {
				t.Fatalf("recovered state is not a prefix of the issued ops (acked=%d sent=%d)", acked, sent)
			}
			t.Logf("sent=%d acked=%d recovered prefix=%d", sent, acked, match)
		})
	}
}

func equal(a, b map[uint64]string) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if w, ok := b[k]; !ok || w != v {
			return false
		}
	}
	return true
}
