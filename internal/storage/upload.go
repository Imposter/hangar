// SPDX-License-Identifier: MIT

package storage

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"io"
	"regexp"
	"strings"
)

var (
	// ErrTooLarge is an upload over the size limit (HTTP 413).
	ErrTooLarge = errors.New("upload too large")
	// ErrMismatch is an upload whose size or SHA-256 isn't what the client declared (HTTP 422).
	ErrMismatch = errors.New("upload does not match its declared size or checksum")
)

var sha256Re = regexp.MustCompile(`^[0-9a-f]{64}$`)

// ValidSHA256 reports whether s is a lowercase hex SHA-256.
func ValidSHA256(s string) bool { return sha256Re.MatchString(s) }

// ArtifactKey is the content-addressed key of an object.
func ArtifactKey(sha string) string { return "artifacts/" + sha }

// Mover is a store that can rename an object without copying it.
type Mover interface {
	Move(ctx context.Context, src, dst string) error
}

// Pinger is a store that can check it is reachable.
type Pinger interface {
	Ping(ctx context.Context) error
}

// Uploaded is a stored upload.
type Uploaded struct {
	Key     string
	SHA256  string
	Size    int64
	Existed bool // the same bytes were already stored
}

// Upload streams r into the store, hashing as it writes. It is first stored under a
// temporary key; once its size (if declaredSize >= 0) and SHA-256 (if declaredSHA != "")
// check out, it moves to its content-addressed key, unless that already exists. On any
// failure the temporary object is deleted.
func Upload(ctx context.Context, st Store, r io.Reader, declaredSize int64, declaredSHA string, max int64, contentType string) (Uploaded, error) {
	declaredSHA = strings.ToLower(declaredSHA)
	if declaredSHA != "" && !ValidSHA256(declaredSHA) {
		return Uploaded{}, fmt.Errorf("%w: X-Hangar-SHA256 is not a hex SHA-256", ErrMismatch)
	}
	if declaredSize > max {
		return Uploaded{}, ErrTooLarge
	}
	b := make([]byte, 16)
	rand.Read(b)
	tmp := "uploads/" + hex.EncodeToString(b)
	h := &hashReader{r: r, h: sha256.New(), max: max}
	if err := st.Put(ctx, tmp, h, declaredSize, contentType); err != nil {
		st.Delete(context.WithoutCancel(ctx), tmp)
		if h.over {
			return Uploaded{}, ErrTooLarge
		}
		if errors.Is(err, errTooLarge) {
			return Uploaded{}, ErrTooLarge
		}
		return Uploaded{}, err
	}
	fail := func(err error) (Uploaded, error) {
		st.Delete(context.WithoutCancel(ctx), tmp)
		return Uploaded{}, err
	}
	if h.over {
		return fail(ErrTooLarge)
	}
	sum := hex.EncodeToString(h.h.Sum(nil))
	if declaredSize >= 0 && h.n != declaredSize {
		return fail(fmt.Errorf("%w: received %d bytes, declared %d", ErrMismatch, h.n, declaredSize))
	}
	if declaredSHA != "" && sum != declaredSHA {
		return fail(fmt.Errorf("%w: SHA-256 is %s, declared %s", ErrMismatch, sum, declaredSHA))
	}
	out := Uploaded{Key: ArtifactKey(sum), SHA256: sum, Size: h.n}
	existed, err := Finalize(ctx, st, tmp, sum)
	if err != nil {
		return fail(err)
	}
	out.Existed = existed
	return out, nil
}

// Finalize moves a verified object from its temporary key to its content-addressed one,
// artifacts/<sha>. When that object exists already, the temporary one is deleted and
// existed is true. The temporary object is left for the caller to delete on an error.
func Finalize(ctx context.Context, st Store, tmp, sha string) (existed bool, err error) {
	key := ArtifactKey(sha)
	if _, err := st.Stat(ctx, key); err == nil {
		st.Delete(context.WithoutCancel(ctx), tmp)
		return true, nil
	} else if !errors.Is(err, ErrNotFound) {
		return false, err
	}
	if m, ok := st.(Mover); ok {
		return false, m.Move(ctx, tmp, key)
	}
	if err := st.Copy(ctx, tmp, key); err != nil {
		return false, err
	}
	st.Delete(context.WithoutCancel(ctx), tmp)
	return false, nil
}

var errTooLarge = errors.New("too large")

// hashReader hashes and counts what passes through, and fails past max bytes.
type hashReader struct {
	r    io.Reader
	h    hash.Hash
	n    int64
	max  int64
	over bool
}

func (h *hashReader) Read(p []byte) (int, error) {
	n, err := h.r.Read(p)
	if n > 0 {
		h.h.Write(p[:n])
		h.n += int64(n)
		if h.n > h.max {
			h.over = true
			return n, errTooLarge
		}
	}
	return n, err
}
