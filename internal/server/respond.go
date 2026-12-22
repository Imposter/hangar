// SPDX-License-Identifier: MIT

package server

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"

	"github.com/Imposter/hangar/internal/db"
)

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	enc.Encode(v)
}

type apiError struct {
	Error   string `json:"error"`
	Message string `json:"message,omitempty"`
}

func writeError(w http.ResponseWriter, status int, code, msg string) {
	writeJSON(w, status, apiError{Error: code, Message: msg})
}

// writeDBError answers for an error from the db package.
func (s *Server) writeDBError(w http.ResponseWriter, r *http.Request, err error) {
	var c *db.Conflict
	var in *db.Invalid
	switch {
	case errors.Is(err, db.ErrNotFound):
		writeError(w, http.StatusNotFound, "not_found", "not found")
	case errors.As(err, &c):
		writeError(w, http.StatusConflict, c.Code, c.Message)
	case errors.As(err, &in):
		writeError(w, http.StatusBadRequest, in.Code, in.Message)
	default:
		s.log.Error("internal error", "request_id", requestID(r), "err", err)
		writeError(w, http.StatusInternalServerError, "internal", "internal error")
	}
}

// decode reads a JSON body of at most 1 MiB into v.
func decode(w http.ResponseWriter, r *http.Request, v any) bool {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20))
	if err := dec.Decode(v); err != nil {
		if errors.Is(err, io.EOF) {
			writeError(w, http.StatusBadRequest, "bad_request", "a JSON body is required")
			return false
		}
		var mbe *http.MaxBytesError
		if errors.As(err, &mbe) {
			writeError(w, http.StatusRequestEntityTooLarge, "too_large", "the body is over 1 MiB")
			return false
		}
		writeError(w, http.StatusBadRequest, "bad_request", "invalid JSON: "+err.Error())
		return false
	}
	return true
}

// page reads limit= and cursor=.
func page(r *http.Request) (db.Page, bool) {
	var p db.Page
	if l := r.URL.Query().Get("limit"); l != "" {
		n, err := strconv.Atoi(l)
		if err != nil || n < 1 || n > 200 {
			return p, false
		}
		p.Limit = n
	}
	if c := r.URL.Query().Get("cursor"); c != "" {
		n, err := strconv.ParseUint(c, 10, 64)
		if err != nil {
			return p, false
		}
		p.Cursor = uint(n)
	}
	return p, true
}

// pageOut is a page of a list.
type pageOut[T any] struct {
	Items      []T    `json:"items"`
	NextCursor string `json:"next_cursor,omitempty"`
}

func newPage[T any](items []T, next uint) pageOut[T] {
	if items == nil {
		items = []T{}
	}
	p := pageOut[T]{Items: items}
	if next != 0 {
		p.NextCursor = strconv.FormatUint(uint64(next), 10)
	}
	return p
}
