// SPDX-License-Identifier: MIT

package server

import (
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"

	"github.com/Imposter/hangar/internal/config"
	"github.com/Imposter/hangar/internal/db"
	"github.com/Imposter/hangar/internal/manifest"
	"github.com/Imposter/hangar/internal/semver"
	"github.com/Imposter/hangar/internal/storage"
)

// handleClient routes the public client API (spec sections 7 and 13.4).
func (s *Server) handleClient(w http.ResponseWriter, r *http.Request) {
	h := w.Header()
	h.Set("Access-Control-Allow-Origin", "*")
	h.Set("Access-Control-Expose-Headers", "ETag, Content-Length, Content-Range, Accept-Ranges, X-Request-ID")
	if r.Method == http.MethodOptions {
		r.Pattern = "OPTIONS /v1/"
		h.Set("Access-Control-Allow-Methods", "GET, HEAD, POST")
		h.Set("Access-Control-Allow-Headers", "If-None-Match, Range, If-Range, Content-Type, X-Hangar-Install-Key")
		h.Set("Access-Control-Max-Age", "86400")
		w.WriteHeader(http.StatusNoContent)
		return
	}
	seg := strings.Split(strings.TrimPrefix(r.URL.Path, "/v1/"), "/")
	get := r.Method == http.MethodGet || r.Method == http.MethodHead
	route := func(p string) { r.Pattern = p }
	if !s.clientLimit.Allow(ipKey(s.clientIP(r))) {
		route("/v1/ (rate limited)")
		s.metrics.RateLimited.WithLabelValues("client_ip").Inc()
		h.Set("Retry-After", "1")
		writeError(w, http.StatusTooManyRequests, "rate_limited", "too many requests")
		return
	}
	switch {
	case len(seg) == 1 && seg[0] == "keys" && get:
		route("GET /v1/keys")
		s.handleKeys(w, r)
	case len(seg) == 3 && seg[0] == "artifacts" && get:
		route("GET /v1/artifacts/{sha256}/{name}")
		s.handlePublicArtifact(w, r, seg[1], seg[2])
	case len(seg) == 2 && seg[1] == "releases" && get:
		route("GET /v1/{product}/releases")
		s.handleReleaseList(w, r, seg[0])
	case len(seg) == 3 && seg[1] == "releases" && get:
		route("GET /v1/{product}/releases/{version}")
		s.handleReleaseOne(w, r, seg[0], seg[2], false)
	case len(seg) == 4 && seg[1] == "releases" && seg[3] == "notes" && get:
		route("GET /v1/{product}/releases/{version}/notes")
		s.handleReleaseOne(w, r, seg[0], seg[2], true)
	case len(seg) == 4 && seg[1] == "installs" && seg[3] == "manifest.json" && get:
		route("GET /v1/{product}/installs/{install_id}/manifest.json")
		s.handleInstallManifest(w, r, seg[0], seg[2])
	case len(seg) == 4 && seg[1] == "installs" && seg[3] == "report" && r.Method == http.MethodPost:
		route("POST /v1/{product}/installs/{install_id}/report")
		s.handleReport(w, r, seg[0], seg[2])
	case len(seg) == 3 && seg[2] == "manifest.json" && get:
		route("GET /v1/{product}/{channel}/manifest.json")
		s.handleChannelManifest(w, r, seg[0], seg[1])
	default:
		route("/v1/ (unmatched)")
		writeError(w, http.StatusNotFound, "not_found", "no such endpoint")
	}
}

func (s *Server) handleKeys(w http.ResponseWriter, r *http.Request) {
	keys := []manifest.Key{}
	if s.signer != nil {
		keys = append(keys, s.signer.JWK())
	}
	for _, k := range s.cfg.Signing.RetiredKeys {
		keys = append(keys, manifest.Key{Kid: k.Kid, Alg: "Ed25519", X: k.X})
	}
	w.Header().Set("Cache-Control", "public, max-age=300")
	writeJSON(w, http.StatusOK, map[string]any{"keys": keys})
}

// clientProduct loads a product for the client API, or answers 404.
func (s *Server) clientProduct(w http.ResponseWriter, r *http.Request, slug string) (*db.Product, bool) {
	p, err := s.db.Product(r.Context(), slug)
	if errors.Is(err, db.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "no product "+slug)
		return nil, false
	}
	if err != nil {
		s.writeDBError(w, r, err)
		return nil, false
	}
	return p, true
}

func (s *Server) countManifest(p, channel, kind string, code int) {
	s.metrics.Manifests.WithLabelValues(p, channel, kind, strconv.Itoa(code)).Inc()
}

// manifestFor builds the manifest of rel for a platform. It answers the error itself and
// returns nil when there is no artifact to offer.
func (s *Server) manifestFor(w http.ResponseWriter, r *http.Request, p *db.Product, channel string, rel *db.Release, platform string) *manifest.Manifest {
	arts, err := s.db.Artifacts(r.Context(), rel.ID)
	if err != nil {
		s.writeDBError(w, r, err)
		return nil
	}
	art, err := db.SelectArtifact(arts, platform)
	var pr *db.ErrPlatformRequired
	switch {
	case errors.As(err, &pr):
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "platform_required", "message": "this release has several platforms; add ?platform=", "platforms": pr.Platforms})
		return nil
	case errors.Is(err, db.ErrNoArtifact):
		writeError(w, http.StatusNotFound, "no_artifact", "release "+rel.Version+" has no installable artifact for this platform")
		return nil
	case err != nil:
		s.writeDBError(w, r, err)
		return nil
	}
	base := s.baseURL(r)
	m := &manifest.Manifest{
		Product: p.Slug, Channel: channel, Platform: art.Platform, Version: rel.Version, Name: art.Name, ContentType: art.ContentType,
		Size: art.Size, SHA256: art.SHA256, URL: s.publicArtifactURL(base, art),
	}
	if req := db.DecodeStringMap(rel.Requires); len(req) > 0 {
		m.Requires = req
	}
	if rel.PublishedAt != nil {
		m.ReleasedAt = manifest.FormatTime(*rel.PublishedAt)
	}
	if rel.Notes != "" {
		m.NotesURL = base + "/v1/" + p.Slug + "/releases/" + escapeVersion(rel.Version) + "/notes"
		m.Notes = manifest.Summary(rel.Notes, 280)
	}
	if s.cfg.Manifest.RedirectDownloads {
		if u, err := s.store.PresignGet(r.Context(), art.Key, s.cfg.Manifest.PresignTTL.D()); err == nil {
			m.URL = u
		} else {
			s.log.Warn("presigning a download", "key", art.Key, "err", err)
		}
	}
	return m
}

func escapeVersion(v string) string { return strings.ReplaceAll(v, "+", "%2B") }

// writeManifest serves a manifest with its ETag, honouring If-None-Match.
func (s *Server) writeManifest(w http.ResponseWriter, r *http.Request, m *manifest.Manifest, cacheControl string) int {
	body, err := manifest.Encode(*m, s.signer)
	if err != nil {
		s.writeDBError(w, r, err)
		return http.StatusInternalServerError
	}
	tag := manifest.ETag(body)
	h := w.Header()
	h.Set("ETag", tag)
	h.Set("Cache-Control", cacheControl)
	h.Set("Vary", "Accept-Encoding")
	if etagMatch(r.Header.Get("If-None-Match"), tag) {
		w.WriteHeader(http.StatusNotModified)
		return http.StatusNotModified
	}
	h.Set("Content-Type", "application/json")
	h.Set("Content-Length", strconv.Itoa(len(body)))
	w.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		w.Write(body)
	}
	return http.StatusOK
}

// etagMatch reports whether an If-None-Match header names tag (weak comparison).
func etagMatch(header, tag string) bool {
	if header == "" {
		return false
	}
	for _, t := range strings.Split(header, ",") {
		t = strings.TrimSpace(t)
		if t == "*" || strings.TrimPrefix(t, "W/") == tag {
			return true
		}
	}
	return false
}

var platformParamRe = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,62}$`)

// notNewer reports whether rel is not newer than current (current is valid semver).
func notNewer(rel, current string) bool {
	c, err := semver.Compare(rel, current)
	return err == nil && c <= 0
}

func (s *Server) handleChannelManifest(w http.ResponseWriter, r *http.Request, product, channel string) {
	p, ok := s.clientProduct(w, r, product)
	if !ok {
		return
	}
	q := r.URL.Query()
	platform, current := q.Get("platform"), q.Get("current")
	if platform != "" && !platformParamRe.MatchString(platform) {
		writeError(w, http.StatusBadRequest, "bad_platform", "platform must be a slug")
		return
	}
	if current != "" && !semver.Valid(current) {
		writeError(w, http.StatusBadRequest, "bad_version", "current must be a semantic version")
		return
	}
	s.serveChannelManifest(w, r, p, channel, platform, current)
}

func (s *Server) serveChannelManifest(w http.ResponseWriter, r *http.Request, p *db.Product, channel, platform, current string) {
	res, err := s.db.NewResolver(r.Context(), p)
	if err != nil {
		s.writeDBError(w, r, err)
		return
	}
	if res.Channels[channel] == nil {
		writeError(w, http.StatusNotFound, "not_found", "no channel "+channel)
		return
	}
	rel := res.Anonymous(channel, s.cfg.Rollouts.AnonymousFollowNew)
	if rel == nil {
		s.countManifest(p.Slug, channel, "channel", http.StatusNotFound)
		writeError(w, http.StatusNotFound, "no_release", "the channel has no release")
		return
	}
	if current != "" && notNewer(rel.Version, current) {
		s.countManifest(p.Slug, channel, "channel", http.StatusNoContent)
		w.Header().Set("Cache-Control", "public, max-age="+strconv.Itoa(*s.cfg.Manifest.CacheMaxAge))
		w.WriteHeader(http.StatusNoContent)
		return
	}
	m := s.manifestFor(w, r, p, channel, rel, platform)
	if m == nil {
		return
	}
	code := s.writeManifest(w, r, m, "public, max-age="+strconv.Itoa(*s.cfg.Manifest.CacheMaxAge))
	s.countManifest(p.Slug, channel, "channel", code)
}

// installKeyOK checks X-Hangar-Install-Key when the product has a key.
func (s *Server) installKeyOK(w http.ResponseWriter, r *http.Request, p *db.Product) bool {
	if p.InstallKeyHash == "" {
		return true
	}
	got := r.Header.Get("X-Hangar-Install-Key")
	if got == "" || subtle.ConstantTimeCompare([]byte(db.Hash(got)), []byte(p.InstallKeyHash)) != 1 {
		writeError(w, http.StatusUnauthorized, "install_key_required", "this product needs a valid X-Hangar-Install-Key")
		return false
	}
	return true
}

func (s *Server) installAllowed(w http.ResponseWriter, p *db.Product, id string) bool {
	if !s.installLimit.Allow(p.Slug + "/" + id) {
		s.metrics.RateLimited.WithLabelValues("install").Inc()
		w.Header().Set("Retry-After", "5")
		writeError(w, http.StatusTooManyRequests, "rate_limited", "this install is asking too often")
		return false
	}
	return true
}

func (s *Server) handleInstallManifest(w http.ResponseWriter, r *http.Request, product, id string) {
	p, ok := s.clientProduct(w, r, product)
	if !ok {
		return
	}
	if !s.installKeyOK(w, r, p) {
		return
	}
	if !db.ValidInstallID(id) {
		writeError(w, http.StatusBadRequest, "bad_install_id", "install IDs are 1-128 of A-Z a-z 0-9 . _ : -")
		return
	}
	q := r.URL.Query()
	requested, platform, current := q.Get("channel"), q.Get("platform"), q.Get("current")
	if requested != "" && !config.ValidSlug(requested) {
		writeError(w, http.StatusBadRequest, "bad_channel", "channel must be a slug")
		return
	}
	if platform != "" && !platformParamRe.MatchString(platform) {
		writeError(w, http.StatusBadRequest, "bad_platform", "platform must be a slug")
		return
	}
	if current != "" && !semver.Valid(current) {
		writeError(w, http.StatusBadRequest, "bad_version", "current must be a semantic version")
		return
	}
	var facts map[string]string
	for k, v := range q {
		if f, ok := strings.CutPrefix(k, "req."); ok && len(v) > 0 {
			if facts == nil {
				facts = map[string]string{}
			}
			facts[f] = v[0]
		}
	}
	if !s.installAllowed(w, p, id) {
		return
	}
	in, err := s.db.TouchInstall(r.Context(), p, id, db.Contact{Requested: requested, Version: current, Platform: platform, Facts: facts, IP: s.storedIP(s.clientIP(r))}, p.AutoRegister)
	if errors.Is(err, db.ErrNotFound) {
		// Unknown install and no auto-register: the plain channel manifest, nothing stored.
		ch := requested
		if ch == "" {
			ch = p.DefaultChannel
		}
		s.serveChannelManifest(w, r, p, ch, platform, current)
		return
	}
	if err != nil {
		s.writeDBError(w, r, err)
		return
	}
	res, err := s.db.NewResolver(r.Context(), p)
	if err != nil {
		s.writeDBError(w, r, err)
		return
	}
	eff := res.Resolve(in.InstallID, in.RequestedChannel, in.AssignedChannel, in.PinnedVersion)
	if eff.Release == nil {
		s.countManifest(p.Slug, eff.Channel, "install", http.StatusNotFound)
		writeError(w, http.StatusNotFound, "no_release", "no release for this install")
		return
	}
	downgrade := false
	if current != "" {
		c, _ := semver.Compare(eff.Release.Version, current)
		switch {
		case c == 0, c < 0 && !eff.Pinned:
			// Up to date, or (unpinned) already newer than the channel.
			s.countManifest(p.Slug, eff.Channel, "install", http.StatusNoContent)
			w.Header().Set("Cache-Control", "private, no-cache")
			w.WriteHeader(http.StatusNoContent)
			return
		case c < 0:
			downgrade = true // a pin below what the install runs: an intentional downgrade
		}
	}
	if platform == "" {
		platform = in.Platform
	}
	m := s.manifestFor(w, r, p, eff.Channel, eff.Release, platform)
	if m == nil {
		return
	}
	m.InstallChannel, m.Pinned, m.Downgrade = eff.Channel, eff.Pinned, downgrade
	code := s.writeManifest(w, r, m, "private, no-cache")
	s.countManifest(p.Slug, eff.Channel, "install", code)
}

func (s *Server) handleReport(w http.ResponseWriter, r *http.Request, product, id string) {
	p, ok := s.clientProduct(w, r, product)
	if !ok {
		return
	}
	if !s.installKeyOK(w, r, p) {
		return
	}
	if !db.ValidInstallID(id) {
		writeError(w, http.StatusBadRequest, "bad_install_id", "install IDs are 1-128 of A-Z a-z 0-9 . _ : -")
		return
	}
	var in struct {
		Version  string `json:"version"`
		Result   string `json:"result"`
		Detail   string `json:"detail"`
		Platform string `json:"platform"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 8<<10)).Decode(&in); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", "invalid JSON")
		return
	}
	if !db.ValidResult(in.Result) {
		writeError(w, http.StatusBadRequest, "bad_result", "result must be ok, failed or rolled_back")
		return
	}
	if len(in.Version) > 128 || (in.Version != "" && !semver.Valid(in.Version)) {
		writeError(w, http.StatusBadRequest, "bad_version", "version must be a semantic version")
		return
	}
	if in.Platform != "" && !platformParamRe.MatchString(in.Platform) {
		writeError(w, http.StatusBadRequest, "bad_platform", "platform must be a slug")
		return
	}
	if r := []rune(in.Detail); len(r) > 256 {
		in.Detail = string(r[:256])
	}
	if !s.installAllowed(w, p, id) {
		return
	}
	_, err := s.db.ReportInstall(r.Context(), p, id, db.Report{Version: in.Version, Result: in.Result, Detail: in.Detail, Platform: in.Platform, IP: s.storedIP(s.clientIP(r))}, p.AutoRegister)
	if err != nil && !errors.Is(err, db.ErrNotFound) {
		s.writeDBError(w, r, err)
		return
	}
	s.metrics.Reports.WithLabelValues(in.Result).Inc()
	writeJSON(w, http.StatusAccepted, map[string]bool{"stored": err == nil})
}

// ---- releases for changelogs (7.3) ---------------------------------------------------------

type clientArtifact struct {
	Platform    string `json:"platform"`
	Name        string `json:"name"`
	URL         string `json:"url"`
	ContentType string `json:"content_type"`
	Size        int64  `json:"size"`
	SHA256      string `json:"sha256"`
}

type clientRelease struct {
	Version     string            `json:"version"`
	ReleasedAt  string            `json:"released_at,omitempty"`
	Channels    []string          `json:"channels"`
	Notes       string            `json:"notes"`
	NotesURL    string            `json:"notes_url"`
	Requires    map[string]string `json:"requires,omitempty"`
	Platform    string            `json:"platform,omitempty"`
	Name        string            `json:"name,omitempty"`
	URL         string            `json:"url,omitempty"`
	ContentType string            `json:"content_type,omitempty"`
	Size        *int64            `json:"size,omitempty"`
	SHA256      string            `json:"sha256,omitempty"`
	Artifacts   []clientArtifact  `json:"artifacts"`
}

func (s *Server) clientRelease(r *http.Request, p *db.Product, rel *db.Release, arts []*db.Artifact, chans []string, platform string) clientRelease {
	base := s.baseURL(r)
	out := clientRelease{Version: rel.Version, Channels: chans, Notes: rel.Notes, NotesURL: base + "/v1/" + p.Slug + "/releases/" + escapeVersion(rel.Version) + "/notes", Artifacts: []clientArtifact{}}
	if out.Channels == nil {
		out.Channels = []string{}
	}
	if req := db.DecodeStringMap(rel.Requires); len(req) > 0 {
		out.Requires = req
	}
	if rel.PublishedAt != nil {
		out.ReleasedAt = manifest.FormatTime(*rel.PublishedAt)
	}
	for _, a := range db.Installables(arts) {
		out.Artifacts = append(out.Artifacts, clientArtifact{Platform: a.Platform, Name: a.Name, URL: s.publicArtifactURL(base, a), ContentType: a.ContentType, Size: a.Size, SHA256: a.SHA256})
	}
	if a, err := db.SelectArtifact(arts, platform); err == nil {
		size := a.Size
		out.Platform, out.Name, out.URL, out.ContentType, out.Size, out.SHA256 = a.Platform, a.Name, s.publicArtifactURL(base, a), a.ContentType, &size, a.SHA256
	}
	return out
}

func (s *Server) handleReleaseList(w http.ResponseWriter, r *http.Request, product string) {
	p, ok := s.clientProduct(w, r, product)
	if !ok {
		return
	}
	platform := r.URL.Query().Get("platform")
	rels, err := s.db.PublishedReleases(r.Context(), p.ID)
	if err != nil {
		s.writeDBError(w, r, err)
		return
	}
	ids := make([]uint, len(rels))
	for i, x := range rels {
		ids[i] = x.ID
	}
	arts, err := s.db.ArtifactsFor(r.Context(), ids)
	if err != nil {
		s.writeDBError(w, r, err)
		return
	}
	chans, err := s.db.CurrentChannels(r.Context(), p.ID)
	if err != nil {
		s.writeDBError(w, r, err)
		return
	}
	out := make([]clientRelease, 0, len(rels))
	for _, x := range rels {
		out = append(out, s.clientRelease(r, p, x, arts[x.ID], chans[x.ID], platform))
	}
	w.Header().Set("Cache-Control", "public, max-age="+strconv.Itoa(*s.cfg.Manifest.CacheMaxAge))
	writeJSON(w, http.StatusOK, map[string]any{"product": p.Slug, "releases": out})
}

func (s *Server) handleReleaseOne(w http.ResponseWriter, r *http.Request, product, version string, notesOnly bool) {
	p, ok := s.clientProduct(w, r, product)
	if !ok {
		return
	}
	rel, err := s.db.Release(r.Context(), p.ID, version)
	if errors.Is(err, db.ErrNotFound) || (err == nil && rel.State == db.StateDraft) {
		writeError(w, http.StatusNotFound, "not_found", "no release "+version)
		return
	}
	if err != nil {
		s.writeDBError(w, r, err)
		return
	}
	if rel.State == db.StateYanked {
		writeError(w, http.StatusGone, "yanked", "release "+rel.Version+" was withdrawn")
		return
	}
	w.Header().Set("Cache-Control", "public, max-age="+strconv.Itoa(*s.cfg.Manifest.CacheMaxAge))
	if notesOnly {
		w.Header().Set("Content-Type", "text/markdown; charset=utf-8")
		w.Write([]byte(rel.Notes))
		return
	}
	arts, err := s.db.Artifacts(r.Context(), rel.ID)
	if err != nil {
		s.writeDBError(w, r, err)
		return
	}
	chans, err := s.db.CurrentChannels(r.Context(), p.ID)
	if err != nil {
		s.writeDBError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, s.clientRelease(r, p, rel, arts, chans[rel.ID], r.URL.Query().Get("platform")))
}

// ---- artifact downloads (7.2) --------------------------------------------------------------

func (s *Server) handlePublicArtifact(w http.ResponseWriter, r *http.Request, sha, name string) {
	if !storage.ValidSHA256(sha) {
		writeError(w, http.StatusNotFound, "not_found", "no such artifact")
		return
	}
	art, err := s.db.PublicArtifact(r.Context(), sha, name)
	switch {
	case errors.Is(err, db.ErrNotFound):
		writeError(w, http.StatusNotFound, "not_found", "no such artifact")
		return
	case errors.Is(err, db.ErrGone):
		writeError(w, http.StatusGone, "yanked", "every release with this artifact was withdrawn")
		return
	case err != nil:
		s.writeDBError(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	s.serveArtifact(w, r, art)
}

// serveArtifact streams an artifact with Range, HEAD, ETag and If-None-Match support.
func (s *Server) serveArtifact(w http.ResponseWriter, r *http.Request, art *db.Artifact) {
	h := w.Header()
	tag := `"` + art.SHA256 + `"`
	h.Set("ETag", tag)
	h.Set("Accept-Ranges", "bytes")
	h.Set("Content-Type", art.ContentType)
	h.Set("Content-Disposition", `attachment; filename="`+art.Name+`"`)
	if etagMatch(r.Header.Get("If-None-Match"), tag) {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	rangeHdr := r.Header.Get("Range")
	if ir := r.Header.Get("If-Range"); ir != "" && ir != tag {
		rangeHdr = ""
	}
	rng, err := parseRange(rangeHdr, art.Size)
	if errors.Is(err, errUnsatisfiable) {
		h.Set("Content-Range", "bytes */"+strconv.FormatInt(art.Size, 10))
		writeError(w, http.StatusRequestedRangeNotSatisfiable, "bad_range", "the range is outside the artifact")
		return
	}
	status, length := http.StatusOK, art.Size
	var srng *storage.Range
	if err == nil && rng != nil {
		status, length = http.StatusPartialContent, rng.Length
		srng = rng
		h.Set("Content-Range", "bytes "+strconv.FormatInt(rng.Start, 10)+"-"+strconv.FormatInt(rng.Start+rng.Length-1, 10)+"/"+strconv.FormatInt(art.Size, 10))
	}
	h.Set("Content-Length", strconv.FormatInt(length, 10))
	if r.Method == http.MethodHead {
		w.WriteHeader(status)
		return
	}
	body, _, err := s.store.Open(r.Context(), art.Key, srng)
	if err != nil {
		h.Del("Content-Length")
		h.Del("Content-Range")
		h.Del("Content-Disposition")
		s.log.Error("opening an artifact", "key", art.Key, "err", err)
		writeError(w, http.StatusBadGateway, "storage", "the artifact can't be read from storage")
		return
	}
	defer body.Close()
	w.WriteHeader(status)
	n, _ := io.CopyN(w, body, length)
	s.metrics.BytesServed.Add(float64(n))
}

var errUnsatisfiable = errors.New("range not satisfiable")

// parseRange reads a Range header for an object of size bytes. It returns nil (serve it
// whole) for no header, a header in another unit, several ranges or a malformed one, as
// RFC 9110 allows; errUnsatisfiable for a single range outside the object.
func parseRange(h string, size int64) (*storage.Range, error) {
	spec, ok := strings.CutPrefix(h, "bytes=")
	if h == "" || !ok || strings.Contains(spec, ",") {
		return nil, nil
	}
	spec = strings.TrimSpace(spec)
	first, last, ok := strings.Cut(spec, "-")
	if !ok {
		return nil, nil
	}
	if first == "" { // suffix: the last N bytes
		n, err := strconv.ParseInt(last, 10, 64)
		if err != nil || n < 0 {
			return nil, nil
		}
		if n == 0 || size == 0 {
			return nil, errUnsatisfiable
		}
		n = min(n, size)
		return &storage.Range{Start: size - n, Length: n}, nil
	}
	start, err := strconv.ParseInt(first, 10, 64)
	if err != nil || start < 0 {
		return nil, nil
	}
	if start >= size {
		return nil, errUnsatisfiable
	}
	end := size - 1
	if last != "" {
		e, err := strconv.ParseInt(last, 10, 64)
		if err != nil || e < start {
			return nil, nil
		}
		end = min(e, size-1)
	}
	return &storage.Range{Start: start, Length: end - start + 1}, nil
}
