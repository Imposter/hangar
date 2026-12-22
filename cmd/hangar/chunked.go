// SPDX-License-Identifier: MIT

package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"time"
)

// serverLimits are the upload limits Hangar advertises in /api/v1/info.
type serverLimits struct {
	MaxUpload    int64 `json:"max_upload"`
	SinglePutMax int64 `json:"single_put_max"`
	PartSizeMin  int64 `json:"part_size_min"`
	PartSizeMax  int64 `json:"part_size_max"`
}

// limits reads the server's upload limits; nil from a server without chunked uploads.
func (c *apiClient) limits(ctx context.Context) *serverLimits {
	req, err := http.NewRequestWithContext(ctx, "GET", c.server+"/api/v1/info", nil)
	if err != nil {
		return nil
	}
	var l serverLimits
	if _, err := c.send(req, &l); err != nil || l.SinglePutMax == 0 || l.PartSizeMax == 0 {
		return nil
	}
	return &l
}

type chunkedFile struct {
	name, platform, role, sha, contentType string
	size                                   int64
}

type uploadState struct {
	ID          string `json:"id"`
	PartSizeMin int64  `json:"part_size_min"`
	PartSizeMax int64  `json:"part_size_max"`
	Received    int64  `json:"received_bytes"`
	NextPart    int    `json:"next_part"`
}

const (
	firstPart  = 8 << 20          // the first part's size, before any throughput is known
	partTarget = 20 * time.Second // what a part should take, well inside proxy timeouts
	maxRetries = 8
)

// nextPartSize sizes a part to take about partTarget at the measured rate, within the
// server's bounds; it moves at most 4x from the last size so one odd part doesn't swing it.
func nextPartSize(last int64, took time.Duration, lo, hi int64) int64 {
	n := last
	if took > 0 {
		n = int64(float64(last) * float64(partTarget) / float64(took))
	}
	n = max(min(n, 4*last), last/4)
	n = n &^ (1<<20 - 1) // whole MiB
	return max(min(n, hi), lo)
}

// retryable is an error worth another try: the network, the server or a proxy in the way.
func retryable(err error) bool {
	var ae *apiErr
	if errors.As(err, &ae) {
		return ae.Status >= 500 || ae.Status == http.StatusTooManyRequests || ae.Status == http.StatusRequestTimeout ||
			ae.Code == "part_incomplete" || ae.Code == "part_checksum_mismatch" || ae.Code == "part_in_progress"
	}
	return !errors.Is(err, context.Canceled)
}

func backoff(ctx context.Context, try int) error {
	d := min(time.Second<<try, 30*time.Second)
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(d):
		return nil
	}
}

// chunked uploads f in parts (spec section 8.1), resuming after transient errors.
func (c *apiClient) chunked(ctx context.Context, rel string, f *os.File, cf chunkedFile, lim *serverLimits) error {
	if cf.size > lim.MaxUpload {
		return fmt.Errorf("%d bytes is over the server's upload limit of %d", cf.size, lim.MaxUpload)
	}
	var st uploadState
	if _, err := c.do(ctx, "POST", rel+"/uploads", map[string]any{"name": cf.name, "platform": cf.platform, "role": cf.role,
		"size": cf.size, "sha256": cf.sha, "content_type": cf.contentType}, &st); err != nil {
		return err
	}
	up := rel + "/uploads/" + url.PathEscape(st.ID)
	ok := false
	defer func() {
		if !ok { // leave nothing behind on the server; it would expire anyway
			c.do(context.WithoutCancel(ctx), "DELETE", up, nil, nil)
		}
	}()
	size := max(min(int64(firstPart), st.PartSizeMax), st.PartSizeMin)
	start, tries := time.Now(), 0
	for st.Received < cf.size {
		n := min(size, cf.size-st.Received)
		t0 := time.Now()
		err := c.part(ctx, up, f, &st, n)
		if err != nil {
			if tries++; tries > maxRetries || !retryable(err) {
				return err
			}
			fmt.Printf("    part %d: %v; retrying\n", st.NextPart, err)
			if err := backoff(ctx, tries); err != nil {
				return err
			}
			// Where is the server? A part may have arrived even though the answer didn't.
			if _, err := c.do(ctx, "GET", up, nil, &st); err != nil && !retryable(err) {
				return err
			}
			size = max(size/2&^(1<<20-1), st.PartSizeMin) // a smaller part is likelier to get through
			continue
		}
		tries = 0
		size = nextPartSize(n, time.Since(t0), st.PartSizeMin, st.PartSizeMax)
		el := time.Since(start).Seconds()
		fmt.Printf("    %s: %5.1f%% (%d/%d MiB, %.1f MiB/s)\n", cf.name, 100*float64(st.Received)/float64(cf.size),
			st.Received>>20, cf.size>>20, float64(st.Received)/(1<<20)/max(el, 0.001))
	}
	for tries = 0; ; tries++ {
		_, err := c.do(ctx, "POST", up+"/complete", map[string]any{}, nil)
		if err == nil {
			ok = true
			return nil
		}
		if tries >= maxRetries || !retryable(err) {
			return err
		}
		if err := backoff(ctx, tries+1); err != nil {
			return err
		}
	}
}

// part sends the n bytes of f from st.Received as part st.NextPart, and moves st on.
func (c *apiClient) part(ctx context.Context, up string, f *os.File, st *uploadState, n int64) error {
	h := sha256.New()
	if _, err := io.Copy(h, io.NewSectionReader(f, st.Received, n)); err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, "PUT", c.base+up+"/parts/"+strconv.Itoa(st.NextPart), io.NewSectionReader(f, st.Received, n))
	if err != nil {
		return err
	}
	req.ContentLength = n
	req.Header.Set("Content-Type", "application/octet-stream")
	req.Header.Set("X-Hangar-Part-SHA256", hex.EncodeToString(h.Sum(nil)))
	var out struct {
		Received int64 `json:"received_bytes"`
		NextPart int   `json:"next_part"`
	}
	_, err = c.send(req, &out)
	var ae *apiErr
	if errors.As(err, &ae) && ae.Code == "part_received" {
		// An earlier try got through: carry on from where the server is.
		_, err = c.do(ctx, "GET", up, nil, st)
		return err
	}
	if err != nil {
		return err
	}
	st.Received, st.NextPart = out.Received, out.NextPart
	return nil
}
