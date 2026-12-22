// SPDX-License-Identifier: MIT

package db

import (
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"sort"

	"github.com/Imposter/hangar/internal/semver"
	"gorm.io/gorm"
)

// ErrGone is an artifact whose every release is yanked.
var ErrGone = errors.New("gone")

// Releases lists a product's releases, newest first, optionally in one state.
func (d *DB) Releases(ctx context.Context, productID uint, state string, p Page) ([]*Release, uint, error) {
	q := d.q(ctx).Where("product_id = ?", productID)
	if state != "" {
		q = q.Where("state = ?", state)
	}
	var rows []*Release
	if err := p.apply(q).Find(&rows).Error; err != nil {
		return nil, 0, err
	}
	rows, cur := next(rows, p, func(r *Release) uint { return r.ID })
	return rows, cur, nil
}

// PublishedReleases lists a product's published (not yanked) releases, highest version first.
func (d *DB) PublishedReleases(ctx context.Context, productID uint) ([]*Release, error) {
	var rows []*Release
	if err := d.q(ctx).Where("product_id = ? AND state = ?", productID, StatePublished).Find(&rows).Error; err != nil {
		return nil, err
	}
	SortReleases(rows)
	return rows, nil
}

// SortReleases sorts releases by version, highest first.
func SortReleases(rows []*Release) {
	sort.SliceStable(rows, func(i, j int) bool {
		c, err := semver.Compare(rows[i].Version, rows[j].Version)
		if err != nil {
			return rows[i].ID > rows[j].ID
		}
		if c == 0 {
			return rows[i].ID > rows[j].ID
		}
		return c > 0
	})
}

// Release finds a product's release by version: the exact string, or else the version
// without build metadata.
func (d *DB) Release(ctx context.Context, productID uint, version string) (*Release, error) {
	return findRelease(d.q(ctx), productID, version)
}

func findRelease(q *gorm.DB, productID uint, version string) (*Release, error) {
	var r Release
	err := q.Take(&r, "product_id = ? AND version = ?", productID, version).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		v, perr := semver.Parse(version)
		if perr != nil {
			return nil, ErrNotFound
		}
		err = q.Take(&r, "product_id = ? AND version_core = ?", productID, v.Core()).Error
	}
	if err != nil {
		return nil, notFound(err)
	}
	return &r, nil
}

// ReleasesByID loads releases by ID.
func (d *DB) ReleasesByID(ctx context.Context, ids []uint) (map[uint]*Release, error) {
	out := map[uint]*Release{}
	if len(ids) == 0 {
		return out, nil
	}
	var rows []*Release
	if err := d.q(ctx).Where("id IN ?", ids).Find(&rows).Error; err != nil {
		return nil, err
	}
	for _, r := range rows {
		out[r.ID] = r
	}
	return out, nil
}

// CreateRelease creates a draft. A version that exists (also with other build metadata) is
// a conflict.
func (d *DB) CreateRelease(ctx context.Context, a Actor, p *Product, version, notes string, requires map[string]string) (*Release, error) {
	v, err := semver.Parse(version)
	if err != nil {
		return nil, invalid("bad_version", "%v", err)
	}
	req, err := EncodeStringMap("requires", requires)
	if err != nil {
		return nil, err
	}
	r := &Release{ProductID: p.ID, Version: version, VersionCore: v.Core(), State: StateDraft, Notes: notes, Requires: req, CreatedBySub: a.Sub, CreatedByName: a.Name}
	err = d.tx(ctx, func(tx *gorm.DB) error {
		if err := tx.Create(r).Error; err != nil {
			if isDuplicate(err) {
				return conflict("exists", "release %s of %s already exists", version, p.Slug)
			}
			return err
		}
		return audit(tx, a, "release.create", p.Slug+"/"+version, nil, r)
	})
	if err != nil {
		return nil, err
	}
	return r, nil
}

// UpdateRelease changes notes (any state) and requires (drafts only). nil: unchanged.
func (d *DB) UpdateRelease(ctx context.Context, a Actor, p *Product, version string, notes *string, requires *map[string]string) (*Release, error) {
	var r *Release
	err := d.tx(ctx, func(tx *gorm.DB) error {
		var err error
		if r, err = findRelease(d.forUpdate(tx), p.ID, version); err != nil {
			return err
		}
		before := *r
		if requires != nil {
			req, err := EncodeStringMap("requires", *requires)
			if err != nil {
				return err
			}
			if req != r.Requires {
				if r.State != StateDraft {
					return conflict("not_draft", "requires can only change on a draft")
				}
				r.Requires = req
			}
		}
		if notes != nil {
			r.Notes = *notes
		}
		if err := tx.Model(r).Select("notes", "requires", "updated_at").Updates(r).Error; err != nil {
			return err
		}
		return audit(tx, a, "release.update", p.Slug+"/"+r.Version, before, r)
	})
	return r, err
}

// DeleteRelease deletes a draft and its artifacts, returning the storage keys no longer
// referenced.
func (d *DB) DeleteRelease(ctx context.Context, a Actor, p *Product, version string) (orphans []string, err error) {
	err = d.tx(ctx, func(tx *gorm.DB) error {
		r, err := findRelease(d.forUpdate(tx), p.ID, version)
		if err != nil {
			return err
		}
		if r.State != StateDraft {
			return conflict("not_draft", "only drafts can be deleted; yank a published release instead")
		}
		var keys []string
		if err := tx.Model(&Artifact{}).Where("release_id = ?", r.ID).Pluck("object_key", &keys).Error; err != nil {
			return err
		}
		if err := tx.Where("release_id = ?", r.ID).Delete(&Artifact{}).Error; err != nil {
			return err
		}
		if err := tx.Delete(r).Error; err != nil {
			return err
		}
		if orphans, err = unreferenced(tx, keys); err != nil {
			return err
		}
		return audit(tx, a, "release.delete", p.Slug+"/"+r.Version, r, nil)
	})
	return orphans, err
}

// Artifacts lists a release's artifacts by name.
func (d *DB) Artifacts(ctx context.Context, releaseID uint) ([]*Artifact, error) {
	var out []*Artifact
	return out, d.q(ctx).Where("release_id = ?", releaseID).Order("name").Find(&out).Error
}

// ArtifactsFor lists the artifacts of several releases, by release ID.
func (d *DB) ArtifactsFor(ctx context.Context, releaseIDs []uint) (map[uint][]*Artifact, error) {
	out := map[uint][]*Artifact{}
	if len(releaseIDs) == 0 {
		return out, nil
	}
	var rows []*Artifact
	if err := d.q(ctx).Where("release_id IN ?", releaseIDs).Order("name").Find(&rows).Error; err != nil {
		return nil, err
	}
	for _, a := range rows {
		out[a.ReleaseID] = append(out[a.ReleaseID], a)
	}
	return out, nil
}

// ErrPlatformRequired is a manifest request without a platform for a release that has
// several installable artifacts and none for "any".
type ErrPlatformRequired struct{ Platforms []string }

func (e *ErrPlatformRequired) Error() string { return "platform required" }

// ErrNoArtifact is a release without an installable artifact for the platform.
var ErrNoArtifact = errors.New("no installable artifact for the platform")

// Installables are a release's installable artifacts.
func Installables(arts []*Artifact) []*Artifact {
	var out []*Artifact
	for _, a := range arts {
		if a.Role == RoleInstallable {
			out = append(out, a)
		}
	}
	return out
}

// SelectArtifact picks the installable artifact a client on platform gets (section 6):
// that platform's; with no platform, the "any" one, or the only one.
func SelectArtifact(arts []*Artifact, platform string) (*Artifact, error) {
	inst := Installables(arts)
	if platform != "" {
		for _, a := range inst {
			if a.Platform == platform {
				return a, nil
			}
		}
		return nil, ErrNoArtifact
	}
	for _, a := range inst {
		if a.Platform == PlatformAny {
			return a, nil
		}
	}
	switch len(inst) {
	case 0:
		return nil, ErrNoArtifact
	case 1:
		return inst[0], nil
	}
	e := &ErrPlatformRequired{}
	for _, a := range inst {
		e.Platforms = append(e.Platforms, a.Platform)
	}
	sort.Strings(e.Platforms)
	return nil, e
}

// CheckDraft returns the release if it is a draft that can take artifacts.
func (d *DB) CheckDraft(ctx context.Context, p *Product, version string) (*Release, error) {
	r, err := d.Release(ctx, p.ID, version)
	if err != nil {
		return nil, err
	}
	if r.State != StateDraft {
		return nil, conflict("not_draft", "artifacts can only change on a draft")
	}
	return r, nil
}

// PutArtifact adds an artifact to a draft, replacing one of the same name. It returns
// whether one was replaced, and the storage keys no longer referenced.
func (d *DB) PutArtifact(ctx context.Context, a Actor, p *Product, version string, art *Artifact) (replaced bool, orphans []string, err error) {
	err = d.tx(ctx, func(tx *gorm.DB) error {
		r, err := findRelease(d.forUpdate(tx), p.ID, version)
		if err != nil {
			return err
		}
		if r.State != StateDraft {
			return conflict("not_draft", "artifacts can only change on a draft")
		}
		var old Artifact
		err = tx.Take(&old, "release_id = ? AND name = ?", r.ID, art.Name).Error
		var before any
		switch {
		case err == nil:
			replaced = true
			before = old
			if err := tx.Delete(&old).Error; err != nil {
				return err
			}
		case !errors.Is(err, gorm.ErrRecordNotFound):
			return err
		}
		var n int64
		if err := tx.Model(&Platform{}).Where("product_id = ? AND slug = ?", p.ID, art.Platform).Count(&n).Error; err != nil {
			return err
		}
		if n == 0 {
			return invalid("unknown_platform", "platform %q does not exist on %s", art.Platform, p.Slug)
		}
		if art.Role == RoleInstallable {
			if err := tx.Model(&Artifact{}).Where("release_id = ? AND platform = ? AND role = ? AND name <> ?", r.ID, art.Platform, RoleInstallable, art.Name).Count(&n).Error; err != nil {
				return err
			}
			if n > 0 {
				return conflict("platform_taken", "release %s already has an installable artifact for platform %q", r.Version, art.Platform)
			}
		}
		art.ID = 0
		art.ReleaseID = r.ID
		if err := tx.Create(art).Error; err != nil {
			return err
		}
		if replaced && old.Key != art.Key {
			if orphans, err = unreferenced(tx, []string{old.Key}); err != nil {
				return err
			}
		}
		return audit(tx, a, "artifact.put", p.Slug+"/"+r.Version+"/"+art.Name, before, art)
	})
	return replaced, orphans, err
}

// DeleteArtifact removes an artifact from a draft.
func (d *DB) DeleteArtifact(ctx context.Context, a Actor, p *Product, version, name string) (orphans []string, err error) {
	err = d.tx(ctx, func(tx *gorm.DB) error {
		r, err := findRelease(d.forUpdate(tx), p.ID, version)
		if err != nil {
			return err
		}
		if r.State != StateDraft {
			return conflict("not_draft", "artifacts can only change on a draft")
		}
		var art Artifact
		if err := tx.Take(&art, "release_id = ? AND name = ?", r.ID, name).Error; err != nil {
			return notFound(err)
		}
		if err := tx.Delete(&art).Error; err != nil {
			return err
		}
		if orphans, err = unreferenced(tx, []string{art.Key}); err != nil {
			return err
		}
		return audit(tx, a, "artifact.delete", p.Slug+"/"+r.Version+"/"+name, art, nil)
	})
	return orphans, err
}

// Artifact finds a release's artifact by name.
func (d *DB) Artifact(ctx context.Context, releaseID uint, name string) (*Artifact, error) {
	var art Artifact
	if err := d.q(ctx).Take(&art, "release_id = ? AND name = ?", releaseID, name).Error; err != nil {
		return nil, notFound(err)
	}
	return &art, nil
}

// PublicArtifact finds an artifact by checksum and name for the device API. ErrNotFound:
// unknown, or only in drafts. ErrGone: every release holding it is yanked.
func (d *DB) PublicArtifact(ctx context.Context, sha256, name string) (*Artifact, error) {
	var rows []struct {
		Artifact
		State string
	}
	err := d.q(ctx).Table("artifacts").Select("artifacts.*, releases.state AS state").
		Joins("JOIN releases ON releases.id = artifacts.release_id").
		Where("artifacts.sha256 = ? AND artifacts.name = ? AND releases.state <> ?", sha256, name, StateDraft).
		Order("artifacts.id DESC").Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return nil, ErrNotFound
	}
	for _, r := range rows {
		if r.State == StatePublished {
			a := r.Artifact
			return &a, nil
		}
	}
	return nil, ErrGone
}

// PublishRelease freezes a draft. It needs at least one installable artifact.
func (d *DB) PublishRelease(ctx context.Context, a Actor, p *Product, version string) (*Release, error) {
	var r *Release
	err := d.tx(ctx, func(tx *gorm.DB) error {
		var err error
		if r, err = findRelease(d.forUpdate(tx), p.ID, version); err != nil {
			return err
		}
		if r.State != StateDraft {
			return conflict("not_draft", "release %s is already %s", r.Version, r.State)
		}
		var n int64
		if err := tx.Model(&Artifact{}).Where("release_id = ? AND role = ?", r.ID, RoleInstallable).Count(&n).Error; err != nil {
			return err
		}
		if n == 0 {
			return conflict("no_installable", "a release needs at least one installable artifact to be published")
		}
		before := *r
		t := now()
		r.State, r.PublishedAt, r.PublishedBySub, r.PublishedByName = StatePublished, &t, a.Sub, a.Name
		if err := tx.Model(r).Select("state", "published_at", "published_by_sub", "published_by_name", "updated_at").Updates(r).Error; err != nil {
			return err
		}
		return audit(tx, a, "release.publish", p.Slug+"/"+r.Version, before, r)
	})
	return r, err
}

// YankRelease withdraws a published release and moves every channel off it:
//
//   - the rolling release yanked: the rollout stops and everyone gets the base;
//   - the base yanked during a rollout: the base becomes the most recent earlier base that
//     is still published. With none, the rolling release goes to 100 % only if
//     promoteRolling, else the yank is refused (409 rollout_needs_base);
//   - the base yanked, nothing rolling: the channel falls back to the most recent earlier
//     base that is still published, or is emptied.
func (d *DB) YankRelease(ctx context.Context, a Actor, p *Product, version, reason string, promoteRolling bool) (*Release, error) {
	var r *Release
	err := d.tx(ctx, func(tx *gorm.DB) error {
		var err error
		if r, err = findRelease(d.forUpdate(tx), p.ID, version); err != nil {
			return err
		}
		switch r.State {
		case StateDraft:
			return conflict("not_published", "a draft can't be yanked; delete it instead")
		case StateYanked:
			return conflict("already_yanked", "release %s is already yanked", r.Version)
		}
		before := *r
		t := now()
		r.State, r.YankedAt, r.YankedBySub, r.YankedByName, r.YankReason = StateYanked, &t, a.Sub, a.Name, reason
		if err := tx.Model(r).Select("state", "yanked_at", "yanked_by_sub", "yanked_by_name", "yank_reason", "updated_at").Updates(r).Error; err != nil {
			return err
		}
		var chans []*Channel
		if err := d.forUpdate(tx).Where("product_id = ? AND (release_id = ? OR previous_release_id = ?)", p.ID, r.ID, r.ID).Order("id").Find(&chans).Error; err != nil {
			return err
		}
		for _, c := range chans {
			if err := fallBack(tx, a, p, c, r, promoteRolling); err != nil {
				return err
			}
		}
		return audit(tx, a, "release.yank", p.Slug+"/"+r.Version, before, r)
	})
	return r, err
}

// fallBack moves a channel off a yanked release.
func fallBack(tx *gorm.DB, a Actor, p *Product, c *Channel, yanked *Release, promoteRolling bool) error {
	t := now()
	pub := &Publication{ChannelID: c.ID, PreviousReleaseID: &yanked.ID, Kind: PubFallback, BySub: a.Sub, ByName: a.Name, CreatedAt: t}
	before, err := channelSnapshot(tx, c)
	if err != nil {
		return err
	}
	rolling := c.Rolling()
	var newBase *uint
	switch {
	case rolling != nil && *rolling == yanked.ID:
		// Stop the rollout: everyone gets the base.
		c.ReleaseID, c.PreviousReleaseID, c.RolloutPercent = c.PreviousReleaseID, nil, 100
	case rolling != nil:
		// The base was yanked under a rollout.
		prev, err := previousBase(tx, c, yanked.ID, *rolling)
		if err != nil {
			return err
		}
		switch {
		case prev != nil:
			c.PreviousReleaseID, newBase = &prev.ID, &prev.ID
		case promoteRolling:
			c.PreviousReleaseID, c.RolloutPercent, newBase = nil, 100, rolling
		default:
			var rr Release
			if err := tx.Take(&rr, "id = ?", *rolling).Error; err != nil {
				return err
			}
			return conflict("rollout_needs_base", "%s is the base of the %d %% rollout of %s on %s, and %s has no earlier fully rolled-out release to fall back to; yank with promote_rolling to give everyone %s, or put another release on %s first",
				yanked.Version, c.RolloutPercent, rr.Version, c.Slug, c.Slug, rr.Version, c.Slug)
		}
	default:
		prev, err := previousBase(tx, c, yanked.ID)
		if err != nil {
			return err
		}
		c.ReleaseID, c.PreviousReleaseID, c.RolloutPercent = nil, nil, 100
		if prev != nil {
			c.ReleaseID, newBase = &prev.ID, &prev.ID
		}
	}
	if c.ReleaseID == nil {
		pub.Kind = PubCleared
	}
	// The history names what installs outside any rollout now get.
	pub.ReleaseID = c.Base()
	if pub.ReleaseID == nil {
		pub.ReleaseID = c.ReleaseID
	}
	c.CurrentSince, c.CurrentBySub, c.CurrentByName = &t, a.Sub, a.Name
	if err := saveChannel(tx, c); err != nil {
		return err
	}
	if err := tx.Create(pub).Error; err != nil {
		return err
	}
	if newBase != nil {
		if err := recordBase(tx, c, *newBase); err != nil {
			return err
		}
	}
	after, err := channelSnapshot(tx, c)
	if err != nil {
		return err
	}
	return audit(tx, a, "channel."+pub.Kind, p.Slug+"/"+c.Slug, before, after)
}

// channelSnapshot is a channel's state for the audit log, by version.
func channelSnapshot(tx *gorm.DB, c *Channel) (map[string]any, error) {
	version := func(id *uint) (any, error) {
		if id == nil {
			return nil, nil
		}
		var r Release
		if err := tx.Select("version").Take(&r, "id = ?", *id).Error; err != nil {
			return nil, err
		}
		return r.Version, nil
	}
	cur, err := version(c.ReleaseID)
	if err != nil {
		return nil, err
	}
	base, err := version(c.Base())
	if err != nil {
		return nil, err
	}
	return map[string]any{"channel": c.Slug, "version": cur, "base_version": base, "rollout_percent": c.RolloutPercent}, nil
}

func channelState(slug, version string) map[string]any {
	m := map[string]any{"channel": slug, "version": nil}
	if version != "" {
		m["version"] = version
	}
	return m
}

var mapKeyRe = regexp.MustCompile(`^[A-Za-z0-9._-]{1,64}$`)

// EncodeStringMap validates and encodes a free string map (requires, facts) as JSON.
func EncodeStringMap(field string, m map[string]string) (string, error) {
	if len(m) > 32 {
		return "", invalid("bad_"+field, "%s has at most 32 entries", field)
	}
	for k, v := range m {
		if !mapKeyRe.MatchString(k) {
			return "", invalid("bad_"+field, "%s key %q: 1-64 of A-Z a-z 0-9 . _ -", field, k)
		}
		if len(v) > 256 {
			return "", invalid("bad_"+field, "%s value for %q is over 256 bytes", field, k)
		}
	}
	if m == nil {
		m = map[string]string{}
	}
	b, _ := json.Marshal(m) // keys sorted
	return string(b), nil
}

// DecodeStringMap decodes a map written by EncodeStringMap.
func DecodeStringMap(s string) map[string]string {
	m := map[string]string{}
	_ = json.Unmarshal([]byte(s), &m)
	return m
}
