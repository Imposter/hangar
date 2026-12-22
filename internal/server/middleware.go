// SPDX-License-Identifier: MIT

package server

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"log/slog"
	"net"
	"net/http"
	"regexp"
	"runtime/debug"
	"strings"
	"time"

	"github.com/Imposter/hangar/internal/config"
	"github.com/Imposter/hangar/internal/telemetry"
)

type ctxKey int

const requestIDKey ctxKey = iota

var requestIDRe = regexp.MustCompile(`^[A-Za-z0-9._-]{1,64}$`)

// requestID is the request's ID, from X-Request-ID when the client sent a sane one.
func requestID(r *http.Request) string {
	id, _ := r.Context().Value(requestIDKey).(string)
	return id
}

// recorder captures the status and size of a response.
type recorder struct {
	http.ResponseWriter
	status int
	bytes  int64
}

func (r *recorder) WriteHeader(code int) {
	if r.status == 0 {
		r.status = code
	}
	r.ResponseWriter.WriteHeader(code)
}

func (r *recorder) Write(b []byte) (int, error) {
	if r.status == 0 {
		r.status = http.StatusOK
	}
	n, err := r.ResponseWriter.Write(b)
	r.bytes += int64(n)
	return n, err
}

func (r *recorder) Unwrap() http.ResponseWriter { return r.ResponseWriter }

func (r *recorder) Flush() {
	if f, ok := r.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

// middleware adds request IDs, security headers, panic recovery, logs and metrics.
func (s *Server) middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		id := r.Header.Get("X-Request-ID")
		if !requestIDRe.MatchString(id) {
			b := make([]byte, 8)
			rand.Read(b)
			id = hex.EncodeToString(b)
		}
		ctx, span := telemetry.StartServer(s.tracer, r)
		r = r.WithContext(context.WithValue(ctx, requestIDKey, id))
		w.Header().Set("X-Request-ID", id)
		w.Header().Set("X-Content-Type-Options", "nosniff")
		rec := &recorder{ResponseWriter: w}
		defer func() {
			if v := recover(); v != nil {
				if v == http.ErrAbortHandler {
					panic(v)
				}
				s.log.Error("panic", "request_id", id, "panic", v, "stack", string(debug.Stack()))
				if rec.status == 0 {
					writeError(rec, http.StatusInternalServerError, "internal", "internal error")
				}
			}
			status := rec.status
			if status == 0 {
				status = http.StatusOK
			}
			route := r.Pattern
			if route == "" {
				route = "unmatched"
			}
			d := time.Since(start)
			s.metrics.HTTP(r.Context(), route, status, d)
			telemetry.EndServer(span, r.Method, r.Pattern, status)
			lvl := slog.LevelInfo
			if status >= 500 {
				lvl = slog.LevelError
			} else if route == "GET /healthz" || route == "GET /readyz" || route == "GET /metrics" {
				lvl = slog.LevelDebug
			}
			s.log.Log(r.Context(), lvl, "request", "request_id", id, "method", r.Method, "path", r.URL.Path, "route", route,
				"status", status, "bytes", rec.bytes, "duration_ms", d.Milliseconds(), "ip", s.clientIP(r))
		}()
		if s.devMode() && !config.IsLoopbackHost(r.Host) {
			// Dev mode signs everyone in: only for this machine, by name too, so a page whose
			// DNS name rebinds to 127.0.0.1 (or a port forward) can't drive it.
			r.Pattern = "dev mode: foreign host"
			writeError(rec, http.StatusForbidden, "dev_mode_host", "development sign-in only answers requests for localhost, 127.0.0.1 or [::1]")
			return
		}
		// Per-request deadlines instead of the server's whole-request timeouts: uploads
		// extend the read deadline, downloads extend the write deadline as they go.
		rc := http.NewResponseController(rec)
		rc.SetReadDeadline(time.Now().Add(requestDeadline))
		rc.SetWriteDeadline(time.Now().Add(requestDeadline))
		next.ServeHTTP(rec, r)
		// net/http doesn't clear a write deadline between requests on a kept-alive
		// connection (it clears the read deadline): drop ours so the next request
		// doesn't inherit it.
		rc.SetWriteDeadline(time.Time{})
	})
}

// requestDeadline bounds reading a request and writing its answer, except for uploads
// (uploadDeadline) and artifact downloads (which move it on with every write).
const requestDeadline = 2 * time.Minute

// uploadDeadline gives an upload request time to arrive: an hour for a whole artifact, which
// may be large on a slow link. Parts get the same, though proxies cut them much sooner.
func (s *Server) uploadDeadline(w http.ResponseWriter) {
	rc := http.NewResponseController(w)
	t := time.Now().Add(time.Hour)
	rc.SetReadDeadline(t)
	rc.SetWriteDeadline(t.Add(time.Minute))
}

// deadlineWriter moves the write deadline on before each write, so a download of any size
// works while a stalled reader is still dropped.
type deadlineWriter struct {
	w  http.ResponseWriter
	rc *http.ResponseController
}

func (d deadlineWriter) Write(p []byte) (int, error) {
	d.rc.SetWriteDeadline(time.Now().Add(requestDeadline))
	return d.w.Write(p)
}

// clientIP is the caller's address: the connection's peer, or, when the peer is a trusted
// proxy, the last address in X-Forwarded-For that isn't one.
func (s *Server) clientIP(r *http.Request) net.IP {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	ip := net.ParseIP(host)
	if ip == nil || !s.cfg.TrustedProxy(ip) {
		return ip
	}
	parts := strings.Split(r.Header.Get("X-Forwarded-For"), ",")
	for i := len(parts) - 1; i >= 0; i-- {
		p := net.ParseIP(strings.TrimSpace(parts[i]))
		if p == nil {
			break
		}
		ip = p
		if !s.cfg.TrustedProxy(p) {
			break
		}
	}
	return ip
}

func ipKey(ip net.IP) string {
	if ip == nil {
		return "unknown"
	}
	return ip.String()
}

// storedIP is an install's address as kept: its /24 or /48 unless installs.store_full_ip.
func (s *Server) storedIP(ip net.IP) string {
	if ip == nil {
		return ""
	}
	if s.cfg.Installs.StoreFullIP {
		return ip.String()
	}
	if v4 := ip.To4(); v4 != nil {
		return v4.Mask(net.CIDRMask(24, 32)).String() + "/24"
	}
	return ip.Mask(net.CIDRMask(48, 128)).String() + "/48"
}

// baseURL is the server's external base URL. It is always public_url (which defaults to
// the listen address only for a loopback listener), never the request's Host: manifests
// are cached publicly, and a Host header must not be able to point them elsewhere.
func (s *Server) baseURL(*http.Request) string { return s.cfg.PublicURL }

// secureCookies reports whether cookies get the Secure flag: always over HTTPS, and
// whenever public_url is https.
func (s *Server) secureCookies(r *http.Request) bool {
	return strings.HasPrefix(s.baseURL(r), "https://")
}
