// SPDX-License-Identifier: MIT

package db

import (
	"context"
	"encoding/json"
	"errors"
	"hash/fnv"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/Imposter/hangar/internal/semver"
	"gorm.io/gorm"
)

var (
	installIDRe = regexp.MustCompile(`^[A-Za-z0-9._:-]{1,128}$`)
	tagRe       = regexp.MustCompile(`^[A-Za-z0-9._:-]{1,64}$`)
)

// ValidInstallID reports whether s is a valid install ID.
func ValidInstallID(s string) bool { return installIDRe.MatchString(s) }

// Install results.
const (
	ResultOK         = "ok"
	ResultFailed     = "failed"
	ResultRolledBack = "rolled_back"
	ResultNone       = "none"
)

// ValidResult reports whether an install may report result.
func ValidResult(r string) bool {
	return r == ResultOK || r == ResultFailed || r == ResultRolledBack
}

// historyKeep is how many events an install keeps.
const historyKeep = 100

// InstallTags decodes an install's tags.
func InstallTags(in *Install) []string {
	tags := []string{}
	_ = json.Unmarshal([]byte(in.Tags), &tags)
	return tags
}

func encodeTags(tags []string) (string, error) {
	seen := map[string]bool{}
	out := []string{}
	for _, t := range tags {
		if !tagRe.MatchString(t) {
			return "", invalid("bad_tag", "invalid tag %q: 1-64 of A-Z a-z 0-9 . _ : -", t)
		}
		if !seen[t] {
			seen[t] = true
			out = append(out, t)
		}
	}
	if len(out) > 32 {
		return "", invalid("bad_tag", "at most 32 tags")
	}
	sort.Strings(out)
	b, _ := json.Marshal(out)
	return string(b), nil
}

// ---- rollout and resolution ----------------------------------------------------------------

// Bucket is an install's position in a release's staged rollout:
// fnv1a64(install_id + "/" + version) mod 10000.
func Bucket(installID, version string) uint64 {
	h := fnv.New64a()
	h.Write([]byte(installID + "/" + version))
	return h.Sum64() % 10000
}

// InRollout reports whether an install gets a release rolled out to percent of installs.
// An install that is in at some percent stays in at every higher one.
func InRollout(installID, version string, percent int) bool {
	if percent >= 100 {
		return true
	}
	return Bucket(installID, version) < uint64(percent)*100
}

// Resolution is the release an install should run, and why.
type Resolution struct {
	Channel    string   // the channel in force ("" when none exists)
	Release    *Release // nil: nothing to run
	Pinned     bool     // Release is the install's pin
	PinInvalid bool     // the install has a pin that isn't a published release
	Assigned   bool     // the channel is an admin assignment
	InRollout  bool     // the channel's current release applies (false: its previous one)
}

// Resolver works out effective releases for a product's installs.
type Resolver struct {
	Product  *Product
	Channels map[string]*Channel
	releases map[uint]*Release
}

// NewResolver loads a product's channels and its published and yanked releases.
func (d *DB) NewResolver(ctx context.Context, p *Product) (*Resolver, error) {
	chans, err := d.Channels(ctx, p.ID)
	if err != nil {
		return nil, err
	}
	var rels []*Release
	if err := d.q(ctx).Where("product_id = ? AND state <> ?", p.ID, StateDraft).Find(&rels).Error; err != nil {
		return nil, err
	}
	r := &Resolver{Product: p, Channels: map[string]*Channel{}, releases: map[uint]*Release{}}
	for _, c := range chans {
		r.Channels[c.Slug] = c
	}
	for _, x := range rels {
		r.releases[x.ID] = x
	}
	return r, nil
}

func (r *Resolver) published(id *uint) *Release {
	if id == nil {
		return nil
	}
	if x := r.releases[*id]; x != nil && x.State == StatePublished {
		return x
	}
	return nil
}

// ByID is a published or yanked release by ID, or nil.
func (r *Resolver) ByID(id uint) *Release { return r.releases[id] }

// Current is a channel's current release, for installs in its rollout.
func (r *Resolver) Current(channel string) *Release {
	if c := r.Channels[channel]; c != nil {
		return r.published(c.ReleaseID)
	}
	return nil
}

// Version finds a published or yanked release by version (exact, or without build metadata).
func (r *Resolver) Version(v string) *Release {
	core := ""
	if sv, err := semver.Parse(v); err == nil {
		core = sv.Core()
	}
	var byCore *Release
	for _, x := range r.releases {
		if x.Version == v {
			return x
		}
		if core != "" && x.VersionCore == core {
			byCore = x
		}
	}
	return byCore
}

// EffectiveChannel is the channel in force: the assignment, else the request, else the
// product's default. A name that is not one of the product's channels is skipped.
func (r *Resolver) EffectiveChannel(requested string, assigned *string) (string, bool) {
	if assigned != nil && r.Channels[*assigned] != nil {
		return *assigned, true
	}
	if requested != "" && r.Channels[requested] != nil {
		return requested, false
	}
	if r.Channels[r.Product.DefaultChannel] != nil {
		return r.Product.DefaultChannel, false
	}
	return "", false
}

// Resolve decides an install's release (section 13.2): its pin, if that is a published
// release; else its channel's current release if the install is in the rollout, else the
// channel's previous release.
func (r *Resolver) Resolve(installID, requested string, assigned, pinned *string) Resolution {
	var res Resolution
	res.Channel, res.Assigned = r.EffectiveChannel(requested, assigned)
	if pinned != nil {
		if x := r.Version(*pinned); x != nil && x.State == StatePublished {
			res.Release, res.Pinned, res.InRollout = x, true, true
			return res
		}
		res.PinInvalid = true
	}
	c := r.Channels[res.Channel]
	if c == nil {
		return res
	}
	cur := r.published(c.ReleaseID)
	if cur == nil {
		return res
	}
	if InRollout(installID, cur.Version, c.RolloutPercent) {
		res.Release, res.InRollout = cur, true
		return res
	}
	res.Release = r.published(c.PreviousReleaseID)
	return res
}

// Anonymous is the release of a channel's plain manifest (section 7.1): the current one once
// fully rolled out (or always, with followNew), else the previous one.
func (r *Resolver) Anonymous(channel string, followNew bool) *Release {
	c := r.Channels[channel]
	if c == nil {
		return nil
	}
	if c.RolloutPercent >= 100 || followNew {
		return r.published(c.ReleaseID)
	}
	return r.published(c.PreviousReleaseID)
}

// ---- install contact -----------------------------------------------------------------------

// Contact is what an install tells Hangar with a manifest request. Empty fields (nil
// Facts) leave the stored value alone.
type Contact struct {
	Requested string
	Version   string
	Platform  string
	Facts     map[string]string
	IP        string
}

// Install finds an install.
func (d *DB) Install(ctx context.Context, productID uint, installID string) (*Install, error) {
	var in Install
	if err := d.q(ctx).Take(&in, "product_id = ? AND install_id = ?", productID, installID).Error; err != nil {
		return nil, notFound(err)
	}
	return &in, nil
}

// TouchInstall records a manifest request: it creates the install if create, updates its
// last-seen fields, and adds a check-in event when what it reports changed. ErrNotFound:
// the install is unknown and create is false.
func (d *DB) TouchInstall(ctx context.Context, p *Product, installID string, c Contact, create bool) (*Install, error) {
	facts := ""
	if c.Facts != nil {
		var err error
		if facts, err = EncodeStringMap("facts", c.Facts); err != nil {
			return nil, err
		}
	}
	var in Install
	err := d.tx(ctx, func(tx *gorm.DB) error {
		t := now()
		err := d.forUpdate(tx).Take(&in, "product_id = ? AND install_id = ?", p.ID, installID).Error
		changed := false
		switch {
		case errors.Is(err, gorm.ErrRecordNotFound):
			if !create {
				return ErrNotFound
			}
			in = Install{ProductID: p.ID, InstallID: installID, Tags: "[]", Facts: "{}", RequestedChannel: c.Requested, Version: c.Version, Platform: c.Platform, FirstSeen: t, LastSeen: t, LastIP: c.IP, LastResult: ResultNone}
			if facts != "" {
				in.Facts = facts
			}
			if err := tx.Create(&in).Error; err != nil {
				return err
			}
			changed = true
		case err != nil:
			return err
		default:
			if c.Requested != "" && c.Requested != in.RequestedChannel {
				in.RequestedChannel, changed = c.Requested, true
			}
			if c.Version != "" && c.Version != in.Version {
				in.Version, changed = c.Version, true
			}
			if c.Platform != "" && c.Platform != in.Platform {
				in.Platform, changed = c.Platform, true
			}
			if facts != "" && facts != in.Facts {
				in.Facts, changed = facts, true
			}
			in.LastSeen, in.LastIP = t, c.IP
			if err := tx.Model(&in).Select("requested_channel", "version", "platform", "facts", "last_seen", "last_ip").Updates(&in).Error; err != nil {
				return err
			}
		}
		if !changed {
			return nil
		}
		return addEvent(tx, &InstallEvent{InstallID: in.ID, Kind: EventCheckin, Version: in.Version, Channel: in.RequestedChannel, Platform: in.Platform, Facts: in.Facts, IP: c.IP, At: t})
	})
	if err != nil {
		return nil, err
	}
	return &in, nil
}

// Report is an install's report after an update attempt.
type Report struct {
	Version, Result, Detail, Platform, IP string
}

// ReportInstall records a report. An install reporting "ok" runs the reported version.
// ErrNotFound: unknown install and create is false.
func (d *DB) ReportInstall(ctx context.Context, p *Product, installID string, rep Report, create bool) (*Install, error) {
	var in Install
	err := d.tx(ctx, func(tx *gorm.DB) error {
		t := now()
		err := d.forUpdate(tx).Take(&in, "product_id = ? AND install_id = ?", p.ID, installID).Error
		switch {
		case errors.Is(err, gorm.ErrRecordNotFound):
			if !create {
				return ErrNotFound
			}
			in = Install{ProductID: p.ID, InstallID: installID, Tags: "[]", Facts: "{}", FirstSeen: t, LastSeen: t, LastResult: ResultNone}
			if err := tx.Create(&in).Error; err != nil {
				return err
			}
		case err != nil:
			return err
		}
		if rep.Result == ResultOK && rep.Version != "" {
			in.Version = rep.Version
		}
		if rep.Platform != "" {
			in.Platform = rep.Platform
		}
		in.LastSeen, in.LastIP = t, rep.IP
		in.LastResult, in.LastResultVersion, in.LastResultAt = rep.Result, rep.Version, &t
		if err := tx.Model(&in).Select("version", "platform", "last_seen", "last_ip", "last_result", "last_result_version", "last_result_at").Updates(&in).Error; err != nil {
			return err
		}
		return addEvent(tx, &InstallEvent{InstallID: in.ID, Kind: EventReport, Version: rep.Version, Platform: in.Platform, Result: rep.Result, Detail: rep.Detail, IP: rep.IP, At: t})
	})
	if err != nil {
		return nil, err
	}
	return &in, nil
}

func addEvent(tx *gorm.DB, e *InstallEvent) error {
	if err := tx.Create(e).Error; err != nil {
		return err
	}
	return tx.Exec(`DELETE FROM install_events WHERE install_id = ? AND id NOT IN
		(SELECT id FROM install_events WHERE install_id = ? ORDER BY id DESC LIMIT ?)`, e.InstallID, e.InstallID, historyKeep).Error
}

// InstallEvents lists an install's history, newest first.
func (d *DB) InstallEvents(ctx context.Context, in *Install) ([]*InstallEvent, error) {
	var out []*InstallEvent
	return out, d.q(ctx).Where("install_id = ?", in.ID).Order("id DESC").Limit(historyKeep).Find(&out).Error
}

// ---- publisher side ------------------------------------------------------------------------

// InstallFilter narrows an install list. Channel matches the channel in force as stored
// (the assignment, else the request, else the product's default).
type InstallFilter struct {
	Channel    string
	Version    string
	Platform   string
	Tag        string
	SeenWithin time.Duration
	Query      string // substring of the ID or name, case-insensitive
}

// Installs lists a product's installs, most recently registered first.
func (d *DB) Installs(ctx context.Context, p *Product, f InstallFilter, pg Page) ([]*Install, uint, error) {
	q := d.q(ctx).Where("product_id = ?", p.ID)
	if f.Channel != "" {
		q = q.Where("COALESCE(assigned_channel, NULLIF(requested_channel, ''), ?) = ?", p.DefaultChannel, f.Channel)
	}
	if f.Version != "" {
		q = q.Where("version = ?", f.Version)
	}
	if f.Platform != "" {
		q = q.Where("platform = ?", f.Platform)
	}
	if f.Tag != "" {
		q = q.Where("tags LIKE ? ESCAPE '\\'", "%"+escapeLike(`"`+f.Tag+`"`)+"%")
	}
	if f.SeenWithin > 0 {
		q = q.Where("last_seen >= ?", now().Add(-f.SeenWithin))
	}
	if f.Query != "" {
		like := "%" + escapeLike(strings.ToLower(f.Query)) + "%"
		q = q.Where("(LOWER(install_id) LIKE ? ESCAPE '\\' OR LOWER(name) LIKE ? ESCAPE '\\')", like, like)
	}
	var rows []*Install
	if err := pg.apply(q).Find(&rows).Error; err != nil {
		return nil, 0, err
	}
	rows, cur := next(rows, pg, func(x *Install) uint { return x.ID })
	return rows, cur, nil
}

// Set is an optional nullable field of a patch: a nil *Set leaves the field alone; a Set
// with a nil Value clears it.
type Set struct{ Value *string }

// InstallPatch is a change to one or more installs.
type InstallPatch struct {
	Name            *string
	Tags            *[]string
	AssignedChannel *Set
	PinnedVersion   *Set
	AddTags         []string
	RemoveTags      []string
}

func installState(in *Install) map[string]any {
	return map[string]any{"name": in.Name, "tags": InstallTags(in), "assigned_channel": in.AssignedChannel, "pinned_version": in.PinnedVersion}
}

// checkPatch validates the channel and the pin, and stores the pin as the release's exact
// version.
func (d *DB) checkPatch(tx *gorm.DB, p *Product, ch *InstallPatch) error {
	if ch.Name != nil && len(*ch.Name) > 200 {
		return invalid("bad_name", "the name is at most 200 characters")
	}
	if ch.AssignedChannel != nil && ch.AssignedChannel.Value != nil {
		var n int64
		if err := tx.Model(&Channel{}).Where("product_id = ? AND slug = ?", p.ID, *ch.AssignedChannel.Value).Count(&n).Error; err != nil {
			return err
		}
		if n == 0 {
			return invalid("unknown_channel", "channel %q does not exist", *ch.AssignedChannel.Value)
		}
	}
	if ch.PinnedVersion != nil && ch.PinnedVersion.Value != nil {
		r, err := findRelease(tx, p.ID, *ch.PinnedVersion.Value)
		if errors.Is(err, ErrNotFound) {
			return invalid("unknown_version", "release %s does not exist", *ch.PinnedVersion.Value)
		}
		if err != nil {
			return err
		}
		if r.State != StatePublished {
			return conflict("not_published", "release %s is %s; only published releases can be pinned", r.Version, r.State)
		}
		v := r.Version
		ch.PinnedVersion = &Set{Value: &v}
	}
	for _, t := range append(append([]string{}, ch.AddTags...), ch.RemoveTags...) {
		if !tagRe.MatchString(t) {
			return invalid("bad_tag", "invalid tag %q", t)
		}
	}
	return nil
}

func applyPatch(in *Install, ch *InstallPatch) error {
	if ch.Name != nil {
		in.Name = *ch.Name
	}
	tags := InstallTags(in)
	if ch.Tags != nil {
		tags = *ch.Tags
	}
	tags = append(tags, ch.AddTags...)
	if len(ch.RemoveTags) > 0 {
		drop := map[string]bool{}
		for _, t := range ch.RemoveTags {
			drop[t] = true
		}
		var kept []string
		for _, t := range tags {
			if !drop[t] {
				kept = append(kept, t)
			}
		}
		tags = kept
	}
	enc, err := encodeTags(tags)
	if err != nil {
		return err
	}
	in.Tags = enc
	if ch.AssignedChannel != nil {
		in.AssignedChannel = ch.AssignedChannel.Value
	}
	if ch.PinnedVersion != nil {
		in.PinnedVersion = ch.PinnedVersion.Value
	}
	return nil
}

// PatchInstall changes one install.
func (d *DB) PatchInstall(ctx context.Context, a Actor, p *Product, installID string, ch InstallPatch) (*Install, error) {
	var in Install
	err := d.tx(ctx, func(tx *gorm.DB) error {
		if err := d.forUpdate(tx).Take(&in, "product_id = ? AND install_id = ?", p.ID, installID).Error; err != nil {
			return notFound(err)
		}
		if err := d.checkPatch(tx, p, &ch); err != nil {
			return err
		}
		before := installState(&in)
		if err := applyPatch(&in, &ch); err != nil {
			return err
		}
		if err := tx.Model(&in).Select("name", "tags", "assigned_channel", "pinned_version").Updates(&in).Error; err != nil {
			return err
		}
		return audit(tx, a, "install.update", p.Slug+"/"+installID, before, installState(&in))
	})
	if err != nil {
		return nil, err
	}
	return &in, nil
}

// BulkPatchInstalls applies one change to several installs, skipping unknown IDs, and
// returns how many it changed.
func (d *DB) BulkPatchInstalls(ctx context.Context, a Actor, p *Product, ids []string, ch InstallPatch) (int, error) {
	if len(ids) > 1000 {
		return 0, invalid("too_many", "at most 1000 installs at once")
	}
	if len(ids) == 0 {
		return 0, nil
	}
	n := 0
	err := d.tx(ctx, func(tx *gorm.DB) error {
		if err := d.checkPatch(tx, p, &ch); err != nil {
			return err
		}
		var rows []*Install
		if err := d.forUpdate(tx).Where("product_id = ? AND install_id IN ?", p.ID, ids).Find(&rows).Error; err != nil {
			return err
		}
		for _, in := range rows {
			before := installState(in)
			if err := applyPatch(in, &ch); err != nil {
				return err
			}
			if err := tx.Model(in).Select("tags", "assigned_channel", "pinned_version").Updates(in).Error; err != nil {
				return err
			}
			if err := audit(tx, a, "install.update", p.Slug+"/"+in.InstallID, before, installState(in)); err != nil {
				return err
			}
			n++
		}
		return nil
	})
	return n, err
}

// DeleteInstall forgets an install and its history.
func (d *DB) DeleteInstall(ctx context.Context, a Actor, p *Product, installID string) error {
	return d.tx(ctx, func(tx *gorm.DB) error {
		var in Install
		if err := tx.Take(&in, "product_id = ? AND install_id = ?", p.ID, installID).Error; err != nil {
			return notFound(err)
		}
		if err := tx.Where("install_id = ?", in.ID).Delete(&InstallEvent{}).Error; err != nil {
			return err
		}
		if err := tx.Delete(&in).Error; err != nil {
			return err
		}
		return audit(tx, a, "install.delete", p.Slug+"/"+installID, installState(&in), nil)
	})
}

// InstallCounts summarise a product's installs.
type InstallCounts struct {
	Total      int64            `json:"total"`
	Seen24h    int64            `json:"seen_24h"`
	ByVersion  map[string]int64 `json:"by_version"`
	ByChannel  map[string]int64 `json:"by_channel"`
	ByPlatform map[string]int64 `json:"by_platform"`
	// OnCurrent counts, per channel, the installs in it that run its current release.
	OnCurrent map[string]int64 `json:"on_current"`
}

// CountInstalls summarises a product's installs. An install counts in the channel in force
// for it; pins are not considered.
func (d *DB) CountInstalls(ctx context.Context, r *Resolver) (*InstallCounts, error) {
	var rows []struct {
		Assigned  *string
		Requested string
		Version   string
		Platform  string
		N         int64
	}
	p := r.Product
	err := d.q(ctx).Model(&Install{}).
		Select("assigned_channel AS assigned, requested_channel AS requested, version, platform, COUNT(*) AS n").
		Where("product_id = ?", p.ID).Group("assigned_channel, requested_channel, version, platform").Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	out := &InstallCounts{ByVersion: map[string]int64{}, ByChannel: map[string]int64{}, ByPlatform: map[string]int64{}, OnCurrent: map[string]int64{}}
	for _, row := range rows {
		out.Total += row.N
		out.ByVersion[row.Version] += row.N
		out.ByPlatform[row.Platform] += row.N
		ch, _ := r.EffectiveChannel(row.Requested, row.Assigned)
		out.ByChannel[ch] += row.N
		if cur := r.Current(ch); cur != nil && cur.Version == row.Version {
			out.OnCurrent[ch] += row.N
		}
	}
	if err := d.q(ctx).Model(&Install{}).Where("product_id = ? AND last_seen >= ?", p.ID, now().Add(-24*time.Hour)).Count(&out.Seen24h).Error; err != nil {
		return nil, err
	}
	return out, nil
}
