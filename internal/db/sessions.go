// SPDX-License-Identifier: MIT

package db

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"gorm.io/gorm"
)

// CreateSession stores a session and returns its ID for the cookie.
func (d *DB) CreateSession(ctx context.Context, s *Session, ttl time.Duration, roles []string) (string, error) {
	id := NewSecret()
	b, _ := json.Marshal(roles)
	if roles == nil {
		b = []byte("[]")
	}
	t := now()
	s.IDHash, s.Roles, s.CSRF, s.CreatedAt, s.ExpiresAt = Hash(id), string(b), NewSecret(), t, t.Add(ttl)
	return id, d.q(ctx).Create(s).Error
}

// SessionByID finds a live session by its cookie value.
func (d *DB) SessionByID(ctx context.Context, id string) (*Session, error) {
	var s Session
	if err := d.q(ctx).Take(&s, "id_hash = ? AND expires_at > ?", Hash(id), now()).Error; err != nil {
		return nil, notFound(err)
	}
	return &s, nil
}

// SessionRoles decodes a session's roles.
func SessionRoles(s *Session) []string {
	var roles []string
	_ = json.Unmarshal([]byte(s.Roles), &roles)
	return roles
}

// DeleteSession ends a session.
func (d *DB) DeleteSession(ctx context.Context, id string) error {
	return d.q(ctx).Where("id_hash = ?", Hash(id)).Delete(&Session{}).Error
}

// CreateLoginState stores an authorization request and returns its state parameter.
func (d *DB) CreateLoginState(ctx context.Context, verifier, nonce, returnTo string, ttl time.Duration) (string, error) {
	state := NewSecret()
	return state, d.q(ctx).Create(&LoginState{StateHash: Hash(state), Verifier: verifier, Nonce: nonce, ReturnTo: returnTo, ExpiresAt: now().Add(ttl)}).Error
}

// TakeLoginState finds and deletes an authorization request: each state works once.
func (d *DB) TakeLoginState(ctx context.Context, state string) (*LoginState, error) {
	var ls LoginState
	err := d.tx(ctx, func(tx *gorm.DB) error {
		if err := tx.Take(&ls, "state_hash = ?", Hash(state)).Error; err != nil {
			return notFound(err)
		}
		res := tx.Where("state_hash = ?", ls.StateHash).Delete(&LoginState{})
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			return ErrNotFound
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if ls.ExpiresAt.Before(now()) {
		return nil, ErrNotFound
	}
	return &ls, nil
}

// Sweep deletes expired sessions and login states.
func (d *DB) Sweep(ctx context.Context) error {
	t := now()
	return errors.Join(
		d.q(ctx).Where("expires_at <= ?", t).Delete(&Session{}).Error,
		d.q(ctx).Where("expires_at <= ?", t).Delete(&LoginState{}).Error,
	)
}

// AuditFilter narrows the audit log.
type AuditFilter struct {
	Action string // exact action, or a prefix ending in "." (e.g. "release.")
	Actor  string // sub
	Target string // prefix
}

// Audit lists audit entries, newest first.
func (d *DB) Audit(ctx context.Context, f AuditFilter, p Page) ([]*AuditEntry, uint, error) {
	q := d.q(ctx).Model(&AuditEntry{})
	if f.Action != "" {
		if f.Action[len(f.Action)-1] == '.' {
			q = q.Where("action LIKE ? ESCAPE '\\'", escapeLike(f.Action)+"%")
		} else {
			q = q.Where("action = ?", f.Action)
		}
	}
	if f.Actor != "" {
		q = q.Where("actor_sub = ?", f.Actor)
	}
	if f.Target != "" {
		q = q.Where("target LIKE ? ESCAPE '\\'", escapeLike(f.Target)+"%")
	}
	var rows []*AuditEntry
	if err := p.apply(q).Find(&rows).Error; err != nil {
		return nil, 0, err
	}
	rows, cur := next(rows, p, func(x *AuditEntry) uint { return x.ID })
	return rows, cur, nil
}

func escapeLike(s string) string {
	out := make([]byte, 0, len(s))
	for i := 0; i < len(s); i++ {
		if s[i] == '%' || s[i] == '_' || s[i] == '\\' {
			out = append(out, '\\')
		}
		out = append(out, s[i])
	}
	return string(out)
}
