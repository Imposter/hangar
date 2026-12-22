// SPDX-License-Identifier: MIT

package telemetry

import (
	"context"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace"
	"gorm.io/gorm"

	"github.com/Imposter/hangar/internal/metrics"
	"github.com/Imposter/hangar/internal/storage"
)

// KnownMethod is an HTTP method, or _OTHER for one that isn't standard (so attributes
// stay bounded).
func KnownMethod(m string) string {
	switch m {
	case http.MethodGet, http.MethodHead, http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete, http.MethodOptions:
		return m
	}
	return "_OTHER"
}

// ---- the HTTP server -----------------------------------------------------------------------

// StartServer begins the server span of a request, continuing a traceparent from the
// caller (sampled by Hangar's own ratio). Without tp, the request's context and a no-op span.
func StartServer(tp trace.TracerProvider, r *http.Request) (context.Context, trace.Span) {
	if tp == nil {
		return r.Context(), trace.SpanFromContext(context.Background())
	}
	ctx := Propagator.Extract(r.Context(), propagation.HeaderCarrier(r.Header))
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}
	method := KnownMethod(r.Method)
	return tp.Tracer(metrics.Scope).Start(ctx, method, trace.WithSpanKind(trace.SpanKindServer), trace.WithAttributes(
		attribute.String("http.request.method", method), attribute.String("url.scheme", scheme)))
}

// EndServer names the span "<method> <route>" once the mux has matched, and records the status.
func EndServer(span trace.Span, method, route string, status int) {
	if !span.IsRecording() {
		span.End()
		return
	}
	method = KnownMethod(method)
	if route != "" {
		// The mux pattern may start with the method already ("GET /v1/...").
		if strings.HasPrefix(route, method+" ") {
			route = strings.TrimPrefix(route, method+" ")
		}
		span.SetName(method + " " + route)
		span.SetAttributes(attribute.String("http.route", route))
	}
	span.SetAttributes(attribute.Int("http.response.status_code", status))
	if status >= 500 {
		span.SetAttributes(attribute.String("error.type", strconv.Itoa(status)))
		span.SetStatus(codes.Error, "")
	}
	span.End()
}

// ---- outbound HTTP -------------------------------------------------------------------------

// transport makes a client span for each outbound request and sends the trace context on
// (traceparent). The span holds the method, scheme, host and status: never the path or the
// query (an upstream's or client's URLs can carry identifiers), and no header.
type transport struct {
	base   http.RoundTripper
	tracer trace.Tracer
	name   string
}

// Transport instruments rt (nil: http.DefaultTransport) for tp; peer names what it talks to
// (oidc, ...), as the span's hangar.peer. Without tp, rt itself.
func Transport(rt http.RoundTripper, tp trace.TracerProvider, peer string) http.RoundTripper {
	if tp == nil {
		return rt
	}
	if rt == nil {
		rt = http.DefaultTransport
	}
	return &transport{base: rt, tracer: tp.Tracer(metrics.Scope), name: peer}
}

func (t *transport) RoundTrip(r *http.Request) (*http.Response, error) {
	method := KnownMethod(r.Method)
	ctx, span := t.tracer.Start(r.Context(), method, trace.WithSpanKind(trace.SpanKindClient), trace.WithAttributes(
		attribute.String("http.request.method", method),
		attribute.String("url.scheme", r.URL.Scheme),
		attribute.String("server.address", r.URL.Hostname()),
		attribute.String("hangar.peer", t.name),
	))
	defer span.End()
	r = r.Clone(ctx)
	Propagator.Inject(ctx, propagation.HeaderCarrier(r.Header))
	res, err := t.base.RoundTrip(r)
	if err != nil {
		// The kind of failure only: an error's text can name addresses and URLs.
		span.SetAttributes(attribute.String("error.type", errorType(err)))
		span.SetStatus(codes.Error, "")
		return nil, err
	}
	span.SetAttributes(attribute.Int("http.response.status_code", res.StatusCode))
	if res.StatusCode >= 400 {
		span.SetAttributes(attribute.String("error.type", strconv.Itoa(res.StatusCode)))
		span.SetStatus(codes.Error, "")
	}
	return res, nil
}

func errorType(err error) string {
	if t, ok := err.(interface{ Timeout() bool }); ok && t.Timeout() {
		return "timeout"
	}
	return "connection"
}

// Client returns c with its transport instrumented (c itself without tp).
func Client(c *http.Client, tp trace.TracerProvider, peer string) *http.Client {
	if tp == nil {
		return c
	}
	cc := *c
	cc.Transport = Transport(c.Transport, tp, peer)
	return &cc
}

// ---- the database --------------------------------------------------------------------------

// GormTracing makes a client span for each database statement: named "<operation> <table>",
// with the database system, operation and table. The SQL text (with placeholders, never
// the values) only with statements; errors are recorded by kind, not message (a database's
// message can quote the values, an email address or a hash).
type GormTracing struct {
	Tracer     trace.TracerProvider
	Statements bool
	// System is db.system.name: "postgresql" or "sqlite" from the dialect when empty.
	System string
}

func (GormTracing) Name() string { return "hangar:tracing" }

// Initialize registers the callbacks.
func (g GormTracing) Initialize(db *gorm.DB) error {
	tracer := g.Tracer.Tracer(metrics.Scope)
	if g.System == "" {
		g.System = db.Dialector.Name()
		if g.System == "postgres" {
			g.System = "postgresql"
		}
	}
	before := func(op string) func(*gorm.DB) {
		return func(tx *gorm.DB) {
			ctx, span := tracer.Start(tx.Statement.Context, op, trace.WithSpanKind(trace.SpanKindClient),
				trace.WithAttributes(attribute.String("db.system.name", g.System), attribute.String("db.operation.name", op)))
			tx.InstanceSet("hangar:span", spanState{span, op, tx.Statement.Context})
			tx.Statement.Context = ctx
		}
	}
	after := func(tx *gorm.DB) {
		v, ok := tx.InstanceGet("hangar:span")
		if !ok {
			return
		}
		st := v.(spanState)
		span := st.span
		tx.Statement.Context = st.parent
		defer span.End()
		op := st.op
		if op == "ROW" || op == "RAW" {
			// Name raw statements by their leading keyword (never more of the text).
			if f := strings.Fields(tx.Statement.SQL.String()); len(f) > 0 {
				switch k := strings.ToUpper(f[0]); k {
				case "SELECT", "INSERT", "UPDATE", "DELETE", "WITH":
					op = k
				}
			}
			span.SetAttributes(attribute.String("db.operation.name", op))
			span.SetName(op)
		}
		if t := tx.Statement.Table; t != "" {
			span.SetAttributes(attribute.String("db.collection.name", t))
			span.SetName(op + " " + t)
		}
		if g.Statements {
			span.SetAttributes(attribute.String("db.query.text", tx.Statement.SQL.String()))
		}
		if err := tx.Error; err != nil && err != gorm.ErrRecordNotFound {
			span.SetAttributes(attribute.String("error.type", "db_error"))
			span.SetStatus(codes.Error, "")
		}
	}
	cb := db.Callback()
	for _, c := range []struct {
		op       string
		register func(string, func(*gorm.DB)) error
		after    func(string, func(*gorm.DB)) error
	}{
		{"INSERT", cb.Create().Before("gorm:create").Register, cb.Create().After("gorm:create").Register},
		{"SELECT", cb.Query().Before("gorm:query").Register, cb.Query().After("gorm:query").Register},
		{"UPDATE", cb.Update().Before("gorm:update").Register, cb.Update().After("gorm:update").Register},
		{"DELETE", cb.Delete().Before("gorm:delete").Register, cb.Delete().After("gorm:delete").Register},
		{"ROW", cb.Row().Before("gorm:row").Register, cb.Row().After("gorm:row").Register},
		{"RAW", cb.Raw().Before("gorm:raw").Register, cb.Raw().After("gorm:raw").Register},
	} {
		name := "hangar:trace_" + strings.ToLower(c.op)
		if err := c.register(name+"_before", before(c.op)); err != nil {
			return err
		}
		if err := c.after(name+"_after", after); err != nil {
			return err
		}
	}
	return nil
}

type spanState struct {
	span   trace.Span
	op     string
	parent context.Context
}

// ---- storage -------------------------------------------------------------------------------

// Store wraps st with a client span per operation, named "storage <op>" with the driver.
// Keys aren't recorded: they are content hashes and upload names, not secrets, but they are
// unbounded and say nothing an operator needs. Without tp, st itself.
func Store(st storage.Store, tp trace.TracerProvider, driver string) storage.Store {
	if tp == nil {
		return st
	}
	return &tracedStore{st: st, tracer: tp.Tracer(metrics.Scope), driver: driver}
}

type tracedStore struct {
	st     storage.Store
	tracer trace.Tracer
	driver string
}

func (t *tracedStore) start(ctx context.Context, op string) (context.Context, trace.Span) {
	return t.tracer.Start(ctx, "storage "+op, trace.WithSpanKind(trace.SpanKindClient), trace.WithAttributes(
		attribute.String("hangar.storage.driver", t.driver), attribute.String("hangar.storage.operation", op)))
}

func end(span trace.Span, err error) {
	if err != nil && err != storage.ErrNotFound {
		span.SetAttributes(attribute.String("error.type", "storage_error"))
		span.SetStatus(codes.Error, "")
	}
	span.End()
}

func (t *tracedStore) Put(ctx context.Context, key string, r io.Reader, size int64, contentType string) error {
	ctx, span := t.start(ctx, "put")
	err := t.st.Put(ctx, key, r, size, contentType)
	end(span, err)
	return err
}

func (t *tracedStore) Open(ctx context.Context, key string, rng *storage.Range) (io.ReadCloser, storage.ObjectInfo, error) {
	ctx, span := t.start(ctx, "open")
	rc, info, err := t.st.Open(ctx, key, rng)
	end(span, err)
	return rc, info, err
}

func (t *tracedStore) Stat(ctx context.Context, key string) (storage.ObjectInfo, error) {
	ctx, span := t.start(ctx, "stat")
	info, err := t.st.Stat(ctx, key)
	end(span, err)
	return info, err
}

func (t *tracedStore) Delete(ctx context.Context, key string) error {
	ctx, span := t.start(ctx, "delete")
	err := t.st.Delete(ctx, key)
	end(span, err)
	return err
}

func (t *tracedStore) PresignGet(ctx context.Context, key string, ttl time.Duration) (string, error) {
	ctx, span := t.start(ctx, "presign")
	u, err := t.st.PresignGet(ctx, key, ttl)
	end(span, err)
	return u, err
}

func (t *tracedStore) Copy(ctx context.Context, src, dst string) error {
	ctx, span := t.start(ctx, "copy")
	err := t.st.Copy(ctx, src, dst)
	end(span, err)
	return err
}

// Move renames when the store can, else copies and deletes, as storage.Upload would.
func (t *tracedStore) Move(ctx context.Context, src, dst string) error {
	m, ok := t.st.(storage.Mover)
	if !ok {
		if err := t.Copy(ctx, src, dst); err != nil {
			return err
		}
		return t.Delete(context.WithoutCancel(ctx), src)
	}
	ctx, span := t.start(ctx, "move")
	err := m.Move(ctx, src, dst)
	end(span, err)
	return err
}

// Ping checks the store when it can be checked.
func (t *tracedStore) Ping(ctx context.Context) error {
	p, ok := t.st.(storage.Pinger)
	if !ok {
		return nil
	}
	ctx, span := t.start(ctx, "ping")
	err := p.Ping(ctx)
	end(span, err)
	return err
}

// Unwrap is the store under the spans.
func (t *tracedStore) Unwrap() storage.Store { return t.st }

func (t *tracedStore) CreateMultipart(ctx context.Context, key, contentType string) (string, error) {
	m, ok := t.st.(storage.Multipart)
	if !ok {
		return "", storage.ErrUnsupported
	}
	ctx, span := t.start(ctx, "multipart.create")
	id, err := m.CreateMultipart(ctx, key, contentType)
	end(span, err)
	return id, err
}

func (t *tracedStore) UploadPart(ctx context.Context, key, uploadID string, n int, r io.Reader, size int64) (string, error) {
	m, ok := t.st.(storage.Multipart)
	if !ok {
		return "", storage.ErrUnsupported
	}
	ctx, span := t.start(ctx, "multipart.part")
	etag, err := m.UploadPart(ctx, key, uploadID, n, r, size)
	end(span, err)
	return etag, err
}

func (t *tracedStore) CompleteMultipart(ctx context.Context, key, uploadID string, parts []storage.Part) error {
	m, ok := t.st.(storage.Multipart)
	if !ok {
		return storage.ErrUnsupported
	}
	ctx, span := t.start(ctx, "multipart.complete")
	err := m.CompleteMultipart(ctx, key, uploadID, parts)
	end(span, err)
	return err
}

func (t *tracedStore) AbortMultipart(ctx context.Context, key, uploadID string) error {
	m, ok := t.st.(storage.Multipart)
	if !ok {
		return storage.ErrUnsupported
	}
	ctx, span := t.start(ctx, "multipart.abort")
	err := m.AbortMultipart(ctx, key, uploadID)
	end(span, err)
	return err
}

func (t *tracedStore) Import(ctx context.Context, path, key string) error {
	m, ok := t.st.(storage.Importer)
	if !ok {
		return storage.ErrUnsupported
	}
	ctx, span := t.start(ctx, "import")
	err := m.Import(ctx, path, key)
	end(span, err)
	return err
}
