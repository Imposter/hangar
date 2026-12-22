// SPDX-License-Identifier: MIT

package manifest

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"
	"unicode/utf8"
)

func sample() Manifest {
	return Manifest{
		Product: "acme-thermostat", Channel: "stable", Platform: "esp32s3", Version: "0.2.0",
		URL: "https://u.example.com/v1/artifacts/ab/fw.bin", Name: "fw.bin", ContentType: "application/octet-stream",
		Size: 1512731, SHA256: "ab", Requires: map[string]string{"hw": ">=B"}, ReleasedAt: "2026-12-22T15:04:05Z",
	}
}

func TestEncodeCanonical(t *testing.T) {
	b, err := Encode(sample(), nil)
	if err != nil {
		t.Fatal(err)
	}
	want := `{"channel":"stable","content_type":"application/octet-stream","name":"fw.bin","platform":"esp32s3","product":"acme-thermostat","released_at":"2026-12-22T15:04:05Z","requires":{"hw":">=B"},"sha256":"ab","size":1512731,"url":"https://u.example.com/v1/artifacts/ab/fw.bin","version":"0.2.0"}`
	if string(b) != want {
		t.Errorf("got  %s\nwant %s", b, want)
	}
	if strings.Contains(string(b), "sig") || strings.Contains(string(b), "notes") {
		t.Error("omitted fields present")
	}
}

func TestSignVerify(t *testing.T) {
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	s := NewSigner(priv, "2026-12")
	body, err := Encode(sample(), s)
	if err != nil {
		t.Fatal(err)
	}
	if err := Verify(body, pub); err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	json.Unmarshal(body, &m)
	if m["kid"] != "2026-12" {
		t.Errorf("kid %v", m["kid"])
	}
	// The signature covers the canonical form without sig and kid, so it can be checked
	// from scratch the way the spec describes.
	c, _ := Canonical(sample())
	sig, _ := base64.RawURLEncoding.DecodeString(m["sig"].(string))
	if !ed25519.Verify(pub, c, sig) {
		t.Error("signature is not over the canonical form")
	}
	tampered := strings.Replace(string(body), `"0.2.0"`, `"0.2.1"`, 1)
	if err := Verify([]byte(tampered), pub); err == nil {
		t.Error("tampered manifest verified")
	}
	other, _, _ := ed25519.GenerateKey(rand.Reader)
	if err := Verify(body, other); err == nil {
		t.Error("wrong key verified")
	}
	pemKey, _ := EncodePrivateKey(priv)
	if !strings.Contains(string(pemKey), "PRIVATE KEY") {
		t.Error("pem")
	}
	if NewSigner(priv, "").Kid != DefaultKid(pub) || len(DefaultKid(pub)) != 11 {
		t.Error("default kid")
	}
	if s.JWK().Alg != "Ed25519" || s.JWK().X != base64.RawURLEncoding.EncodeToString(pub) {
		t.Error("jwk")
	}
}

func TestETag(t *testing.T) {
	a, b := ETag([]byte("a")), ETag([]byte("b"))
	if a == b || a[0] != '"' || len(a) != 34 {
		t.Errorf("%s %s", a, b)
	}
}

func TestSummary(t *testing.T) {
	md := "# Release 0.2.0\n\n**Fixes** the [sensor](https://x) drift.\n\n- item `one`\n- item two\n\n```\ncode\n```\n<b>html</b> ![img](x.png)"
	got := Summary(md, 280)
	want := "Release 0.2.0 Fixes the sensor drift. item one item two code html img"
	if got != want {
		t.Errorf("got  %q\nwant %q", got, want)
	}
	long := strings.Repeat("word ", 100)
	s := Summary(long, 280)
	if utf8.RuneCountInString(s) > 280 || !strings.HasSuffix(s, "…") {
		t.Errorf("long: %d %q", utf8.RuneCountInString(s), s[len(s)-10:])
	}
	if Summary("", 280) != "" {
		t.Error("empty")
	}
}
