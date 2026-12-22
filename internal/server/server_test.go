// SPDX-License-Identifier: MIT

package server

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"log/slog"
	"mime/multipart"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/Imposter/hangar/internal/auth/oidctest"
	"github.com/Imposter/hangar/internal/config"
	"github.com/Imposter/hangar/internal/db"
	"github.com/Imposter/hangar/internal/manifest"
	"github.com/Imposter/hangar/internal/storage"
)

type env struct {
	t     *testing.T
	srv   *httptest.Server
	op    *oidctest.Server
	db    *db.DB
	s     *Server
	cfg   *config.Config
	token string // a publisher+admin bearer token
	pub   ed25519.PublicKey
	priv  ed25519.PrivateKey
	h     http.Handler
}

// newEnv starts Hangar with a fake OIDC provider, a SQLite database and an fs store.
// extra is appended to the YAML config; a limits section in it replaces the default one.
func newEnv(t *testing.T, extra string) *env {
	t.Helper()
	op := oidctest.New()
	t.Cleanup(op.Close)
	dir := t.TempDir()
	e := &env{t: t, op: op}
	// The server's URL must be known before the config: reserve it by starting the
	// test server with a handler that is filled in below.
	e.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { e.h.ServeHTTP(w, r) }))
	t.Cleanup(e.srv.Close)
	op.Audience = e.srv.URL
	limits := "limits: {max_upload: 1KiB, client_rps_per_ip: 1000, client_burst: 1000, install_rps: 1000, install_burst: 1000}\n"
	if strings.Contains(extra, "limits:") {
		limits = ""
	}
	yaml := "listen: \"127.0.0.1:0\"\npublic_url: \"" + e.srv.URL + "\"\n" +
		"database: {driver: sqlite, dsn: \"" + filepath.ToSlash(filepath.Join(dir, "h.db")) + "\"}\n" +
		"storage: {driver: fs, fs: {dir: \"" + filepath.ToSlash(filepath.Join(dir, "objects")) + "\"}}\n" +
		"auth:\n  issuer: \"" + op.URL + "\"\n  client_id: hangar\n  client_secret: secret\n  provider_name: Fake\n  service_clients: {ci-client: publisher}\n" +
		limits + extra
	path := filepath.Join(dir, "hangar.yaml")
	os.WriteFile(path, []byte(yaml), 0o600)
	c, err := config.LoadWith(path, func(string) (string, bool) { return "", false })
	if err != nil {
		t.Fatal(err)
	}
	e.cfg = c
	e.pub, e.priv, _ = ed25519.GenerateKey(rand.Reader)
	e.start()
	e.token = op.AccessToken(map[string]any{"sub": "ci", "name": "CI", "roles": []string{"hangar:admin"}})
	return e
}

// start opens the database and the store and builds the server, as a process start does.
func (e *env) start() {
	t := e.t
	d, err := db.Open("sqlite", e.cfg.Database.DSN, true)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	st, _ := storage.NewFS(e.cfg.Storage.FS.Dir)
	ui := fstest.MapFS{"index.html": {Data: []byte("<html>app</html>")}, "assets/app-1234.js": {Data: []byte("js")}}
	s, err := New(Options{Config: e.cfg, DB: d, Store: st, Signer: manifest.NewSigner(e.priv, "test-kid"), Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), UI: ui, Version: "test"})
	if err != nil {
		t.Fatal(err)
	}
	e.db, e.s, e.h = d, s, s.Handler()
}

// restart drops the server, its database connection and all its memory, and starts again.
func (e *env) restart() {
	e.db.Close()
	e.start()
}

type resp struct {
	code int
	h    http.Header
	body []byte
}

func (r resp) json(t *testing.T) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(r.body, &m); err != nil {
		t.Fatalf("not JSON (%d): %s", r.code, r.body)
	}
	return m
}

func (e *env) req(method, path string, body any, hdr ...string) resp {
	e.t.Helper()
	var rd io.Reader
	switch b := body.(type) {
	case nil:
	case []byte:
		rd = bytes.NewReader(b)
	case string:
		rd = strings.NewReader(b)
	default:
		j, _ := json.Marshal(b)
		rd = bytes.NewReader(j)
	}
	req, _ := http.NewRequest(method, e.srv.URL+path, rd)
	if body != nil {
		if _, ok := body.([]byte); !ok {
			req.Header.Set("Content-Type", "application/json")
		}
	}
	auth := true
	for i := 0; i+1 < len(hdr); i += 2 {
		if hdr[i] == "Host" {
			req.Host = hdr[i+1]
			continue
		}
		if hdr[i] == "Authorization" && hdr[i+1] == "" {
			auth = false
			continue
		}
		req.Header.Set(hdr[i], hdr[i+1])
	}
	if auth && req.Header.Get("Authorization") == "" && strings.HasPrefix(path, "/api/") {
		req.Header.Set("Authorization", "Bearer "+e.token)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	return resp{res.StatusCode, res.Header, b}
}

func (e *env) must(want int, r resp) resp {
	e.t.Helper()
	if r.code != want {
		e.t.Fatalf("status %d, want %d: %s", r.code, want, r.body)
	}
	return r
}

func sum(b []byte) string {
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:])
}

// release creates and publishes version with one installable file per platform.
func (e *env) release(product, version string, files map[string][]byte) {
	e.t.Helper()
	e.must(201, e.req("POST", "/api/v1/products/"+product+"/releases", map[string]any{"version": version, "notes": "# " + version + "\n\nFixes **things**."}))
	for pl, data := range files {
		e.must(201, e.req("PUT", "/api/v1/products/"+product+"/releases/"+version+"/artifacts/app-"+pl+".bin", data, "X-Hangar-Platform", pl, "X-Hangar-SHA256", sum(data)))
	}
	e.must(200, e.req("POST", "/api/v1/products/"+product+"/releases/"+version+"/publish", map[string]any{}))
}

func TestPublishFlow(t *testing.T) {
	e := newEnv(t, "")
	e.must(200, e.req("GET", "/healthz", nil))
	e.must(200, e.req("GET", "/readyz", nil))

	// Auth: none, a bad token, a viewer.
	r := e.must(401, e.req("GET", "/api/v1/products", nil, "Authorization", ""))
	if r.json(t)["provider_name"] != "Fake" {
		t.Errorf("401 body %s", r.body)
	}
	e.must(401, e.req("GET", "/api/v1/products", nil, "Authorization", "Bearer "+e.op.Mint(map[string]any{"sub": "x"}, "RS256", "JWT", "rsa")))
	viewer := "Bearer " + e.op.AccessToken(map[string]any{"sub": "v", "roles": []string{"hangar:viewer"}})
	e.must(200, e.req("GET", "/api/v1/products", nil, "Authorization", viewer))
	e.must(403, e.req("POST", "/api/v1/products", map[string]any{"slug": "x"}, "Authorization", viewer))
	// A client-credentials token of a configured service client: publisher, not admin.
	ci := "Bearer " + e.op.AccessToken(map[string]any{"sub": "ci-client", "client_id": "ci-client", "scope": "hangar.publish"})
	e.must(403, e.req("POST", "/api/v1/products", map[string]any{"slug": "x"}, "Authorization", ci))
	// Review I4: the hangar.publish scope alone grants nothing, for users or other clients.
	for _, claims := range []map[string]any{
		{"sub": "someone", "scope": "hangar.publish"},
		{"sub": "someone", "client_id": "ci-client", "scope": "hangar.publish"},
		{"sub": "other-client", "client_id": "other-client", "scope": "hangar.publish"},
	} {
		e.must(403, e.req("GET", "/api/v1/products", nil, "Authorization", "Bearer "+e.op.AccessToken(claims)))
	}

	// Product with a second platform.
	p := e.must(201, e.req("POST", "/api/v1/products", map[string]any{"slug": "acme-app", "name": "Acme App"})).json(t)
	if chans := p["channels"].([]any); len(chans) != 2 {
		t.Fatalf("channels %v", chans)
	}
	e.must(400, e.req("POST", "/api/v1/products", map[string]any{"slug": "Bad Slug"}))
	e.must(201, e.req("POST", "/api/v1/products/acme-app/platforms", map[string]any{"slug": "windows-x64", "name": "Windows"}))

	// A draft, uploads and their checks.
	e.must(201, e.req("POST", "/api/v1/products/acme-app/releases", map[string]any{"version": "1.0.0", "notes": "First.", "requires": map[string]string{"os": ">=10"}}, "Authorization", ci))
	e.must(409, e.req("POST", "/api/v1/products/acme-app/releases", map[string]any{"version": "1.0.0"}))
	img := bytes.Repeat([]byte("A"), 600)
	art := "/api/v1/products/acme-app/releases/1.0.0/artifacts/"
	e.must(422, e.req("PUT", art+"app.bin", img, "X-Hangar-SHA256", strings.Repeat("0", 64)))
	e.must(413, e.req("PUT", art+"big.bin", bytes.Repeat([]byte("B"), 2000)))
	e.must(400, e.req("PUT", art+"app.bin", img, "X-Hangar-Platform", "macos"))
	e.must(400, e.req("PUT", art+"..bin", img))
	a := e.must(201, e.req("PUT", art+"app.bin", img, "X-Hangar-SHA256", sum(img), "Content-Type", "application/x-www-form-urlencoded", "Authorization", ci)).json(t)
	if a["sha256"] != sum(img) || a["platform"] != "any" || a["role"] != "installable" || a["content_type"] != "application/octet-stream" {
		t.Errorf("artifact %v", a)
	}
	e.must(200, e.req("PUT", art+"app.bin", img)) // replace: 200
	e.must(409, e.req("PUT", art+"other.bin", []byte("x")))
	win := []byte("windows build")
	// The browser's form upload.
	var mb bytes.Buffer
	mw := multipart.NewWriter(&mb)
	mw.WriteField("platform", "windows-x64")
	mw.WriteField("sha256", sum(win))
	fw, _ := mw.CreateFormFile("file", "app.exe")
	fw.Write(win)
	mw.Close()
	e.must(201, e.req("POST", art+"app.exe/form", mb.Bytes(), "Content-Type", mw.FormDataContentType()))
	e.must(201, e.req("PUT", art+"app.pdb", []byte("symbols"), "X-Hangar-Role", "extra", "X-Hangar-Platform", "windows-x64"))
	// Draft download for publishers; nothing public yet.
	if r := e.must(200, e.req("GET", art+"app.bin", nil)); !bytes.Equal(r.body, img) {
		t.Error("draft download")
	}
	e.must(404, e.req("GET", "/v1/artifacts/"+sum(img)+"/app.bin", nil))
	e.must(404, e.req("GET", "/v1/acme-app/stable/manifest.json", nil))

	rel := e.must(200, e.req("POST", "/api/v1/products/acme-app/releases/1.0.0/publish", map[string]any{}, "Authorization", ci)).json(t)
	if rel["state"] != "published" || len(rel["artifacts"].([]any)) != 3 {
		t.Fatalf("published %v", rel)
	}
	e.must(409, e.req("PUT", art+"late.bin", []byte("x")))
	reqs := map[string]any{"requires": map[string]string{"os": ">=11"}}
	e.must(409, e.req("PATCH", "/api/v1/products/acme-app/releases/1.0.0", reqs))
	e.must(200, e.req("PATCH", "/api/v1/products/acme-app/releases/1.0.0", map[string]any{"notes": "# 1.0.0\n\nThe **first** release."}))

	// Empty channel, then put it on stable.
	r = e.must(404, e.req("GET", "/v1/acme-app/stable/manifest.json", nil))
	if r.json(t)["error"] != "no_release" {
		t.Errorf("empty channel: %s", r.body)
	}
	e.must(200, e.req("PUT", "/api/v1/products/acme-app/channels/stable/release", map[string]any{"version": "1.0.0"}, "Authorization", ci))

	// The manifest: platform selection. With no platform=, the "any" artifact.
	if m := e.must(200, e.req("GET", "/v1/acme-app/stable/manifest.json", nil)).json(t); m["platform"] != "any" || m["name"] != "app.bin" {
		t.Errorf("default platform: %v", m)
	}
	e.must(404, e.req("GET", "/v1/acme-app/stable/manifest.json?platform=linux", nil))
	r = e.must(200, e.req("GET", "/v1/acme-app/stable/manifest.json?platform=windows-x64", nil))
	m := r.json(t)
	if m["version"] != "1.0.0" || m["platform"] != "windows-x64" || m["name"] != "app.exe" || m["sha256"] != sum(win) || m["kid"] != "test-kid" ||
		m["notes"] != "1.0.0 The first release." || m["requires"].(map[string]any)["os"] != ">=10" || !strings.HasPrefix(m["url"].(string), e.srv.URL+"/v1/artifacts/") {
		t.Errorf("manifest %s", r.body)
	}
	if err := manifest.Verify(r.body, e.pub); err != nil {
		t.Errorf("signature: %v", err)
	}
	if r.h.Get("Cache-Control") != "public, max-age=60" || r.h.Get("Access-Control-Allow-Origin") != "*" || r.h.Get("X-Request-ID") == "" {
		t.Errorf("headers %v", r.h)
	}
	e.must(304, e.req("GET", "/v1/acme-app/stable/manifest.json?platform=windows-x64", nil, "If-None-Match", r.h.Get("ETag")))
	// Review I6: the Host header never reaches a (publicly cached) manifest.
	if m := e.must(200, e.req("GET", "/v1/acme-app/stable/manifest.json?platform=windows-x64", nil, "Host", "evil.example")).json(t); !strings.HasPrefix(m["url"].(string), e.srv.URL+"/") {
		t.Errorf("Host header leaked into the manifest: %v", m["url"])
	}
	e.must(204, e.req("GET", "/v1/acme-app/stable/manifest.json?platform=windows-x64&current=1.0.0", nil))
	e.must(204, e.req("GET", "/v1/acme-app/stable/manifest.json?platform=windows-x64&current=2.0.0", nil))
	e.must(200, e.req("GET", "/v1/acme-app/stable/manifest.json?platform=windows-x64&current=0.9.0", nil))
	e.must(400, e.req("GET", "/v1/acme-app/stable/manifest.json?current=v1", nil))
	e.must(404, e.req("GET", "/v1/nope/stable/manifest.json", nil))
	e.must(404, e.req("GET", "/v1/acme-app/nightly/manifest.json", nil))
	e.must(200, e.req("GET", "/v1/keys", nil))

	// Downloads: whole, HEAD, ranges.
	dl := m["url"].(string)[len(e.srv.URL):]
	r = e.must(200, e.req("GET", dl, nil))
	if !bytes.Equal(r.body, win) || r.h.Get("ETag") != `"`+sum(win)+`"` || r.h.Get("Accept-Ranges") != "bytes" {
		t.Errorf("download %q %v", r.body, r.h)
	}
	r = e.must(206, e.req("GET", dl, nil, "Range", "bytes=0-6"))
	if string(r.body) != "windows" || r.h.Get("Content-Range") != "bytes 0-6/13" {
		t.Errorf("range %q %v", r.body, r.h.Get("Content-Range"))
	}
	if r = e.must(206, e.req("GET", dl, nil, "Range", "bytes=-5")); string(r.body) != "build" {
		t.Errorf("suffix range %q", r.body)
	}
	e.must(416, e.req("GET", dl, nil, "Range", "bytes=100-"))
	e.must(200, e.req("GET", dl, nil, "Range", "bytes=0-1,3-4"))
	if r = e.must(200, e.req("HEAD", dl, nil)); len(r.body) != 0 || r.h.Get("Content-Length") != "13" {
		t.Errorf("HEAD %v", r.h)
	}
	e.must(304, e.req("GET", dl, nil, "If-None-Match", `"`+sum(win)+`"`))

	// Changelog endpoints.
	r = e.must(200, e.req("GET", "/v1/acme-app/releases?platform=windows-x64", nil))
	rl := r.json(t)["releases"].([]any)
	if len(rl) != 1 || rl[0].(map[string]any)["channels"].([]any)[0] != "stable" || rl[0].(map[string]any)["name"] != "app.exe" {
		t.Errorf("releases %s", r.body)
	}
	if r = e.must(200, e.req("GET", "/v1/acme-app/releases/1.0.0/notes", nil)); !strings.HasPrefix(r.h.Get("Content-Type"), "text/markdown") {
		t.Errorf("notes type %s", r.h.Get("Content-Type"))
	}

	// A second release, a refused downgrade, a yank and its fallback.
	e.release("acme-app", "1.1.0", map[string][]byte{"any": []byte("v110 any"), "windows-x64": []byte("v110 win")})
	e.must(200, e.req("PUT", "/api/v1/products/acme-app/channels/stable/release", map[string]any{"version": "1.1.0"}))
	r = e.must(409, e.req("PUT", "/api/v1/products/acme-app/channels/stable/release", map[string]any{"version": "1.0.0"}))
	if r.json(t)["error"] != "downgrade" {
		t.Errorf("downgrade %s", r.body)
	}
	e.must(400, e.req("POST", "/api/v1/products/acme-app/releases/1.1.0/yank", map[string]any{}))
	e.must(200, e.req("POST", "/api/v1/products/acme-app/releases/1.1.0/yank", map[string]any{"reason": "crashes on start"}))
	m = e.must(200, e.req("GET", "/v1/acme-app/stable/manifest.json?platform=windows-x64", nil)).json(t)
	if m["version"] != "1.0.0" {
		t.Errorf("after yank: %v", m["version"])
	}
	e.must(410, e.req("GET", "/v1/artifacts/"+sum([]byte("v110 win"))+"/app-windows-x64.bin", nil))
	e.must(410, e.req("GET", "/v1/acme-app/releases/1.1.0", nil))

	// The release page's data and the history.
	rel = e.must(200, e.req("GET", "/api/v1/products/acme-app/releases/1.0.0", nil)).json(t)
	if len(rel["history"].([]any)) < 2 || rel["channels"].([]any)[0] != "stable" {
		t.Errorf("release detail %v", rel)
	}
	h := e.must(200, e.req("GET", "/api/v1/products/acme-app/channels/stable/history", nil)).json(t)["items"].([]any)
	if len(h) != 3 || h[0].(map[string]any)["action"] != "fallback" {
		t.Errorf("history %v", h)
	}
	list := e.must(200, e.req("GET", "/api/v1/products/acme-app/releases?state=yanked", nil)).json(t)["items"].([]any)
	if len(list) != 1 {
		t.Errorf("yanked list %v", list)
	}
	audit := e.must(200, e.req("GET", "/api/v1/audit?limit=5", nil)).json(t)
	if len(audit["items"].([]any)) != 5 || audit["next_cursor"] == nil {
		t.Errorf("audit page %v", audit)
	}
	e.must(403, e.req("GET", "/api/v1/audit", nil, "Authorization", ci))

	// Deleting: drafts only; products only without published releases.
	e.must(201, e.req("POST", "/api/v1/products/acme-app/releases", map[string]any{"version": "2.0.0-rc.1"}))
	e.must(201, e.req("PUT", "/api/v1/products/acme-app/releases/2.0.0-rc.1/artifacts/x.bin", []byte("unique bytes")))
	e.must(204, e.req("DELETE", "/api/v1/products/acme-app/releases/2.0.0-rc.1", nil))
	if _, err := os.Stat(filepath.Join(filepath.Dir(e.dbPath()), "objects", "artifacts", sum([]byte("unique bytes")))); !os.IsNotExist(err) {
		t.Errorf("orphaned object kept: %v", err)
	}
	e.must(409, e.req("DELETE", "/api/v1/products/acme-app/releases/1.0.0", nil))
	e.must(409, e.req("DELETE", "/api/v1/products/acme-app", nil))

	// The UI and metrics.
	if r = e.must(200, e.req("GET", "/products/acme-app", nil)); string(r.body) != "<html>app</html>" || r.h.Get("Content-Security-Policy") == "" {
		t.Errorf("SPA fallback %s", r.body)
	}
	if r = e.must(200, e.req("GET", "/assets/app-1234.js", nil)); !strings.Contains(r.h.Get("Cache-Control"), "immutable") {
		t.Errorf("asset cache %v", r.h)
	}
	e.must(404, e.req("GET", "/assets/missing.js", nil))
	for _, deep := range []string{"/p/acme-app/releases/1.0.0", "/p/acme-app/releases/2.0.0-rc.1+build.5", "/p/acme-app/installs/aa:bb.cc"} {
		if r = e.must(200, e.req("GET", deep, nil)); string(r.body) != "<html>app</html>" {
			t.Errorf("deep link %s: %s", deep, r.body)
		}
	}
	csp := r.h.Get("Content-Security-Policy")
	if !strings.Contains(csp, "script-src 'self' 'wasm-unsafe-eval';") || strings.Contains(csp, "'unsafe-eval'") {
		t.Errorf("CSP %q", csp)
	}
	for _, p := range []string{"/auth/nothing", "/v1", "/healthz/x", "/metrics/x"} {
		if r = e.must(404, e.req("GET", p, nil)); bytes.Contains(r.body, []byte("<html>")) {
			t.Errorf("%s served the app", p)
		}
	}
	e.must(404, e.req("GET", "/api/v1/nothing", nil))
	r = e.must(200, e.req("GET", "/metrics", nil))
	for _, series := range []string{
		`hangar_http_requests_total{code="201",route="PUT /api/v1/products/{p}/releases/{v}/artifacts/{name}"}`,
		`hangar_http_request_duration_seconds_bucket{route="GET /v1/{product}/{channel}/manifest.json",le="0.005"}`,
		`hangar_uploads_total{result="ok"}`,
		`hangar_uploads_total{result="mismatch"}`,
		`hangar_uploads_total{result="too_large"}`,
		`hangar_upload_bytes_total `,
		`hangar_artifact_bytes_served_total `,
		`hangar_build_info{version="test"} 1`,
	} {
		if !bytes.Contains(r.body, []byte(series)) {
			t.Errorf("/metrics has no %s", series)
		}
	}
	if t.Failed() {
		t.Logf("%s", r.body)
	}
	if !bytes.Contains(r.body, []byte(`hangar_manifest_requests_total{channel="stable",code="200",kind="channel",product="acme-app"}`)) ||
		!bytes.Contains(r.body, []byte(`route="GET /v1/{product}/{channel}/manifest.json"`)) {
		t.Errorf("metrics missing series")
	}
}

func (e *env) dbPath() string {
	var p string
	e.db.Gorm().Raw("PRAGMA database_list").Row().Scan(new(int), new(string), &p)
	return p
}

func TestSessionFlow(t *testing.T) {
	e := newEnv(t, "")
	e.op.User["roles"] = []string{"hangar:publisher"}
	e.op.IDTokenRoles = false // roles only from userinfo
	jar, _ := cookiejar.New(nil)
	c := &http.Client{Jar: jar}
	res, err := c.Get(e.srv.URL + "/auth/login?return_to=/products/x")
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.Request.URL.Path != "/products/x" {
		t.Fatalf("landed on %s (%d)", res.Request.URL, res.StatusCode)
	}
	u, _ := url.Parse(e.srv.URL)
	var cookie *http.Cookie
	for _, ck := range jar.Cookies(u) {
		if ck.Name == sessionCookie {
			cookie = ck
		}
	}
	if cookie == nil {
		t.Fatal("no session cookie")
	}
	ck := sessionCookie + "=" + cookie.Value
	me := e.must(200, e.req("GET", "/api/v1/me", nil, "Authorization", "", "Cookie", ck)).json(t)
	if me["sub"] != "user-1" || me["name"] != "Ada Lovelace" || me["role"] != "publisher" || me["csrf_token"] == "" {
		t.Fatalf("me %v", me)
	}
	csrf := me["csrf_token"].(string)
	body := map[string]any{"slug": "p1"}
	// Publisher can't create products; CSRF is checked first.
	e.must(403, e.req("POST", "/api/v1/products", body, "Authorization", "", "Cookie", ck))
	r := e.must(403, e.req("POST", "/api/v1/products", body, "Authorization", "", "Cookie", ck, "X-Hangar-CSRF", csrf))
	if r.json(t)["error"] != "forbidden" {
		t.Errorf("want forbidden, got %s", r.body)
	}
	// Return-to is kept on this server.
	if safeReturn("https://evil.example") != "/" || safeReturn("//evil") != "/" || safeReturn("/a?b=c") != "/a?b=c" || safeReturn(`/\evil`) != "/" {
		t.Error("safeReturn")
	}
	// Logout: needs CSRF, then ends the session and points at the provider.
	e.must(403, e.req("POST", "/auth/logout", nil, "Cookie", ck))
	r = e.must(200, e.req("POST", "/auth/logout", nil, "Cookie", ck, "X-Hangar-CSRF", csrf, "Accept", "application/json"))
	if !strings.HasPrefix(r.json(t)["redirect"].(string), e.op.URL+"/logout?") {
		t.Errorf("logout %s", r.body)
	}
	e.must(401, e.req("GET", "/api/v1/me", nil, "Authorization", "", "Cookie", ck))
	// A forged callback is refused.
	e.must(400, e.req("GET", "/auth/callback?state=forged&code=x", nil))
}

func TestDevMode(t *testing.T) {
	dir := t.TempDir()
	write := func(listen string) string {
		p := filepath.Join(dir, "c.yaml")
		os.WriteFile(p, []byte("listen: \""+listen+"\"\nauth: {dev_user: {sub: dev, roles: [admin]}}\n"), 0o600)
		return p
	}
	none := func(string) (string, bool) { return "", false }
	if _, err := config.LoadWith(write(":8080"), none); err == nil || !strings.Contains(err.Error(), "loopback") {
		t.Errorf("dev mode on all interfaces: %v", err)
	}
	if _, err := config.LoadWith(write("0.0.0.0:8080"), none); err == nil {
		t.Error("dev mode on 0.0.0.0 accepted")
	}
	c, err := config.LoadWith(write("127.0.0.1:8080"), none)
	if err != nil {
		t.Fatal(err)
	}
	c.Database.DSN = filepath.Join(dir, "d.db")
	d, _ := db.Open("sqlite", c.Database.DSN, true)
	defer d.Close()
	st, _ := storage.NewFS(filepath.Join(dir, "o"))
	s, err := New(Options{Config: c, DB: d, Store: st, Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(s.Handler())
	defer ts.Close()
	jar, _ := cookiejar.New(nil)
	cl := &http.Client{Jar: jar}
	res, err := cl.Get(ts.URL + "/auth/login?return_to=/api/v1/me")
	if err != nil {
		t.Fatal(err)
	}
	var me map[string]any
	json.NewDecoder(res.Body).Decode(&me)
	res.Body.Close()
	if me["sub"] != "dev" || me["role"] != "admin" {
		t.Errorf("dev me %v", me)
	}
	req, _ := http.NewRequest("POST", ts.URL+"/api/v1/products", strings.NewReader(`{"slug":"devp"}`))
	req.Header.Set("Authorization", "Bearer dev")
	res, _ = http.DefaultClient.Do(req)
	if res.StatusCode != 201 {
		t.Errorf("dev bearer: %d", res.StatusCode)
	}
	// Review I3: DNS rebinding or a port forward brings a foreign Host; dev mode refuses it.
	for _, host := range []string{"attacker.example", "attacker.example:" + strings.Split(ts.URL, ":")[2], "localhost.attacker.example", "192.168.1.5:8080"} {
		for _, path := range []string{"/api/v1/products", "/auth/login", "/"} {
			req, _ = http.NewRequest("GET", ts.URL+path, nil)
			req.Host = host
			req.Header.Set("Authorization", "Bearer dev")
			res, _ = http.DefaultClient.Do(req)
			res.Body.Close()
			if res.StatusCode != http.StatusForbidden {
				t.Errorf("dev mode, Host %s %s: %d", host, path, res.StatusCode)
			}
		}
	}
	for _, host := range []string{"localhost:8080", "[::1]:8080", "127.0.0.1"} {
		req, _ = http.NewRequest("GET", ts.URL+"/api/v1/me", nil)
		req.Host = host
		req.Header.Set("Authorization", "Bearer dev")
		res, _ = http.DefaultClient.Do(req)
		res.Body.Close()
		if res.StatusCode != 200 {
			t.Errorf("dev mode, Host %s: %d", host, res.StatusCode)
		}
	}
}

func TestParseRange(t *testing.T) {
	cases := []struct {
		h          string
		start, n   int64
		whole, bad bool
	}{
		{h: "", whole: true},
		{h: "bytes=0-9", start: 0, n: 10},
		{h: "bytes=5-", start: 5, n: 95},
		{h: "bytes=90-200", start: 90, n: 10},
		{h: "bytes=-10", start: 90, n: 10},
		{h: "bytes=-500", start: 0, n: 100},
		{h: "bytes=100-", bad: true},
		{h: "bytes=-0", bad: true},
		{h: "bytes=0-1,5-6", whole: true},
		{h: "items=0-1", whole: true},
		{h: "bytes=5-2", whole: true},
		{h: "bytes=x-", whole: true},
	}
	for _, c := range cases {
		r, err := parseRange(c.h, 100)
		switch {
		case c.bad:
			if err != errUnsatisfiable {
				t.Errorf("%q: %v %v", c.h, r, err)
			}
		case c.whole:
			if r != nil || err != nil {
				t.Errorf("%q: %v %v", c.h, r, err)
			}
		default:
			if err != nil || r == nil || r.Start != c.start || r.Length != c.n {
				t.Errorf("%q: %+v %v", c.h, r, err)
			}
		}
	}
}
