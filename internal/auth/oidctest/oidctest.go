// SPDX-License-Identifier: MIT

// Package oidctest is a fake OpenID Connect provider for tests: discovery, JWKS (an RSA
// and an EC key), the authorization endpoint (which signs the configured user in at once),
// the token endpoint (authorization code with PKCE, and client credentials), userinfo,
// introspection and end_session.
package oidctest

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/go-jose/go-jose/v4"
)

// Server is a running fake provider.
type Server struct {
	*httptest.Server
	ClientID, ClientSecret string
	// User is the claims of whoever signs in (sub, name, email, roles...).
	User map[string]any
	// Audience is the aud of access tokens.
	Audience string
	// IDTokenRoles puts the user's roles in the ID token (else only in userinfo).
	IDTokenRoles bool

	RSA *rsa.PrivateKey
	EC  *ecdsa.PrivateKey

	mu     sync.Mutex
	codes  map[string]code
	opaque map[string]map[string]any
	// JWKSHits counts JWKS fetches.
	JWKSHits int
}

type code struct {
	challenge, nonce, redirect string
}

// New starts a provider.
func New() *Server {
	s := &Server{ClientID: "hangar", ClientSecret: "secret", codes: map[string]code{}, opaque: map[string]map[string]any{}, IDTokenRoles: true}
	s.RSA, _ = rsa.GenerateKey(rand.Reader, 2048)
	s.EC, _ = ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	mux := http.NewServeMux()
	s.Server = httptest.NewServer(mux)
	s.User = map[string]any{"sub": "user-1", "name": "Ada Lovelace", "email": "ada@example.com", "roles": []string{"hangar:admin"}}
	s.Audience = "https://updates.example.com"
	mux.HandleFunc("GET /.well-known/openid-configuration", s.discovery)
	mux.HandleFunc("GET /jwks", s.jwks)
	mux.HandleFunc("GET /authorize", s.authorize)
	mux.HandleFunc("POST /token", s.token)
	mux.HandleFunc("GET /userinfo", s.userinfo)
	mux.HandleFunc("POST /introspect", s.introspect)
	mux.HandleFunc("GET /logout", func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("logged out")) })
	return s
}

func (s *Server) discovery(w http.ResponseWriter, r *http.Request) {
	u := s.URL
	writeJSON(w, map[string]any{
		"issuer": u, "authorization_endpoint": u + "/authorize", "token_endpoint": u + "/token",
		"userinfo_endpoint": u + "/userinfo", "jwks_uri": u + "/jwks", "introspection_endpoint": u + "/introspect",
		"end_session_endpoint": u + "/logout", "response_types_supported": []string{"code"},
		"subject_types_supported": []string{"public"}, "id_token_signing_alg_values_supported": []string{"RS256", "ES256"},
	})
}

func (s *Server) jwks(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	s.JWKSHits++
	s.mu.Unlock()
	writeJSON(w, jose.JSONWebKeySet{Keys: []jose.JSONWebKey{
		{Key: s.RSA.Public(), KeyID: "rsa", Algorithm: "RS256", Use: "sig"},
		{Key: s.EC.Public(), KeyID: "ec", Algorithm: "ES256", Use: "sig"},
	}})
}

func (s *Server) authorize(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	if q.Get("client_id") != s.ClientID || q.Get("response_type") != "code" || q.Get("code_challenge_method") != "S256" || q.Get("code_challenge") == "" {
		http.Error(w, "bad authorization request", http.StatusBadRequest)
		return
	}
	c := randString()
	s.mu.Lock()
	s.codes[c] = code{challenge: q.Get("code_challenge"), nonce: q.Get("nonce"), redirect: q.Get("redirect_uri")}
	s.mu.Unlock()
	to, _ := url.Parse(q.Get("redirect_uri"))
	rq := to.Query()
	rq.Set("code", c)
	rq.Set("state", q.Get("state"))
	to.RawQuery = rq.Encode()
	http.Redirect(w, r, to.String(), http.StatusFound)
}

func (s *Server) clientOK(r *http.Request) bool {
	id, secret, ok := r.BasicAuth()
	if !ok {
		id, secret = r.PostForm.Get("client_id"), r.PostForm.Get("client_secret")
	}
	id, _ = url.QueryUnescape(id)
	secret, _ = url.QueryUnescape(secret)
	return id == s.ClientID && secret == s.ClientSecret
}

func (s *Server) token(w http.ResponseWriter, r *http.Request) {
	r.ParseForm()
	if !s.clientOK(r) {
		w.WriteHeader(http.StatusUnauthorized)
		writeJSON(w, map[string]string{"error": "invalid_client"})
		return
	}
	now := time.Now()
	switch r.PostForm.Get("grant_type") {
	case "authorization_code":
		s.mu.Lock()
		c, ok := s.codes[r.PostForm.Get("code")]
		delete(s.codes, r.PostForm.Get("code"))
		s.mu.Unlock()
		sum := sha256.Sum256([]byte(r.PostForm.Get("code_verifier")))
		if !ok || base64.RawURLEncoding.EncodeToString(sum[:]) != c.challenge || r.PostForm.Get("redirect_uri") != c.redirect {
			w.WriteHeader(http.StatusBadRequest)
			writeJSON(w, map[string]string{"error": "invalid_grant"})
			return
		}
		id := maps.Clone(s.User)
		if !s.IDTokenRoles {
			delete(id, "roles")
		}
		id["iss"], id["aud"], id["nonce"], id["iat"], id["exp"] = s.URL, s.ClientID, c.nonce, now.Unix(), now.Add(time.Hour).Unix()
		writeJSON(w, map[string]any{
			"access_token": s.AccessToken(map[string]any{"sub": s.User["sub"]}),
			"id_token":     s.Mint(id, "RS256", "JWT", "rsa"), "token_type": "Bearer", "expires_in": 3600,
		})
	case "client_credentials":
		writeJSON(w, map[string]any{"access_token": s.AccessToken(map[string]any{"sub": s.ClientID, "client_id": s.ClientID, "scope": r.PostForm.Get("scope")}), "token_type": "Bearer", "expires_in": 3600})
	default:
		w.WriteHeader(http.StatusBadRequest)
		writeJSON(w, map[string]string{"error": "unsupported_grant_type"})
	}
}

func (s *Server) userinfo(w http.ResponseWriter, r *http.Request) {
	if !strings.HasPrefix(r.Header.Get("Authorization"), "Bearer ") {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	writeJSON(w, s.User)
}

func (s *Server) introspect(w http.ResponseWriter, r *http.Request) {
	r.ParseForm()
	if !s.clientOK(r) {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	s.mu.Lock()
	c, ok := s.opaque[r.PostForm.Get("token")]
	s.mu.Unlock()
	if !ok {
		writeJSON(w, map[string]any{"active": false})
		return
	}
	out := maps.Clone(c)
	out["active"] = true
	writeJSON(w, out)
}

// Opaque registers an opaque token that introspection answers for.
func (s *Server) Opaque(claims map[string]any) string {
	t := randString()
	s.mu.Lock()
	s.opaque[t] = claims
	s.mu.Unlock()
	return t
}

// AccessToken mints an RS256 at+jwt for the audience, valid for an hour, with claims
// added to iss, aud, iat and exp.
func (s *Server) AccessToken(claims map[string]any) string {
	now := time.Now()
	c := map[string]any{"iss": s.URL, "aud": s.Audience, "iat": now.Unix(), "exp": now.Add(time.Hour).Unix()}
	maps.Copy(c, claims)
	return s.Mint(c, "RS256", "at+jwt", "rsa")
}

// Mint signs claims as a JWT with the RSA key (RS*, PS*), the EC key (ES256) or a shared
// secret (HS*, to test that it is refused).
func (s *Server) Mint(claims map[string]any, alg, typ, kid string) string {
	var key any = s.RSA
	switch {
	case strings.HasPrefix(alg, "ES"):
		key = s.EC
	case strings.HasPrefix(alg, "HS"):
		key = []byte("a shared secret that is long enough for HS256")
	}
	opts := (&jose.SignerOptions{}).WithHeader(jose.HeaderKey("kid"), kid)
	if typ != "" {
		opts = opts.WithType(jose.ContentType(typ))
	}
	sig, err := jose.NewSigner(jose.SigningKey{Algorithm: jose.SignatureAlgorithm(alg), Key: key}, opts)
	if err != nil {
		panic(err)
	}
	b, _ := json.Marshal(claims)
	obj, err := sig.Sign(b)
	if err != nil {
		panic(err)
	}
	out, _ := obj.CompactSerialize()
	return out
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(v)
}

func randString() string {
	b := make([]byte, 18)
	rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}
