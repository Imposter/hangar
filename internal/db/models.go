// SPDX-License-Identifier: MIT

package db

import "time"

// Release states.
const (
	StateDraft     = "draft"
	StatePublished = "published"
	StateYanked    = "yanked"
)

// Publication kinds.
const (
	PubSet      = "set"      // a publisher made the release current
	PubFallback = "fallback" // the current release was yanked; the channel fell back to this one
	PubCleared  = "cleared"  // the current release was yanked and nothing was left to fall back to
)

// Product is something that takes updates.
type Product struct {
	ID          uint   `gorm:"primaryKey" json:"-"`
	Slug        string `gorm:"size:63;not null;uniqueIndex" json:"slug"`
	Name        string `gorm:"size:200;not null" json:"name"`
	Description string `gorm:"type:text;not null;default:''" json:"description"`
	// DefaultChannel is the channel of installs that neither ask for nor are assigned one.
	DefaultChannel string `gorm:"size:63;not null;default:'stable'" json:"default_channel"`
	// AutoRegister creates an install record on an install's first contact.
	AutoRegister bool `gorm:"not null;default:true" json:"auto_register"`
	// InstallKeyHash, when set, is the SHA-256 of the key install endpoints require.
	InstallKeyHash string    `gorm:"size:64;not null;default:''" json:"-"`
	CreatedAt      time.Time `gorm:"not null" json:"created_at"`
	UpdatedAt      time.Time `gorm:"not null" json:"updated_at"`
}

// Channel is a named stream within a product, pointing at no more than one release.
type Channel struct {
	ID        uint   `gorm:"primaryKey" json:"-"`
	ProductID uint   `gorm:"not null;uniqueIndex:channels_product_slug,priority:1" json:"-"`
	Slug      string `gorm:"size:63;not null;uniqueIndex:channels_product_slug,priority:2" json:"slug"`
	Name      string `gorm:"size:200;not null" json:"name"`
	// A channel is a base release (the last one that reached 100 %) plus, during a staged
	// rollout, a rolling release that a share of installs get:
	//
	//   RolloutPercent == 100: ReleaseID is the base; PreviousReleaseID is nil.
	//   RolloutPercent  < 100: ReleaseID is rolling; PreviousReleaseID is the base (nil
	//                          if the channel was empty when the rollout started).
	ReleaseID         *uint `gorm:"index" json:"-"`
	PreviousReleaseID *uint `json:"-"`
	// RolloutPercent is the share of installs (1-100) that get ReleaseID.
	RolloutPercent int        `gorm:"not null;default:100" json:"rollout_percent"`
	CurrentSince   *time.Time `json:"current_since,omitempty"`
	CurrentBySub   string     `gorm:"size:255;not null;default:''" json:"-"`
	CurrentByName  string     `gorm:"size:255;not null;default:''" json:"-"`
	CreatedAt      time.Time  `gorm:"not null" json:"created_at"`
	UpdatedAt      time.Time  `gorm:"not null" json:"updated_at"`
}

// Release is one version of a product.
type Release struct {
	ID          uint   `gorm:"primaryKey" json:"-"`
	ProductID   uint   `gorm:"not null;uniqueIndex:releases_product_version,priority:1;uniqueIndex:releases_product_core,priority:1" json:"-"`
	Version     string `gorm:"size:128;not null;uniqueIndex:releases_product_version,priority:2" json:"version"`
	VersionCore string `gorm:"size:128;not null;uniqueIndex:releases_product_core,priority:2" json:"-"`
	State       string `gorm:"size:16;not null;index" json:"state"`
	Notes       string `gorm:"type:text;not null;default:''" json:"notes"`
	// Requires is a JSON object of free string keys and values, never interpreted.
	Requires        string     `gorm:"type:text;not null;default:'{}'" json:"requires"`
	CreatedAt       time.Time  `gorm:"not null" json:"created_at"`
	UpdatedAt       time.Time  `gorm:"not null" json:"updated_at"`
	CreatedBySub    string     `gorm:"size:255;not null;default:''" json:"-"`
	CreatedByName   string     `gorm:"size:255;not null;default:''" json:"-"`
	PublishedAt     *time.Time `json:"published_at,omitempty"`
	PublishedBySub  string     `gorm:"size:255;not null;default:''" json:"-"`
	PublishedByName string     `gorm:"size:255;not null;default:''" json:"-"`
	YankedAt        *time.Time `json:"yanked_at,omitempty"`
	YankedBySub     string     `gorm:"size:255;not null;default:''" json:"-"`
	YankedByName    string     `gorm:"size:255;not null;default:''" json:"-"`
	YankReason      string     `gorm:"type:text;not null;default:''" json:"yank_reason,omitempty"`
}

// Artifact is a file in a release.
type Artifact struct {
	ID          uint      `gorm:"primaryKey" json:"-"`
	ReleaseID   uint      `gorm:"not null;uniqueIndex:artifacts_release_name,priority:1" json:"-"`
	Name        string    `gorm:"size:128;not null;uniqueIndex:artifacts_release_name,priority:2" json:"name"`
	Platform    string    `gorm:"size:63;not null;index" json:"platform"`
	Role        string    `gorm:"size:16;not null" json:"role"`
	Size        int64     `gorm:"not null" json:"size"`
	SHA256      string    `gorm:"column:sha256;size:64;not null;index" json:"sha256"`
	ContentType string    `gorm:"size:255;not null" json:"content_type"`
	Key         string    `gorm:"column:object_key;size:512;not null;index" json:"-"`
	CreatedAt   time.Time `gorm:"not null" json:"created_at"`
}

// Publication is a release becoming current on a channel (or the channel being emptied).
type Publication struct {
	ID                uint      `gorm:"primaryKey" json:"-"`
	ChannelID         uint      `gorm:"not null;index" json:"-"`
	ReleaseID         *uint     `gorm:"index" json:"-"`
	PreviousReleaseID *uint     `json:"-"`
	Kind              string    `gorm:"size:16;not null" json:"kind"`
	BySub             string    `gorm:"size:255;not null;default:''" json:"-"`
	ByName            string    `gorm:"size:255;not null;default:''" json:"-"`
	CreatedAt         time.Time `gorm:"not null;index" json:"at"`
}

// ChannelBase records a release becoming a channel's base (reaching 100 %). The yank
// fallback walks these back.
type ChannelBase struct {
	ID        uint      `gorm:"primaryKey"`
	ChannelID uint      `gorm:"not null;index"`
	ReleaseID uint      `gorm:"not null"`
	CreatedAt time.Time `gorm:"not null"`
}

// Upload is a chunked upload in progress (spec section 8.1).
type Upload struct {
	ID          uint   `gorm:"primaryKey"`
	PublicID    string `gorm:"size:32;not null;uniqueIndex"`
	ProductID   uint   `gorm:"not null;index"`
	ReleaseID   uint   `gorm:"not null;index"`
	Name        string `gorm:"size:128;not null"`
	Platform    string `gorm:"size:63;not null"`
	Role        string `gorm:"size:16;not null"`
	ContentType string `gorm:"size:255;not null"`
	Size        int64  `gorm:"not null"`
	SHA256      string `gorm:"column:sha256;size:64;not null;default:''"` // declared; "" for none
	Received    int64  `gorm:"not null;default:0"`
	NextPart    int    `gorm:"not null;default:1"`
	// HashState is the SHA-256 state after the received bytes (encoding.BinaryMarshaler).
	HashState []byte
	// Key is the temporary object; MultipartID and Parts (JSON) are the S3 multipart
	// upload, when the store has them. Without, the parts are in the staging directory.
	Key         string    `gorm:"column:object_key;size:255;not null"`
	MultipartID string    `gorm:"size:1024;not null;default:''"`
	Parts       string    `gorm:"type:text;not null;default:'[]'"`
	BySub       string    `gorm:"size:255;not null;default:''"`
	ByName      string    `gorm:"size:255;not null;default:''"`
	ExpiresAt   time.Time `gorm:"not null;index"`
	CreatedAt   time.Time `gorm:"not null"`
	UpdatedAt   time.Time `gorm:"not null"`
}

// AuditEntry is one state change.
type AuditEntry struct {
	ID        uint      `gorm:"primaryKey"`
	At        time.Time `gorm:"not null;index"`
	ActorSub  string    `gorm:"size:255;not null;default:''"`
	ActorName string    `gorm:"size:255;not null;default:''"`
	Action    string    `gorm:"size:64;not null;index"`
	Target    string    `gorm:"size:512;not null;default:''"`
	Before    string    `gorm:"type:text;not null;default:''"`
	After     string    `gorm:"type:text;not null;default:''"`
	RequestID string    `gorm:"size:64;not null;default:''"`
}

// Session is a signed-in browser. The cookie holds the ID; the table holds its hash.
type Session struct {
	IDHash    string    `gorm:"primaryKey;size:64"`
	Sub       string    `gorm:"size:255;not null"`
	Name      string    `gorm:"size:255;not null;default:''"`
	Email     string    `gorm:"size:255;not null;default:''"`
	Roles     string    `gorm:"type:text;not null;default:'[]'"` // JSON array
	CSRF      string    `gorm:"column:csrf;size:64;not null"`
	IDToken   string    `gorm:"type:text;not null;default:''"`
	CreatedAt time.Time `gorm:"not null"`
	ExpiresAt time.Time `gorm:"not null;index"`
}

// LoginState is an authorization request in flight.
type LoginState struct {
	StateHash string    `gorm:"primaryKey;size:64"`
	Verifier  string    `gorm:"size:128;not null"`
	Nonce     string    `gorm:"size:128;not null"`
	ReturnTo  string    `gorm:"size:2048;not null;default:'/'"`
	ExpiresAt time.Time `gorm:"not null;index"`
}

// Install is a running copy of a product that identifies itself (section 13).
type Install struct {
	ID                uint       `gorm:"primaryKey"`
	ProductID         uint       `gorm:"not null;uniqueIndex:installs_product_install,priority:1"`
	InstallID         string     `gorm:"size:128;not null;uniqueIndex:installs_product_install,priority:2"`
	Platform          string     `gorm:"size:63;not null;default:''"`
	Name              string     `gorm:"size:200;not null;default:''"`
	Tags              string     `gorm:"type:text;not null;default:'[]'"` // JSON array, sorted
	RequestedChannel  string     `gorm:"size:63;not null;default:''"`
	AssignedChannel   *string    `gorm:"size:63"`
	PinnedVersion     *string    `gorm:"size:128"`
	Version           string     `gorm:"size:128;not null;default:'';index"`
	Facts             string     `gorm:"type:text;not null;default:'{}'"` // JSON object
	FirstSeen         time.Time  `gorm:"not null"`
	LastSeen          time.Time  `gorm:"not null;index"`
	LastIP            string     `gorm:"size:64;not null;default:''"`
	LastResult        string     `gorm:"size:16;not null;default:'none'"`
	LastResultVersion string     `gorm:"size:128;not null;default:''"`
	LastResultAt      *time.Time ``
}

// Install event kinds.
const (
	EventCheckin = "checkin" // a manifest request that changed what the install reports
	EventReport  = "report"
)

// InstallEvent is a line of an install's history. The last 100 per install are kept.
type InstallEvent struct {
	ID        uint      `gorm:"primaryKey"`
	InstallID uint      `gorm:"not null;index"` // Install.ID
	Kind      string    `gorm:"size:16;not null"`
	Version   string    `gorm:"size:128;not null;default:''"`
	Channel   string    `gorm:"size:63;not null;default:''"`
	Platform  string    `gorm:"size:63;not null;default:''"`
	Facts     string    `gorm:"type:text;not null;default:''"`
	Result    string    `gorm:"size:16;not null;default:''"`
	Detail    string    `gorm:"size:256;not null;default:''"`
	IP        string    `gorm:"size:64;not null;default:''"`
	At        time.Time `gorm:"not null"`
}

// Platform is a target a product ships for.
type Platform struct {
	ID        uint      `gorm:"primaryKey" json:"-"`
	ProductID uint      `gorm:"not null;uniqueIndex:platforms_product_slug,priority:1" json:"-"`
	Slug      string    `gorm:"size:63;not null;uniqueIndex:platforms_product_slug,priority:2" json:"slug"`
	Name      string    `gorm:"size:200;not null" json:"name"`
	CreatedAt time.Time `gorm:"not null" json:"created_at"`
}

// Artifact roles.
const (
	RoleInstallable = "installable"
	RoleExtra       = "extra"
)

// PlatformAny is the platform of platform-independent artifacts; every product has it.
const PlatformAny = "any"

// models are the tables, in creation order.
func models() []any {
	return []any{&Product{}, &Platform{}, &Channel{}, &Release{}, &Artifact{}, &Publication{}, &ChannelBase{}, &Upload{}, &AuditEntry{}, &Session{}, &LoginState{}, &Install{}, &InstallEvent{}}
}
