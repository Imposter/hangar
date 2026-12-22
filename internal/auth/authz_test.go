// SPDX-License-Identifier: MIT

package auth

import "testing"

func TestLevel(t *testing.T) {
	a := &Authorizer{Roles: RoleNames{"hangar:viewer", "hangar:publisher", "hangar:admin"}, ServiceClients: map[string]Level{"ci": Publish}}
	cases := []struct {
		name   string
		p      Principal
		anyone bool
		want   Level
	}{
		{"no roles", Principal{RolesPresent: true}, false, None},
		{"no roles, allow any user", Principal{RolesPresent: true}, true, Read},
		{"viewer", Principal{Roles: []string{"hangar:viewer"}, RolesPresent: true}, false, Read},
		{"publisher", Principal{Roles: []string{"other", "hangar:publisher"}, RolesPresent: true}, false, Publish},
		{"admin beats viewer", Principal{Roles: []string{"hangar:viewer", "hangar:admin"}, RolesPresent: true}, false, Admin},
		{"admin role, read scope", Principal{Roles: []string{"hangar:admin"}, RolesPresent: true, Scopes: []string{"hangar.read"}}, false, Read},
		{"admin role, publish scope", Principal{Roles: []string{"hangar:admin"}, RolesPresent: true, Scopes: []string{"hangar.publish"}}, false, Admin},
		{"viewer role, publish scope", Principal{Roles: []string{"hangar:viewer"}, RolesPresent: true, Scopes: []string{"hangar.publish"}}, false, Read},
		{"roles claim empty, publish scope", Principal{RolesPresent: true, Scopes: []string{"hangar.publish"}}, false, None},
		// Review I4: a scope never grants a level on its own.
		{"no roles claim, publish scope", Principal{Scopes: []string{"openid", "hangar.publish"}}, false, None},
		{"no roles claim, publish scope, allow any user", Principal{Scopes: []string{"hangar.publish"}}, true, Read},
		{"no roles claim, read scope", Principal{Scopes: []string{"hangar.read"}}, false, None},
		{"service client", Principal{ServiceClient: "ci", Scopes: []string{"hangar.publish"}}, false, Publish},
		{"service client, read scope", Principal{ServiceClient: "ci", Scopes: []string{"hangar.read"}}, false, Read},
		{"unlisted service client", Principal{ServiceClient: "other", Scopes: []string{"hangar.publish"}}, false, None},
		{"user of a listed client", Principal{Sub: "u1", Scopes: []string{"hangar.publish"}}, false, None},
		{"no roles claim, other scopes", Principal{Scopes: []string{"openid"}}, false, None},
		{"other scopes ignored", Principal{Roles: []string{"hangar:publisher"}, RolesPresent: true, Scopes: []string{"openid"}}, false, Publish},
	}
	for _, c := range cases {
		a.AllowAnyUser = c.anyone
		if got := a.Level(&c.p); got != c.want {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
	if a.Allows(nil, Read) {
		t.Error("nil principal allowed")
	}
}
