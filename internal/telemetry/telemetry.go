// SPDX-License-Identifier: MIT

// Package telemetry sets up OpenTelemetry for Hangar, as Gatehouse does: the meter provider
// (always a Prometheus reader for /metrics, plus OTLP push when configured), the tracer
// provider (OTLP, sampled; off by default), and the instrumentation Hangar applies itself:
// HTTP server and client spans, database spans and storage spans.
//
// Hangar instruments HTTP with its own small middleware rather than the contrib otelhttp
// package, because otelhttp records what an update server shouldn't keep: the client's
// address, the user agent and the raw path, which holds install IDs. Spans here carry only
// the method, the route pattern, the scheme and the status.
package telemetry

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	"go.opentelemetry.io/contrib/instrumentation/runtime"
	"go.opentelemetry.io/otel/attribute"
	otelprom "go.opentelemetry.io/otel/exporters/prometheus"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/propagation"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/trace"

	"github.com/Imposter/hangar/internal/config"
)

// Propagator carries trace context in and out: W3C traceparent and tracestate.
var Propagator propagation.TextMapPropagator = propagation.TraceContext{}

// Telemetry is what Setup made.
type Telemetry struct {
	// Meters makes the instruments.
	Meters metric.MeterProvider
	// Tracer makes spans: nil when tracing is off (nothing is then instrumented).
	Tracer trace.TracerProvider
	// Prometheus serves /metrics.
	Prometheus http.Handler

	shutdown []func(context.Context) error
}

// Shutdown flushes and stops the exporters.
func (t *Telemetry) Shutdown(ctx context.Context) error {
	var errs []error
	for _, f := range t.shutdown {
		errs = append(errs, f(ctx))
	}
	return errors.Join(errs...)
}

// Setup builds the providers cfg asks for. runtimeMetrics adds the Go runtime's metrics
// (once per process: the server's, not tests').
func Setup(ctx context.Context, cfg *config.Config, version string, runtimeMetrics bool) (*Telemetry, error) {
	tc := &cfg.Telemetry
	t := &Telemetry{}
	res, err := newResource(ctx, tc, version)
	if err != nil {
		return nil, err
	}
	reader, h, err := PrometheusReader()
	if err != nil {
		return nil, err
	}
	t.Prometheus = h
	readers := []sdkmetric.Option{sdkmetric.WithReader(reader), sdkmetric.WithResource(res)}
	if tc.MetricsPushed() {
		exp, err := metricExporter(ctx, &tc.OTLP)
		if err != nil {
			return nil, err
		}
		readers = append(readers, sdkmetric.WithReader(sdkmetric.NewPeriodicReader(exp, sdkmetric.WithInterval(tc.Metrics.ExportInterval.D()))))
	}
	mp := sdkmetric.NewMeterProvider(readers...)
	t.Meters = mp
	t.shutdown = append(t.shutdown, mp.Shutdown)
	if runtimeMetrics {
		if err := runtime.Start(runtime.WithMeterProvider(mp)); err != nil {
			return nil, err
		}
	}
	if tc.TracesEnabled() {
		exp, err := traceExporter(ctx, &tc.OTLP)
		if err != nil {
			return nil, err
		}
		tp := sdktrace.NewTracerProvider(sdktrace.WithBatcher(exp), sdktrace.WithResource(res), sdktrace.WithSampler(Sampler(*tc.Traces.SampleRatio)))
		t.Tracer = tp
		t.shutdown = append(t.shutdown, tp.Shutdown)
	}
	return t, nil
}

// PrometheusReader is a metric reader collected at each scrape of the handler: the
// Prometheus text format, from a registry of its own (nothing registered globally).
func PrometheusReader() (sdkmetric.Reader, http.Handler, error) {
	reg := prometheus.NewRegistry()
	exp, err := otelprom.New(otelprom.WithRegisterer(reg), otelprom.WithoutScopeInfo())
	if err != nil {
		return nil, nil, err
	}
	return exp, promhttp.HandlerFor(reg, promhttp.HandlerOpts{}), nil
}

// Sampler keeps ratio of the traces Hangar starts. A parent span of Hangar's own keeps its
// decision; a parent from outside (a traceparent header from anyone on the internet) is
// continued, but sampled by the ratio, so a caller can't make every request recorded.
func Sampler(ratio float64) sdktrace.Sampler {
	r := sdktrace.TraceIDRatioBased(ratio)
	return sdktrace.ParentBased(r, sdktrace.WithRemoteParentSampled(r), sdktrace.WithRemoteParentNotSampled(r))
}

func newResource(ctx context.Context, tc *config.Telemetry, version string) (*resource.Resource, error) {
	attrs := []attribute.KeyValue{attribute.String("service.name", tc.ServiceName), attribute.String("service.version", version)}
	for k, v := range tc.ResourceAttributes {
		attrs = append(attrs, attribute.String(k, v))
	}
	return resource.New(ctx, resource.WithAttributes(attrs...))
}

// exportTimeout is how long Shutdown may take to flush.
const exportTimeout = 5 * time.Second

// ShutdownTimeout is a context for Shutdown.
func ShutdownTimeout() (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), exportTimeout)
}
