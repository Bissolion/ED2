// Package protocol implements the JSONL request/response contract on top of
// the storage engine. One JSON object per line in, one per line out, in
// order, with the request "id" echoed back verbatim.
package protocol

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"

	"ed2/internal/store"
)

// Store is what the protocol needs from the engine.
type Store interface {
	Put(key uint64, value []byte) error
	Get(key uint64) ([]byte, bool, error)
	Delete(key uint64) (bool, error)
}

type request struct {
	ID    json.RawMessage `json:"id"`
	Op    string          `json:"op"`
	Key   json.RawMessage `json:"key"`
	Value *string         `json:"value"`
}

type response struct {
	ID     json.RawMessage `json:"id,omitempty"`
	Status string          `json:"status"`
	Value  *string         `json:"value,omitempty"`
	Error  string          `json:"error,omitempty"`
}

// Stats counts what Run processed.
type Stats struct{ Requests, Errors int }

// Run streams requests from r to s and writes responses to w. Only one line
// is held in memory at a time, so the workload size does not matter. Output
// is flushed whenever the input has no more buffered data, so interactive
// callers always get their answer promptly while batch input stays fast.
//
// Run returns early only for I/O errors on r or w, or when the engine is
// no longer usable; protocol errors become per-request error responses.
func Run(s Store, r io.Reader, w io.Writer) (Stats, error) {
	in := bufio.NewReaderSize(r, 1<<20)
	out := bufio.NewWriterSize(w, 1<<16)
	var st Stats
	for {
		line, err := in.ReadBytes('\n')
		if len(bytes.TrimSpace(line)) > 0 {
			st.Requests++
			resp := handle(s, line)
			if resp.Status == "error" {
				st.Errors++
			}
			if werr := writeResponse(out, resp); werr != nil {
				return st, werr
			}
			if resp.Status == "error" && resp.Error == store.ErrFailed.Error() {
				out.Flush()
				return st, store.ErrFailed
			}
		}
		if err == io.EOF {
			return st, out.Flush()
		}
		if err != nil {
			out.Flush()
			return st, err
		}
		if in.Buffered() == 0 {
			if ferr := out.Flush(); ferr != nil {
				return st, ferr
			}
		}
	}
}

func writeResponse(w *bufio.Writer, resp response) error {
	b, err := json.Marshal(resp)
	if err != nil {
		return err
	}
	b = append(b, '\n')
	_, err = w.Write(b)
	return err
}

func parseKey(raw json.RawMessage) (uint64, error) {
	s := string(bytes.TrimSpace(raw))
	if s == "" || s == "null" {
		return 0, errors.New("missing key")
	}
	if len(s) >= 2 && s[0] == '"' && s[len(s)-1] == '"' { // decimal string form
		s = s[1 : len(s)-1]
	}
	k, err := strconv.ParseUint(s, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("invalid key %s: must be an unsigned 64-bit integer", string(raw))
	}
	return k, nil
}

func handle(s Store, line []byte) response {
	var req request
	if err := json.Unmarshal(line, &req); err != nil {
		return response{Status: "error", Error: "malformed request: " + err.Error()}
	}
	resp := response{ID: req.ID}
	fail := func(msg string) response {
		resp.Status, resp.Error = "error", msg
		return resp
	}
	switch req.Op {
	case "put", "get", "delete":
	case "":
		return fail("missing op")
	default:
		return fail(fmt.Sprintf("unsupported op %q", req.Op))
	}
	key, err := parseKey(req.Key)
	if err != nil {
		return fail(err.Error())
	}
	switch req.Op {
	case "put":
		if req.Value == nil {
			return fail("put requires a value")
		}
		if err := s.Put(key, []byte(*req.Value)); err != nil {
			return fail(err.Error())
		}
		resp.Status = "ok"
	case "get":
		v, found, err := s.Get(key)
		switch {
		case err != nil:
			return fail(err.Error())
		case !found:
			resp.Status = "not_found"
		default:
			sv := string(v)
			resp.Status, resp.Value = "ok", &sv
		}
	case "delete":
		if _, err := s.Delete(key); err != nil {
			return fail(err.Error())
		}
		resp.Status = "ok"
	}
	return resp
}
