// SPDX-License-Identifier: MIT

package config

import (
	"bufio"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// The telemetry section follows Gatehouse's (github.com/Imposter/gatehouse), key for key.

// OTLP protocols.
const (
	OTLPHTTP = "http/protobuf"
	OTLPGRPC = "grpc"
)

// Telemetry exports metrics and traces with OpenTelemetry (OTLP) to a collector. Metrics are
// pushed when otlp.endpoint is set (unless metrics.enabled is false); traces only with
// traces.enabled. /metrics is served whatever this says.
type Telemetry struct {
	// ServiceName is the service.name resource attribute.
	ServiceName string `yaml:"service_name"`
	// ResourceAttributes are more resource attributes (deployment.environment.name, ...).
	ResourceAttributes map[string]string `yaml:"resource_attributes"`
	OTLP               OTLP              `yaml:"otlp"`
	Metrics            TelemetryMetrics  `yaml:"metrics"`
	Traces             TelemetryTraces   `yaml:"traces"`
}

// OTLP is the collector Hangar exports to.
type OTLP struct {
	// Endpoint is the collector's base URL for http/protobuf (/v1/metrics and /v1/traces
	// are added), or host:port for grpc. Setting it turns export on.
	Endpoint string `yaml:"endpoint"`
	// Protocol is http/protobuf (default) or grpc.
	Protocol string `yaml:"protocol"`
	// Headers are sent with every export, usually the collector's token.
	Headers map[string]string `yaml:"headers"`
	// HeadersFile holds more headers, one "Name: value" per line (# starts a comment).
	HeadersFile string `yaml:"headers_file"`
	// Insecure sends without TLS: only to a collector on localhost.
	Insecure bool     `yaml:"insecure"`
	Timeout  Duration `yaml:"timeout"`
}

// TelemetryMetrics is the OTLP metrics export.
type TelemetryMetrics struct {
	// Enabled pushes metrics when otlp.endpoint is set (nil: true).
	Enabled        *bool    `yaml:"enabled"`
	ExportInterval Duration `yaml:"export_interval"`
}

// TelemetryTraces is tracing.
type TelemetryTraces struct {
	// Enabled records spans and exports them. Needs otlp.endpoint.
	Enabled bool `yaml:"enabled"`
	// SampleRatio is the share of traces kept, 0 to 1 (default 0.1). A traceparent from
	// outside is continued but sampled by this ratio, never by its own flag.
	SampleRatio *float64 `yaml:"sample_ratio"`
	// DBStatements adds each query's SQL text (with placeholders, never values) to its span.
	DBStatements bool `yaml:"db_statements"`
}

// MetricsPushed says whether metrics are pushed over OTLP.
func (t *Telemetry) MetricsPushed() bool {
	return t.OTLP.Endpoint != "" && (t.Metrics.Enabled == nil || *t.Metrics.Enabled)
}

// TracesEnabled says whether spans are recorded and exported.
func (t *Telemetry) TracesEnabled() bool { return t.Traces.Enabled && t.OTLP.Endpoint != "" }

var (
	headerNameRe = regexp.MustCompile(`^[A-Za-z0-9!#$%&'*+.^_|~-]+$`)
	resAttrRe    = regexp.MustCompile(`^[a-z][a-z0-9_.]{0,127}$`)
)

func (c *Config) finishTelemetry(baseDir string) error {
	t := &c.Telemetry
	def(&t.ServiceName, "hangar")
	for k := range t.ResourceAttributes {
		if !resAttrRe.MatchString(k) {
			return fmt.Errorf("telemetry.resource_attributes: %q is not an attribute name (lowercase, dots and underscores)", k)
		}
	}
	if t.Traces.SampleRatio == nil {
		r := 0.1
		t.Traces.SampleRatio = &r
	}
	if r := *t.Traces.SampleRatio; r < 0 || r > 1 {
		return errors.New("telemetry.traces.sample_ratio must be between 0 and 1")
	}
	o := &t.OTLP
	if o.Endpoint == "" {
		if t.Traces.Enabled {
			return errors.New("telemetry.traces.enabled needs telemetry.otlp.endpoint")
		}
		if t.Metrics.Enabled != nil && *t.Metrics.Enabled {
			return errors.New("telemetry.metrics.enabled needs telemetry.otlp.endpoint")
		}
		if len(o.Headers) > 0 || o.HeadersFile != "" || o.Protocol != "" {
			return errors.New("telemetry.otlp: set endpoint")
		}
		return nil
	}
	def(&o.Protocol, OTLPHTTP)
	host := ""
	switch o.Protocol {
	case OTLPHTTP:
		u, err := url.Parse(o.Endpoint)
		if err != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http") || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
			return errors.New("telemetry.otlp.endpoint must be the collector's http(s) URL, e.g. https://otel.example.com:4318")
		}
		if (u.Scheme == "http") != o.Insecure {
			return errors.New("telemetry.otlp: an http:// endpoint needs insecure: true, and insecure needs an http:// endpoint")
		}
		host = u.Hostname()
	case OTLPGRPC:
		if strings.Contains(o.Endpoint, "://") {
			return errors.New("telemetry.otlp.endpoint is host:port for grpc")
		}
		h, port, err := net.SplitHostPort(o.Endpoint)
		if err != nil || h == "" || port == "" {
			return errors.New("telemetry.otlp.endpoint is host:port for grpc")
		}
		host = h
	default:
		return fmt.Errorf("telemetry.otlp.protocol must be %s or %s", OTLPHTTP, OTLPGRPC)
	}
	if o.Insecure && !IsLoopbackHost(host) {
		return errors.New("telemetry.otlp.insecure is for a collector on localhost only: use TLS")
	}
	if o.HeadersFile != "" {
		path := o.HeadersFile
		if !filepath.IsAbs(path) {
			path = filepath.Join(baseDir, path)
		}
		f, err := os.Open(path)
		if err != nil {
			return fmt.Errorf("telemetry.otlp.headers_file: %w", err)
		}
		defer f.Close()
		if o.Headers == nil {
			o.Headers = map[string]string{}
		}
		sc := bufio.NewScanner(f)
		for n := 1; sc.Scan(); n++ {
			line := strings.TrimSpace(sc.Text())
			if line == "" || strings.HasPrefix(line, "#") {
				continue
			}
			name, value, ok := strings.Cut(line, ":")
			if !ok {
				return fmt.Errorf("telemetry.otlp.headers_file: line %d is not \"Name: value\"", n)
			}
			o.Headers[strings.TrimSpace(name)] = strings.TrimSpace(value)
		}
		if err := sc.Err(); err != nil {
			return fmt.Errorf("telemetry.otlp.headers_file: %w", err)
		}
	}
	for k, v := range o.Headers {
		if !headerNameRe.MatchString(k) || strings.ContainsAny(v, "\r\n") {
			return fmt.Errorf("telemetry.otlp.headers: %q is not a valid header", k)
		}
	}
	def(&o.Timeout, Duration(10*time.Second))
	if o.Timeout.D() < time.Second || o.Timeout.D() > time.Minute {
		return errors.New("telemetry.otlp.timeout must be between 1s and 1m")
	}
	def(&t.Metrics.ExportInterval, Duration(time.Minute))
	if t.Metrics.ExportInterval.D() < 5*time.Second {
		return errors.New("telemetry.metrics.export_interval must be at least 5s")
	}
	return nil
}
