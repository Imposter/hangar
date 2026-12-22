// SPDX-License-Identifier: MIT

package storage

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
)

// Multipart is a store that takes an object in parts (S3 multipart uploads). Parts are
// numbered from 1 and may differ in size; every part but the last must be at least
// MinPart bytes.
type Multipart interface {
	CreateMultipart(ctx context.Context, key, contentType string) (uploadID string, err error)
	// UploadPart stores part n, exactly size bytes of r. Sending n again replaces it.
	UploadPart(ctx context.Context, key, uploadID string, n int, r io.Reader, size int64) (etag string, err error)
	CompleteMultipart(ctx context.Context, key, uploadID string, parts []Part) error
	AbortMultipart(ctx context.Context, key, uploadID string) error
}

// Part is a stored part of a multipart upload.
type Part struct {
	N    int    `json:"n"`
	ETag string `json:"etag"`
}

// MinPart is S3's smallest part, other than the last.
const MinPart = 5 << 20

// Importer is a store that can take a local file as an object without copying it (the
// fs store renames it into place when it is on the same filesystem).
type Importer interface {
	Import(ctx context.Context, path, key string) error
}

// Base is the store under any wrappers (a wrapper has Unwrap), to ask what it can do.
func Base(st Store) Store {
	for {
		u, ok := st.(interface{ Unwrap() Store })
		if !ok {
			return st
		}
		st = u.Unwrap()
	}
}

// Staging keeps the parts of chunked uploads as files in a directory, for stores without
// multipart uploads.
type Staging struct{ Dir string }

var stagingIDRe = regexp.MustCompile(`^[a-f0-9]{16,64}$`)

// Path is the file of upload id.
func (s Staging) Path(id string) (string, error) {
	if !stagingIDRe.MatchString(id) {
		return "", fmt.Errorf("bad staging id %q", id)
	}
	return filepath.Join(s.Dir, id+".part"), nil
}

// Write puts exactly size bytes of r at offset, the bytes received so far: anything after
// it (a part that was cut short before) is dropped first. On an error the file may hold a
// partial part, which the next Write at the same offset drops.
func (s Staging) Write(id string, offset int64, r io.Reader, size int64) error {
	p, err := s.Path(id)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(s.Dir, 0o750); err != nil {
		return err
	}
	f, err := os.OpenFile(p, os.O_WRONLY|os.O_CREATE, 0o640)
	if err != nil {
		return err
	}
	defer f.Close()
	if err := f.Truncate(offset); err != nil {
		return err
	}
	if _, err := f.Seek(offset, io.SeekStart); err != nil {
		return err
	}
	n, err := io.CopyN(f, r, size)
	if err != nil {
		if errors.Is(err, io.EOF) {
			return fmt.Errorf("part cut short: %d of %d bytes: %w", n, size, io.ErrUnexpectedEOF)
		}
		return err
	}
	return f.Sync()
}

// Remove deletes upload id's file, if any.
func (s Staging) Remove(id string) error {
	p, err := s.Path(id)
	if err != nil {
		return err
	}
	if err := os.Remove(p); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

// Free is the space available in the staging directory, in bytes.
func (s Staging) Free() (int64, error) {
	if err := os.MkdirAll(s.Dir, 0o750); err != nil {
		return 0, err
	}
	return freeSpace(s.Dir)
}
