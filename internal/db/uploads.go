// SPDX-License-Identifier: MIT

package db

import (
	"context"
	"errors"
	"time"

	"gorm.io/gorm"
)

// ErrPartConflict is a part update that lost to another (the upload moved on).
var ErrPartConflict = errors.New("the upload moved on")

// CreateUpload records a chunked upload of a draft's artifact, after the same checks a
// single upload gets before its bytes: the release is a draft, the platform exists and no
// other installable artifact holds it.
func (d *DB) CreateUpload(ctx context.Context, a Actor, p *Product, version string, u *Upload) error {
	return d.tx(ctx, func(tx *gorm.DB) error {
		r, err := findRelease(tx, p.ID, version)
		if err != nil {
			return err
		}
		if r.State != StateDraft {
			return conflict("not_draft", "artifacts can only change on a draft")
		}
		var n int64
		if err := tx.Model(&Platform{}).Where("product_id = ? AND slug = ?", p.ID, u.Platform).Count(&n).Error; err != nil {
			return err
		}
		if n == 0 {
			return invalid("unknown_platform", "platform %q does not exist on %s", u.Platform, p.Slug)
		}
		if u.Role == RoleInstallable {
			if err := tx.Model(&Artifact{}).Where("release_id = ? AND platform = ? AND role = ? AND name <> ?", r.ID, u.Platform, RoleInstallable, u.Name).Count(&n).Error; err != nil {
				return err
			}
			if n > 0 {
				return conflict("platform_taken", "release %s already has an installable artifact for platform %q", r.Version, u.Platform)
			}
		}
		u.ProductID, u.ReleaseID, u.BySub, u.ByName = p.ID, r.ID, a.Sub, a.Name
		if u.Parts == "" {
			u.Parts = "[]"
		}
		return tx.Create(u).Error
	})
}

// Upload finds an upload of a release by its public ID.
func (d *DB) Upload(ctx context.Context, p *Product, version, id string) (*Upload, error) {
	r, err := findRelease(d.q(ctx), p.ID, version)
	if err != nil {
		return nil, err
	}
	var u Upload
	if err := d.q(ctx).Take(&u, "public_id = ? AND release_id = ?", id, r.ID).Error; err != nil {
		return nil, notFound(err)
	}
	return &u, nil
}

// AdvanceUpload records a part: only if the upload is still at part u.NextPart-1 (so two
// writers can't both count one). u holds the new state.
func (d *DB) AdvanceUpload(ctx context.Context, u *Upload, ttl time.Duration) error {
	u.ExpiresAt = now().Add(ttl)
	res := d.q(ctx).Model(&Upload{}).Where("id = ? AND next_part = ?", u.ID, u.NextPart-1).
		Updates(map[string]any{"received": u.Received, "next_part": u.NextPart, "hash_state": u.HashState, "parts": u.Parts, "expires_at": u.ExpiresAt, "updated_at": now()})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return ErrPartConflict
	}
	return nil
}

// DeleteUpload forgets an upload (its staged data is the caller's).
func (d *DB) DeleteUpload(ctx context.Context, u *Upload) error {
	return d.q(ctx).Delete(&Upload{}, u.ID).Error
}

// ExpiredUploads are the uploads past their expiry, and those of releases or products that
// no longer exist or are no longer drafts.
func (d *DB) ExpiredUploads(ctx context.Context) ([]*Upload, error) {
	var out []*Upload
	err := d.q(ctx).Where("expires_at < ? OR release_id NOT IN (?)", now(),
		d.q(ctx).Model(&Release{}).Select("id").Where("state = ?", StateDraft)).Limit(500).Find(&out).Error
	return out, err
}

// UploadExists reports whether an upload with this public ID is recorded.
func (d *DB) UploadExists(ctx context.Context, id string) (bool, error) {
	var n int64
	err := d.q(ctx).Model(&Upload{}).Where("public_id = ?", id).Count(&n).Error
	return n > 0, err
}
