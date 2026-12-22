// SPDX-License-Identifier: MIT

package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func load(t *testing.T, yaml string, env map[string]string) (*Config, error) {
	t.Helper()
	dir := t.TempDir()
	p := filepath.Join(dir, "hangar.yaml")
	os.WriteFile(p, []byte(yaml), 0o600)
	os.WriteFile(filepath.Join(dir, "secret"), []byte("from-file\n"), 0o600)
	return LoadWith(p, func(k string) (string, bool) { v, ok := env[k]; return v, ok })
}

func TestDefaults(t *testing.T) {
	c, err := load(t, "public_url: https://u.example.com\n", nil)
	if err != nil {
		t.Fatal(err)
	}
	if c.Listen != ":8080" || c.Storage.Driver != "fs" || c.Limits.MaxUpload != 2<<30 || c.Limits.SinglePutMax != 95<<20 || c.Limits.PartSizeMax != 32<<20 || filepath.ToSlash(c.Storage.StagingDir) != "data/staging" || *c.Manifest.CacheMaxAge != 60 ||
		c.Auth.SessionTTL.D() != 12*time.Hour || c.Auth.TokenTypes[0] != "at+jwt" || *c.Limits.ClientRPSPerIP != 5 {
		t.Errorf("defaults %+v", c)
	}
}

func TestEnvAndFiles(t *testing.T) {
	yaml := `
public_url: https://u.example.com/
auth:
  issuer: https://auth.example.com
  client_id: hangar
  client_secret_file: secret
storage:
  driver: s3
  s3: {bucket: b, prefix: p}
limits: {max_upload: 10MiB}
`
	c, err := load(t, yaml, map[string]string{
		"HANGAR_STORAGE_S3_USE_PATH_STYLE": "true", "HANGAR_LIMITS_MAX_UPLOAD": "1GiB", "HANGAR_AUTH_SCOPES": "openid, roles",
		"HANGAR_MANIFEST_CACHE_MAX_AGE": "0", "HANGAR_AUTH_SESSION_TTL": "1h",
	})
	if err != nil {
		t.Fatal(err)
	}
	if c.Auth.ClientSecret != "from-file" || !c.Storage.S3.UsePathStyle || c.Limits.MaxUpload != 1<<30 || c.Storage.S3.Prefix != "p/" ||
		len(c.Auth.Scopes) != 2 || *c.Manifest.CacheMaxAge != 0 || c.Auth.SessionTTL.D() != time.Hour {
		t.Errorf("%+v", c)
	}
	if c.PublicURL != "https://u.example.com" || c.Auth.Audience != "https://u.example.com" || c.Auth.RedirectURL != "https://u.example.com/auth/callback" || c.Auth.ProviderName != "auth.example.com" {
		t.Errorf("derived %q %q %q", c.PublicURL, c.Auth.Audience, c.Auth.RedirectURL)
	}
	c, err = load(t, "", map[string]string{"HANGAR_AUTH_DEV_USER_SUB": "me", "HANGAR_LISTEN": "127.0.0.1:9000"})
	if err != nil || c.Auth.DevUser == nil || c.Auth.DevUser.Sub != "me" || c.Auth.DevUser.Roles[0] != "admin" {
		t.Errorf("dev user from env: %+v %v", c.Auth.DevUser, err)
	}
}

func TestInvalid(t *testing.T) {
	cases := map[string]string{
		"auth:\n  client_secret: x\n  client_secret_file: secret\n": "not both",
		"storage: {driver: s3}\n":                                   "bucket",
		"auth: {issuer: https://a, algorithms: [HS256]}\n":          "client_id",
		"auth: {roles_claim: 'a..b'}\n":                             "roles_claim",
		"manifest: {redirect_downloads: true}\n":                    "redirect_downloads",
		"unknown_key: 1\n":                                          "unknown_key",
		"limits: {max_upload: lots}\n":                              "invalid size",
		"limits: {part_size_max: 100MiB}\n":                         "part_size_max",
		"limits: {part_size_max: 1MiB}\n":                           "part_size_max",
		"limits: {single_put_max: 200MB}\n":                         "single_put_max",
		"limits: {upload_ttl: 1s}\n":                                "upload_ttl",
		"auth: {dev_user: {sub: x}}\n":                              "loopback",
		"auth: {issuer: https://a, client_id: c, algorithms: [none]}\npublic_url: https://u\n": "asymmetric",
	}
	for yaml, want := range cases {
		if _, err := load(t, yaml, nil); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: %v, want %q", yaml, err, want)
		}
	}
}

// Review I6: absolute URLs always come from public_url.
func TestPublicURL(t *testing.T) {
	if _, err := load(t, "", nil); err == nil || !strings.Contains(err.Error(), "public_url: required") {
		t.Errorf("no public_url on :8080: %v", err)
	}
	c, err := load(t, "listen: 127.0.0.1:9000\n", nil)
	if err != nil || c.PublicURL != "http://127.0.0.1:9000" {
		t.Errorf("loopback default %q %v", c.PublicURL, err)
	}
	for host, ok := range map[string]bool{"localhost:8080": true, "127.0.0.1": true, "[::1]:9": true, "127.0.0.2:80": true, "LOCALHOST": true,
		"attacker.example:8080": false, "localhost.attacker.example": false, "192.168.1.2:8080": false, "": false} {
		if IsLoopbackHost(host) != ok {
			t.Errorf("IsLoopbackHost(%q) != %v", host, ok)
		}
	}
}

func TestServiceClients(t *testing.T) {
	c, err := load(t, "public_url: https://u\n", map[string]string{"HANGAR_AUTH_SERVICE_CLIENTS": "hangar-ci=publisher, reader=viewer"})
	if err != nil || c.Auth.ServiceClients["hangar-ci"] != "publisher" || c.Auth.ServiceClients["reader"] != "viewer" {
		t.Errorf("%v %v", c.Auth.ServiceClients, err)
	}
	if _, err := load(t, "public_url: https://u\nauth: {service_clients: {ci: owner}}\n", nil); err == nil {
		t.Error("bad level accepted")
	}
}

func TestByteSize(t *testing.T) {
	for in, want := range map[string]ByteSize{"64MiB": 64 << 20, "1024": 1024, "10MB": 10e6, "1.5KiB": 1536, "2G": 2 << 30} {
		if got, err := ParseByteSize(in); err != nil || got != want {
			t.Errorf("%s: %d %v", in, got, err)
		}
	}
}

func TestExampleConfig(t *testing.T) {
	for _, p := range []string{"../../hangar.example.yaml", "../../examples/hangar.compose.yaml"} {
		if _, err := LoadWith(p, func(string) (string, bool) { return "", false }); err != nil {
			t.Errorf("%s: %v", p, err)
		}
	}
}
