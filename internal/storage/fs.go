// SPDX-License-Identifier: MIT

package storage

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// FS keeps objects as files under a directory. Writes go to a temporary file in the same
// directory tree and are renamed into place, so a reader never sees half an object.
type FS struct {
	dir string
}

// NewFS opens (and creates) a directory store.
func NewFS(dir string) (*FS, error) {
	if err := os.MkdirAll(filepath.Join(dir, ".tmp"), 0o750); err != nil {
		return nil, err
	}
	return &FS{dir: dir}, nil
}

// validKey allows the keys Hangar makes: lowercase letters, digits, "-", "_", "." and "/",
// with no empty, "." or ".." segments.
func validKey(key string) bool {
	if key == "" || len(key) > 512 || strings.HasPrefix(key, "/") {
		return false
	}
	for _, seg := range strings.Split(key, "/") {
		if seg == "" || seg == "." || seg == ".." || strings.HasPrefix(seg, ".") {
			return false
		}
	}
	for _, c := range key {
		if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-' || c == '_' || c == '.' || c == '/') {
			return false
		}
	}
	return true
}

func (s *FS) path(key string) (string, error) {
	if !validKey(key) {
		return "", fmt.Errorf("storage: invalid key %q", key)
	}
	return filepath.Join(s.dir, filepath.FromSlash(key)), nil
}

func (s *FS) tempFile() (*os.File, error) {
	b := make([]byte, 12)
	rand.Read(b)
	return os.OpenFile(filepath.Join(s.dir, ".tmp", hex.EncodeToString(b)), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o640)
}

func (s *FS) Put(ctx context.Context, key string, r io.Reader, size int64, contentType string) error {
	p, err := s.path(key)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
		return err
	}
	f, err := s.tempFile()
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer os.Remove(tmp)
	n, err := io.Copy(f, ctxReader{ctx, r})
	if err == nil && size >= 0 && n != size {
		err = fmt.Errorf("storage: wrote %d bytes, expected %d", n, size)
	}
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	return os.Rename(tmp, p)
}

func (s *FS) Open(ctx context.Context, key string, rng *Range) (io.ReadCloser, ObjectInfo, error) {
	p, err := s.path(key)
	if err != nil {
		return nil, ObjectInfo{}, err
	}
	f, err := os.Open(p)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, ObjectInfo{}, ErrNotFound
	}
	if err != nil {
		return nil, ObjectInfo{}, err
	}
	st, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, ObjectInfo{}, err
	}
	info := ObjectInfo{Size: st.Size(), ModTime: st.ModTime()}
	if rng == nil {
		return f, info, nil
	}
	if _, err := f.Seek(rng.Start, io.SeekStart); err != nil {
		f.Close()
		return nil, ObjectInfo{}, err
	}
	var r io.Reader = f
	if rng.Length >= 0 {
		r = io.LimitReader(f, rng.Length)
	}
	return readCloser{r, f}, info, nil
}

func (s *FS) Stat(ctx context.Context, key string) (ObjectInfo, error) {
	p, err := s.path(key)
	if err != nil {
		return ObjectInfo{}, err
	}
	st, err := os.Stat(p)
	if errors.Is(err, fs.ErrNotExist) {
		return ObjectInfo{}, ErrNotFound
	}
	if err != nil {
		return ObjectInfo{}, err
	}
	return ObjectInfo{Size: st.Size(), ModTime: st.ModTime()}, nil
}

func (s *FS) Delete(ctx context.Context, key string) error {
	p, err := s.path(key)
	if err != nil {
		return err
	}
	if err := os.Remove(p); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

func (s *FS) PresignGet(ctx context.Context, key string, ttl time.Duration) (string, error) {
	return "", ErrUnsupported
}

func (s *FS) Copy(ctx context.Context, src, dst string) error {
	r, _, err := s.Open(ctx, src, nil)
	if err != nil {
		return err
	}
	defer r.Close()
	return s.Put(ctx, dst, r, -1, "")
}

// Move renames src to dst: an upload's last step, without copying the bytes.
func (s *FS) Move(ctx context.Context, src, dst string) error {
	sp, err := s.path(src)
	if err != nil {
		return err
	}
	dp, err := s.path(dst)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(dp), 0o750); err != nil {
		return err
	}
	return os.Rename(sp, dp)
}

// Ping checks that the directory is there.
func (s *FS) Ping(ctx context.Context) error {
	_, err := os.Stat(s.dir)
	return err
}

type readCloser struct {
	io.Reader
	io.Closer
}

// ctxReader stops a copy when the context ends.
type ctxReader struct {
	ctx context.Context
	r   io.Reader
}

func (c ctxReader) Read(p []byte) (int, error) {
	if err := c.ctx.Err(); err != nil {
		return 0, err
	}
	return c.r.Read(p)
}

// Import makes the file at path the object key: a rename when both are on one filesystem,
// else a copy. The file is gone afterwards.
func (s *FS) Import(ctx context.Context, path, key string) error {
	dp, err := s.path(key)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(dp), 0o750); err != nil {
		return err
	}
	if err := os.Rename(path, dp); err == nil {
		return nil
	}
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	if err := s.Put(ctx, key, f, -1, ""); err != nil {
		return err
	}
	f.Close()
	return os.Remove(path)
}
