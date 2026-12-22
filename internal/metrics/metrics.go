// SPDX-License-Identifier: MIT

// Package metrics holds Hangar's Prometheus metrics. Labels are bounded: routes are mux
// patterns, products and channels exist in the database (unknown ones are "unknown").
package metrics

import (
	"net/http"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

// Metrics is one server's collectors, on their own registry.
type Metrics struct {
	Registry      *prometheus.Registry
	Requests      *prometheus.CounterVec
	Duration      *prometheus.HistogramVec
	Manifests     *prometheus.CounterVec
	BytesServed   prometheus.Counter
	Uploads       *prometheus.CounterVec
	UploadedBytes prometheus.Counter
	Reports       *prometheus.CounterVec
	RateLimited   *prometheus.CounterVec
}

// New registers the collectors and a build_info gauge.
func New(version string) *Metrics {
	r := prometheus.NewRegistry()
	m := &Metrics{
		Registry: r,
		Requests: prometheus.NewCounterVec(prometheus.CounterOpts{Name: "hangar_http_requests_total", Help: "HTTP requests by route and status."}, []string{"route", "code"}),
		Duration: prometheus.NewHistogramVec(prometheus.HistogramOpts{Name: "hangar_http_request_duration_seconds", Help: "HTTP request duration by route.", Buckets: prometheus.DefBuckets}, []string{"route"}),
		Manifests: prometheus.NewCounterVec(prometheus.CounterOpts{Name: "hangar_manifest_requests_total", Help: "Manifest requests by product, channel, kind (channel or install) and status."},
			[]string{"product", "channel", "kind", "code"}),
		BytesServed:   prometheus.NewCounter(prometheus.CounterOpts{Name: "hangar_artifact_bytes_served_total", Help: "Artifact bytes sent to clients."}),
		Uploads:       prometheus.NewCounterVec(prometheus.CounterOpts{Name: "hangar_uploads_total", Help: "Artifact uploads by result."}, []string{"result"}),
		UploadedBytes: prometheus.NewCounter(prometheus.CounterOpts{Name: "hangar_upload_bytes_total", Help: "Bytes of accepted uploads."}),
		Reports:       prometheus.NewCounterVec(prometheus.CounterOpts{Name: "hangar_install_reports_total", Help: "Install reports by result."}, []string{"result"}),
		RateLimited:   prometheus.NewCounterVec(prometheus.CounterOpts{Name: "hangar_rate_limited_total", Help: "Requests refused by a rate limit, by limit."}, []string{"limit"}),
	}
	info := prometheus.NewGaugeVec(prometheus.GaugeOpts{Name: "hangar_build_info", Help: "Build information."}, []string{"version"})
	info.WithLabelValues(version).Set(1)
	r.MustRegister(m.Requests, m.Duration, m.Manifests, m.BytesServed, m.Uploads, m.UploadedBytes, m.Reports, m.RateLimited, info,
		collectors.NewGoCollector(), collectors.NewProcessCollector(collectors.ProcessCollectorOpts{}))
	return m
}

// Handler serves the registry.
func (m *Metrics) Handler() http.Handler {
	return promhttp.HandlerFor(m.Registry, promhttp.HandlerOpts{Registry: m.Registry})
}
