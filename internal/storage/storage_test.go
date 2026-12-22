// SPDX-License-Identifier: MIT

package storage

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
)

func TestFS(t *testing.T) {
	st, err := NewFS(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	conformance(t, st)
	if _, err := st.PresignGet(context.Background(), "artifacts/x", time.Minute); !errors.Is(err, ErrUnsupported) {
		t.Errorf("presign: %v", err)
	}
	for _, k := range []string{"../x", "a//b", "/abs", "a/../b", "A", ".tmp/x", ""} {
		if err := st.Put(context.Background(), k, strings.NewReader(""), 0, ""); err == nil {
			t.Errorf("key %q accepted", k)
		}
	}
}

// TestS3 runs the same checks against an S3-compatible server, when
// HANGAR_TEST_S3_ENDPOINT is set (with HANGAR_TEST_S3_ACCESS_KEY, HANGAR_TEST_S3_SECRET_KEY,
// and optionally HANGAR_TEST_S3_BUCKET and HANGAR_TEST_S3_REGION). The bucket is created
// if it is missing.
func TestS3(t *testing.T) {
	ep := os.Getenv("HANGAR_TEST_S3_ENDPOINT")
	if ep == "" {
		t.Skip("HANGAR_TEST_S3_ENDPOINT not set")
	}
	bucket := envOr("HANGAR_TEST_S3_BUCKET", "hangar-test")
	ctx := context.Background()
	st, err := NewS3(ctx, S3Config{
		Endpoint: ep, Region: envOr("HANGAR_TEST_S3_REGION", "us-east-1"), Bucket: bucket, Prefix: "test-" + hex.EncodeToString(randBytes(4)) + "/",
		AccessKeyID: os.Getenv("HANGAR_TEST_S3_ACCESS_KEY"), SecretAccessKey: os.Getenv("HANGAR_TEST_S3_SECRET_KEY"),
		UsePathStyle: true, PartSize: 5 << 20,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := st.Ping(ctx); err != nil {
		if _, cerr := st.client.CreateBucket(ctx, &s3.CreateBucketInput{Bucket: aws.String(bucket)}); cerr != nil {
			t.Fatalf("bucket: %v; create: %v", err, cerr)
		}
	}
	conformance(t, st)

	// Multipart: an upload of unknown size larger than one part.
	big := randBytes(11 << 20)
	up, err := Upload(ctx, st, bytes.NewReader(big), -1, "", 64<<20, "application/octet-stream")
	if err != nil {
		t.Fatal(err)
	}
	r, info, err := st.Open(ctx, up.Key, &Range{Start: 6 << 20, Length: 10})
	if err != nil {
		t.Fatal(err)
	}
	got, _ := io.ReadAll(r)
	r.Close()
	if !bytes.Equal(got, big[6<<20:6<<20+10]) || info.Size != int64(len(big)) {
		t.Errorf("multipart range: %d bytes, size %d", len(got), info.Size)
	}
	u, err := st.PresignGet(ctx, up.Key, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := http.Get(u)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 200 || len(body) != len(big) {
		t.Errorf("presigned GET: %d, %d bytes", resp.StatusCode, len(body))
	}
	st.Delete(ctx, up.Key)

	// Chunked uploads: parts of different sizes, a part sent twice, then complete.
	data := randBytes(13<<20 + 77)
	key := "uploads/" + hex.EncodeToString(randBytes(8))
	id, err := st.CreateMultipart(ctx, key, "application/x-test")
	if err != nil {
		t.Fatal(err)
	}
	var parts []Part
	bounds := []int{0, 6 << 20, 6<<20 + MinPart, len(data)} // 6 MiB, 5 MiB, the rest
	for i := 1; i < len(bounds); i++ {
		chunk := data[bounds[i-1]:bounds[i]]
		if i == 2 { // a retry of the same part number replaces it
			if _, err := st.UploadPart(ctx, key, id, i, bytes.NewReader(randBytes(len(chunk))), int64(len(chunk))); err != nil {
				t.Fatal(err)
			}
		}
		etag, err := st.UploadPart(ctx, key, id, i, io.MultiReader(bytes.NewReader(chunk)), int64(len(chunk)))
		if err != nil {
			t.Fatalf("part %d: %v", i, err)
		}
		parts = append(parts, Part{N: i, ETag: etag})
	}
	if err := st.CompleteMultipart(ctx, key, id, parts); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(data)
	if _, err := Finalize(ctx, st, key, hex.EncodeToString(sum[:])); err != nil {
		t.Fatal(err)
	}
	r, info, err = st.Open(ctx, ArtifactKey(hex.EncodeToString(sum[:])), nil)
	if err != nil {
		t.Fatal(err)
	}
	h := sha256.New()
	io.Copy(h, r)
	r.Close()
	if info.Size != int64(len(data)) || !bytes.Equal(h.Sum(nil), sum[:]) || info.ContentType != "application/x-test" {
		t.Errorf("multipart object: %d bytes, %q", info.Size, info.ContentType)
	}
	if _, err := st.Stat(ctx, key); !errors.Is(err, ErrNotFound) {
		t.Errorf("temporary object kept: %v", err)
	}
	st.Delete(ctx, ArtifactKey(hex.EncodeToString(sum[:])))
	// Abort drops an unfinished one, and is idempotent.
	id, err = st.CreateMultipart(ctx, key, "")
	if err != nil {
		t.Fatal(err)
	}
	st.UploadPart(ctx, key, id, 1, bytes.NewReader(data[:MinPart]), MinPart)
	if err := st.AbortMultipart(ctx, key, id); err != nil {
		t.Fatal(err)
	}
	if err := st.AbortMultipart(ctx, key, id); err != nil {
		t.Errorf("second abort: %v", err)
	}
}

func TestStaging(t *testing.T) {
	s := Staging{Dir: filepath.Join(t.TempDir(), "staging")}
	id := strings.Repeat("a", 32)
	if err := s.Write(id, 0, strings.NewReader("hello "), 6); err != nil {
		t.Fatal(err)
	}
	// A part cut short is an error, and the next write at the same offset drops it.
	if err := s.Write(id, 6, strings.NewReader("wor"), 5); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("short part: %v", err)
	}
	if err := s.Write(id, 6, strings.NewReader("world"), 5); err != nil {
		t.Fatal(err)
	}
	p, _ := s.Path(id)
	if b, _ := os.ReadFile(p); string(b) != "hello world" {
		t.Errorf("staged %q", b)
	}
	if free, err := s.Free(); err != nil || free <= 0 {
		t.Errorf("free %d %v", free, err)
	}
	if _, err := s.Path("../etc"); err == nil {
		t.Error("a bad id was accepted")
	}
	fs, _ := NewFS(filepath.Join(t.TempDir(), "objects"))
	if err := fs.Import(context.Background(), p, "uploads/x"); err != nil {
		t.Fatal(err)
	}
	if info, err := fs.Stat(context.Background(), "uploads/x"); err != nil || info.Size != 11 {
		t.Errorf("imported %+v %v", info, err)
	}
	if err := s.Remove(id); err != nil {
		t.Errorf("remove of a moved file: %v", err)
	}
}

func envOr(k, d string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return d
}

func randBytes(n int) []byte {
	b := make([]byte, n)
	rand.Read(b)
	return b
}

func conformance(t *testing.T, st Store) {
	ctx := context.Background()
	data := []byte("hello, hangar firmware image")
	sum := sha256.Sum256(data)
	hexSum := hex.EncodeToString(sum[:])

	// A wrong checksum is refused and nothing is left behind.
	if _, err := Upload(ctx, st, bytes.NewReader(data), int64(len(data)), strings.Repeat("0", 64), 1<<20, ""); !errors.Is(err, ErrMismatch) {
		t.Fatalf("bad checksum: %v", err)
	}
	if _, err := st.Stat(ctx, ArtifactKey(hexSum)); !errors.Is(err, ErrNotFound) {
		t.Fatalf("mismatched upload stored: %v", err)
	}
	if _, err := Upload(ctx, st, bytes.NewReader(data), -1, "", 10, ""); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("too large: %v", err)
	}
	if _, err := Upload(ctx, st, bytes.NewReader(data), int64(len(data)+1), "", 1<<20, ""); err == nil {
		t.Fatal("short body accepted")
	}

	up, err := Upload(ctx, st, bytes.NewReader(data), int64(len(data)), strings.ToUpper(hexSum), 1<<20, "application/octet-stream")
	if err != nil {
		t.Fatal(err)
	}
	if up.Key != "artifacts/"+hexSum || up.Size != int64(len(data)) || up.Existed {
		t.Fatalf("upload %+v", up)
	}
	again, err := Upload(ctx, st, bytes.NewReader(data), -1, "", 1<<20, "")
	if err != nil || !again.Existed || again.Key != up.Key {
		t.Fatalf("dedupe %+v %v", again, err)
	}
	info, err := st.Stat(ctx, up.Key)
	if err != nil || info.Size != int64(len(data)) {
		t.Fatalf("stat %+v %v", info, err)
	}
	read := func(rng *Range) string {
		r, info, err := st.Open(ctx, up.Key, rng)
		if err != nil {
			t.Fatal(err)
		}
		defer r.Close()
		if info.Size != int64(len(data)) {
			t.Errorf("open size %d", info.Size)
		}
		b, _ := io.ReadAll(r)
		return string(b)
	}
	if got := read(nil); got != string(data) {
		t.Errorf("read %q", got)
	}
	if got := read(&Range{Start: 7, Length: 6}); got != "hangar" {
		t.Errorf("range %q", got)
	}
	if got := read(&Range{Start: 20, Length: -1}); got != string(data[20:]) {
		t.Errorf("open-ended range %q", got)
	}
	if _, _, err := st.Open(ctx, "artifacts/missing", nil); !errors.Is(err, ErrNotFound) {
		t.Errorf("missing: %v", err)
	}
	if err := st.Delete(ctx, up.Key); err != nil {
		t.Fatal(err)
	}
	if err := st.Delete(ctx, up.Key); err != nil {
		t.Errorf("second delete: %v", err)
	}
	if _, err := st.Stat(ctx, up.Key); !errors.Is(err, ErrNotFound) {
		t.Errorf("deleted: %v", err)
	}
}
