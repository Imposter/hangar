// SPDX-License-Identifier: MIT

package server

import (
	"crypto/subtle"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/Imposter/hangar/internal/auth"
	"github.com/Imposter/hangar/internal/db"
	"golang.org/x/oauth2"
)

const sessionCookie = "hangar_session"

// apiHandler is a publisher API handler, called with an authorized principal.
type apiHandler func(w http.ResponseWriter, r *http.Request, p *auth.Principal)

func (s *Server) devMode() bool { return s.cfg.Auth.DevUser != nil }

// devPrincipal is the configured development user. Its roles may be level names.
func (s *Server) devPrincipal() *auth.Principal {
	u := s.cfg.Auth.DevUser
	roles := make([]string, 0, len(u.Roles))
	for _, r := range u.Roles {
		switch r {
		case "viewer":
			r = s.cfg.Auth.Roles.Viewer
		case "publisher":
			r = s.cfg.Auth.Roles.Publisher
		case "admin":
			r = s.cfg.Auth.Roles.Admin
		}
		roles = append(roles, r)
	}
	return &auth.Principal{Sub: u.Sub, Name: u.Name, Email: u.Email, Roles: roles, RolesPresent: true, Via: "dev"}
}

func (s *Server) providerName() string {
	switch {
	case s.devMode():
		return "development sign-in"
	case s.cfg.Auth.ProviderName != "":
		return s.cfg.Auth.ProviderName
	}
	return ""
}

func (s *Server) unauthorized(w http.ResponseWriter, msg string) {
	writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "unauthorized", "message": msg, "provider_name": s.providerName(), "login_url": "/auth/login"})
}

// principal authenticates a request: a bearer token, else a session cookie. nil, nil: anonymous.
func (s *Server) principal(r *http.Request) (*auth.Principal, error) {
	if h := r.Header.Get("Authorization"); h != "" {
		scheme, token, ok := strings.Cut(h, " ")
		if !ok || !strings.EqualFold(scheme, "Bearer") || token == "" {
			return nil, auth.ErrInvalidToken
		}
		token = strings.TrimSpace(token)
		if s.devMode() && token == "dev" {
			return s.devPrincipal(), nil
		}
		if s.bearer == nil {
			return nil, errors.New("bearer tokens are not accepted: no OIDC issuer is configured")
		}
		return s.bearer.Authenticate(r.Context(), token)
	}
	c, err := r.Cookie(sessionCookie)
	if err != nil || c.Value == "" {
		return nil, nil
	}
	sess, err := s.db.SessionByID(r.Context(), c.Value)
	if errors.Is(err, db.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &auth.Principal{Sub: sess.Sub, Name: sess.Name, Email: sess.Email, Roles: db.SessionRoles(sess), RolesPresent: true, Via: "session", CSRF: sess.CSRF}, nil
}

// api wraps a publisher API handler: authentication, the auth-failure rate limit, CSRF
// for sessions, and the level check.
func (s *Server) api(need auth.Level, h apiHandler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		ip := ipKey(s.clientIP(r))
		if s.authFail.Exhausted(ip) && r.Header.Get("Authorization") != "" {
			s.metrics.RateLimited("auth_failures")
			w.Header().Set("Retry-After", "60")
			writeError(w, http.StatusTooManyRequests, "rate_limited", "too many failed authentications")
			return
		}
		p, err := s.principal(r)
		if err != nil {
			s.authFail.Allow(ip)
			if errors.Is(err, auth.ErrInvalidToken) {
				w.Header().Set("WWW-Authenticate", `Bearer error="invalid_token"`)
				s.log.Info("bearer token refused", "request_id", requestID(r), "reason", err.Error())
				s.unauthorized(w, err.Error())
				return
			}
			s.log.Error("authentication", "request_id", requestID(r), "err", err)
			writeError(w, http.StatusServiceUnavailable, "auth_unavailable", "could not check the credentials: "+err.Error())
			return
		}
		if p == nil {
			w.Header().Set("WWW-Authenticate", `Bearer`)
			s.unauthorized(w, "sign in first")
			return
		}
		if p.Via == "session" && r.Method != http.MethodGet && r.Method != http.MethodHead {
			got := r.Header.Get("X-Hangar-CSRF")
			if got == "" || subtle.ConstantTimeCompare([]byte(got), []byte(p.CSRF)) != 1 {
				writeError(w, http.StatusForbidden, "csrf", "missing or wrong X-Hangar-CSRF header")
				return
			}
		}
		if need > auth.None && !s.authz.Allows(p, need) {
			writeError(w, http.StatusForbidden, "forbidden", "this needs the "+need.String()+" role")
			return
		}
		h(w, r, p)
	})
}

func actorOf(r *http.Request, p *auth.Principal) db.Actor {
	return db.Actor{Sub: p.Sub, Name: p.Name, RequestID: requestID(r)}
}

// levelRoles are the roles a level includes, as the UI reads them.
func levelRoles(l auth.Level) []string {
	out := []string{}
	for _, x := range []auth.Level{auth.Read, auth.Publish, auth.Admin} {
		if l >= x {
			out = append(out, x.String())
		}
	}
	return out
}

func (s *Server) handleMe(w http.ResponseWriter, r *http.Request, p *auth.Principal) {
	l := s.authz.Level(p)
	roles := p.Roles
	if roles == nil {
		roles = []string{}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"sub": p.Sub, "name": p.Name, "email": p.Email,
		"roles": levelRoles(l), "role": l.String(), "claimed_roles": roles, "scopes": p.Scopes,
		"csrf_token": p.CSRF, "via": p.Via,
	})
}

func (s *Server) handleInfo(w http.ResponseWriter, r *http.Request) {
	mode := "none"
	switch {
	case s.devMode():
		mode = "dev"
	case s.rp != nil:
		mode = "oidc"
	}
	lo, hi := s.partBounds()
	var keys []string
	if s.signer != nil {
		keys = []string{s.signer.Kid}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"name": "hangar", "version": s.version, "auth": mode, "provider_name": s.providerName(),
		"login_url": "/auth/login", "signing_kids": keys, "max_upload": int64(s.cfg.Limits.MaxUpload),
		"single_put_max": s.singleMax(), "part_size_min": lo, "part_size_max": hi,
	})
}

// safeReturn keeps return_to a path on this server.
func safeReturn(v string) string {
	if v == "" || !strings.HasPrefix(v, "/") || strings.HasPrefix(v, "//") || strings.HasPrefix(v, "/\\") || strings.ContainsAny(v, "\r\n") {
		return "/"
	}
	if u, err := url.Parse(v); err != nil || u.Host != "" || u.Scheme != "" {
		return "/"
	}
	return v
}

func (s *Server) setSessionCookie(w http.ResponseWriter, r *http.Request, id string, ttl time.Duration) {
	http.SetCookie(w, &http.Cookie{Name: sessionCookie, Value: id, Path: "/", HttpOnly: true, Secure: s.secureCookies(r), SameSite: http.SameSiteLaxMode, MaxAge: int(ttl.Seconds())})
}

func (s *Server) authError(w http.ResponseWriter, r *http.Request, status int, msg string) {
	s.authFail.Allow(ipKey(s.clientIP(r)))
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	w.Write([]byte("Sign-in failed: " + msg + "\n\nStart again at /auth/login.\n"))
}

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	ret := safeReturn(r.URL.Query().Get("return_to"))
	ttl := s.cfg.Auth.SessionTTL.D()
	if s.devMode() {
		p := s.devPrincipal()
		id, err := s.db.CreateSession(r.Context(), &db.Session{Sub: p.Sub, Name: p.Name, Email: p.Email}, ttl, p.Roles)
		if err != nil {
			s.writeDBError(w, r, err)
			return
		}
		s.setSessionCookie(w, r, id, ttl)
		http.Redirect(w, r, ret, http.StatusSeeOther)
		return
	}
	if s.rp == nil {
		writeError(w, http.StatusServiceUnavailable, "auth_unavailable", "no OIDC provider is configured")
		return
	}
	if s.authFail.Exhausted(ipKey(s.clientIP(r))) {
		writeError(w, http.StatusTooManyRequests, "rate_limited", "too many failed sign-ins")
		return
	}
	verifier, nonce := oauth2.GenerateVerifier(), db.NewSecret()
	state, err := s.db.CreateLoginState(r.Context(), verifier, nonce, ret, 10*time.Minute)
	if err != nil {
		s.writeDBError(w, r, err)
		return
	}
	u, err := s.rp.AuthURL(r.Context(), state, nonce, verifier)
	if err != nil {
		s.log.Error("sign-in", "err", err)
		writeError(w, http.StatusBadGateway, "provider_unavailable", "the sign-in provider can't be reached")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	http.Redirect(w, r, u, http.StatusFound)
}

func (s *Server) handleCallback(w http.ResponseWriter, r *http.Request) {
	if s.rp == nil {
		writeError(w, http.StatusServiceUnavailable, "auth_unavailable", "no OIDC provider is configured")
		return
	}
	q := r.URL.Query()
	if e := q.Get("error"); e != "" {
		s.authError(w, r, http.StatusBadRequest, "the provider answered "+e+" "+q.Get("error_description"))
		return
	}
	ls, err := s.db.TakeLoginState(r.Context(), q.Get("state"))
	if err != nil {
		s.authError(w, r, http.StatusBadRequest, "unknown or expired sign-in attempt")
		return
	}
	login, err := s.rp.Exchange(r.Context(), q.Get("code"), ls.Verifier, ls.Nonce)
	if err != nil {
		s.log.Warn("sign-in failed", "request_id", requestID(r), "err", err)
		s.authError(w, r, http.StatusBadRequest, "the provider's answer did not check out")
		return
	}
	ttl := s.cfg.Auth.SessionTTL.D()
	id, err := s.db.CreateSession(r.Context(), &db.Session{Sub: login.Sub, Name: login.Name, Email: login.Email, IDToken: login.IDToken}, ttl, login.Roles)
	if err != nil {
		s.writeDBError(w, r, err)
		return
	}
	s.log.Info("signed in", "request_id", requestID(r), "sub", login.Sub, "roles", login.Roles)
	s.setSessionCookie(w, r, id, ttl)
	w.Header().Set("Cache-Control", "no-store")
	http.Redirect(w, r, ls.ReturnTo, http.StatusSeeOther)
}

// handleLogout ends the session. It needs the CSRF header, or a same-origin Origin (for a
// plain form post). It answers JSON {"redirect": url} when asked for JSON, else a 303.
func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	redirect := "/"
	c, err := r.Cookie(sessionCookie)
	if err == nil && c.Value != "" {
		sess, err := s.db.SessionByID(r.Context(), c.Value)
		if err == nil {
			got := r.Header.Get("X-Hangar-CSRF")
			sameOrigin := r.Header.Get("Origin") != "" && r.Header.Get("Origin") == s.baseURL(r)
			if !sameOrigin && subtle.ConstantTimeCompare([]byte(got), []byte(sess.CSRF)) != 1 {
				writeError(w, http.StatusForbidden, "csrf", "missing or wrong X-Hangar-CSRF header")
				return
			}
			s.db.DeleteSession(r.Context(), c.Value)
			if s.rp != nil {
				if u := s.rp.EndSessionURL(r.Context(), sess.IDToken, s.baseURL(r)+"/"); u != "" {
					redirect = u
				}
			}
		}
	}
	http.SetCookie(w, &http.Cookie{Name: sessionCookie, Value: "", Path: "/", HttpOnly: true, Secure: s.secureCookies(r), SameSite: http.SameSiteLaxMode, MaxAge: -1})
	if slices.ContainsFunc(strings.Split(r.Header.Get("Accept"), ","), func(a string) bool { return strings.Contains(a, "json") }) {
		writeJSON(w, http.StatusOK, map[string]string{"redirect": redirect})
		return
	}
	http.Redirect(w, r, redirect, http.StatusSeeOther)
}
