// SPDX-License-Identifier: MIT

// Package metrics holds Hangar's metrics, as OpenTelemetry instruments. Where they go (the
// Prometheus /metrics endpoint, an OTLP collector) is the meter provider's business
// (internal/telemetry). A nil *Metrics records nothing.
//
// Attributes are bounded: routes are mux patterns (not paths), products and channels exist
// in the database, results and limits are fixed sets. No attribute holds an install ID, an
// address or anything else from a request.
package metrics

import (
	"context"
	"strconv"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
)

// Scope is the instrumentation scope of Hangar's metrics and spans.
const Scope = "github.com/Imposter/hangar"

// Metrics is one server's instruments.
type Metrics struct {
	meter metric.Meter

	requests      metric.Int64Counter
	duration      metric.Float64Histogram
	manifests     metric.Int64Counter
	bytesServed   metric.Int64Counter
	uploads       metric.Int64Counter
	uploadedBytes metric.Int64Counter
	reports       metric.Int64Counter
	rateLimited   metric.Int64Counter
}

// New makes the instruments from mp, and a build_info gauge for version. nil mp: nil.
//
// Names are chosen so the Prometheus exporter gives the names Hangar always had: dots
// become underscores, counters get _total, and the unit "s" adds _seconds. Units in braces
// add nothing.
func New(mp metric.MeterProvider, version string) (*Metrics, error) {
	if mp == nil {
		return nil, nil
	}
	m := &Metrics{meter: mp.Meter(Scope, metric.WithInstrumentationVersion(version))}
	var err error
	counter := func(dst *metric.Int64Counter, name, desc, unit string) {
		if err == nil {
			*dst, err = m.meter.Int64Counter(name, metric.WithDescription(desc), metric.WithUnit(unit))
		}
	}
	counter(&m.requests, "hangar.http_requests", "HTTP requests by route and status.", "{request}")
	if err == nil {
		m.duration, err = m.meter.Float64Histogram("hangar.http_request_duration", metric.WithDescription("HTTP request duration by route."), metric.WithUnit("s"),
			metric.WithExplicitBucketBoundaries(0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10))
	}
	counter(&m.manifests, "hangar.manifest_requests", "Manifest requests by product, channel, kind (channel or install) and status.", "{request}")
	counter(&m.bytesServed, "hangar.artifact_bytes_served", "Artifact bytes sent to clients.", "{byte}")
	counter(&m.uploads, "hangar.uploads", "Artifact uploads by result.", "{upload}")
	counter(&m.uploadedBytes, "hangar.upload_bytes", "Bytes of accepted uploads.", "{byte}")
	counter(&m.reports, "hangar.install_reports", "Install reports by result.", "{report}")
	counter(&m.rateLimited, "hangar.rate_limited", "Requests refused by a rate limit, by limit.", "{request}")
	if err != nil {
		return nil, err
	}
	build, err := m.meter.Int64ObservableGauge("hangar.build_info", metric.WithDescription("Always 1; the version attribute is Hangar's version."))
	if err != nil {
		return nil, err
	}
	attrs := metric.WithAttributes(attribute.String("version", version))
	_, err = m.meter.RegisterCallback(func(_ context.Context, o metric.Observer) error {
		o.ObserveInt64(build, 1, attrs)
		return nil
	}, build)
	return m, err
}

func add(c metric.Int64Counter, n int64, kv ...attribute.KeyValue) {
	c.Add(context.Background(), n, metric.WithAttributes(kv...))
}

// HTTP records a request: route is the mux pattern it matched.
func (m *Metrics) HTTP(ctx context.Context, route string, status int, d time.Duration) {
	if m == nil {
		return
	}
	m.requests.Add(ctx, 1, metric.WithAttributes(attribute.String("route", route), attribute.String("code", strconv.Itoa(status))))
	m.duration.Record(ctx, d.Seconds(), metric.WithAttributes(attribute.String("route", route)))
}

// Manifest records a manifest request.
func (m *Metrics) Manifest(product, channel, kind string, status int) {
	if m != nil {
		add(m.manifests, 1, attribute.String("product", product), attribute.String("channel", channel), attribute.String("kind", kind), attribute.String("code", strconv.Itoa(status)))
	}
}

// Served counts artifact bytes sent.
func (m *Metrics) Served(n int64) {
	if m != nil && n > 0 {
		add(m.bytesServed, n)
	}
}

// Upload records an upload's result (ok, too_large, mismatch, refused, error) and, when
// accepted, its size.
func (m *Metrics) Upload(result string, size int64) {
	if m == nil {
		return
	}
	add(m.uploads, 1, attribute.String("result", result))
	if result == "ok" && size > 0 {
		add(m.uploadedBytes, size)
	}
}

// Report records an install report's result.
func (m *Metrics) Report(result string) {
	if m != nil {
		add(m.reports, 1, attribute.String("result", result))
	}
}

// RateLimited records a refusal by a limit (client_ip, install, auth_failures).
func (m *Metrics) RateLimited(limit string) {
	if m != nil {
		add(m.rateLimited, 1, attribute.String("limit", limit))
	}
}
