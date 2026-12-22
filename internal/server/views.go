// SPDX-License-Identifier: MIT

package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/Imposter/hangar/internal/db"
	"github.com/Imposter/hangar/internal/semver"
)

// The publisher API's JSON shapes. docs/decisions.md lists them.

type actorView struct {
	Sub  string `json:"sub"`
	Name string `json:"name"`
}

func actorOrNil(sub, name string) *actorView {
	if sub == "" && name == "" {
		return nil
	}
	return &actorView{Sub: sub, Name: name}
}

type currentView struct {
	Version     string     `json:"version"`
	State       string     `json:"state"`
	PublishedAt *time.Time `json:"published_at"` // when it became current on the channel
	PublishedBy *actorView `json:"published_by"`
}

type adoptionView struct {
	Total   int64 `json:"total"`
	Current int64 `json:"current"`
}

type channelView struct {
	Slug            string        `json:"slug"`
	Name            string        `json:"name"`
	Current         *currentView  `json:"current"`
	RolloutPercent  int           `json:"rollout_percent"`
	PreviousVersion *string       `json:"previous_version"`
	Default         bool          `json:"default"`
	Adoption        *adoptionView `json:"adoption,omitempty"`
	CreatedAt       time.Time     `json:"created_at"`
}

type platformView struct {
	Slug      string    `json:"slug"`
	Name      string    `json:"name"`
	CreatedAt time.Time `json:"created_at"`
}

type productView struct {
	Slug           string            `json:"slug"`
	Name           string            `json:"name"`
	Description    string            `json:"description"`
	DefaultChannel string            `json:"default_channel"`
	AutoRegister   bool              `json:"auto_register"`
	InstallKey     bool              `json:"install_key"`
	Channels       []channelView     `json:"channels"`
	Platforms      []platformView    `json:"platforms"`
	Stats          *db.InstallCounts `json:"stats"`
	CreatedAt      time.Time         `json:"created_at"`
	UpdatedAt      time.Time         `json:"updated_at"`
}

type artifactView struct {
	Name        string    `json:"name"`
	Platform    string    `json:"platform"`
	Role        string    `json:"role"`
	Size        int64     `json:"size"`
	SHA256      string    `json:"sha256"`
	ContentType string    `json:"content_type"`
	CreatedAt   time.Time `json:"created_at"`
	// URL is the public download URL (only served once the release is published).
	URL string `json:"url"`
	// DownloadURL is the publisher API download, which works for drafts too.
	DownloadURL string `json:"download_url"`
}

type publicationView struct {
	Channel         string     `json:"channel"`
	Version         *string    `json:"version"`
	PreviousVersion *string    `json:"previous_version"`
	Action          string     `json:"action"` // set, fallback or cleared
	At              time.Time  `json:"at"`
	By              *actorView `json:"by"`
}

type releaseView struct {
	Version     string            `json:"version"`
	State       string            `json:"state"`
	Notes       string            `json:"notes"`
	Requires    map[string]string `json:"requires"`
	CreatedAt   time.Time         `json:"created_at"`
	CreatedBy   *actorView        `json:"created_by"`
	UpdatedAt   time.Time         `json:"updated_at"`
	PublishedAt *time.Time        `json:"published_at"`
	PublishedBy *actorView        `json:"published_by"`
	YankedAt    *time.Time        `json:"yanked_at"`
	YankedBy    *actorView        `json:"yanked_by"`
	YankReason  *string           `json:"yank_reason"`
	Size        *int64            `json:"size"` // total size of the installable artifacts
	Artifacts   []artifactView    `json:"artifacts"`
	Channels    []string          `json:"channels"`
	History     []publicationView `json:"history,omitempty"`
}

func strPtr(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func (s *Server) publicArtifactURL(base string, a *db.Artifact) string {
	return base + "/v1/artifacts/" + a.SHA256 + "/" + url.PathEscape(a.Name)
}

func artifactViews(base, product, version string, arts []*db.Artifact, s *Server) []artifactView {
	out := make([]artifactView, 0, len(arts))
	for _, a := range arts {
		out = append(out, artifactView{
			Name: a.Name, Platform: a.Platform, Role: a.Role, Size: a.Size, SHA256: a.SHA256, ContentType: a.ContentType, CreatedAt: a.CreatedAt,
			URL:         s.publicArtifactURL(base, a),
			DownloadURL: "/api/v1/products/" + url.PathEscape(product) + "/releases/" + url.PathEscape(version) + "/artifacts/" + url.PathEscape(a.Name),
		})
	}
	return out
}

func (s *Server) releaseView(r *http.Request, p *db.Product, rel *db.Release, arts []*db.Artifact, chans []string) releaseView {
	v := releaseView{
		Version: rel.Version, State: rel.State, Notes: rel.Notes, Requires: db.DecodeStringMap(rel.Requires),
		CreatedAt: rel.CreatedAt, CreatedBy: actorOrNil(rel.CreatedBySub, rel.CreatedByName), UpdatedAt: rel.UpdatedAt,
		PublishedAt: rel.PublishedAt, PublishedBy: actorOrNil(rel.PublishedBySub, rel.PublishedByName),
		YankedAt: rel.YankedAt, YankedBy: actorOrNil(rel.YankedBySub, rel.YankedByName), YankReason: strPtr(rel.YankReason),
		Artifacts: artifactViews(s.baseURL(r), p.Slug, rel.Version, arts, s), Channels: chans,
	}
	if v.Channels == nil {
		v.Channels = []string{}
	}
	var total int64
	inst := db.Installables(arts)
	for _, a := range inst {
		total += a.Size
	}
	if len(inst) > 0 {
		v.Size = &total
	}
	return v
}

func historyViews(h []db.History) []publicationView {
	out := make([]publicationView, 0, len(h))
	for _, x := range h {
		out = append(out, publicationView{Channel: x.Channel, Version: strPtr(x.Version), PreviousVersion: strPtr(x.PreviousVersion), Action: x.Kind, At: x.CreatedAt, By: actorOrNil(x.BySub, x.ByName)})
	}
	return out
}

func channelViewOf(c *db.Channel, res *db.Resolver, counts *db.InstallCounts) channelView {
	v := channelView{Slug: c.Slug, Name: c.Name, RolloutPercent: c.RolloutPercent, CreatedAt: c.CreatedAt, Default: res.Product.DefaultChannel == c.Slug}
	if v.RolloutPercent == 0 {
		v.RolloutPercent = 100
	}
	if c.ReleaseID != nil {
		if rel := res.ByID(*c.ReleaseID); rel != nil {
			v.Current = &currentView{Version: rel.Version, State: rel.State, PublishedAt: c.CurrentSince, PublishedBy: actorOrNil(c.CurrentBySub, c.CurrentByName)}
		}
	}
	if c.PreviousReleaseID != nil {
		if rel := res.ByID(*c.PreviousReleaseID); rel != nil {
			v.PreviousVersion = &rel.Version
		}
	}
	if counts != nil {
		v.Adoption = &adoptionView{Total: counts.ByChannel[c.Slug], Current: counts.OnCurrent[c.Slug]}
	}
	return v
}

// productView loads everything a product's summary shows.
func (s *Server) productView(ctx context.Context, p *db.Product) (*productView, error) {
	res, err := s.db.NewResolver(ctx, p)
	if err != nil {
		return nil, err
	}
	counts, err := s.db.CountInstalls(ctx, res)
	if err != nil {
		return nil, err
	}
	chans, err := s.db.Channels(ctx, p.ID)
	if err != nil {
		return nil, err
	}
	pls, err := s.db.Platforms(ctx, p.ID)
	if err != nil {
		return nil, err
	}
	v := &productView{
		Slug: p.Slug, Name: p.Name, Description: p.Description, DefaultChannel: p.DefaultChannel, AutoRegister: p.AutoRegister,
		InstallKey: p.InstallKeyHash != "", Stats: counts, CreatedAt: p.CreatedAt, UpdatedAt: p.UpdatedAt,
		Channels: []channelView{}, Platforms: []platformView{},
	}
	for _, c := range chans {
		v.Channels = append(v.Channels, channelViewOf(c, res, counts))
	}
	for _, pl := range pls {
		v.Platforms = append(v.Platforms, platformView{Slug: pl.Slug, Name: pl.Name, CreatedAt: pl.CreatedAt})
	}
	return v, nil
}

type installEventView struct {
	At       time.Time         `json:"at"`
	Kind     string            `json:"kind"`
	Version  *string           `json:"version"`
	Channel  *string           `json:"channel"`
	Platform *string           `json:"platform"`
	Facts    map[string]string `json:"facts,omitempty"`
	Result   *string           `json:"result"`
	Detail   *string           `json:"detail"`
}

type installView struct {
	InstallID         string             `json:"install_id"`
	Platform          *string            `json:"platform"`
	Name              string             `json:"name"`
	Tags              []string           `json:"tags"`
	RequestedChannel  *string            `json:"requested_channel"`
	AssignedChannel   *string            `json:"assigned_channel"`
	PinnedVersion     *string            `json:"pinned_version"`
	Version           *string            `json:"version"`
	Facts             map[string]string  `json:"facts"`
	FirstSeen         time.Time          `json:"first_seen"`
	LastSeen          time.Time          `json:"last_seen"`
	LastIP            *string            `json:"last_ip"`
	LastResult        string             `json:"last_result"`
	LastResultVersion *string            `json:"last_result_version"`
	LastResultAt      *time.Time         `json:"last_result_at"`
	EffectiveChannel  *string            `json:"effective_channel"`
	EffectiveVersion  *string            `json:"effective_version"`
	Assigned          bool               `json:"assigned"`
	Pinned            bool               `json:"pinned"`
	PinInvalid        bool               `json:"pin_invalid"`
	InRollout         bool               `json:"in_rollout"`
	UpdatePending     bool               `json:"update_pending"`
	History           []installEventView `json:"history,omitempty"`
}

func installViewOf(in *db.Install, res *db.Resolver, events []*db.InstallEvent) installView {
	r := res.Resolve(in.InstallID, in.RequestedChannel, in.AssignedChannel, in.PinnedVersion)
	v := installView{
		InstallID: in.InstallID, Platform: strPtr(in.Platform), Name: in.Name, Tags: db.InstallTags(in),
		RequestedChannel: strPtr(in.RequestedChannel), AssignedChannel: in.AssignedChannel, PinnedVersion: in.PinnedVersion,
		Version: strPtr(in.Version), Facts: db.DecodeStringMap(in.Facts), FirstSeen: in.FirstSeen, LastSeen: in.LastSeen,
		LastIP: strPtr(in.LastIP), LastResult: in.LastResult, LastResultVersion: strPtr(in.LastResultVersion), LastResultAt: in.LastResultAt,
		EffectiveChannel: strPtr(r.Channel), Assigned: r.Assigned, Pinned: r.Pinned, PinInvalid: r.PinInvalid, InRollout: r.InRollout,
	}
	if r.Release != nil {
		v.EffectiveVersion = &r.Release.Version
		if in.Version == "" {
			v.UpdatePending = true
		} else if c, err := semver.Compare(r.Release.Version, in.Version); err != nil || c != 0 {
			v.UpdatePending = true
		}
	}
	for _, e := range events {
		ev := installEventView{At: e.At, Kind: e.Kind, Version: strPtr(e.Version), Channel: strPtr(e.Channel), Platform: strPtr(e.Platform), Result: strPtr(e.Result), Detail: strPtr(e.Detail)}
		if e.Facts != "" {
			ev.Facts = db.DecodeStringMap(e.Facts)
		}
		v.History = append(v.History, ev)
	}
	if events != nil && v.History == nil {
		v.History = []installEventView{}
	}
	return v
}

type auditView struct {
	ID        string          `json:"id"`
	At        time.Time       `json:"at"`
	Actor     actorView       `json:"actor"`
	Action    string          `json:"action"`
	Target    string          `json:"target"`
	Before    json.RawMessage `json:"before"`
	After     json.RawMessage `json:"after"`
	RequestID string          `json:"request_id,omitempty"`
}

func auditViewOf(e *db.AuditEntry) auditView {
	raw := func(s string) json.RawMessage {
		if s == "" {
			return json.RawMessage("null")
		}
		return json.RawMessage(s)
	}
	return auditView{ID: strconv.FormatUint(uint64(e.ID), 10), At: e.At, Actor: actorView{Sub: e.ActorSub, Name: e.ActorName}, Action: e.Action, Target: e.Target, Before: raw(e.Before), After: raw(e.After), RequestID: e.RequestID}
}
