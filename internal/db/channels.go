// SPDX-License-Identifier: MIT

package db

import (
	"context"
	"errors"
	"strings"

	"github.com/Imposter/hangar/internal/semver"
	"gorm.io/gorm"
)

// Channels lists a product's channels in creation order.
func (d *DB) Channels(ctx context.Context, productID uint) ([]*Channel, error) {
	var out []*Channel
	return out, d.q(ctx).Where("product_id = ?", productID).Order("id").Find(&out).Error
}

// ChannelsFor lists the channels of several products, by product ID.
func (d *DB) ChannelsFor(ctx context.Context, productIDs []uint) (map[uint][]*Channel, error) {
	out := map[uint][]*Channel{}
	if len(productIDs) == 0 {
		return out, nil
	}
	var rows []*Channel
	if err := d.q(ctx).Where("product_id IN ?", productIDs).Order("id").Find(&rows).Error; err != nil {
		return nil, err
	}
	for _, c := range rows {
		out[c.ProductID] = append(out[c.ProductID], c)
	}
	return out, nil
}

// Channel finds a product's channel by slug.
func (d *DB) Channel(ctx context.Context, productID uint, slug string) (*Channel, error) {
	var c Channel
	if err := d.q(ctx).Take(&c, "product_id = ? AND slug = ?", productID, slug).Error; err != nil {
		return nil, notFound(err)
	}
	return &c, nil
}

// CreateChannel adds a channel to a product.
func (d *DB) CreateChannel(ctx context.Context, a Actor, p *Product, slug, name string) (*Channel, error) {
	if reservedChannels[slug] {
		return nil, invalid("reserved_slug", "the channel slug %q is reserved", slug)
	}
	if strings.TrimSpace(name) == "" {
		name = slug
	}
	c := &Channel{ProductID: p.ID, Slug: slug, Name: name}
	err := d.tx(ctx, func(tx *gorm.DB) error {
		if err := tx.Create(c).Error; err != nil {
			if isDuplicate(err) {
				return conflict("exists", "channel %q already exists", slug)
			}
			return err
		}
		return audit(tx, a, "channel.create", p.Slug+"/"+slug, nil, map[string]any{"slug": slug, "name": name})
	})
	if err != nil {
		return nil, err
	}
	return c, nil
}

// DeleteChannel deletes an empty channel and its history.
func (d *DB) DeleteChannel(ctx context.Context, a Actor, p *Product, slug string) error {
	return d.tx(ctx, func(tx *gorm.DB) error {
		var c Channel
		if err := d.forUpdate(tx).Take(&c, "product_id = ? AND slug = ?", p.ID, slug).Error; err != nil {
			return notFound(err)
		}
		if c.ReleaseID != nil {
			return conflict("not_empty", "channel %q has a current release", slug)
		}
		if err := tx.Where("channel_id = ?", c.ID).Delete(&ChannelBase{}).Error; err != nil {
			return err
		}
		if err := tx.Where("channel_id = ?", c.ID).Delete(&Publication{}).Error; err != nil {
			return err
		}
		if err := tx.Delete(&c).Error; err != nil {
			return err
		}
		return audit(tx, a, "channel.delete", p.Slug+"/"+slug, map[string]any{"slug": c.Slug, "name": c.Name}, nil)
	})
}

// SetChannelRelease makes a published release current on a channel, rolled out to
// percent of the installs (0: 100). Moving to a lower version than the current one needs
// allowDowngrade. Setting the current release again only changes the percent.
//
// The base (the last release that reached 100 %) stays what installs outside the rollout
// get: a new release put on during a rollout replaces the rolling one, never the base.
// Putting the base itself back on ends the rollout.
func (d *DB) SetChannelRelease(ctx context.Context, a Actor, p *Product, slug, version string, allowDowngrade bool, percent int) (*Channel, error) {
	if percent == 0 {
		percent = 100
	}
	if percent < 1 || percent > 100 {
		return nil, invalid("bad_percent", "rollout_percent must be between 1 and 100")
	}
	var c Channel
	err := d.tx(ctx, func(tx *gorm.DB) error {
		if err := d.forUpdate(tx).Take(&c, "product_id = ? AND slug = ?", p.ID, slug).Error; err != nil {
			return notFound(err)
		}
		r, err := findRelease(tx, p.ID, version)
		if errors.Is(err, ErrNotFound) {
			return invalid("unknown_version", "release %s of %s does not exist", version, p.Slug)
		}
		if err != nil {
			return err
		}
		if r.State != StatePublished {
			return conflict("not_published", "release %s is %s; only published releases can be put on a channel", r.Version, r.State)
		}
		prevVersion := ""
		if c.ReleaseID != nil {
			if *c.ReleaseID == r.ID {
				if c.RolloutPercent == percent {
					return nil
				}
				return d.setRollout(tx, a, p, &c, r.Version, percent)
			}
			var cur Release
			if err := tx.Take(&cur, "id = ?", *c.ReleaseID).Error; err != nil {
				return err
			}
			prevVersion = cur.Version
			if cmp, err := semver.Compare(r.Version, cur.Version); err == nil && cmp < 0 && !allowDowngrade {
				return conflict("downgrade", "%s is older than the channel's current %s; set allow_downgrade to move back", r.Version, cur.Version)
			}
		}
		pub := &Publication{ChannelID: c.ID, ReleaseID: &r.ID, PreviousReleaseID: c.ReleaseID, Kind: PubSet, BySub: a.Sub, ByName: a.Name}
		t := now()
		pub.CreatedAt = t
		beforeState := channelState(slug, prevVersion)
		beforeState["rollout_percent"] = c.RolloutPercent
		base := c.Base()
		if base != nil && *base == r.ID {
			percent = 100 // back to the base: the rollout is over
		}
		c.PreviousReleaseID = nil
		if percent < 100 {
			c.PreviousReleaseID = base
		}
		c.ReleaseID, c.RolloutPercent, c.CurrentSince, c.CurrentBySub, c.CurrentByName = &r.ID, percent, &t, a.Sub, a.Name
		if err := saveChannel(tx, &c); err != nil {
			return err
		}
		if err := tx.Create(pub).Error; err != nil {
			return err
		}
		if percent == 100 {
			if err := recordBase(tx, &c, r.ID); err != nil {
				return err
			}
		}
		afterState := channelState(slug, r.Version)
		afterState["rollout_percent"] = percent
		return audit(tx, a, "channel.set", p.Slug+"/"+slug, beforeState, afterState)
	})
	if err != nil {
		return nil, err
	}
	return &c, nil
}

// History is a publication with the names a client needs.
type History struct {
	*Publication
	Channel         string
	Version         string // "" for a cleared channel
	PreviousVersion string
}

// ChannelHistory lists a channel's publications, newest first.
func (d *DB) ChannelHistory(ctx context.Context, c *Channel, p Page) ([]History, uint, error) {
	var rows []*Publication
	if err := p.apply(d.q(ctx).Where("channel_id = ?", c.ID)).Find(&rows).Error; err != nil {
		return nil, 0, err
	}
	rows, cur := next(rows, p, func(x *Publication) uint { return x.ID })
	h, err := d.history(ctx, rows, map[uint]string{c.ID: c.Slug})
	return h, cur, err
}

// ReleaseHistory lists the publications that made a release current or moved a channel
// away from it, newest first.
func (d *DB) ReleaseHistory(ctx context.Context, r *Release) ([]History, error) {
	var rows []*Publication
	if err := d.q(ctx).Where("release_id = ? OR previous_release_id = ?", r.ID, r.ID).Order("id DESC").Limit(200).Find(&rows).Error; err != nil {
		return nil, err
	}
	var chans []*Channel
	if err := d.q(ctx).Where("product_id = ?", r.ProductID).Find(&chans).Error; err != nil {
		return nil, err
	}
	names := map[uint]string{}
	for _, c := range chans {
		names[c.ID] = c.Slug
	}
	return d.history(ctx, rows, names)
}

func (d *DB) history(ctx context.Context, rows []*Publication, channels map[uint]string) ([]History, error) {
	var ids []uint
	for _, r := range rows {
		if r.ReleaseID != nil {
			ids = append(ids, *r.ReleaseID)
		}
		if r.PreviousReleaseID != nil {
			ids = append(ids, *r.PreviousReleaseID)
		}
	}
	rels, err := d.ReleasesByID(ctx, ids)
	if err != nil {
		return nil, err
	}
	out := make([]History, 0, len(rows))
	for _, r := range rows {
		h := History{Publication: r, Channel: channels[r.ChannelID]}
		if r.ReleaseID != nil && rels[*r.ReleaseID] != nil {
			h.Version = rels[*r.ReleaseID].Version
		}
		if r.PreviousReleaseID != nil && rels[*r.PreviousReleaseID] != nil {
			h.PreviousVersion = rels[*r.PreviousReleaseID].Version
		}
		out = append(out, h)
	}
	return out, nil
}

// CurrentChannels maps each release of a product to the slugs of the channels it is current on.
func (d *DB) CurrentChannels(ctx context.Context, productID uint) (map[uint][]string, error) {
	chans, err := d.Channels(ctx, productID)
	if err != nil {
		return nil, err
	}
	out := map[uint][]string{}
	for _, c := range chans {
		if c.ReleaseID != nil {
			out[*c.ReleaseID] = append(out[*c.ReleaseID], c.Slug)
		}
	}
	return out, nil
}

// SetRollout changes the share of devices that get a channel's current release.
func (d *DB) SetRollout(ctx context.Context, a Actor, p *Product, slug string, percent int) (*Channel, error) {
	if percent < 1 || percent > 100 {
		return nil, invalid("bad_percent", "percent must be between 1 and 100")
	}
	var c Channel
	err := d.tx(ctx, func(tx *gorm.DB) error {
		if err := d.forUpdate(tx).Take(&c, "product_id = ? AND slug = ?", p.ID, slug).Error; err != nil {
			return notFound(err)
		}
		if c.ReleaseID == nil {
			return conflict("empty_channel", "channel %q has no current release", slug)
		}
		var r Release
		if err := tx.Take(&r, "id = ?", *c.ReleaseID).Error; err != nil {
			return err
		}
		if c.RolloutPercent == percent {
			return nil
		}
		return d.setRollout(tx, a, p, &c, r.Version, percent)
	})
	if err != nil {
		return nil, err
	}
	return &c, nil
}

func (d *DB) setRollout(tx *gorm.DB, a Actor, p *Product, c *Channel, version string, percent int) error {
	if c.RolloutPercent >= 100 {
		return conflict("fully_rolled_out", "%s already reached 100 %% on %s and is its base; put another release on to start a new rollout", version, c.Slug)
	}
	before := map[string]any{"channel": c.Slug, "version": version, "rollout_percent": c.RolloutPercent}
	c.RolloutPercent = percent
	if percent == 100 {
		c.PreviousReleaseID = nil
	}
	if err := saveChannel(tx, c); err != nil {
		return err
	}
	if percent == 100 {
		if err := recordBase(tx, c, *c.ReleaseID); err != nil {
			return err
		}
	}
	after := map[string]any{"channel": c.Slug, "version": version, "rollout_percent": percent}
	return audit(tx, a, "channel.rollout", p.Slug+"/"+c.Slug, before, after)
}

// Base is the channel's base release: the last one that reached 100 %.
func (c *Channel) Base() *uint {
	if c.RolloutPercent >= 100 {
		return c.ReleaseID
	}
	return c.PreviousReleaseID
}

// Rolling is the release being rolled out, or nil.
func (c *Channel) Rolling() *uint {
	if c.RolloutPercent < 100 {
		return c.ReleaseID
	}
	return nil
}

func saveChannel(tx *gorm.DB, c *Channel) error {
	return tx.Model(c).Select("release_id", "previous_release_id", "rollout_percent", "current_since", "current_by_sub", "current_by_name", "updated_at").Updates(c).Error
}

func recordBase(tx *gorm.DB, c *Channel, releaseID uint) error {
	return tx.Create(&ChannelBase{ChannelID: c.ID, ReleaseID: releaseID, CreatedAt: now()}).Error
}

// previousBase is the most recent base of c that is still published, other than the
// releases in skip.
func previousBase(tx *gorm.DB, c *Channel, skip ...uint) (*Release, error) {
	var rows []*ChannelBase
	if err := tx.Where("channel_id = ?", c.ID).Order("id DESC").Find(&rows).Error; err != nil {
		return nil, err
	}
	seen := map[uint]bool{}
	for _, id := range skip {
		seen[id] = true
	}
	for _, b := range rows {
		if seen[b.ReleaseID] {
			continue
		}
		seen[b.ReleaseID] = true
		var r Release
		err := tx.Take(&r, "id = ? AND state = ?", b.ReleaseID, StatePublished).Error
		if err == nil {
			return &r, nil
		}
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, err
		}
	}
	return nil, nil
}
