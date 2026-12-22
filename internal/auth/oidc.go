// SPDX-License-Identifier: MIT

package auth

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/Imposter/hangar/internal/claimpath"
	"github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"
)

// Metadata is the part of the provider's discovery document Hangar uses.
type Metadata struct {
	Issuer                string `json:"issuer"`
	JWKSURI               string `json:"jwks_uri"`
	IntrospectionEndpoint string `json:"introspection_endpoint"`
	EndSessionEndpoint    string `json:"end_session_endpoint"`
}

// Provider is an OIDC provider, discovered on first use and again after a failure (at
// most every RetryInterval), so Hangar starts while its provider is down.
type Provider struct {
	Issuer        string
	Client        *http.Client
	RetryInterval time.Duration

	mu    sync.Mutex
	p     *oidc.Provider
	meta  Metadata
	tried time.Time
	err   error
}

func (p *Provider) ctx(ctx context.Context) context.Context {
	if p.Client != nil {
		return oidc.ClientContext(ctx, p.Client)
	}
	return ctx
}

// Get returns the discovered provider.
func (p *Provider) Get(ctx context.Context) (*oidc.Provider, *Metadata, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.p != nil {
		return p.p, &p.meta, nil
	}
	if !p.tried.IsZero() && time.Since(p.tried) < p.RetryInterval {
		return nil, nil, p.err
	}
	p.tried = time.Now()
	op, err := oidc.NewProvider(p.ctx(ctx), p.Issuer)
	if err != nil {
		p.err = fmt.Errorf("OIDC discovery for %s: %w", p.Issuer, err)
		return nil, nil, p.err
	}
	var m Metadata
	if err := op.Claims(&m); err != nil {
		p.err = err
		return nil, nil, err
	}
	p.p, p.meta, p.err = op, m, nil
	return op, &p.meta, nil
}

// JWKSURL is the provider's jwks_uri.
func (p *Provider) JWKSURL(ctx context.Context) (string, error) {
	_, m, err := p.Get(ctx)
	if err != nil {
		return "", err
	}
	if m.JWKSURI == "" {
		return "", errors.New("the provider publishes no jwks_uri")
	}
	return m.JWKSURI, nil
}

// IntrospectionURL is the provider's introspection_endpoint.
func (p *Provider) IntrospectionURL(ctx context.Context) (string, error) {
	_, m, err := p.Get(ctx)
	if err != nil {
		return "", err
	}
	if m.IntrospectionEndpoint == "" {
		return "", errors.New("the provider publishes no introspection_endpoint")
	}
	return m.IntrospectionEndpoint, nil
}

// RP is Hangar as a confidential OIDC client using the authorization code flow with PKCE.
type RP struct {
	Provider     *Provider
	ClientID     string
	ClientSecret string
	RedirectURL  string
	Scopes       []string
	RolesPath    claimpath.Path
}

func (rp *RP) oauth(op *oidc.Provider) *oauth2.Config {
	return &oauth2.Config{ClientID: rp.ClientID, ClientSecret: rp.ClientSecret, RedirectURL: rp.RedirectURL, Scopes: rp.Scopes, Endpoint: op.Endpoint()}
}

// AuthURL is where to send the browser to sign in.
func (rp *RP) AuthURL(ctx context.Context, state, nonce, verifier string) (string, error) {
	op, _, err := rp.Provider.Get(ctx)
	if err != nil {
		return "", err
	}
	return rp.oauth(op).AuthCodeURL(state, oidc.Nonce(nonce), oauth2.S256ChallengeOption(verifier)), nil
}

// Login is a completed sign-in.
type Login struct {
	Sub, Name, Email string
	Roles            []string
	IDToken          string
}

// Exchange redeems the code, validates the ID token and its nonce, and reads the user's
// roles: from the ID token, else from userinfo, else from the access token if it is a JWT.
// The access token came straight from the token endpoint over TLS, so its payload is read
// without checking its signature.
func (rp *RP) Exchange(ctx context.Context, code, verifier, nonce string) (*Login, error) {
	op, _, err := rp.Provider.Get(ctx)
	if err != nil {
		return nil, err
	}
	octx := rp.Provider.ctx(ctx)
	tok, err := rp.oauth(op).Exchange(octx, code, oauth2.VerifierOption(verifier))
	if err != nil {
		return nil, fmt.Errorf("token exchange: %w", err)
	}
	raw, _ := tok.Extra("id_token").(string)
	if raw == "" {
		return nil, errors.New("the token response has no id_token")
	}
	idt, err := op.Verifier(&oidc.Config{ClientID: rp.ClientID}).Verify(octx, raw)
	if err != nil {
		return nil, fmt.Errorf("ID token: %w", err)
	}
	if idt.Nonce != nonce {
		return nil, errors.New("ID token: nonce mismatch")
	}
	var claims map[string]any
	if err := idt.Claims(&claims); err != nil {
		return nil, err
	}
	l := &Login{Sub: idt.Subject, IDToken: raw}
	l.Name, l.Email = displayName(claims), str(claims, "email")
	roles, ok := rp.RolesPath.Strings(claims)
	if !ok {
		if ui, err := op.UserInfo(octx, oauth2.StaticTokenSource(tok)); err == nil {
			var uc map[string]any
			if ui.Claims(&uc) == nil && uc["sub"] == idt.Subject {
				roles, ok = rp.RolesPath.Strings(uc)
				if l.Email == "" {
					l.Email = str(uc, "email")
				}
			}
		}
	}
	if !ok && LooksLikeJWT(tok.AccessToken) {
		if ac := unverifiedClaims(tok.AccessToken); ac != nil && ac["sub"] == idt.Subject {
			roles, _ = rp.RolesPath.Strings(ac)
		}
	}
	l.Roles = roles
	return l, nil
}

// EndSessionURL is the provider's logout URL for an ID token, or "" if it has none.
func (rp *RP) EndSessionURL(ctx context.Context, idToken, postLogout string) string {
	_, m, err := rp.Provider.Get(ctx)
	if err != nil || m.EndSessionEndpoint == "" {
		return ""
	}
	u, err := url.Parse(m.EndSessionEndpoint)
	if err != nil {
		return ""
	}
	q := u.Query()
	if idToken != "" {
		q.Set("id_token_hint", idToken)
	}
	q.Set("client_id", rp.ClientID)
	if postLogout != "" {
		q.Set("post_logout_redirect_uri", postLogout)
	}
	u.RawQuery = q.Encode()
	return u.String()
}

func unverifiedClaims(jwt string) map[string]any {
	parts := strings.Split(jwt, ".")
	if len(parts) != 3 {
		return nil
	}
	b, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return nil
	}
	var m map[string]any
	if json.Unmarshal(b, &m) != nil {
		return nil
	}
	return m
}

func str(m map[string]any, k string) string {
	s, _ := m[k].(string)
	return s
}

func displayName(c map[string]any) string {
	for _, k := range []string{"name", "preferred_username", "email", "sub", "client_id"} {
		if s := str(c, k); s != "" {
			return s
		}
	}
	return ""
}

// Bearer authenticates Authorization: Bearer tokens: JWTs with Validator, other tokens
// with Introspector when one is configured.
type Bearer struct {
	Validator    *Validator
	Introspector *Introspector
	RolesPath    claimpath.Path
}

// Authenticate validates a token and returns its principal.
func (b *Bearer) Authenticate(ctx context.Context, token string) (*Principal, error) {
	var claims map[string]any
	var err error
	switch {
	case LooksLikeJWT(token) && b.Validator != nil:
		claims, err = b.Validator.Validate(ctx, token)
	case b.Introspector != nil:
		claims, err = b.Introspector.Introspect(ctx, token)
	default:
		return nil, invalidToken("not a JWT, and introspection is not configured")
	}
	if err != nil {
		return nil, err
	}
	p := &Principal{Sub: str(claims, "sub"), Name: displayName(claims), Email: str(claims, "email"), Scopes: ScopesOf(claims), Via: "bearer"}
	if p.Sub == "" {
		p.Sub = str(claims, "client_id")
	}
	if p.Sub == "" {
		return nil, invalidToken("no sub")
	}
	p.Roles, p.RolesPresent = b.RolesPath.Strings(claims)
	// A token a client got for itself (client credentials): its sub is its client ID.
	if cid := str(claims, "client_id"); cid != "" && cid == p.Sub {
		p.ServiceClient = cid
	} else if azp := str(claims, "azp"); azp != "" && azp == p.Sub && str(claims, "client_id") == "" {
		p.ServiceClient = azp
	}
	return p, nil
}
