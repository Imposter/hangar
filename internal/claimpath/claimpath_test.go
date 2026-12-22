// SPDX-License-Identifier: MIT

package claimpath

import (
	"reflect"
	"testing"
)

func TestParse(t *testing.T) {
	good := map[string]Path{
		"roles":              {"roles"},
		"realm_access.roles": {"realm_access", "roles"},
		`resource_access["https://updates.example.com"].roles`: {"resource_access", "https://updates.example.com", "roles"},
		`["a.b"]`:              {"a.b"},
		`x["q\"uote"]["b\\s"]`: {"x", `q"uote`, `b\s`},
	}
	for in, want := range good {
		got, err := Parse(in)
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("Parse(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, in := range []string{"", ".", "a.", "a..b", `a["b`, `a["b"`, `a["b"]c`, "a[b]"} {
		if _, err := Parse(in); err == nil {
			t.Errorf("Parse(%q): want error", in)
		}
	}
}

func TestStrings(t *testing.T) {
	claims := map[string]any{
		"roles": []any{"a", "b", 3},
		"scope": "x y,z",
		"resource_access": map[string]any{
			"https://u.example.com": map[string]any{"roles": []any{"hangar:admin"}},
		},
	}
	p, _ := Parse(`resource_access["https://u.example.com"].roles`)
	if v, ok := p.Strings(claims); !ok || !reflect.DeepEqual(v, []string{"hangar:admin"}) {
		t.Errorf("got %v %v", v, ok)
	}
	if v, _ := (Path{"roles"}).Strings(claims); !reflect.DeepEqual(v, []string{"a", "b"}) {
		t.Errorf("got %v", v)
	}
	if v, _ := (Path{"scope"}).Strings(claims); !reflect.DeepEqual(v, []string{"x", "y", "z"}) {
		t.Errorf("got %v", v)
	}
	if _, ok := (Path{"missing", "x"}).Strings(claims); ok {
		t.Error("missing claim reported present")
	}
}
