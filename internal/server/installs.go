// SPDX-License-Identifier: MIT

package server

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/Imposter/hangar/internal/auth"
	"github.com/Imposter/hangar/internal/db"
)

// parseWithin reads seen_within: a Go duration ("36h") or a number of days ("7d").
func parseWithin(s string) (time.Duration, bool) {
	if s == "" {
		return 0, true
	}
	if d, ok := strings.CutSuffix(s, "d"); ok {
		n, err := strconv.Atoi(d)
		if err != nil || n < 0 {
			return 0, false
		}
		return time.Duration(n) * 24 * time.Hour, true
	}
	d, err := time.ParseDuration(s)
	return d, err == nil && d >= 0
}

func (s *Server) listInstalls(w http.ResponseWriter, r *http.Request, _ *auth.Principal) {
	p, ok := s.product(w, r)
	if !ok {
		return
	}
	pg, ok := page(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "bad_request", "bad limit or cursor")
		return
	}
	q := r.URL.Query()
	within, ok := parseWithin(q.Get("seen_within"))
	if !ok {
		writeError(w, http.StatusBadRequest, "bad_request", "seen_within is a duration such as 24h or 7d")
		return
	}
	f := db.InstallFilter{Channel: q.Get("channel"), Version: q.Get("version"), Platform: q.Get("platform"), Tag: q.Get("tag"), SeenWithin: within, Query: q.Get("q")}
	rows, next, err := s.db.Installs(r.Context(), p, f, pg)
	if err != nil {
		s.writeDBError(w, r, err)
		return
	}
	res, err := s.db.NewResolver(r.Context(), p)
	if err != nil {
		s.writeDBError(w, r, err)
		return
	}
	out := make([]installView, 0, len(rows))
	for _, in := range rows {
		out = append(out, installViewOf(in, res, nil))
	}
	writeJSON(w, http.StatusOK, newPage(out, next))
}

func (s *Server) installOut(w http.ResponseWriter, r *http.Request, p *db.Product, in *db.Install) {
	res, err := s.db.NewResolver(r.Context(), p)
	if err != nil {
		s.writeDBError(w, r, err)
		return
	}
	ev, err := s.db.InstallEvents(r.Context(), in)
	if err != nil {
		s.writeDBError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, installViewOf(in, res, ev))
}

func (s *Server) getInstall(w http.ResponseWriter, r *http.Request, _ *auth.Principal) {
	p, ok := s.product(w, r)
	if !ok {
		return
	}
	in, err := s.db.Install(r.Context(), p.ID, r.PathValue("id"))
	if err != nil {
		s.writeDBError(w, r, err)
		return
	}
	s.installOut(w, r, p, in)
}

// nullable reads an optional, nullable string field: absent leaves it alone, null clears it.
func nullable(m map[string]json.RawMessage, key string) (*db.Set, bool) {
	raw, ok := m[key]
	if !ok {
		return nil, true
	}
	if string(raw) == "null" {
		return &db.Set{}, true
	}
	var v string
	if json.Unmarshal(raw, &v) != nil {
		return nil, false
	}
	if v == "" {
		return &db.Set{}, true
	}
	return &db.Set{Value: &v}, true
}

// installPatch reads a patch: name, tags, assigned_channel, pinned_version, add_tags, remove_tags.
func installPatch(m map[string]json.RawMessage) (db.InstallPatch, string) {
	var ch db.InstallPatch
	var ok bool
	if ch.AssignedChannel, ok = nullable(m, "assigned_channel"); !ok {
		return ch, "assigned_channel must be a string or null"
	}
	if ch.PinnedVersion, ok = nullable(m, "pinned_version"); !ok {
		return ch, "pinned_version must be a string or null"
	}
	if raw, has := m["name"]; has {
		var n string
		if json.Unmarshal(raw, &n) != nil {
			return ch, "name must be a string"
		}
		ch.Name = &n
	}
	if raw, has := m["tags"]; has {
		var t []string
		if json.Unmarshal(raw, &t) != nil {
			return ch, "tags must be a list of strings"
		}
		ch.Tags = &t
	}
	for key, dst := range map[string]*[]string{"add_tags": &ch.AddTags, "remove_tags": &ch.RemoveTags} {
		if raw, has := m[key]; has {
			if json.Unmarshal(raw, dst) != nil {
				return ch, key + " must be a list of strings"
			}
		}
	}
	return ch, ""
}

func (s *Server) patchInstall(w http.ResponseWriter, r *http.Request, pr *auth.Principal) {
	p, ok := s.product(w, r)
	if !ok {
		return
	}
	var m map[string]json.RawMessage
	if !decode(w, r, &m) {
		return
	}
	ch, msg := installPatch(m)
	if msg != "" {
		writeError(w, http.StatusBadRequest, "bad_request", msg)
		return
	}
	in, err := s.db.PatchInstall(r.Context(), actorOf(r, pr), p, r.PathValue("id"), ch)
	if err != nil {
		s.writeDBError(w, r, err)
		return
	}
	s.installOut(w, r, p, in)
}

func (s *Server) bulkInstalls(w http.ResponseWriter, r *http.Request, pr *auth.Principal) {
	p, ok := s.product(w, r)
	if !ok {
		return
	}
	var in struct {
		IDs []string                   `json:"ids"`
		Set map[string]json.RawMessage `json:"set"`
	}
	if !decode(w, r, &in) {
		return
	}
	for _, k := range []string{"name", "tags"} {
		if _, has := in.Set[k]; has {
			writeError(w, http.StatusBadRequest, "bad_request", k+" can't be set in bulk; use add_tags and remove_tags")
			return
		}
	}
	ch, msg := installPatch(in.Set)
	if msg != "" {
		writeError(w, http.StatusBadRequest, "bad_request", msg)
		return
	}
	n, err := s.db.BulkPatchInstalls(r.Context(), actorOf(r, pr), p, in.IDs, ch)
	if err != nil {
		s.writeDBError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]int{"updated": n})
}

func (s *Server) deleteInstall(w http.ResponseWriter, r *http.Request, pr *auth.Principal) {
	p, ok := s.product(w, r)
	if !ok {
		return
	}
	if err := s.db.DeleteInstall(r.Context(), actorOf(r, pr), p, r.PathValue("id")); err != nil {
		s.writeDBError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
