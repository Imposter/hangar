// SPDX-License-Identifier: MIT

package auth

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/Imposter/hangar/internal/auth/oidctest"
	"github.com/Imposter/hangar/internal/claimpath"
	"github.com/go-jose/go-jose/v4"
)

func newValidator(op *oidctest.Server) *Validator {
	p := &Provider{Issuer: op.URL, Client: http.DefaultClient}
	return &Validator{
		Issuer: op.URL, Audience: op.Audience, TokenTypes: []string{"at+jwt"},
		Algorithms: []string{"RS256", "ES256", "EdDSA"}, Leeway: 30 * time.Second,
		Keys: &JWKS{URL: p.JWKSURL, Client: http.DefaultClient, MinInterval: time.Hour},
	}
}

func TestValidator(t *testing.T) {
	op := oidctest.New()
	defer op.Close()
	v := newValidator(op)
	ctx := context.Background()
	now := time.Now()
	base := func() map[string]any {
		return map[string]any{"iss": op.URL, "aud": op.Audience, "sub": "ci", "exp": now.Add(time.Hour).Unix(), "iat": now.Unix()}
	}
	with := func(k string, val any) map[string]any {
		c := base()
		if val == nil {
			delete(c, k)
		} else {
			c[k] = val
		}
		return c
	}
	good := []struct{ name, tok string }{
		{"RS256", op.Mint(base(), "RS256", "at+jwt", "rsa")},
		{"ES256", op.Mint(base(), "ES256", "at+jwt", "ec")},
		{"typ with application/ prefix", op.Mint(base(), "RS256", "application/at+jwt", "rsa")},
		{"aud list", op.Mint(with("aud", []string{"other", op.Audience}), "RS256", "at+jwt", "rsa")},
		{"exp within leeway", op.Mint(with("exp", now.Add(-10*time.Second).Unix()), "RS256", "at+jwt", "rsa")},
		{"no kid", op.Mint(base(), "ES256", "at+jwt", "")},
	}
	for _, c := range good {
		if _, err := v.Validate(ctx, c.tok); err != nil {
			t.Errorf("%s: %v", c.name, err)
		}
	}
	other, _ := rsa.GenerateKey(rand.Reader, 2048)
	forged := func() string {
		sig, _ := jose.NewSigner(jose.SigningKey{Algorithm: "RS256", Key: other}, (&jose.SignerOptions{}).WithType("at+jwt").WithHeader("kid", "rsa"))
		b, _ := json.Marshal(base())
		o, _ := sig.Sign(b)
		s, _ := o.CompactSerialize()
		return s
	}()
	bad := []struct{ name, tok, want string }{
		{"HS256", op.Mint(base(), "HS256", "at+jwt", "rsa"), "unexpected signature algorithm"},
		{"PS256 not on allowlist", op.Mint(base(), "PS256", "at+jwt", "rsa"), "unexpected signature algorithm"},
		{"typ JWT", op.Mint(base(), "RS256", "JWT", "rsa"), "typ"},
		{"no typ", op.Mint(base(), "RS256", "", "rsa"), "typ"},
		{"wrong aud", op.Mint(with("aud", "https://elsewhere"), "RS256", "at+jwt", "rsa"), "aud"},
		{"no aud", op.Mint(with("aud", nil), "RS256", "at+jwt", "rsa"), "aud"},
		{"wrong iss", op.Mint(with("iss", op.URL+"/"), "RS256", "at+jwt", "rsa"), "iss"},
		{"expired", op.Mint(with("exp", now.Add(-time.Minute).Unix()), "RS256", "at+jwt", "rsa"), "expired"},
		{"no exp", op.Mint(with("exp", nil), "RS256", "at+jwt", "rsa"), "exp"},
		{"not yet valid", op.Mint(with("nbf", now.Add(time.Minute).Unix()), "RS256", "at+jwt", "rsa"), "not valid yet"},
		{"forged", forged, "signature"},
		{"ES256 token claiming the RSA kid", op.Mint(base(), "ES256", "at+jwt", "rsa"), "signature"},
		{"garbage", "a.b.c", "invalid"},
	}
	for _, c := range bad {
		_, err := v.Validate(ctx, c.tok)
		if err == nil || !errors.Is(err, ErrInvalidToken) || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v (want %q)", c.name, err, c.want)
		}
	}
}

func TestJWKSRefetch(t *testing.T) {
	op := oidctest.New()
	defer op.Close()
	v := newValidator(op)
	v.Keys.MinInterval = 0
	ctx := context.Background()
	tok := op.AccessToken(map[string]any{"sub": "x"})
	for i := 0; i < 3; i++ {
		if _, err := v.Validate(ctx, tok); err != nil {
			t.Fatal(err)
		}
	}
	if op.JWKSHits != 1 {
		t.Errorf("known kid refetched: %d fetches", op.JWKSHits)
	}
	// An unknown kid refetches, but no more often than MinInterval.
	v.Keys.MinInterval = time.Hour
	unknown := op.Mint(map[string]any{"iss": op.URL, "aud": op.Audience, "sub": "x", "exp": time.Now().Add(time.Hour).Unix()}, "RS256", "at+jwt", "rotated")
	v.Keys.tried = time.Time{}
	v.Validate(ctx, unknown)
	v.Validate(ctx, unknown)
	if op.JWKSHits != 2 {
		t.Errorf("unknown kid: %d fetches, want 2", op.JWKSHits)
	}
}

func TestBearer(t *testing.T) {
	op := oidctest.New()
	defer op.Close()
	p := &Provider{Issuer: op.URL, Client: http.DefaultClient}
	path, _ := claimpath.Parse(`resource_access["https://updates.example.com"].roles`)
	b := &Bearer{
		Validator:    newValidator(op),
		Introspector: &Introspector{Endpoint: p.IntrospectionURL, ClientID: op.ClientID, ClientSecret: op.ClientSecret, Issuer: op.URL, Audience: op.Audience, Client: http.DefaultClient},
		RolesPath:    path,
	}
	ctx := context.Background()
	pr, err := b.Authenticate(ctx, op.AccessToken(map[string]any{
		"sub": "ci", "scope": "hangar.publish openid",
		"resource_access": map[string]any{"https://updates.example.com": map[string]any{"roles": []string{"hangar:publisher"}}},
	}))
	if err != nil {
		t.Fatal(err)
	}
	if pr.Sub != "ci" || !pr.RolesPresent || pr.Roles[0] != "hangar:publisher" || pr.Scopes[0] != "hangar.publish" || pr.Via != "bearer" {
		t.Errorf("%+v", pr)
	}
	// A client-credentials token is a service client; a user's token from that client isn't.
	if pr, err = b.Authenticate(ctx, op.AccessToken(map[string]any{"sub": "hangar-ci", "client_id": "hangar-ci", "scope": "hangar.publish"})); err != nil || pr.ServiceClient != "hangar-ci" {
		t.Errorf("service client %+v %v", pr, err)
	}
	if pr, err = b.Authenticate(ctx, op.AccessToken(map[string]any{"sub": "user-9", "client_id": "hangar-ci", "scope": "hangar.publish"})); err != nil || pr.ServiceClient != "" {
		t.Errorf("user token as service client %+v %v", pr, err)
	}
	opaque := op.Opaque(map[string]any{"sub": "svc", "iss": op.URL, "aud": op.Audience, "scope": "hangar.read", "exp": float64(time.Now().Add(time.Hour).Unix())})
	pr, err = b.Authenticate(ctx, opaque)
	if err != nil || pr.Sub != "svc" || pr.RolesPresent {
		t.Fatalf("introspected %+v %v", pr, err)
	}
	if _, err := b.Authenticate(ctx, "not-a-known-token"); !errors.Is(err, ErrInvalidToken) {
		t.Errorf("inactive: %v", err)
	}
	wrongAud := op.Opaque(map[string]any{"sub": "svc", "aud": "other"})
	if _, err := b.Authenticate(ctx, wrongAud); !errors.Is(err, ErrInvalidToken) {
		t.Errorf("introspected wrong aud: %v", err)
	}
	b.Introspector = nil
	if _, err := b.Authenticate(ctx, opaque); !errors.Is(err, ErrInvalidToken) {
		t.Errorf("opaque without introspection: %v", err)
	}
}
