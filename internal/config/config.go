// SPDX-License-Identifier: MIT

// Package config loads Hangar's configuration: a YAML file, then HANGAR_* environment
// overrides, then secrets read from *_file keys, then defaults and validation.
package config

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/Imposter/hangar/internal/claimpath"
	"gopkg.in/yaml.v3"
)

// Config is the whole configuration file.
type Config struct {
	baseDir string // the config file's directory, for relative paths
	// Listen is the address of the HTTP server, for example ":8080".
	Listen string `yaml:"listen"`
	// MetricsListen, when set, serves /metrics on its own address instead of on Listen.
	MetricsListen string `yaml:"metrics_listen"`
	// PublicURL is the server's external base URL, without a trailing slash. Manifest URLs
	// and the OIDC redirect URL are built from it. Empty: derived from each request.
	PublicURL string `yaml:"public_url"`
	// TrustedProxies are the CIDRs (or single IPs) whose X-Forwarded-For and
	// X-Forwarded-Proto headers are believed.
	TrustedProxies []string `yaml:"trusted_proxies"`

	Log      Log      `yaml:"log"`
	Database Database `yaml:"database"`
	Storage  Storage  `yaml:"storage"`
	Auth     Auth     `yaml:"auth"`
	Manifest Manifest `yaml:"manifest"`
	Signing  Signing  `yaml:"signing"`
	Limits   Limits   `yaml:"limits"`
	Installs Installs `yaml:"installs"`
	Rollouts Rollouts `yaml:"rollouts"`
	Web      Web      `yaml:"web"`
	// Telemetry exports metrics and traces over OTLP. Off unless telemetry.otlp.endpoint
	// is set. /metrics (Prometheus) is served either way.
	Telemetry Telemetry `yaml:"telemetry"`

	trusted []*net.IPNet
}

type Log struct {
	// Level is debug, info, warn or error.
	Level string `yaml:"level"`
	// Format is json (default) or text.
	Format string `yaml:"format"`
}

type Database struct {
	// Driver is sqlite (default) or postgres.
	Driver string `yaml:"driver"`
	// DSN is a SQLite file path or file: URI, or a PostgreSQL URL or keyword string.
	DSN     string `yaml:"dsn" file:"dsn_file"`
	DSNFile string `yaml:"dsn_file"`
}

type Storage struct {
	// Driver is fs (default) or s3.
	Driver string    `yaml:"driver"`
	FS     FSStorage `yaml:"fs"`
	S3     S3Storage `yaml:"s3"`
	// StagingDir holds chunked uploads in progress when the store isn't S3 (S3 takes the
	// parts as a multipart upload). Default: "staging" next to fs.dir, so data/staging. Keep
	// it on a real disk with room for the largest upload, never a tmpfs, and on the same
	// filesystem as fs.dir so finishing an upload is a rename.
	StagingDir string `yaml:"staging_dir"`
}

type FSStorage struct {
	// Dir holds the objects. Default data/objects.
	Dir string `yaml:"dir"`
}

type S3Storage struct {
	Endpoint            string   `yaml:"endpoint"`
	Region              string   `yaml:"region"`
	Bucket              string   `yaml:"bucket"`
	Prefix              string   `yaml:"prefix"`
	AccessKeyID         string   `yaml:"access_key_id" file:"access_key_id_file"`
	AccessKeyIDFile     string   `yaml:"access_key_id_file"`
	SecretAccessKey     string   `yaml:"secret_access_key" file:"secret_access_key_file"`
	SecretAccessKeyFile string   `yaml:"secret_access_key_file"`
	UsePathStyle        bool     `yaml:"use_path_style"`
	InsecureSkipVerify  bool     `yaml:"insecure_skip_verify"`
	PartSize            ByteSize `yaml:"part_size"`
}

type Auth struct {
	// Issuer is the OIDC provider's issuer URL. Empty disables OIDC sign-in and bearer tokens.
	Issuer string `yaml:"issuer"`
	// ProviderName is shown on the sign-in button. Default: the issuer's host.
	ProviderName     string `yaml:"provider_name"`
	ClientID         string `yaml:"client_id"`
	ClientSecret     string `yaml:"client_secret" file:"client_secret_file"`
	ClientSecretFile string `yaml:"client_secret_file"`
	// RedirectURL defaults to public_url + /auth/callback.
	RedirectURL string   `yaml:"redirect_url"`
	Scopes      []string `yaml:"scopes"`
	// Audience is the value bearer tokens' aud must contain. Default: public_url.
	Audience string `yaml:"audience"`
	// TokenTypes are the accepted JWT typ headers. Default ["at+jwt"].
	TokenTypes []string `yaml:"token_types"`
	// Algorithms are the accepted JWS algorithms (asymmetric only).
	Algorithms []string `yaml:"algorithms"`
	// RolesClaim is the claim path holding roles (see docs/decisions.md for the syntax).
	RolesClaim   string    `yaml:"roles_claim"`
	Roles        RoleNames `yaml:"roles"`
	AllowAnyUser bool      `yaml:"allow_any_user"`
	// ServiceClients gives OAuth clients that act as themselves (client credentials, no
	// user, so no roles claim) a level: viewer, publisher or admin, by client ID. A token
	// counts as the client's own when its sub equals its client_id (or azp).
	ServiceClients map[string]string `yaml:"service_clients"`
	SessionTTL     Duration          `yaml:"session_ttl"`
	// JWKSRefreshInterval is the minimum time between JWKS refetches for unknown kids.
	JWKSRefreshInterval Duration      `yaml:"jwks_refresh_interval"`
	Introspection       Introspection `yaml:"introspection"`
	// DevUser enables the development auth mode: /auth/login signs in as this user without
	// a provider. Refused unless listen is a loopback address.
	DevUser *DevUser `yaml:"dev_user"`
}

type RoleNames struct {
	Viewer    string `yaml:"viewer"`
	Publisher string `yaml:"publisher"`
	Admin     string `yaml:"admin"`
}

type Introspection struct {
	Enabled bool `yaml:"enabled"`
	// Endpoint defaults to the provider's introspection_endpoint from discovery.
	Endpoint         string `yaml:"endpoint"`
	ClientID         string `yaml:"client_id"`
	ClientSecret     string `yaml:"client_secret" file:"client_secret_file"`
	ClientSecretFile string `yaml:"client_secret_file"`
}

type DevUser struct {
	Sub   string `yaml:"sub"`
	Name  string `yaml:"name"`
	Email string `yaml:"email"`
	// Roles are role names (as configured in auth.roles) or the levels viewer, publisher, admin.
	Roles []string `yaml:"roles"`
}

type Manifest struct {
	CacheMaxAge       *int     `yaml:"cache_max_age"`
	RedirectDownloads bool     `yaml:"redirect_downloads"`
	PresignTTL        Duration `yaml:"presign_ttl"`
}

type Signing struct {
	// KeyFile is a PEM PKCS#8 Ed25519 private key (hangar keygen writes one).
	KeyFile string `yaml:"key_file"`
	Kid     string `yaml:"kid"`
	// RetiredKeys are earlier public keys still published at /v1/keys.
	RetiredKeys []RetiredKey `yaml:"retired_keys"`
}

type RetiredKey struct {
	Kid string `yaml:"kid"`
	// X is the base64url raw Ed25519 public key.
	X string `yaml:"x"`
}

type Limits struct {
	// MaxUpload is the largest artifact (default 2 GiB; at most 5 GiB with s3).
	MaxUpload ByteSize `yaml:"max_upload"`
	// SinglePutMax is the most one upload request may carry (default 95 MiB). Larger files
	// go up in parts. Cloudflare's Free and Pro plans refuse request bodies over 100 MB.
	SinglePutMax ByteSize `yaml:"single_put_max"`
	// PartSizeMax is the largest part of a chunked upload (default 32 MiB, at most 95 MiB,
	// under Cloudflare's 100 MB request limit). Clients pick sizes up to it, aiming for parts
	// that take 20-30 s, since proxies limit how long reading one request may take.
	PartSizeMax ByteSize `yaml:"part_size_max"`
	// UploadTTL is how long a chunked upload lives after its last part (default 24h).
	UploadTTL Duration `yaml:"upload_ttl"`
	// ClientRPSPerIP is the sustained rate of client API (/v1) requests per client IP. 0: no
	// limit. The name follows the spec's example configuration.
	ClientRPSPerIP *float64 `yaml:"client_rps_per_ip"`
	ClientBurst    int      `yaml:"client_burst"`
	// InstallRPS is the sustained rate of install manifest and report requests per install.
	InstallRPS   float64 `yaml:"install_rps"`
	InstallBurst int     `yaml:"install_burst"`
	// AuthFailuresPerMinute is how many failed sign-ins or bearer tokens one IP may send a
	// minute before getting 429s.
	AuthFailuresPerMinute int `yaml:"auth_failures_per_minute"`
}

type Installs struct {
	// StoreFullIP keeps installs' whole addresses instead of their /24 (IPv4) or /48 (IPv6).
	StoreFullIP bool `yaml:"store_full_ip"`
}

type Rollouts struct {
	// AnonymousFollowNew gives plain channel manifests a channel's new release while it is
	// still being rolled out, instead of the previous one.
	AnonymousFollowNew bool `yaml:"anonymous_follow_new"`
}

type Web struct {
	// Dir serves the UI from a directory instead of the embedded build.
	Dir string `yaml:"dir"`
}

// Duration is a time.Duration written as "12h" or "30s".
type Duration time.Duration

func (d *Duration) UnmarshalYAML(n *yaml.Node) error {
	v, err := time.ParseDuration(n.Value)
	if err != nil {
		return err
	}
	*d = Duration(v)
	return nil
}

func (d Duration) D() time.Duration { return time.Duration(d) }

var slugRe = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,62}$`)

// ValidSlug reports whether s is a valid product or channel slug.
func ValidSlug(s string) bool { return slugRe.MatchString(s) }

// Load reads the file at path (empty: no file), applies environment overrides from env
// (nil: os.Environ), reads *_file secrets and validates the result.
func Load(path string) (*Config, error) {
	return LoadWith(path, os.LookupEnv)
}

// LoadWith is Load with a custom environment lookup, for tests.
func LoadWith(path string, lookup func(string) (string, bool)) (*Config, error) {
	c := &Config{}
	baseDir := "."
	if path != "" {
		raw, err := os.ReadFile(path)
		if err != nil {
			return nil, err
		}
		dec := yaml.NewDecoder(bytes.NewReader(raw))
		dec.KnownFields(true)
		if err := dec.Decode(c); err != nil && !errors.Is(err, io.EOF) {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
		baseDir = filepath.Dir(path)
	}
	if err := applyEnv(c, "HANGAR", lookup); err != nil {
		return nil, err
	}
	if err := readFiles(c, baseDir); err != nil {
		return nil, err
	}
	c.baseDir = baseDir
	if err := c.finish(); err != nil {
		return nil, err
	}
	return c, nil
}

func def[T comparable](v *T, d T) {
	var zero T
	if *v == zero {
		*v = d
	}
}

func (c *Config) finish() error {
	def(&c.Listen, ":8080")
	def(&c.Log.Level, "info")
	def(&c.Log.Format, "json")
	def(&c.Database.Driver, "sqlite")
	def(&c.Database.DSN, "data/hangar.db")
	def(&c.Storage.Driver, "fs")
	def(&c.Storage.FS.Dir, "data/objects")
	def(&c.Storage.S3.Region, "us-east-1")
	def(&c.Storage.S3.PartSize, 8<<20)
	c.PublicURL = strings.TrimRight(c.PublicURL, "/")
	if c.PublicURL == "" && IsLoopbackListen(c.Listen) {
		// Only this machine can connect, so the listen address is the URL.
		c.PublicURL = "http://" + c.Listen
	}
	a := &c.Auth
	def(&a.RolesClaim, "roles")
	def(&a.Roles.Viewer, "hangar:viewer")
	def(&a.Roles.Publisher, "hangar:publisher")
	def(&a.Roles.Admin, "hangar:admin")
	def(&a.SessionTTL, Duration(12*time.Hour))
	def(&a.JWKSRefreshInterval, Duration(30*time.Second))
	def(&a.Audience, c.PublicURL)
	if len(a.TokenTypes) == 0 {
		a.TokenTypes = []string{"at+jwt"}
	}
	if len(a.Algorithms) == 0 {
		a.Algorithms = []string{"RS256", "RS384", "RS512", "PS256", "PS384", "PS512", "ES256", "ES384", "ES512", "EdDSA"}
	}
	if len(a.Scopes) == 0 {
		a.Scopes = []string{"openid", "profile", "email"}
	}
	if a.RedirectURL == "" && c.PublicURL != "" {
		a.RedirectURL = c.PublicURL + "/auth/callback"
	}
	if a.ProviderName == "" && a.Issuer != "" {
		if u, err := url.Parse(a.Issuer); err == nil {
			a.ProviderName = u.Host
		}
	}
	if c.Manifest.CacheMaxAge == nil {
		v := 60
		c.Manifest.CacheMaxAge = &v
	}
	def(&c.Manifest.PresignTTL, Duration(15*time.Minute))
	def(&c.Limits.MaxUpload, 2<<30)
	def(&c.Limits.SinglePutMax, 95<<20)
	def(&c.Limits.PartSizeMax, 32<<20)
	def(&c.Limits.UploadTTL, Duration(24*time.Hour))
	if c.Storage.StagingDir == "" {
		c.Storage.StagingDir = filepath.Join(filepath.Dir(filepath.Clean(c.Storage.FS.Dir)), "staging")
	}
	if c.Limits.ClientRPSPerIP == nil {
		v := 5.0
		c.Limits.ClientRPSPerIP = &v
	}
	def(&c.Limits.ClientBurst, 20)
	def(&c.Limits.InstallRPS, 0.2)
	def(&c.Limits.InstallBurst, 10)
	def(&c.Limits.AuthFailuresPerMinute, 10)
	if err := c.finishTelemetry(c.baseDir); err != nil {
		return err
	}
	return c.validate()
}

func (c *Config) validate() error {
	var errs []error
	bad := func(format string, args ...any) { errs = append(errs, fmt.Errorf(format, args...)) }
	if _, _, err := net.SplitHostPort(c.Listen); err != nil {
		bad("listen: %v", err)
	}
	if c.MetricsListen != "" {
		if _, _, err := net.SplitHostPort(c.MetricsListen); err != nil {
			bad("metrics_listen: %v", err)
		}
	}
	if c.PublicURL == "" {
		bad("public_url: required unless listen is a loopback address; manifest, download and sign-in URLs are built from it, never from the request's Host")
	} else {
		u, err := url.Parse(c.PublicURL)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			bad("public_url: must be an absolute http(s) URL")
		}
	}
	for _, p := range c.TrustedProxies {
		if !strings.Contains(p, "/") {
			if strings.Contains(p, ":") {
				p += "/128"
			} else {
				p += "/32"
			}
		}
		_, n, err := net.ParseCIDR(p)
		if err != nil {
			bad("trusted_proxies: %v", err)
			continue
		}
		c.trusted = append(c.trusted, n)
	}
	switch c.Log.Level {
	case "debug", "info", "warn", "error":
	default:
		bad("log.level: must be debug, info, warn or error")
	}
	switch c.Log.Format {
	case "json", "text":
	default:
		bad("log.format: must be json or text")
	}
	switch c.Database.Driver {
	case "sqlite", "postgres":
	default:
		bad("database.driver: must be sqlite or postgres")
	}
	switch c.Storage.Driver {
	case "fs":
	case "s3":
		if c.Storage.S3.Bucket == "" {
			bad("storage.s3.bucket: required")
		}
		if p := c.Storage.S3.Prefix; p != "" && !strings.HasSuffix(p, "/") {
			c.Storage.S3.Prefix = p + "/"
		}
		if c.Storage.S3.PartSize < 5<<20 {
			bad("storage.s3.part_size: at least 5MiB")
		}
		if c.Limits.MaxUpload > 5<<30 {
			bad("limits.max_upload: at most 5GiB with the s3 driver")
		}
	default:
		bad("storage.driver: must be fs or s3")
	}
	a := &c.Auth
	if a.Issuer != "" {
		if a.ClientID == "" {
			bad("auth.client_id: required with auth.issuer")
		}
		if a.RedirectURL == "" {
			bad("auth.redirect_url: required when public_url is empty")
		}
		if a.Audience == "" {
			bad("auth.audience: required when public_url is empty")
		}
	}
	for _, alg := range a.Algorithms {
		if strings.HasPrefix(alg, "HS") || alg == "none" {
			bad("auth.algorithms: %s is not asymmetric", alg)
		}
	}
	if _, err := claimpath.Parse(a.RolesClaim); err != nil {
		bad("auth.roles_claim: %v", err)
	}
	if a.DevUser != nil {
		if a.DevUser.Sub == "" {
			a.DevUser.Sub = "dev"
		}
		if a.DevUser.Name == "" {
			a.DevUser.Name = "Developer"
		}
		if len(a.DevUser.Roles) == 0 {
			a.DevUser.Roles = []string{"admin"}
		}
		if !IsLoopbackListen(c.Listen) {
			bad("auth.dev_user: only allowed when listen is a loopback address (127.0.0.1, ::1 or localhost), not %q", c.Listen)
		}
	}
	for id, lvl := range a.ServiceClients {
		if lvl != "viewer" && lvl != "publisher" && lvl != "admin" {
			bad("auth.service_clients.%s: %q is not viewer, publisher or admin", id, lvl)
		}
	}
	if a.Introspection.Enabled && a.Issuer == "" && a.Introspection.Endpoint == "" {
		bad("auth.introspection: needs auth.issuer or an endpoint")
	}
	if c.Manifest.RedirectDownloads && c.Storage.Driver != "s3" {
		bad("manifest.redirect_downloads: needs the s3 storage driver")
	}
	if *c.Manifest.CacheMaxAge < 0 {
		bad("manifest.cache_max_age: must not be negative")
	}
	if c.Limits.SinglePutMax <= 0 || c.Limits.SinglePutMax > 95<<20 {
		bad("limits.single_put_max: must be between 1 byte and 95MiB (Cloudflare refuses request bodies over 100 MB)")
	}
	if c.Limits.PartSizeMax < 5<<20 || c.Limits.PartSizeMax > 95<<20 {
		bad("limits.part_size_max: must be between 5MiB (S3's multipart minimum) and 95MiB (Cloudflare refuses request bodies over 100 MB)")
	}
	if c.Limits.UploadTTL.D() < time.Minute {
		bad("limits.upload_ttl: must be at least 1m")
	}
	if c.Limits.MaxUpload <= 0 {
		bad("limits.max_upload: must be positive")
	}
	return errors.Join(errs...)
}

// IsLoopbackListen reports whether a listen address only accepts local connections.
func IsLoopbackListen(listen string) bool {
	host, _, err := net.SplitHostPort(listen)
	if err != nil {
		return false
	}
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// IsLoopbackHost reports whether a Host header (with or without a port) names this
// machine: localhost, or a loopback IP such as 127.0.0.1 or [::1].
func IsLoopbackHost(hostport string) bool {
	host := hostport
	if h, _, err := net.SplitHostPort(hostport); err == nil {
		host = h
	}
	host = strings.TrimSuffix(strings.TrimPrefix(host, "["), "]")
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// TrustedProxy reports whether ip is a configured proxy.
func (c *Config) TrustedProxy(ip net.IP) bool {
	for _, n := range c.trusted {
		if n.Contains(ip) {
			return true
		}
	}
	return false
}

// OIDCEnabled reports whether an OIDC provider is configured.
func (a *Auth) OIDCEnabled() bool { return a.Issuer != "" }
