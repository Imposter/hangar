// SPDX-License-Identifier: MIT

// Package auth authenticates publishers (OIDC sign-in, JWT bearer tokens, RFC 7662
// introspection, a loopback-only development user) and decides what they may do.
package auth

import "slices"

// Level is what a principal may do in the publisher API. Each level includes the ones below.
type Level int

const (
	None    Level = iota
	Read          // hangar:viewer
	Publish       // hangar:publisher
	Admin         // hangar:admin
)

func (l Level) String() string {
	switch l {
	case Read:
		return "viewer"
	case Publish:
		return "publisher"
	case Admin:
		return "admin"
	}
	return "none"
}

// Scopes a bearer token may carry.
const (
	ScopeRead    = "hangar.read"
	ScopePublish = "hangar.publish"
)

// Principal is an authenticated caller.
type Principal struct {
	Sub   string
	Name  string
	Email string
	// Roles are the values of the roles claim. RolesPresent is false when a bearer token
	// has no roles claim at all.
	Roles        []string
	RolesPresent bool
	// Scopes are a bearer token's scopes (nil for sessions).
	Scopes []string
	Via    string // "session", "bearer" or "dev"
	// ServiceClient is the client ID of a token a client got for itself, with no user
	// (client credentials: sub == client_id). "" otherwise.
	ServiceClient string
	// CSRF is the session's CSRF token ("" for bearer tokens).
	CSRF string
}

// RoleNames are the configured role values.
type RoleNames struct{ Viewer, Publisher, Admin string }

// Authorizer turns roles and scopes into a level.
type Authorizer struct {
	Roles        RoleNames
	AllowAnyUser bool
	// ServiceClients gives clients with no user (client credentials, which carry no roles)
	// a level, by client ID. Configured in Hangar, never taken from the token.
	ServiceClients map[string]Level
}

// RoleLevel is the level the principal's roles give.
func (a *Authorizer) RoleLevel(p *Principal) Level {
	l := None
	if a.AllowAnyUser {
		l = Read
	}
	if p.ServiceClient != "" {
		l = max(l, a.ServiceClients[p.ServiceClient])
	}
	for _, r := range p.Roles {
		switch r {
		case a.Roles.Admin:
			l = max(l, Admin)
		case a.Roles.Publisher:
			l = max(l, Publish)
		case a.Roles.Viewer:
			l = max(l, Read)
		}
	}
	return l
}

// hangarScopes reports whether the principal carries any hangar.* scope.
func hangarScopes(p *Principal) bool {
	return slices.Contains(p.Scopes, ScopeRead) || slices.Contains(p.Scopes, ScopePublish)
}

// scopeCap is the highest level the scopes allow: hangar.publish allows everything the
// roles do, hangar.read only reading.
func scopeCap(p *Principal) Level {
	switch {
	case slices.Contains(p.Scopes, ScopePublish):
		return Admin
	case slices.Contains(p.Scopes, ScopeRead):
		return Read
	}
	return None
}

// Level decides what a principal may do (spec section 5). Roles grant levels: the roles
// claim, auth.service_clients for client-credentials tokens, and viewer for anyone when
// auth.allow_any_user is set. Scopes only narrow: with a hangar scope, hangar.read caps at
// viewer, and hangar.publish leaves the role's level. A scope never grants anything on
// its own.
func (a *Authorizer) Level(p *Principal) Level {
	if p == nil {
		return None
	}
	if !hangarScopes(p) {
		return a.RoleLevel(p)
	}
	return min(a.RoleLevel(p), scopeCap(p))
}

// Allows reports whether a principal has at least level need.
func (a *Authorizer) Allows(p *Principal, need Level) bool { return a.Level(p) >= need }
