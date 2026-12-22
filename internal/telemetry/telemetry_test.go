// SPDX-License-Identifier: MIT

package telemetry

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"

	"github.com/Imposter/hangar/internal/config"
	"github.com/Imposter/hangar/internal/metrics"
	"github.com/Imposter/hangar/internal/storage"
)

func load(t *testing.T, yaml string) (*config.Config, error) {
	t.Helper()
	p := filepath.Join(t.TempDir(), "hangar.yaml")
	os.WriteFile(p, []byte("listen: 127.0.0.1:0\n"+yaml), 0o600)
	return config.LoadWith(p, func(string) (string, bool) { return "", false })
}

func TestConfig(t *testing.T) {
	c, err := load(t, "")
	if err != nil || c.Telemetry.ServiceName != "hangar" || *c.Telemetry.Traces.SampleRatio != 0.1 || c.Telemetry.MetricsPushed() || c.Telemetry.TracesEnabled() {
		t.Fatalf("defaults: %+v %v", c.Telemetry, err)
	}
	c, err = load(t, "telemetry: {otlp: {endpoint: \"otel:4317\", protocol: grpc}, traces: {enabled: true, sample_ratio: 1}}\n")
	if err != nil || !c.Telemetry.MetricsPushed() || !c.Telemetry.TracesEnabled() || c.Telemetry.OTLP.Timeout.D().Seconds() != 10 {
		t.Fatalf("grpc: %+v %v", c.Telemetry, err)
	}
	for yaml, want := range map[string]string{
		"telemetry: {traces: {enabled: true}}\n":                                            "needs telemetry.otlp.endpoint",
		"telemetry: {otlp: {endpoint: \"http://otel.example.com:4318\"}}\n":                 "insecure",
		"telemetry: {otlp: {endpoint: \"http://otel.example.com:4318\", insecure: true}}\n": "localhost only",
		"telemetry: {otlp: {endpoint: \"https://otel:4318\", protocol: thrift}}\n":          "protocol",
		"telemetry: {otlp: {endpoint: \"https://otel:4318\"}, traces: {sample_ratio: 2}}\n": "sample_ratio",
		"telemetry: {resource_attributes: {Bad: x}}\n":                                      "resource_attributes",
	} {
		if _, err := load(t, yaml); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: %v, want %q", yaml, err, want)
		}
	}
}

// Setup pushes metrics and traces to an OTLP/HTTP collector.
func TestSetupOTLP(t *testing.T) {
	var mu sync.Mutex
	hits := map[string]int{}
	col := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body)
		mu.Lock()
		hits[r.URL.Path]++
		mu.Unlock()
	}))
	defer col.Close()
	c, err := load(t, "telemetry: {otlp: {endpoint: \""+col.URL+"\", insecure: true, headers: {Authorization: Bearer x}}, traces: {enabled: true, sample_ratio: 1}}\n")
	if err != nil {
		t.Fatal(err)
	}
	tel, err := Setup(context.Background(), c, "test", false)
	if err != nil {
		t.Fatal(err)
	}
	m, err := metrics.New(tel.Meters, "test")
	if err != nil {
		t.Fatal(err)
	}
	m.Upload("ok", 10)
	_, span := tel.Tracer.Tracer("t").Start(context.Background(), "x")
	span.End()
	// The Prometheus endpoint has the same instruments.
	rec := httptest.NewRecorder()
	tel.Prometheus.ServeHTTP(rec, httptest.NewRequest("GET", "/metrics", nil))
	if !strings.Contains(rec.Body.String(), `hangar_uploads_total{result="ok"} 1`) {
		t.Errorf("prometheus: %s", rec.Body)
	}
	ctx, cancel := ShutdownTimeout()
	defer cancel()
	if err := tel.Shutdown(ctx); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	if hits["/v1/metrics"] == 0 || hits["/v1/traces"] == 0 {
		t.Errorf("collector got %v", hits)
	}
}

func TestServerSpans(t *testing.T) {
	sr := tracetest.NewSpanRecorder()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(sr))
	r := httptest.NewRequest("GET", "/v1/acme/installs/aa:bb/manifest.json", nil)
	r.RemoteAddr = "203.0.113.9:4000"
	r.Header.Set("User-Agent", "secret-agent")
	r.Header.Set("traceparent", "00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01")
	ctx, span := StartServer(tp, r)
	st := Store(storage.Store(nil), nil, "fs") // nil tracer: the store itself
	if st != nil {
		t.Error("Store without a tracer wrapped")
	}
	fs, _ := storage.NewFS(t.TempDir())
	traced := Store(fs, tp, "fs")
	traced.Put(ctx, "k", bytes.NewReader([]byte("x")), 1, "")
	if _, err := traced.Stat(ctx, "missing"); err == nil {
		t.Error("stat of a missing key")
	}
	EndServer(span, "GET", "GET /v1/{product}/installs/{install_id}/manifest.json", 200)
	spans := sr.Ended()
	if len(spans) != 3 {
		t.Fatalf("%d spans", len(spans))
	}
	srv := spans[2]
	if srv.Name() != "GET /v1/{product}/installs/{install_id}/manifest.json" || srv.Parent().TraceID().String() != "4bf92f3577b34da6a3ce929d0e0e4736" {
		t.Errorf("server span %q parent %v", srv.Name(), srv.Parent().TraceID())
	}
	for _, s := range spans {
		for _, a := range s.Attributes() {
			if v := a.Value.Emit(); strings.Contains(v, "203.0.113.9") || strings.Contains(v, "aa:bb") || strings.Contains(v, "secret-agent") {
				t.Errorf("span %s records %s=%s", s.Name(), a.Key, v)
			}
		}
	}
	if spans[0].Name() != "storage put" || spans[1].Status().Code != 0 {
		t.Errorf("storage spans %q %v", spans[0].Name(), spans[1].Status())
	}
}
