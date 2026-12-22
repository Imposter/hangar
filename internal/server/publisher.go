// SPDX-License-Identifier: MIT

package server

import (
	"context"
	"errors"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"regexp"
	"strconv"
	"strings"

	"github.com/Imposter/hangar/internal/auth"
	"github.com/Imposter/hangar/internal/config"
	"github.com/Imposter/hangar/internal/db"
	"github.com/Imposter/hangar/internal/storage"
)

// product loads the {p} product, or answers 404.
func (s *Server) product(w http.ResponseWriter, r *http.Request) (*db.Product, bool) {
	p, err := s.db.Product(r.Context(), r.PathValue("p"))
	if err != nil {
		if errors.Is(err, db.ErrNotFound) {
			writeError(w, http.StatusNotFound, "not_found", "no product "+r.PathValue("p"))
		} else {
			s.writeDBError(w, r, err)
		}
		return nil, false
	}
	return p, true
}

// release loads the {v} release of p, or answers 404.
func (s *Server) release(w http.ResponseWriter, r *http.Request, p *db.Product) (*db.Release, bool) {
	rel, err := s.db.Release(r.Context(), p.ID, r.PathValue("v"))
	if err != nil {
		if errors.Is(err, db.ErrNotFound) {
			writeError(w, http.StatusNotFound, "not_found", "no release "+r.PathValue("v")+" of "+p.Slug)
		} else {
			s.writeDBError(w, r, err)
		}
		return nil, false
	}
	return rel, true
}

// deleteOrphans removes objects that no artifact references any more.
func (s *Server) deleteOrphans(ctx context.Context, keys []string) {
	ctx = context.WithoutCancel(ctx)
	for _, k := range keys {
		if used, err := s.db.KeyReferenced(ctx, k); err != nil || used {
			continue
		}
		if err := s.store.Delete(ctx, k); err != nil {
			s.log.Warn("deleting an unreferenced object", "key", k, "err", err)
		}
	}
}

// ---- products ------------------------------------------------------------------------------

func (s *Server) listProducts(w http.ResponseWriter, r *http.Request, _ *auth.Principal) {
	ps, err := s.db.Products(r.Context())
	if err != nil {
		s.writeDBError(w, r, err)
		return
	}
	out := make([]*productView, 0, len(ps))
	for _, p := range ps {
		v, err := s.productView(r.Context(), p)
		if err != nil {
			s.writeDBError(w, r, err)
			return
		}
		out = append(out, v)
	}
	writeJSON(w, http.StatusOK, newPage(out, 0))
}

func (s *Server) getProduct(w http.ResponseWriter, r *http.Request, _ *auth.Principal) {
	p, ok := s.product(w, r)
	if !ok {
		return
	}
	v, err := s.productView(r.Context(), p)
	if err != nil {
		s.writeDBError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

func (s *Server) createProduct(w http.ResponseWriter, r *http.Request, pr *auth.Principal) {
	var in struct{ Slug, Name, Description string }
	if !decode(w, r, &in) {
		return
	}
	if !config.ValidSlug(in.Slug) {
		writeError(w, http.StatusBadRequest, "bad_slug", "slug must match [a-z0-9][a-z0-9-]{0,62}")
		return
	}
	p, err := s.db.CreateProduct(r.Context(), actorOf(r, pr), in.Slug, in.Name, in.Description)
	if err != nil {
		s.writeDBError(w, r, err)
		return
	}
	v, err := s.productView(r.Context(), p)
	if err != nil {
		s.writeDBError(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, v)
}

func (s *Server) updateProduct(w http.ResponseWriter, r *http.Request, pr *auth.Principal) {
	var in struct {
		Name           *string `json:"name"`
		Description    *string `json:"description"`
		DefaultChannel *string `json:"default_channel"`
		AutoRegister   *bool   `json:"auto_register"`
	}
	if !decode(w, r, &in) {
		return
	}
	p, err := s.db.UpdateProduct(r.Context(), actorOf(r, pr), r.PathValue("p"), db.ProductPatch{Name: in.Name, Description: in.Description, DefaultChannel: in.DefaultChannel, AutoRegister: in.AutoRegister})
	if err != nil {
		s.writeDBError(w, r, err)
		return
	}
	v, err := s.productView(r.Context(), p)
	if err != nil {
		s.writeDBError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

func (s *Server) deleteProduct(w http.ResponseWriter, r *http.Request, pr *auth.Principal) {
	orphans, err := s.db.DeleteProduct(r.Context(), actorOf(r, pr), r.PathValue("p"))
	if err != nil {
		s.writeDBError(w, r, err)
		return
	}
	s.deleteOrphans(r.Context(), orphans)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) rotateInstallKey(w http.ResponseWriter, r *http.Request, pr *auth.Principal) {
	p, ok := s.product(w, r)
	if !ok {
		return
	}
	key := "hik_" + db.NewSecret()
	if err := s.db.SetInstallKey(r.Context(), actorOf(r, pr), p, db.Hash(key)); err != nil {
		s.writeDBError(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]string{"key": key, "header": "X-Hangar-Install-Key"})
}

func (s *Server) removeInstallKey(w http.ResponseWriter, r *http.Request, pr *auth.Principal) {
	p, ok := s.product(w, r)
	if !ok {
		return
	}
	if err := s.db.SetInstallKey(r.Context(), actorOf(r, pr), p, ""); err != nil {
		s.writeDBError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// ---- platforms -----------------------------------------------------------------------------

func (s *Server) listPlatforms(w http.ResponseWriter, r *http.Request, _ *auth.Principal) {
	p, ok := s.product(w, r)
	if !ok {
		return
	}
	pls, err := s.db.Platforms(r.Context(), p.ID)
	if err != nil {
		s.writeDBError(w, r, err)
		return
	}
	out := make([]platformView, 0, len(pls))
	for _, pl := range pls {
		out = append(out, platformView{Slug: pl.Slug, Name: pl.Name, CreatedAt: pl.CreatedAt})
	}
	writeJSON(w, http.StatusOK, newPage(out, 0))
}

func (s *Server) createPlatform(w http.ResponseWriter, r *http.Request, pr *auth.Principal) {
	p, ok := s.product(w, r)
	if !ok {
		return
	}
	var in struct{ Slug, Name string }
	if !decode(w, r, &in) {
		return
	}
	if !config.ValidSlug(in.Slug) {
		writeError(w, http.StatusBadRequest, "bad_slug", "slug must match [a-z0-9][a-z0-9-]{0,62}")
		return
	}
	pl, err := s.db.CreatePlatform(r.Context(), actorOf(r, pr), p, in.Slug, in.Name)
	if err != nil {
		s.writeDBError(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, platformView{Slug: pl.Slug, Name: pl.Name, CreatedAt: pl.CreatedAt})
}

func (s *Server) deletePlatform(w http.ResponseWriter, r *http.Request, pr *auth.Principal) {
	p, ok := s.product(w, r)
	if !ok {
		return
	}
	if err := s.db.DeletePlatform(r.Context(), actorOf(r, pr), p, r.PathValue("pl")); err != nil {
		s.writeDBError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// ---- channels ------------------------------------------------------------------------------

func (s *Server) channelOut(ctx context.Context, p *db.Product, slug string) (*channelView, error) {
	res, err := s.db.NewResolver(ctx, p)
	if err != nil {
		return nil, err
	}
	counts, err := s.db.CountInstalls(ctx, res)
	if err != nil {
		return nil, err
	}
	c := res.Channels[slug]
	if c == nil {
		return nil, db.ErrNotFound
	}
	v := channelViewOf(c, res, counts)
	return &v, nil
}

func (s *Server) listChannels(w http.ResponseWriter, r *http.Request, _ *auth.Principal) {
	p, ok := s.product(w, r)
	if !ok {
		return
	}
	v, err := s.productView(r.Context(), p)
	if err != nil {
		s.writeDBError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, newPage(v.Channels, 0))
}

func (s *Server) createChannel(w http.ResponseWriter, r *http.Request, pr *auth.Principal) {
	p, ok := s.product(w, r)
	if !ok {
		return
	}
	var in struct{ Slug, Name string }
	if !decode(w, r, &in) {
		return
	}
	if !config.ValidSlug(in.Slug) {
		writeError(w, http.StatusBadRequest, "bad_slug", "slug must match [a-z0-9][a-z0-9-]{0,62}")
		return
	}
	c, err := s.db.CreateChannel(r.Context(), actorOf(r, pr), p, in.Slug, in.Name)
	if err != nil {
		s.writeDBError(w, r, err)
		return
	}
	v, err := s.channelOut(r.Context(), p, c.Slug)
	if err != nil {
		s.writeDBError(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, v)
}

func (s *Server) deleteChannel(w http.ResponseWriter, r *http.Request, pr *auth.Principal) {
	p, ok := s.product(w, r)
	if !ok {
		return
	}
	if r.PathValue("c") == p.DefaultChannel {
		writeError(w, http.StatusConflict, "default_channel", "the product's default channel can't be deleted")
		return
	}
	if err := s.db.DeleteChannel(r.Context(), actorOf(r, pr), p, r.PathValue("c")); err != nil {
		s.writeDBError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) setChannelRelease(w http.ResponseWriter, r *http.Request, pr *auth.Principal) {
	p, ok := s.product(w, r)
	if !ok {
		return
	}
	var in struct {
		Version        string `json:"version"`
		AllowDowngrade bool   `json:"allow_downgrade"`
		RolloutPercent int    `json:"rollout_percent"`
	}
	if !decode(w, r, &in) {
		return
	}
	if in.Version == "" {
		writeError(w, http.StatusBadRequest, "bad_request", "version is required")
		return
	}
	c, err := s.db.SetChannelRelease(r.Context(), actorOf(r, pr), p, r.PathValue("c"), in.Version, in.AllowDowngrade, in.RolloutPercent)
	if err != nil {
		s.writeDBError(w, r, err)
		return
	}
	v, err := s.channelOut(r.Context(), p, c.Slug)
	if err != nil {
		s.writeDBError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

func (s *Server) setRollout(w http.ResponseWriter, r *http.Request, pr *auth.Principal) {
	p, ok := s.product(w, r)
	if !ok {
		return
	}
	var in struct {
		Percent int `json:"percent"`
	}
	if !decode(w, r, &in) {
		return
	}
	c, err := s.db.SetRollout(r.Context(), actorOf(r, pr), p, r.PathValue("c"), in.Percent)
	if err != nil {
		s.writeDBError(w, r, err)
		return
	}
	v, err := s.channelOut(r.Context(), p, c.Slug)
	if err != nil {
		s.writeDBError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

func (s *Server) channelHistory(w http.ResponseWriter, r *http.Request, _ *auth.Principal) {
	p, ok := s.product(w, r)
	if !ok {
		return
	}
	pg, ok := page(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "bad_request", "bad limit or cursor")
		return
	}
	c, err := s.db.Channel(r.Context(), p.ID, r.PathValue("c"))
	if err != nil {
		s.writeDBError(w, r, err)
		return
	}
	h, next, err := s.db.ChannelHistory(r.Context(), c, pg)
	if err != nil {
		s.writeDBError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, newPage(historyViews(h), next))
}

// ---- releases ------------------------------------------------------------------------------

func (s *Server) listReleases(w http.ResponseWriter, r *http.Request, _ *auth.Principal) {
	p, ok := s.product(w, r)
	if !ok {
		return
	}
	state := r.URL.Query().Get("state")
	switch state {
	case "", db.StateDraft, db.StatePublished, db.StateYanked:
	default:
		writeError(w, http.StatusBadRequest, "bad_request", "state must be draft, published or yanked")
		return
	}
	pg, ok := page(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "bad_request", "bad limit or cursor")
		return
	}
	rels, next, err := s.db.Releases(r.Context(), p.ID, state, pg)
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
	out := make([]releaseView, 0, len(rels))
	for _, x := range rels {
		out = append(out, s.releaseView(r, p, x, arts[x.ID], chans[x.ID]))
	}
	writeJSON(w, http.StatusOK, newPage(out, next))
}

func (s *Server) releaseOut(w http.ResponseWriter, r *http.Request, p *db.Product, rel *db.Release, status int) {
	ctx := r.Context()
	arts, err := s.db.Artifacts(ctx, rel.ID)
	if err != nil {
		s.writeDBError(w, r, err)
		return
	}
	chans, err := s.db.CurrentChannels(ctx, p.ID)
	if err != nil {
		s.writeDBError(w, r, err)
		return
	}
	h, err := s.db.ReleaseHistory(ctx, rel)
	if err != nil {
		s.writeDBError(w, r, err)
		return
	}
	v := s.releaseView(r, p, rel, arts, chans[rel.ID])
	v.History = historyViews(h)
	writeJSON(w, status, v)
}

func (s *Server) getRelease(w http.ResponseWriter, r *http.Request, _ *auth.Principal) {
	p, ok := s.product(w, r)
	if !ok {
		return
	}
	rel, ok := s.release(w, r, p)
	if !ok {
		return
	}
	s.releaseOut(w, r, p, rel, http.StatusOK)
}

func (s *Server) createRelease(w http.ResponseWriter, r *http.Request, pr *auth.Principal) {
	p, ok := s.product(w, r)
	if !ok {
		return
	}
	var in struct {
		Version  string            `json:"version"`
		Notes    string            `json:"notes"`
		Requires map[string]string `json:"requires"`
	}
	if !decode(w, r, &in) {
		return
	}
	rel, err := s.db.CreateRelease(r.Context(), actorOf(r, pr), p, in.Version, in.Notes, in.Requires)
	if err != nil {
		s.writeDBError(w, r, err)
		return
	}
	s.releaseOut(w, r, p, rel, http.StatusCreated)
}

func (s *Server) updateRelease(w http.ResponseWriter, r *http.Request, pr *auth.Principal) {
	p, ok := s.product(w, r)
	if !ok {
		return
	}
	var in struct {
		Notes    *string            `json:"notes"`
		Requires *map[string]string `json:"requires"`
	}
	if !decode(w, r, &in) {
		return
	}
	rel, err := s.db.UpdateRelease(r.Context(), actorOf(r, pr), p, r.PathValue("v"), in.Notes, in.Requires)
	if err != nil {
		s.writeDBError(w, r, err)
		return
	}
	s.releaseOut(w, r, p, rel, http.StatusOK)
}

func (s *Server) deleteRelease(w http.ResponseWriter, r *http.Request, pr *auth.Principal) {
	p, ok := s.product(w, r)
	if !ok {
		return
	}
	orphans, err := s.db.DeleteRelease(r.Context(), actorOf(r, pr), p, r.PathValue("v"))
	if err != nil {
		s.writeDBError(w, r, err)
		return
	}
	s.deleteOrphans(r.Context(), orphans)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) publishRelease(w http.ResponseWriter, r *http.Request, pr *auth.Principal) {
	p, ok := s.product(w, r)
	if !ok {
		return
	}
	rel, err := s.db.PublishRelease(r.Context(), actorOf(r, pr), p, r.PathValue("v"))
	if err != nil {
		s.writeDBError(w, r, err)
		return
	}
	s.releaseOut(w, r, p, rel, http.StatusOK)
}

func (s *Server) yankRelease(w http.ResponseWriter, r *http.Request, pr *auth.Principal) {
	p, ok := s.product(w, r)
	if !ok {
		return
	}
	var in struct {
		Reason         string `json:"reason"`
		PromoteRolling bool   `json:"promote_rolling"`
	}
	if !decode(w, r, &in) {
		return
	}
	if strings.TrimSpace(in.Reason) == "" {
		writeError(w, http.StatusBadRequest, "reason_required", "a reason is required to yank a release")
		return
	}
	rel, err := s.db.YankRelease(r.Context(), actorOf(r, pr), p, r.PathValue("v"), strings.TrimSpace(in.Reason), in.PromoteRolling)
	if err != nil {
		s.writeDBError(w, r, err)
		return
	}
	s.releaseOut(w, r, p, rel, http.StatusOK)
}

// ---- artifacts -----------------------------------------------------------------------------

var artifactNameRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._+~-]{0,127}$`)

// uploadMeta is what an upload declares about itself.
type uploadMeta struct {
	platform, role, sha, contentType string
	size                             int64
}

func (m *uploadMeta) check() (code, msg string) {
	if m.platform == "" {
		m.platform = db.PlatformAny
	}
	if m.role == "" {
		m.role = db.RoleInstallable
	}
	if m.role != db.RoleInstallable && m.role != db.RoleExtra {
		return "bad_role", "role must be installable or extra"
	}
	if m.sha != "" && !storage.ValidSHA256(strings.ToLower(m.sha)) {
		return "bad_sha256", "X-Hangar-SHA256 must be a hex SHA-256"
	}
	ct := m.contentType
	if mt, _, err := mime.ParseMediaType(ct); err != nil || mt == "application/x-www-form-urlencoded" || strings.HasPrefix(mt, "multipart/") {
		ct = ""
	}
	if ct == "" {
		ct = "application/octet-stream"
	}
	m.contentType = ct
	return "", ""
}

// prepareUpload checks the name, the release (a draft) and the platform before any bytes
// are stored.
func (s *Server) prepareUpload(w http.ResponseWriter, r *http.Request, m *uploadMeta) (*db.Product, bool) {
	name := r.PathValue("name")
	if !artifactNameRe.MatchString(name) {
		writeError(w, http.StatusBadRequest, "bad_name", "artifact names are 1-128 of A-Z a-z 0-9 . _ + ~ -, starting with a letter or digit")
		return nil, false
	}
	if code, msg := m.check(); code != "" {
		writeError(w, http.StatusBadRequest, code, msg)
		return nil, false
	}
	p, ok := s.product(w, r)
	if !ok {
		return nil, false
	}
	if _, err := s.db.CheckDraft(r.Context(), p, r.PathValue("v")); err != nil {
		s.writeDBError(w, r, err)
		return nil, false
	}
	has, err := s.db.HasPlatform(r.Context(), p.ID, m.platform)
	if err != nil {
		s.writeDBError(w, r, err)
		return nil, false
	}
	if !has {
		writeError(w, http.StatusBadRequest, "unknown_platform", "platform "+m.platform+" does not exist on "+p.Slug)
		return nil, false
	}
	if m.size > int64(s.cfg.Limits.MaxUpload) {
		s.metrics.Uploads.WithLabelValues("too_large").Inc()
		writeError(w, http.StatusRequestEntityTooLarge, "too_large", "the upload limit is "+strconv.FormatInt(int64(s.cfg.Limits.MaxUpload), 10)+" bytes")
		return nil, false
	}
	return p, true
}

// store streams body into storage and records the artifact.
func (s *Server) storeUpload(w http.ResponseWriter, r *http.Request, pr *auth.Principal, p *db.Product, m uploadMeta, body io.Reader) {
	ctx := r.Context()
	up, err := storage.Upload(ctx, s.store, body, m.size, m.sha, int64(s.cfg.Limits.MaxUpload), m.contentType)
	var mbe *http.MaxBytesError
	switch {
	case errors.Is(err, storage.ErrTooLarge) || errors.As(err, &mbe):
		s.metrics.Uploads.WithLabelValues("too_large").Inc()
		writeError(w, http.StatusRequestEntityTooLarge, "too_large", "the upload limit is "+strconv.FormatInt(int64(s.cfg.Limits.MaxUpload), 10)+" bytes")
		return
	case errors.Is(err, storage.ErrMismatch):
		s.metrics.Uploads.WithLabelValues("mismatch").Inc()
		writeError(w, http.StatusUnprocessableEntity, "checksum_mismatch", err.Error())
		return
	case err != nil:
		s.metrics.Uploads.WithLabelValues("error").Inc()
		s.log.Error("upload", "request_id", requestID(r), "err", err)
		writeError(w, http.StatusBadGateway, "storage", "storing the upload failed")
		return
	}
	art := &db.Artifact{Name: r.PathValue("name"), Platform: m.platform, Role: m.role, Size: up.Size, SHA256: up.SHA256, ContentType: m.contentType, Key: up.Key}
	replaced, orphans, err := s.db.PutArtifact(ctx, actorOf(r, pr), p, r.PathValue("v"), art)
	if err != nil {
		if !up.Existed {
			s.deleteOrphans(ctx, []string{up.Key})
		}
		s.metrics.Uploads.WithLabelValues("refused").Inc()
		s.writeDBError(w, r, err)
		return
	}
	s.deleteOrphans(ctx, orphans)
	s.metrics.Uploads.WithLabelValues("ok").Inc()
	s.metrics.UploadedBytes.Add(float64(up.Size))
	status := http.StatusCreated
	if replaced {
		status = http.StatusOK
	}
	writeJSON(w, status, artifactViews(s.baseURL(r), p.Slug, r.PathValue("v"), []*db.Artifact{art}, s)[0])
}

func (s *Server) putArtifact(w http.ResponseWriter, r *http.Request, pr *auth.Principal) {
	m := uploadMeta{
		platform: r.Header.Get("X-Hangar-Platform"), role: r.Header.Get("X-Hangar-Role"),
		sha: r.Header.Get("X-Hangar-SHA256"), contentType: r.Header.Get("Content-Type"), size: r.ContentLength,
	}
	p, ok := s.prepareUpload(w, r, &m)
	if !ok {
		return
	}
	s.storeUpload(w, r, pr, p, m, http.MaxBytesReader(w, r.Body, int64(s.cfg.Limits.MaxUpload)))
}

// putArtifactForm takes the upload as multipart/form-data: optional text fields platform,
// role, sha256 and size before the file field "file". Headers work as for PUT.
func (s *Server) putArtifactForm(w http.ResponseWriter, r *http.Request, pr *auth.Principal) {
	mr, err := r.MultipartReader()
	if err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", "expected multipart/form-data")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, int64(s.cfg.Limits.MaxUpload)+1<<20)
	m := uploadMeta{platform: r.Header.Get("X-Hangar-Platform"), role: r.Header.Get("X-Hangar-Role"), sha: r.Header.Get("X-Hangar-SHA256"), size: -1}
	for {
		part, err := mr.NextPart()
		if err == io.EOF {
			writeError(w, http.StatusBadRequest, "bad_request", "no file field")
			return
		}
		if err != nil {
			writeError(w, http.StatusBadRequest, "bad_request", "bad multipart body: "+err.Error())
			return
		}
		switch part.FormName() {
		case "file":
			m.contentType = part.Header.Get("Content-Type")
			p, ok := s.prepareUpload(w, r, &m)
			if !ok {
				return
			}
			s.storeUpload(w, r, pr, p, m, part)
			return
		case "platform", "role", "sha256", "size":
			v, err := readField(part)
			if err != nil {
				writeError(w, http.StatusBadRequest, "bad_request", "bad form field")
				return
			}
			switch part.FormName() {
			case "platform":
				m.platform = v
			case "role":
				m.role = v
			case "sha256":
				m.sha = v
			case "size":
				if m.size, err = strconv.ParseInt(v, 10, 64); err != nil {
					writeError(w, http.StatusBadRequest, "bad_request", "bad size field")
					return
				}
			}
		}
	}
}

func readField(p *multipart.Part) (string, error) {
	b, err := io.ReadAll(io.LimitReader(p, 257))
	if err != nil || len(b) > 256 {
		return "", errors.New("field too long")
	}
	return strings.TrimSpace(string(b)), nil
}

func (s *Server) deleteArtifact(w http.ResponseWriter, r *http.Request, pr *auth.Principal) {
	p, ok := s.product(w, r)
	if !ok {
		return
	}
	orphans, err := s.db.DeleteArtifact(r.Context(), actorOf(r, pr), p, r.PathValue("v"), r.PathValue("name"))
	if err != nil {
		s.writeDBError(w, r, err)
		return
	}
	s.deleteOrphans(r.Context(), orphans)
	w.WriteHeader(http.StatusNoContent)
}

// downloadArtifact serves any release's artifact (drafts too) to viewers.
func (s *Server) downloadArtifact(w http.ResponseWriter, r *http.Request, _ *auth.Principal) {
	p, ok := s.product(w, r)
	if !ok {
		return
	}
	rel, ok := s.release(w, r, p)
	if !ok {
		return
	}
	art, err := s.db.Artifact(r.Context(), rel.ID, r.PathValue("name"))
	if err != nil {
		s.writeDBError(w, r, err)
		return
	}
	s.serveArtifact(w, r, art)
}

// ---- audit ---------------------------------------------------------------------------------

func (s *Server) listAudit(w http.ResponseWriter, r *http.Request, _ *auth.Principal) {
	pg, ok := page(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "bad_request", "bad limit or cursor")
		return
	}
	q := r.URL.Query()
	rows, next, err := s.db.Audit(r.Context(), db.AuditFilter{Action: q.Get("action"), Actor: q.Get("actor"), Target: q.Get("target")}, pg)
	if err != nil {
		s.writeDBError(w, r, err)
		return
	}
	out := make([]auditView, 0, len(rows))
	for _, e := range rows {
		out = append(out, auditViewOf(e))
	}
	writeJSON(w, http.StatusOK, newPage(out, next))
}
