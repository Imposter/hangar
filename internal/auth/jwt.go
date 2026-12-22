// SPDX-License-Identifier: MIT

package auth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/go-jose/go-jose/v4"
	"github.com/go-jose/go-jose/v4/jwt"
)

// ErrInvalidToken is a bearer token that doesn't validate. The wrapped message says why.
var ErrInvalidToken = errors.New("invalid token")

func invalidToken(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrInvalidToken, fmt.Sprintf(format, args...))
}

// JWKS is a provider's key set, fetched from its jwks_uri, refetched when a token names a
// kid it doesn't have (at most once per MinInterval) and when older than MaxAge.
type JWKS struct {
	URL         func(ctx context.Context) (string, error)
	Client      *http.Client
	MinInterval time.Duration
	MaxAge      time.Duration

	mu      sync.Mutex
	keys    jose.JSONWebKeySet
	fetched time.Time
	tried   time.Time
}

func (j *JWKS) fetch(ctx context.Context) error {
	u, err := j.URL(ctx)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	resp, err := j.Client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("jwks: %s answered %s", u, resp.Status)
	}
	var set jose.JSONWebKeySet
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&set); err != nil {
		return fmt.Errorf("jwks: %w", err)
	}
	j.keys, j.fetched = set, time.Now()
	return nil
}

// Keys returns the keys for kid (all keys when kid is ""), refetching as needed.
func (j *JWKS) Keys(ctx context.Context, kid string) ([]jose.JSONWebKey, error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	find := func() []jose.JSONWebKey {
		if kid == "" {
			return j.keys.Keys
		}
		return j.keys.Key(kid)
	}
	ks := find()
	stale := j.MaxAge > 0 && !j.fetched.IsZero() && time.Since(j.fetched) > j.MaxAge
	if (len(ks) == 0 || stale) && (j.tried.IsZero() || time.Since(j.tried) >= j.MinInterval) {
		j.tried = time.Now()
		if err := j.fetch(ctx); err != nil && len(j.keys.Keys) == 0 {
			return nil, err
		}
	}
	return find(), nil
}

// Validator checks JWT access tokens the way an OAuth resource server should (spec
// section 5): typ, an asymmetric alg from the allowlist, the signature against the JWKS,
// iss, aud, exp and nbf with leeway.
type Validator struct {
	Issuer     string
	Audience   string
	TokenTypes []string
	Algorithms []string
	Keys       *JWKS
	Leeway     time.Duration
	Now        func() time.Time
}

func (v *Validator) now() time.Time {
	if v.Now != nil {
		return v.Now()
	}
	return time.Now()
}

// LooksLikeJWT reports whether a token has the three parts of a JWS compact serialization.
func LooksLikeJWT(token string) bool { return strings.Count(token, ".") == 2 }

func typMatches(got string, want []string) bool {
	g := strings.ToLower(strings.TrimPrefix(strings.ToLower(got), "application/"))
	for _, w := range want {
		if g == strings.ToLower(strings.TrimPrefix(strings.ToLower(w), "application/")) {
			return true
		}
	}
	return false
}

// Validate checks a token and returns its claims.
func (v *Validator) Validate(ctx context.Context, token string) (map[string]any, error) {
	algs := make([]jose.SignatureAlgorithm, 0, len(v.Algorithms))
	for _, a := range v.Algorithms {
		algs = append(algs, jose.SignatureAlgorithm(a))
	}
	tok, err := jwt.ParseSigned(token, algs)
	if err != nil {
		return nil, invalidToken("%v", err)
	}
	if len(tok.Headers) != 1 {
		return nil, invalidToken("want one signature")
	}
	h := tok.Headers[0]
	if !slices.Contains(v.Algorithms, h.Algorithm) {
		return nil, invalidToken("alg %s is not allowed", h.Algorithm)
	}
	typ, _ := h.ExtraHeaders[jose.HeaderType].(string)
	if !typMatches(typ, v.TokenTypes) {
		return nil, invalidToken("typ %q is not an access token type (want %s)", typ, strings.Join(v.TokenTypes, ", "))
	}
	keys, err := v.Keys.Keys(ctx, h.KeyID)
	if err != nil {
		return nil, fmt.Errorf("fetching the issuer's keys: %w", err)
	}
	var claims map[string]any
	var std jwt.Claims
	verified := false
	for _, k := range keys {
		if k.Use != "" && k.Use != "sig" {
			continue
		}
		if k.Algorithm != "" && k.Algorithm != h.Algorithm {
			continue
		}
		if err := tok.Claims(k.Key, &claims, &std); err == nil {
			verified = true
			break
		}
	}
	if !verified {
		return nil, invalidToken("signature does not verify against the issuer's keys")
	}
	if std.Issuer != v.Issuer {
		return nil, invalidToken("iss %q is not %q", std.Issuer, v.Issuer)
	}
	if !slices.Contains([]string(std.Audience), v.Audience) {
		return nil, invalidToken("aud does not contain %q", v.Audience)
	}
	if std.Expiry == nil {
		return nil, invalidToken("no exp")
	}
	if err := std.ValidateWithLeeway(jwt.Expected{Time: v.now()}, v.Leeway); err != nil {
		return nil, invalidToken("%v", err)
	}
	return claims, nil
}

// Introspector checks opaque tokens with RFC 7662 token introspection.
type Introspector struct {
	Endpoint     func(ctx context.Context) (string, error)
	ClientID     string
	ClientSecret string
	Issuer       string
	Audience     string
	Client       *http.Client
	Now          func() time.Time
}

// Introspect asks the provider about a token and returns its claims if it is active.
func (in *Introspector) Introspect(ctx context.Context, token string) (map[string]any, error) {
	ep, err := in.Endpoint(ctx)
	if err != nil {
		return nil, err
	}
	body := "token=" + urlEscape(token) + "&token_type_hint=access_token"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, ep, strings.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	req.SetBasicAuth(urlEscape(in.ClientID), urlEscape(in.ClientSecret))
	resp, err := in.Client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("introspection: %s", resp.Status)
	}
	var claims map[string]any
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&claims); err != nil {
		return nil, fmt.Errorf("introspection: %w", err)
	}
	if active, _ := claims["active"].(bool); !active {
		return nil, invalidToken("token is not active")
	}
	if iss, ok := claims["iss"].(string); ok && iss != in.Issuer && in.Issuer != "" {
		return nil, invalidToken("iss %q is not %q", iss, in.Issuer)
	}
	if aud, ok := claims["aud"]; ok && in.Audience != "" && !audContains(aud, in.Audience) {
		return nil, invalidToken("aud does not contain %q", in.Audience)
	}
	if exp, ok := claims["exp"].(float64); ok {
		now := time.Now
		if in.Now != nil {
			now = in.Now
		}
		if now().Unix() > int64(exp)+30 {
			return nil, invalidToken("token expired")
		}
	}
	return claims, nil
}

func audContains(aud any, want string) bool {
	switch a := aud.(type) {
	case string:
		return a == want
	case []any:
		for _, x := range a {
			if s, _ := x.(string); s == want {
				return true
			}
		}
	}
	return false
}

// urlEscape is form encoding, which RFC 6749 section 2.3.1 also uses for Basic credentials.
func urlEscape(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-' || c == '.' || c == '_' || c == '~' {
			b.WriteByte(c)
		} else {
			fmt.Fprintf(&b, "%%%02X", c)
		}
	}
	return b.String()
}

// ScopesOf reads a token's scopes: "scope" (space-separated) or "scp" (a list).
func ScopesOf(claims map[string]any) []string {
	if s, ok := claims["scope"].(string); ok {
		return strings.Fields(s)
	}
	if l, ok := claims["scp"].([]any); ok {
		var out []string
		for _, x := range l {
			if s, ok := x.(string); ok {
				out = append(out, s)
			}
		}
		return out
	}
	return nil
}
