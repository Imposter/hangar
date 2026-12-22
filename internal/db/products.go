// SPDX-License-Identifier: MIT

package db

import (
	"context"
	"strings"

	"gorm.io/gorm"
)

// Reserved slugs: product slugs that would collide with the device API's fixed paths, and
// channel slugs that would collide with /v1/{product}/releases and /installs.
var (
	reservedProducts = map[string]bool{"artifacts": true, "keys": true, "api": true, "auth": true}
	reservedChannels = map[string]bool{"releases": true, "installs": true}
)

// ReservedProductSlug reports whether a product may not use slug.
func ReservedProductSlug(slug string) bool { return reservedProducts[slug] }

// ReservedChannelSlug reports whether a channel may not use slug.
func ReservedChannelSlug(slug string) bool { return reservedChannels[slug] }

// Products lists every product, by slug.
func (d *DB) Products(ctx context.Context) ([]*Product, error) {
	var out []*Product
	return out, d.q(ctx).Order("slug").Find(&out).Error
}

// Product finds a product by slug.
func (d *DB) Product(ctx context.Context, slug string) (*Product, error) {
	var p Product
	if err := d.q(ctx).Take(&p, "slug = ?", slug).Error; err != nil {
		return nil, notFound(err)
	}
	return &p, nil
}

// CreateProduct creates a product with the channels stable and beta.
func (d *DB) CreateProduct(ctx context.Context, a Actor, slug, name, description string) (*Product, error) {
	if reservedProducts[slug] {
		return nil, invalid("reserved_slug", "the product slug %q is reserved", slug)
	}
	if strings.TrimSpace(name) == "" {
		name = slug
	}
	p := &Product{Slug: slug, Name: name, Description: description, DefaultChannel: "stable", AutoRegister: true}
	err := d.tx(ctx, func(tx *gorm.DB) error {
		if err := tx.Create(p).Error; err != nil {
			if isDuplicate(err) {
				return conflict("exists", "a product %q already exists", slug)
			}
			return err
		}
		if err := tx.Create(&Platform{ProductID: p.ID, Slug: PlatformAny, Name: "Any"}).Error; err != nil {
			return err
		}
		for _, c := range []struct{ slug, name string }{{"stable", "Stable"}, {"beta", "Beta"}} {
			if err := tx.Create(&Channel{ProductID: p.ID, Slug: c.slug, Name: c.name}).Error; err != nil {
				return err
			}
		}
		return audit(tx, a, "product.create", slug, nil, p)
	})
	if err != nil {
		return nil, err
	}
	return p, nil
}

// ProductPatch is a change to a product; nil fields are unchanged.
type ProductPatch struct {
	Name           *string
	Description    *string
	DefaultChannel *string
	AutoRegister   *bool
}

// UpdateProduct changes a product's settings.
func (d *DB) UpdateProduct(ctx context.Context, a Actor, slug string, ch ProductPatch) (*Product, error) {
	var p Product
	err := d.tx(ctx, func(tx *gorm.DB) error {
		if err := d.forUpdate(tx).Take(&p, "slug = ?", slug).Error; err != nil {
			return notFound(err)
		}
		before := p
		if ch.Name != nil {
			if strings.TrimSpace(*ch.Name) == "" {
				return invalid("bad_name", "the name may not be empty")
			}
			p.Name = *ch.Name
		}
		if ch.Description != nil {
			p.Description = *ch.Description
		}
		if ch.DefaultChannel != nil {
			var n int64
			if err := tx.Model(&Channel{}).Where("product_id = ? AND slug = ?", p.ID, *ch.DefaultChannel).Count(&n).Error; err != nil {
				return err
			}
			if n == 0 {
				return invalid("unknown_channel", "channel %q does not exist", *ch.DefaultChannel)
			}
			p.DefaultChannel = *ch.DefaultChannel
		}
		if ch.AutoRegister != nil {
			p.AutoRegister = *ch.AutoRegister
		}
		if err := tx.Model(&p).Select("name", "description", "default_channel", "auto_register", "updated_at").Updates(&p).Error; err != nil {
			return err
		}
		return audit(tx, a, "product.update", slug, before, p)
	})
	if err != nil {
		return nil, err
	}
	return &p, nil
}

// SetInstallKey sets (keyHash != "") or removes the product's install key.
func (d *DB) SetInstallKey(ctx context.Context, a Actor, p *Product, keyHash string) error {
	had := p.InstallKeyHash != ""
	return d.tx(ctx, func(tx *gorm.DB) error {
		if err := tx.Model(&Product{}).Where("id = ?", p.ID).Updates(map[string]any{"install_key_hash": keyHash, "updated_at": now()}).Error; err != nil {
			return err
		}
		action := "product.install_key.rotate"
		if keyHash == "" {
			action = "product.install_key.remove"
		}
		p.InstallKeyHash = keyHash
		return audit(tx, a, action, p.Slug, map[string]any{"install_key": had}, map[string]any{"install_key": keyHash != ""})
	})
}

// DeleteProduct deletes a product that has never had a release published, with its
// channels and drafts. It returns the storage keys no artifact references any more.
func (d *DB) DeleteProduct(ctx context.Context, a Actor, slug string) (orphans []string, err error) {
	err = d.tx(ctx, func(tx *gorm.DB) error {
		var p Product
		if err := d.forUpdate(tx).Take(&p, "slug = ?", slug).Error; err != nil {
			return notFound(err)
		}
		var n int64
		if err := tx.Model(&Release{}).Where("product_id = ? AND state <> ?", p.ID, StateDraft).Count(&n).Error; err != nil {
			return err
		}
		if n > 0 {
			return conflict("has_releases", "the product has published releases")
		}
		var rels []uint
		if err := tx.Model(&Release{}).Where("product_id = ?", p.ID).Pluck("id", &rels).Error; err != nil {
			return err
		}
		var keys []string
		if len(rels) > 0 {
			if err := tx.Model(&Artifact{}).Where("release_id IN ?", rels).Distinct("object_key").Pluck("object_key", &keys).Error; err != nil {
				return err
			}
			if err := tx.Where("release_id IN ?", rels).Delete(&Artifact{}).Error; err != nil {
				return err
			}
			if err := tx.Where("id IN ?", rels).Delete(&Release{}).Error; err != nil {
				return err
			}
		}
		var chans []uint
		if err := tx.Model(&Channel{}).Where("product_id = ?", p.ID).Pluck("id", &chans).Error; err != nil {
			return err
		}
		if len(chans) > 0 {
			if err := tx.Where("channel_id IN ?", chans).Delete(&ChannelBase{}).Error; err != nil {
				return err
			}
			if err := tx.Where("channel_id IN ?", chans).Delete(&Publication{}).Error; err != nil {
				return err
			}
			if err := tx.Where("id IN ?", chans).Delete(&Channel{}).Error; err != nil {
				return err
			}
		}
		var insts []uint
		if err := tx.Model(&Install{}).Where("product_id = ?", p.ID).Pluck("id", &insts).Error; err != nil {
			return err
		}
		if len(insts) > 0 {
			if err := tx.Where("install_id IN ?", insts).Delete(&InstallEvent{}).Error; err != nil {
				return err
			}
			if err := tx.Where("id IN ?", insts).Delete(&Install{}).Error; err != nil {
				return err
			}
		}
		if err := tx.Where("product_id = ?", p.ID).Delete(&Platform{}).Error; err != nil {
			return err
		}
		if err := tx.Delete(&p).Error; err != nil {
			return err
		}
		orphans, err = unreferenced(tx, keys)
		if err != nil {
			return err
		}
		return audit(tx, a, "product.delete", slug, p, nil)
	})
	return orphans, err
}

// unreferenced returns the keys among keys that no artifact row references.
func unreferenced(tx *gorm.DB, keys []string) ([]string, error) {
	var out []string
	for _, k := range keys {
		var n int64
		if err := tx.Model(&Artifact{}).Where("object_key = ?", k).Count(&n).Error; err != nil {
			return nil, err
		}
		if n == 0 {
			out = append(out, k)
		}
	}
	return out, nil
}

// KeyReferenced reports whether any artifact references a storage key.
func (d *DB) KeyReferenced(ctx context.Context, key string) (bool, error) {
	var n int64
	err := d.q(ctx).Model(&Artifact{}).Where("object_key = ?", key).Count(&n).Error
	return n > 0, err
}

// Platforms lists a product's platforms, by slug.
func (d *DB) Platforms(ctx context.Context, productID uint) ([]*Platform, error) {
	var out []*Platform
	return out, d.q(ctx).Where("product_id = ?", productID).Order("slug").Find(&out).Error
}

// HasPlatform reports whether a product has a platform.
func (d *DB) HasPlatform(ctx context.Context, productID uint, slug string) (bool, error) {
	var n int64
	err := d.q(ctx).Model(&Platform{}).Where("product_id = ? AND slug = ?", productID, slug).Count(&n).Error
	return n > 0, err
}

// CreatePlatform adds a platform to a product.
func (d *DB) CreatePlatform(ctx context.Context, a Actor, p *Product, slug, name string) (*Platform, error) {
	if strings.TrimSpace(name) == "" {
		name = slug
	}
	pl := &Platform{ProductID: p.ID, Slug: slug, Name: name}
	err := d.tx(ctx, func(tx *gorm.DB) error {
		if err := tx.Create(pl).Error; err != nil {
			if isDuplicate(err) {
				return conflict("exists", "platform %q already exists", slug)
			}
			return err
		}
		return audit(tx, a, "platform.create", p.Slug+"/"+slug, nil, pl)
	})
	if err != nil {
		return nil, err
	}
	return pl, nil
}

// DeletePlatform deletes a platform no artifact uses.
func (d *DB) DeletePlatform(ctx context.Context, a Actor, p *Product, slug string) error {
	return d.tx(ctx, func(tx *gorm.DB) error {
		var pl Platform
		if err := tx.Take(&pl, "product_id = ? AND slug = ?", p.ID, slug).Error; err != nil {
			return notFound(err)
		}
		var n int64
		if err := tx.Model(&Artifact{}).Joins("JOIN releases ON releases.id = artifacts.release_id").
			Where("releases.product_id = ? AND artifacts.platform = ?", p.ID, slug).Count(&n).Error; err != nil {
			return err
		}
		if n > 0 {
			return conflict("in_use", "%d artifacts use platform %q", n, slug)
		}
		if err := tx.Delete(&pl).Error; err != nil {
			return err
		}
		return audit(tx, a, "platform.delete", p.Slug+"/"+slug, pl, nil)
	})
}
