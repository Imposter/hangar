// SPDX-License-Identifier: MIT

package server

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Imposter/hangar/internal/auth"
	"github.com/Imposter/hangar/internal/db"
	"github.com/Imposter/hangar/internal/storage"
)

// Chunked uploads (spec section 8.1).

const (
	maxParts = 10000
	// stagingMargin is the free space kept on the staging disk beyond an upload's size.
	stagingMargin = 256 << 20
)

// singleMax is the most one upload request may carry.
func (s *Server) singleMax() int64 {
	return min(int64(s.cfg.Limits.MaxUpload), int64(s.cfg.Limits.SinglePutMax))
}

func (s *Server) tooLarge(w http.ResponseWriter) {
	s.metrics.Upload("too_large", 0)
	if int64(s.cfg.Limits.SinglePutMax) < int64(s.cfg.Limits.MaxUpload) {
		writeError(w, http.StatusRequestEntityTooLarge, "use_chunked_upload", "one request carries at most "+strconv.FormatInt(s.singleMax(), 10)+
			" bytes; upload larger files in parts (POST .../uploads), up to "+strconv.FormatInt(int64(s.cfg.Limits.MaxUpload), 10)+" bytes")
		return
	}
	writeError(w, http.StatusRequestEntityTooLarge, "too_large", "the upload limit is "+strconv.FormatInt(int64(s.cfg.Limits.MaxUpload), 10)+" bytes")
}

// multipart is the store's multipart upload, when it has one (S3).
func (s *Server) multipart() (storage.Multipart, bool) {
	if _, ok := storage.Base(s.store).(storage.Multipart); !ok {
		return nil, false
	}
	m, ok := s.store.(storage.Multipart)
	return m, ok
}

// partBounds are the smallest (but for the last) and largest part.
func (s *Server) partBounds() (lo, hi int64) {
	hi = int64(s.cfg.Limits.PartSizeMax)
	if _, ok := s.multipart(); ok {
		return storage.MinPart, hi
	}
	return 1 << 20, hi
}

func (s *Server) staging() storage.Staging { return storage.Staging{Dir: s.cfg.Storage.StagingDir} }

// partLocks keeps one request per upload at a time, so a part is never written twice at once.
type partLocks struct{ m sync.Map }

func (l *partLocks) lock(id string) (unlock func(), ok bool) {
	v, _ := l.m.LoadOrStore(id, &sync.Mutex{})
	mu := v.(*sync.Mutex)
	if !mu.TryLock() {
		return nil, false
	}
	return mu.Unlock, true
}

type uploadView struct {
	ID          string    `json:"id"`
	Name        string    `json:"name"`
	Platform    string    `json:"platform"`
	Role        string    `json:"role"`
	Size        int64     `json:"size"`
	SHA256      *string   `json:"sha256"`
	ContentType string    `json:"content_type"`
	PartSize    int64     `json:"part_size"`
	PartSizeMin int64     `json:"part_size_min"`
	PartSizeMax int64     `json:"part_size_max"`
	Received    int64     `json:"received_bytes"`
	NextPart    int       `json:"next_part"`
	ExpiresAt   time.Time `json:"expires_at"`
	CreatedAt   time.Time `json:"created_at"`
}

func (s *Server) uploadView(u *db.Upload) uploadView {
	lo, hi := s.partBounds()
	v := uploadView{ID: u.PublicID, Name: u.Name, Platform: u.Platform, Role: u.Role, Size: u.Size, ContentType: u.ContentType,
		PartSize: hi, PartSizeMin: lo, PartSizeMax: hi, Received: u.Received, NextPart: u.NextPart, ExpiresAt: u.ExpiresAt, CreatedAt: u.CreatedAt}
	if u.SHA256 != "" {
		v.SHA256 = &u.SHA256
	}
	return v
}

func (s *Server) createUpload(w http.ResponseWriter, r *http.Request, pr *auth.Principal) {
	var in struct {
		Name        string `json:"name"`
		Platform    string `json:"platform"`
		Role        string `json:"role"`
		Size        int64  `json:"size"`
		SHA256      string `json:"sha256"`
		ContentType string `json:"content_type"`
	}
	if !decode(w, r, &in) {
		return
	}
	if !artifactNameRe.MatchString(in.Name) {
		writeError(w, http.StatusBadRequest, "bad_name", "artifact names are 1-128 of A-Z a-z 0-9 . _ + ~ -, starting with a letter or digit")
		return
	}
	m := uploadMeta{platform: in.Platform, role: in.Role, sha: in.SHA256, contentType: in.ContentType, size: in.Size}
	if code, msg := m.check(); code != "" {
		writeError(w, http.StatusBadRequest, code, strings.Replace(msg, "X-Hangar-SHA256", "sha256", 1))
		return
	}
	if in.Size < 1 {
		writeError(w, http.StatusBadRequest, "bad_size", "size must be at least 1 byte")
		return
	}
	if in.Size > int64(s.cfg.Limits.MaxUpload) {
		s.metrics.Upload("too_large", 0)
		writeError(w, http.StatusRequestEntityTooLarge, "too_large", "the upload limit is "+strconv.FormatInt(int64(s.cfg.Limits.MaxUpload), 10)+" bytes")
		return
	}
	p, ok := s.product(w, r)
	if !ok {
		return
	}
	mp, isMultipart := s.multipart()
	if !isMultipart {
		free, err := s.staging().Free()
		if err != nil {
			s.log.Error("staging free space", "dir", s.cfg.Storage.StagingDir, "err", err)
			writeError(w, http.StatusInternalServerError, "staging", "the staging directory can't be used")
			return
		}
		if free < in.Size+stagingMargin {
			writeError(w, http.StatusInsufficientStorage, "insufficient_storage", "the server's staging disk has "+strconv.FormatInt(free, 10)+" bytes free; this upload needs "+strconv.FormatInt(in.Size+stagingMargin, 10))
			return
		}
	}
	b := make([]byte, 16)
	rand.Read(b)
	id := hex.EncodeToString(b)
	state, _ := sha256.New().(encoding.BinaryMarshaler).MarshalBinary()
	u := &db.Upload{PublicID: id, Name: in.Name, Platform: m.platform, Role: m.role, ContentType: m.contentType, Size: in.Size,
		SHA256: strings.ToLower(m.sha), NextPart: 1, HashState: state, Key: "uploads/" + id, ExpiresAt: time.Now().Add(s.cfg.Limits.UploadTTL.D())}
	if isMultipart {
		mid, err := mp.CreateMultipart(r.Context(), u.Key, u.ContentType)
		if err != nil {
			s.log.Error("starting a multipart upload", "request_id", requestID(r), "err", err)
			writeError(w, http.StatusBadGateway, "storage", "starting the upload failed")
			return
		}
		u.MultipartID = mid
	}
	if err := s.db.CreateUpload(r.Context(), actorOf(r, pr), p, r.PathValue("v"), u); err != nil {
		s.discardUpload(r.Context(), u)
		s.writeDBError(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, s.uploadView(u))
}

// loadUpload finds the {id} upload of the {v} draft of the {p} product.
func (s *Server) loadUpload(w http.ResponseWriter, r *http.Request) (*db.Product, *db.Upload, bool) {
	p, ok := s.product(w, r)
	if !ok {
		return nil, nil, false
	}
	u, err := s.db.Upload(r.Context(), p, r.PathValue("v"), r.PathValue("id"))
	if errors.Is(err, db.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "no upload "+r.PathValue("id"))
		return nil, nil, false
	}
	if err != nil {
		s.writeDBError(w, r, err)
		return nil, nil, false
	}
	if time.Now().After(u.ExpiresAt) {
		writeError(w, http.StatusGone, "expired", "the upload expired; start again")
		return nil, nil, false
	}
	return p, u, true
}

func (s *Server) getUpload(w http.ResponseWriter, r *http.Request, _ *auth.Principal) {
	if _, u, ok := s.loadUpload(w, r); ok {
		writeJSON(w, http.StatusOK, s.uploadView(u))
	}
}

func partState(w http.ResponseWriter, status int, code, msg string, u *db.Upload) {
	writeJSON(w, status, map[string]any{"error": code, "message": msg, "received_bytes": u.Received, "next_part": u.NextPart})
}

func (s *Server) putPart(w http.ResponseWriter, r *http.Request, _ *auth.Principal) {
	s.uploadDeadline(w)
	_, u, ok := s.loadUpload(w, r)
	if !ok {
		return
	}
	n, err := strconv.Atoi(r.PathValue("n"))
	if err != nil || n < 1 || n > maxParts {
		writeError(w, http.StatusBadRequest, "bad_part", "parts are numbered 1 to 10000")
		return
	}
	unlock, ok := s.parts.lock(u.PublicID)
	if !ok {
		partState(w, http.StatusConflict, "part_in_progress", "another request is sending a part of this upload", u)
		return
	}
	defer unlock()
	// Read again under the lock: the request before may have just counted a part.
	if _, u, ok = s.loadUpload(w, r); !ok {
		return
	}
	switch {
	case n < u.NextPart:
		partState(w, http.StatusConflict, "part_received", "part "+strconv.Itoa(n)+" is already in; go on from next_part", u)
		return
	case n > u.NextPart:
		partState(w, http.StatusConflict, "part_out_of_order", "parts go in order; the next is "+strconv.Itoa(u.NextPart), u)
		return
	}
	size := r.ContentLength
	lo, hi := s.partBounds()
	left := u.Size - u.Received
	switch {
	case size < 0:
		partState(w, http.StatusLengthRequired, "length_required", "a part needs Content-Length", u)
		return
	case size == 0 || size > hi || size > left || (size < lo && size != left):
		partState(w, http.StatusBadRequest, "bad_part_size", "a part is "+strconv.FormatInt(lo, 10)+" to "+strconv.FormatInt(hi, 10)+
			" bytes (the last may be smaller) and the upload has "+strconv.FormatInt(left, 10)+" bytes to go", u)
		return
	}
	wantPart := strings.ToLower(r.Header.Get("X-Hangar-Part-SHA256"))
	if wantPart != "" && !storage.ValidSHA256(wantPart) {
		partState(w, http.StatusBadRequest, "bad_sha256", "X-Hangar-Part-SHA256 must be a hex SHA-256", u)
		return
	}
	h := sha256.New()
	if err := h.(encoding.BinaryUnmarshaler).UnmarshalBinary(u.HashState); err != nil {
		s.writeDBError(w, r, err)
		return
	}
	ph := sha256.New()
	body := &countingReader{r: io.TeeReader(http.MaxBytesReader(w, r.Body, size), io.MultiWriter(h, ph))}
	ctx := r.Context()
	var etag string
	if mp, isMultipart := s.multipart(); isMultipart {
		etag, err = mp.UploadPart(ctx, u.Key, u.MultipartID, n, body, size)
	} else {
		err = s.staging().Write(u.PublicID, u.Received, body, size)
	}
	if err == nil && body.n != size {
		err = io.ErrUnexpectedEOF
	}
	if err != nil {
		if ctx.Err() != nil || errors.Is(err, io.ErrUnexpectedEOF) || body.n < size {
			// The client went away or sent less than it said: the part doesn't count.
			partState(w, http.StatusBadRequest, "part_incomplete", "the part arrived incomplete; send it again", u)
			return
		}
		s.log.Error("storing a part", "request_id", requestID(r), "upload", u.PublicID, "part", n, "err", err)
		partState(w, http.StatusBadGateway, "storage", "storing the part failed; send it again", u)
		return
	}
	if wantPart != "" && hex.EncodeToString(ph.Sum(nil)) != wantPart {
		partState(w, http.StatusUnprocessableEntity, "part_checksum_mismatch", "the part's SHA-256 is not X-Hangar-Part-SHA256; send it again", u)
		return
	}
	if etag != "" {
		var parts []storage.Part
		json.Unmarshal([]byte(u.Parts), &parts)
		parts = append(parts, storage.Part{N: n, ETag: etag})
		b, _ := json.Marshal(parts)
		u.Parts = string(b)
	}
	state, err := h.(encoding.BinaryMarshaler).MarshalBinary()
	if err != nil {
		s.writeDBError(w, r, err)
		return
	}
	u.HashState, u.Received, u.NextPart = state, u.Received+size, n+1
	if err := s.db.AdvanceUpload(ctx, u, s.cfg.Limits.UploadTTL.D()); err != nil {
		if errors.Is(err, db.ErrPartConflict) {
			writeError(w, http.StatusConflict, "part_in_progress", "the upload moved on; GET it and go on from next_part")
			return
		}
		s.writeDBError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"received_bytes": u.Received, "next_part": u.NextPart, "complete": u.Received == u.Size})
}

type countingReader struct {
	r io.Reader
	n int64
}

func (c *countingReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.n += int64(n)
	return n, err
}

func (s *Server) completeUpload(w http.ResponseWriter, r *http.Request, pr *auth.Principal) {
	s.uploadDeadline(w) // joining and moving a large object can take a while
	p, u, ok := s.loadUpload(w, r)
	if !ok {
		return
	}
	unlock, ok := s.parts.lock(u.PublicID)
	if !ok {
		partState(w, http.StatusConflict, "part_in_progress", "a part of this upload is still arriving", u)
		return
	}
	defer unlock()
	if p, u, ok = s.loadUpload(w, r); !ok {
		return
	}
	if u.Received != u.Size {
		partState(w, http.StatusConflict, "incomplete", "the upload has "+strconv.FormatInt(u.Received, 10)+" of "+strconv.FormatInt(u.Size, 10)+" bytes", u)
		return
	}
	h := sha256.New()
	if err := h.(encoding.BinaryUnmarshaler).UnmarshalBinary(u.HashState); err != nil {
		s.writeDBError(w, r, err)
		return
	}
	sum := hex.EncodeToString(h.Sum(nil))
	ctx := r.Context()
	if u.SHA256 != "" && sum != u.SHA256 {
		s.discardUpload(ctx, u)
		s.db.DeleteUpload(context.WithoutCancel(ctx), u)
		s.metrics.Upload("mismatch", 0)
		writeError(w, http.StatusUnprocessableEntity, "checksum_mismatch", "the upload's SHA-256 is "+sum+", declared "+u.SHA256+"; the upload is discarded")
		return
	}
	if err := s.assemble(ctx, u); err != nil {
		s.metrics.Upload("error", 0)
		s.log.Error("finishing an upload", "request_id", requestID(r), "upload", u.PublicID, "err", err)
		writeError(w, http.StatusBadGateway, "storage", "finishing the upload failed; try complete again")
		return
	}
	existed, err := storage.Finalize(ctx, s.store, u.Key, sum)
	if err != nil {
		s.store.Delete(context.WithoutCancel(ctx), u.Key)
		s.db.DeleteUpload(context.WithoutCancel(ctx), u)
		s.metrics.Upload("error", 0)
		s.log.Error("finishing an upload", "request_id", requestID(r), "upload", u.PublicID, "err", err)
		writeError(w, http.StatusBadGateway, "storage", "storing the upload failed")
		return
	}
	s.db.DeleteUpload(context.WithoutCancel(ctx), u)
	m := uploadMeta{platform: u.Platform, role: u.Role, contentType: u.ContentType}
	s.recordArtifact(w, r, pr, p, r.PathValue("v"), u.Name, m, storage.Uploaded{Key: storage.ArtifactKey(sum), SHA256: sum, Size: u.Size, Existed: existed})
}

// assemble turns the received parts into the object u.Key.
func (s *Server) assemble(ctx context.Context, u *db.Upload) error {
	if mp, ok := s.multipart(); ok {
		var parts []storage.Part
		if err := json.Unmarshal([]byte(u.Parts), &parts); err != nil {
			return err
		}
		return mp.CompleteMultipart(ctx, u.Key, u.MultipartID, parts)
	}
	path, err := s.staging().Path(u.PublicID)
	if err != nil {
		return err
	}
	if im, ok := s.store.(storage.Importer); ok {
		if err := im.Import(ctx, path, u.Key); !errors.Is(err, storage.ErrUnsupported) {
			return err
		}
	}
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	if err := s.store.Put(ctx, u.Key, f, u.Size, u.ContentType); err != nil {
		return err
	}
	f.Close()
	return os.Remove(path)
}

func (s *Server) deleteUpload(w http.ResponseWriter, r *http.Request, _ *auth.Principal) {
	p, ok := s.product(w, r)
	if !ok {
		return
	}
	u, err := s.db.Upload(r.Context(), p, r.PathValue("v"), r.PathValue("id"))
	if err != nil {
		s.writeDBError(w, r, err)
		return
	}
	unlock, ok := s.parts.lock(u.PublicID)
	if !ok {
		partState(w, http.StatusConflict, "part_in_progress", "a part of this upload is still arriving", u)
		return
	}
	defer unlock()
	s.discardUpload(r.Context(), u)
	if err := s.db.DeleteUpload(r.Context(), u); err != nil {
		s.writeDBError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// discardUpload drops an upload's staged data or multipart upload.
func (s *Server) discardUpload(ctx context.Context, u *db.Upload) {
	ctx = context.WithoutCancel(ctx)
	var err error
	if u.MultipartID != "" {
		if mp, ok := s.multipart(); ok {
			err = mp.AbortMultipart(ctx, u.Key, u.MultipartID)
		}
	} else {
		err = s.staging().Remove(u.PublicID)
	}
	if err != nil {
		s.log.Warn("discarding an upload", "upload", u.PublicID, "err", err)
	}
}

// dropUploads drops the uploads of a release or product just deleted.
func (s *Server) dropUploads(r *http.Request) {
	if err := s.SweepUploads(context.WithoutCancel(r.Context())); err != nil {
		s.log.Warn("sweeping uploads", "request_id", requestID(r), "err", err)
	}
}

// SweepUploads drops expired uploads, those of releases no longer drafts or gone, and
// staging files no upload owns that are older than the upload TTL.
func (s *Server) SweepUploads(ctx context.Context) error {
	expired, err := s.db.ExpiredUploads(ctx)
	if err != nil {
		return err
	}
	for _, u := range expired {
		unlock, ok := s.parts.lock(u.PublicID)
		if !ok {
			continue
		}
		s.discardUpload(ctx, u)
		err := s.db.DeleteUpload(ctx, u)
		unlock()
		s.parts.m.Delete(u.PublicID)
		if err != nil {
			return err
		}
	}
	entries, err := os.ReadDir(s.cfg.Storage.StagingDir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	cutoff := time.Now().Add(-s.cfg.Limits.UploadTTL.D())
	for _, e := range entries {
		id, isPart := strings.CutSuffix(e.Name(), ".part")
		info, err := e.Info()
		if !isPart || err != nil || info.ModTime().After(cutoff) {
			continue
		}
		if known, err := s.db.UploadExists(ctx, id); err == nil && !known {
			s.staging().Remove(id)
		}
	}
	return nil
}
