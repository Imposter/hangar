// SPDX-License-Identifier: MIT

// Package storage keeps artifact bytes in an S3-compatible bucket or a local directory.
package storage

import (
	"context"
	"errors"
	"io"
	"time"
)

var (
	// ErrNotFound is a missing object.
	ErrNotFound = errors.New("storage: object not found")
	// ErrUnsupported is an operation the backend can't do (PresignGet on fs).
	ErrUnsupported = errors.New("storage: unsupported")
)

// Range is a byte range of an object: Length bytes from Start; Length < 0 is to the end.
type Range struct {
	Start, Length int64
}

// ObjectInfo describes a stored object. Size is the whole object's size, also for a
// ranged Open.
type ObjectInfo struct {
	Size        int64
	ContentType string
	ModTime     time.Time
}

// Store is an object store (spec section 4), plus Copy, which uploads need to move a
// verified object from its temporary key to its content-addressed one.
type Store interface {
	Put(ctx context.Context, key string, r io.Reader, size int64, contentType string) error
	Open(ctx context.Context, key string, rng *Range) (io.ReadCloser, ObjectInfo, error)
	Stat(ctx context.Context, key string) (ObjectInfo, error)
	Delete(ctx context.Context, key string) error
	PresignGet(ctx context.Context, key string, ttl time.Duration) (string, error)
	// Copy copies src to dst within the store.
	Copy(ctx context.Context, src, dst string) error
}
