// SPDX-License-Identifier: MIT

package main

import (
	"bytes"
	"crypto/rand"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestNextPartSize(t *testing.T) {
	const lo, hi = 5 << 20, 32 << 20
	for _, c := range []struct {
		last int64
		took time.Duration
		want int64
	}{
		{8 << 20, 10 * time.Second, 16 << 20}, // twice as fast as the target
		{8 << 20, 40 * time.Second, 5 << 20},  // slow: down to the minimum
		{8 << 20, time.Millisecond, 32 << 20}, // fast: at most 4x, and the maximum
		{16 << 20, 20 * time.Second, 16 << 20},
	} {
		if got := nextPartSize(c.last, c.took, lo, hi); got != c.want {
			t.Errorf("nextPartSize(%d, %v) = %d, want %d", c.last, c.took, got, c.want)
		}
	}
}

// A fake Hangar that takes chunked uploads and drops the first try of part 2 after
// storing it, as a proxy cutting the answer would.
type fakeHangar struct {
	mu        sync.Mutex
	data      []byte
	next      int
	dropped   bool
	completed bool
	sizes     []int
}

func (f *fakeHangar) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	state := func() map[string]any {
		return map[string]any{"id": "abc", "part_size_min": 1 << 20, "part_size_max": 4 << 20, "received_bytes": len(f.data), "next_part": f.next}
	}
	p := r.URL.Path
	switch {
	case p == "/api/v1/info":
		json.NewEncoder(w).Encode(map[string]any{"max_upload": 1 << 30, "single_put_max": 2 << 20, "part_size_min": 1 << 20, "part_size_max": 4 << 20})
	case r.Method == "POST" && strings.HasSuffix(p, "/uploads"):
		f.next = 1
		w.WriteHeader(201)
		json.NewEncoder(w).Encode(state())
	case r.Method == "GET" && strings.HasSuffix(p, "/uploads/abc"):
		json.NewEncoder(w).Encode(state())
	case r.Method == "PUT" && strings.Contains(p, "/parts/"):
		n, _ := strconv.Atoi(p[strings.LastIndexByte(p, '/')+1:])
		if n != f.next {
			w.WriteHeader(409)
			m := state()
			m["error"] = map[bool]string{true: "part_received", false: "part_out_of_order"}[n < f.next]
			json.NewEncoder(w).Encode(m)
			return
		}
		b, _ := io.ReadAll(r.Body)
		f.data = append(f.data, b...)
		f.next++
		f.sizes = append(f.sizes, len(b))
		if n == 2 && !f.dropped {
			f.dropped = true
			w.WriteHeader(502)
			return
		}
		json.NewEncoder(w).Encode(state())
	case r.Method == "POST" && strings.HasSuffix(p, "/complete"):
		f.completed = true
		w.WriteHeader(201)
		w.Write([]byte("{}"))
	default:
		http.NotFound(w, r)
	}
}

func TestChunkedClientResumes(t *testing.T) {
	fh := &fakeHangar{}
	srv := httptest.NewServer(fh)
	defer srv.Close()
	data := make([]byte, 9<<20+5)
	rand.Read(data)
	path := filepath.Join(t.TempDir(), "img.bin")
	os.WriteFile(path, data, 0o600)
	f, _ := os.Open(path)
	defer f.Close()
	c := &apiClient{server: srv.URL, base: srv.URL + "/api/v1/products/p", token: "t", http: srv.Client()}
	lim := c.limits(t.Context())
	if lim == nil || lim.SinglePutMax != 2<<20 {
		t.Fatalf("limits %+v", lim)
	}
	err := c.chunked(t.Context(), "/releases/1.0.0", f, chunkedFile{name: "img.bin", platform: "any", role: "installable", size: int64(len(data))}, lim)
	if err != nil {
		t.Fatal(err)
	}
	if !fh.completed || !bytes.Equal(fh.data, data) {
		t.Errorf("completed %v, %d of %d bytes match", fh.completed, len(fh.data), len(data))
	}
	for i, s := range fh.sizes[:len(fh.sizes)-1] {
		if s < 1<<20 || s > 4<<20 {
			t.Errorf("part %d is %d bytes", i+1, s)
		}
	}
}
