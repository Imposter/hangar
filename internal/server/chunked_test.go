// SPDX-License-Identifier: MIT

package server

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"hash"
	"io"
	"math/rand/v2"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Imposter/hangar/internal/db"
)

const chunkLimits = "limits: {max_upload: 64MiB, single_put_max: 3MiB, part_size_max: 5MiB, client_rps_per_ip: 1000, client_burst: 1000}\n"

const mib = 1 << 20

func noise(n int, seed uint64) []byte {
	r := rand.New(rand.NewPCG(seed, seed))
	b := make([]byte, n)
	for i := range b {
		b[i] = byte(r.Uint32())
	}
	return b
}

func (e *env) draft(product, version string) string {
	e.t.Helper()
	e.must(201, e.req("POST", "/api/v1/products", map[string]any{"slug": product}))
	e.must(201, e.req("POST", "/api/v1/products/"+product+"/releases", map[string]any{"version": version}))
	return "/api/v1/products/" + product + "/releases/" + version + "/uploads"
}

func TestChunkedUpload(t *testing.T) {
	e := newEnv(t, chunkLimits)
	base := e.draft("big", "1.0.0")
	data := noise(7*mib+mib/2, 1)

	// One request can't carry it.
	r := e.must(413, e.req("PUT", "/api/v1/products/big/releases/1.0.0/artifacts/big.bin", data, "X-Hangar-SHA256", sum(data)))
	if r.json(t)["error"] != "use_chunked_upload" {
		t.Errorf("single PUT: %s", r.body)
	}
	info := e.must(200, e.req("GET", "/api/v1/info", nil)).json(t)
	if info["single_put_max"] != 3.0*mib || info["part_size_min"] != 1.0*mib || info["part_size_max"] != 5.0*mib {
		t.Errorf("info %v", info)
	}

	e.must(400, e.req("POST", base, map[string]any{"name": "big bin", "size": len(data)}))
	e.must(400, e.req("POST", base, map[string]any{"name": "big.bin", "size": 0}))
	e.must(413, e.req("POST", base, map[string]any{"name": "big.bin", "size": 65 * mib}))
	e.must(400, e.req("POST", base, map[string]any{"name": "big.bin", "size": 10, "platform": "nope"}))
	u := e.must(201, e.req("POST", base, map[string]any{"name": "big.bin", "size": len(data), "sha256": sum(data), "content_type": "application/x-thing"})).json(t)
	id := u["id"].(string)
	if u["part_size_min"] != 1.0*mib || u["part_size_max"] != 5.0*mib || u["next_part"] != 1.0 || u["received_bytes"] != 0.0 || u["sha256"] != sum(data) {
		t.Fatalf("upload %v", u)
	}
	up := base + "/" + id
	part := func(n int, b []byte, hdr ...string) resp {
		return e.req("PUT", fmt.Sprintf("%s/parts/%d", up, n), b, hdr...)
	}
	// Order and sizes.
	if r := e.must(409, part(2, data[:2*mib])); r.json(t)["error"] != "part_out_of_order" || r.json(t)["next_part"] != 1.0 {
		t.Errorf("out of order: %s", r.body)
	}
	e.must(400, part(1, data[:mib/2])) // under the minimum, not the last
	e.must(400, part(1, data[:6*mib])) // over the maximum
	e.must(400, part(0, data[:2*mib])) // no part 0
	e.must(200, part(1, data[:2*mib])) // 2 MiB
	if r := e.must(409, part(1, data[:2*mib])); r.json(t)["error"] != "part_received" || r.json(t)["next_part"] != 2.0 || r.json(t)["received_bytes"] != 2.0*mib {
		t.Errorf("duplicate: %s", r.body)
	}
	// A part whose checksum is wrong doesn't count.
	p2 := data[2*mib : 5*mib]
	e.must(422, part(2, p2, "X-Hangar-Part-SHA256", strings.Repeat("0", 64)))
	if g := e.must(200, e.req("GET", up, nil)).json(t); g["next_part"] != 2.0 || g["received_bytes"] != 2.0*mib {
		t.Errorf("after a bad part: %v", g)
	}
	e.must(200, part(2, p2, "X-Hangar-Part-SHA256", sum(p2))) // 3 MiB: sizes vary
	if r := e.must(409, e.req("POST", up+"/complete", map[string]any{})); r.json(t)["error"] != "incomplete" {
		t.Errorf("early complete: %s", r.body)
	}
	e.must(400, part(3, append(append([]byte{}, data[5*mib:]...), 1, 2, 3))) // past the end
	if r := e.must(200, part(3, data[5*mib:])).json(t); r["complete"] != true || r["received_bytes"] != float64(len(data)) {
		t.Errorf("last part: %v", r)
	}
	a := e.must(201, e.req("POST", up+"/complete", map[string]any{})).json(t)
	if a["sha256"] != sum(data) || a["size"] != float64(len(data)) || a["name"] != "big.bin" || a["content_type"] != "application/x-thing" {
		t.Errorf("artifact %v", a)
	}
	e.must(404, e.req("GET", up, nil))
	if got := e.must(200, e.req("GET", "/api/v1/products/big/releases/1.0.0/artifacts/big.bin", nil)); !bytes.Equal(got.body, data) {
		t.Error("the artifact's bytes differ")
	}
	if left, _ := os.ReadDir(e.cfg.Storage.StagingDir); len(left) != 0 {
		t.Errorf("staging not empty: %v", left)
	}
	audit := e.must(200, e.req("GET", "/api/v1/audit?action=artifact.", nil)).json(t)["items"].([]any)
	if len(audit) != 1 || audit[0].(map[string]any)["target"] != "big/1.0.0/big.bin" {
		t.Errorf("audit %v", audit)
	}
	// A second upload of the same name replaces it (200), as the single PUT does.
	small := data[:mib/4]
	u = e.must(201, e.req("POST", base, map[string]any{"name": "big.bin", "size": len(small)})).json(t)
	e.must(200, e.req("PUT", base+"/"+u["id"].(string)+"/parts/1", small))
	e.must(200, e.req("POST", base+"/"+u["id"].(string)+"/complete", map[string]any{}))
	// Delete abandons one.
	u = e.must(201, e.req("POST", base, map[string]any{"name": "x.bin", "size": 3 * mib, "role": "extra"})).json(t)
	e.must(200, e.req("PUT", base+"/"+u["id"].(string)+"/parts/1", data[:mib]))
	e.must(204, e.req("DELETE", base+"/"+u["id"].(string), nil))
	e.must(404, e.req("GET", base+"/"+u["id"].(string), nil))
	if left, _ := os.ReadDir(e.cfg.Storage.StagingDir); len(left) != 0 {
		t.Errorf("staging not empty after delete: %v", left)
	}
	// Drafts only.
	e.must(201, e.req("PUT", "/api/v1/products/big/releases/1.0.0/artifacts/tiny.bin", []byte("tiny"), "X-Hangar-Role", "extra"))
	e.must(200, e.req("POST", "/api/v1/products/big/releases/1.0.0/publish", map[string]any{}))
	if r := e.must(409, e.req("POST", base, map[string]any{"name": "late.bin", "size": 10})); r.json(t)["error"] != "not_draft" {
		t.Errorf("published: %s", r.body)
	}
}

func TestChunkedResumeAfterRestart(t *testing.T) {
	e := newEnv(t, chunkLimits)
	base := e.draft("app", "2.0.0")
	data := noise(4*mib+123, 2)
	id := e.must(201, e.req("POST", base, map[string]any{"name": "app.bin", "size": len(data), "sha256": sum(data)})).json(t)["id"].(string)
	up := base + "/" + id
	e.must(200, e.req("PUT", up+"/parts/1", data[:mib]))
	e.must(200, e.req("PUT", up+"/parts/2", data[mib:3*mib]))
	// A part cut off mid-body doesn't count.
	req, _ := http.NewRequest("PUT", e.srv.URL+up+"/parts/3", io.LimitReader(bytes.NewReader(data[3*mib:]), mib/2))
	req.ContentLength = int64(len(data) - 3*mib)
	req.Header.Set("Authorization", "Bearer "+e.token)
	if res, err := http.DefaultClient.Do(req); err == nil {
		res.Body.Close()
	}
	e.restart()
	g := e.must(200, e.req("GET", up, nil)).json(t)
	if g["next_part"] != 3.0 || g["received_bytes"] != 3.0*mib {
		t.Fatalf("after restart: %v", g)
	}
	e.must(200, e.req("PUT", up+"/parts/3", data[3*mib:]))
	if a := e.must(201, e.req("POST", up+"/complete", map[string]any{})).json(t); a["sha256"] != sum(data) {
		t.Errorf("artifact %v", a)
	}
}

func TestChunkedMismatchAndExpiry(t *testing.T) {
	e := newEnv(t, chunkLimits)
	base := e.draft("app", "1.0.0")
	data := noise(2*mib, 3)
	id := e.must(201, e.req("POST", base, map[string]any{"name": "app.bin", "size": len(data), "sha256": strings.Repeat("ab", 32)})).json(t)["id"].(string)
	e.must(200, e.req("PUT", base+"/"+id+"/parts/1", data))
	if r := e.must(422, e.req("POST", base+"/"+id+"/complete", map[string]any{})); r.json(t)["error"] != "checksum_mismatch" {
		t.Errorf("mismatch: %s", r.body)
	}
	e.must(404, e.req("GET", base+"/"+id, nil))
	e.must(404, e.req("GET", "/api/v1/products/app/releases/1.0.0/artifacts/app.bin", nil))

	// Expiry: refused at once, swept with its staged data.
	id = e.must(201, e.req("POST", base, map[string]any{"name": "app.bin", "size": len(data) + mib})).json(t)["id"].(string)
	e.must(200, e.req("PUT", base+"/"+id+"/parts/1", data))
	staged := filepath.Join(e.cfg.Storage.StagingDir, id+".part")
	if _, err := os.Stat(staged); err != nil {
		t.Fatal(err)
	}
	e.db.Gorm().Model(&db.Upload{}).Where("public_id = ?", id).Update("expires_at", time.Now().Add(-time.Minute))
	e.must(410, e.req("PUT", base+"/"+id+"/parts/2", data[:mib]))
	// A stray staging file no upload owns, old enough, goes too.
	stray := filepath.Join(e.cfg.Storage.StagingDir, strings.Repeat("c", 32)+".part")
	os.WriteFile(stray, []byte("x"), 0o600)
	old := time.Now().Add(-48 * time.Hour)
	os.Chtimes(stray, old, old)
	if err := e.s.SweepUploads(t.Context()); err != nil {
		t.Fatal(err)
	}
	e.must(404, e.req("GET", base+"/"+id, nil))
	for _, p := range []string{staged, stray} {
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			t.Errorf("%s survived the sweep: %v", p, err)
		}
	}
	// Uploads of a deleted draft are swept too.
	id = e.must(201, e.req("POST", base, map[string]any{"name": "app.bin", "size": len(data) + mib})).json(t)["id"].(string)
	e.must(200, e.req("PUT", base+"/"+id+"/parts/1", data))
	e.must(204, e.req("DELETE", "/api/v1/products/app/releases/1.0.0", nil))
	if n, _ := e.db.UploadExists(t.Context(), id); n {
		t.Error("the deleted draft's upload survived")
	}
}

func TestChunkedAuth(t *testing.T) {
	e := newEnv(t, chunkLimits)
	base := e.draft("app", "1.0.0")
	body := map[string]any{"name": "app.bin", "size": 10}
	e.must(401, e.req("POST", base, body, "Authorization", ""))
	viewer := "Bearer " + e.op.AccessToken(map[string]any{"sub": "v", "roles": []string{"hangar:viewer"}})
	e.must(403, e.req("POST", base, body, "Authorization", viewer))
	id := e.must(201, e.req("POST", base, body)).json(t)["id"].(string)
	e.must(403, e.req("GET", base+"/"+id, nil, "Authorization", viewer))
	e.must(403, e.req("PUT", base+"/"+id+"/parts/1", []byte("0123456789"), "Authorization", viewer))

	// A session needs the CSRF header on every step.
	e.op.User["roles"] = []string{"hangar:publisher"}
	jar, _ := cookiejar.New(nil)
	c := &http.Client{Jar: jar}
	res, err := c.Get(e.srv.URL + "/auth/login")
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	u, _ := url.Parse(e.srv.URL)
	var ck string
	for _, k := range jar.Cookies(u) {
		if k.Name == sessionCookie {
			ck = sessionCookie + "=" + k.Value
		}
	}
	csrf := e.must(200, e.req("GET", "/api/v1/me", nil, "Authorization", "", "Cookie", ck)).json(t)["csrf_token"].(string)
	e.must(403, e.req("POST", base, body, "Authorization", "", "Cookie", ck))
	e.must(403, e.req("PUT", base+"/"+id+"/parts/1", []byte("0123456789"), "Authorization", "", "Cookie", ck))
	e.must(403, e.req("POST", base+"/"+id+"/complete", map[string]any{}, "Authorization", "", "Cookie", ck))
	e.must(403, e.req("DELETE", base+"/"+id, nil, "Authorization", "", "Cookie", ck))
	e.must(200, e.req("PUT", base+"/"+id+"/parts/1", []byte("0123456789"), "Authorization", "", "Cookie", ck, "X-Hangar-CSRF", csrf))
	e.must(201, e.req("POST", base+"/"+id+"/complete", map[string]any{}, "Authorization", "", "Cookie", ck, "X-Hangar-CSRF", csrf))
}

// streamOf is a deterministic stream of n bytes that hashes what it hands out.
type streamOf struct {
	r    *rand.ChaCha8
	left int64
	h    hash.Hash
}

func (s *streamOf) Read(p []byte) (int, error) {
	if s.left == 0 {
		return 0, io.EOF
	}
	if int64(len(p)) > s.left {
		p = p[:s.left]
	}
	s.r.Read(p)
	s.h.Write(p)
	s.left -= int64(len(p))
	return len(p), nil
}

// A 300 MB file in 32 MiB parts, streamed: neither side holds a part in memory.
func TestChunkedLargeStreamed(t *testing.T) {
	if testing.Short() {
		t.Skip("300 MB upload")
	}
	e := newEnv(t, "limits: {max_upload: 512MiB, part_size_max: 32MiB, client_rps_per_ip: 1000, client_burst: 1000}\n")
	base := e.draft("huge", "1.0.0")
	const size = 300_000_000
	id := e.must(201, e.req("POST", base, map[string]any{"name": "huge.img", "size": size})).json(t)["id"].(string)

	runtime.GC()
	var start runtime.MemStats
	runtime.ReadMemStats(&start)
	var peak atomic.Uint64
	stop := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		var m runtime.MemStats
		for {
			select {
			case <-stop:
				return
			case <-time.After(20 * time.Millisecond):
				runtime.ReadMemStats(&m)
				if m.HeapInuse > peak.Load() {
					peak.Store(m.HeapInuse)
				}
			}
		}
	}()
	src := &streamOf{r: rand.NewChaCha8([32]byte{7}), left: size, h: sha256.New()}
	for n, sent := 1, int64(0); sent < size; n++ {
		ps := min(int64(32*mib), size-sent)
		req, _ := http.NewRequest("PUT", fmt.Sprintf("%s%s/%s/parts/%d", e.srv.URL, base, id, n), io.LimitReader(src, ps))
		req.ContentLength = ps
		req.Header.Set("Authorization", "Bearer "+e.token)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(res.Body)
		res.Body.Close()
		if res.StatusCode != 200 {
			t.Fatalf("part %d: %d %s", n, res.StatusCode, b)
		}
		sent += ps
	}
	a := e.must(201, e.req("POST", base+"/"+id+"/complete", map[string]any{})).json(t)
	close(stop)
	<-done
	if want := hex.EncodeToString(src.h.Sum(nil)); a["sha256"] != want || a["size"] != float64(size) {
		t.Errorf("artifact %v, want sha %s", a, want)
	}
	if grew := int64(peak.Load()) - int64(start.HeapInuse); grew > 24*mib {
		t.Errorf("the heap grew by %d MiB during the upload", grew/mib)
	}
	t.Logf("peak heap growth %d KiB", (int64(peak.Load())-int64(start.HeapInuse))/1024)
}
