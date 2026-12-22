// SPDX-License-Identifier: MIT

// Package claimpath finds a value inside a token's claims by a path.
//
// Syntax: keys separated by dots, for example `realm_access.roles`. A key that contains dots
// or brackets (a URL, say) is written in brackets with double quotes:
// `resource_access["https://updates.example.com"].roles`. Inside the quotes, `\"` is a
// quote and `\\` a backslash. A path may start with a bracketed key.
package claimpath

import (
	"errors"
	"fmt"
	"strings"
)

// Path is a parsed claim path: the keys from the outside in.
type Path []string

// Parse parses a claim path.
func Parse(s string) (Path, error) {
	if s == "" {
		return nil, errors.New("empty claim path")
	}
	var out Path
	i := 0
	expectKey := true
	for i < len(s) {
		switch {
		case s[i] == '[':
			if i+1 >= len(s) || s[i+1] != '"' {
				return nil, fmt.Errorf("claim path %q: expected '\"' after '[' at %d", s, i)
			}
			var b strings.Builder
			j := i + 2
			closed := false
			for j < len(s) {
				c := s[j]
				if c == '\\' && j+1 < len(s) {
					b.WriteByte(s[j+1])
					j += 2
					continue
				}
				if c == '"' {
					closed = true
					break
				}
				b.WriteByte(c)
				j++
			}
			if !closed || j+1 >= len(s) || s[j+1] != ']' {
				return nil, fmt.Errorf("claim path %q: unterminated [\"...\"]", s)
			}
			out = append(out, b.String())
			i = j + 2
			expectKey = false
			if i < len(s) && s[i] == '.' {
				i++
				expectKey = true
				if i >= len(s) {
					return nil, fmt.Errorf("claim path %q: ends with '.'", s)
				}
			}
		default:
			if !expectKey {
				return nil, fmt.Errorf("claim path %q: expected '.' or '[' at %d", s, i)
			}
			j := i
			for j < len(s) && s[j] != '.' && s[j] != '[' {
				j++
			}
			if j == i {
				return nil, fmt.Errorf("claim path %q: empty key at %d", s, i)
			}
			out = append(out, s[i:j])
			i = j
			expectKey = false
			if i < len(s) && s[i] == '.' {
				i++
				expectKey = true
				if i >= len(s) {
					return nil, fmt.Errorf("claim path %q: ends with '.'", s)
				}
			}
		}
	}
	return out, nil
}

// Lookup returns the value at the path in claims, and whether it is there.
func (p Path) Lookup(claims map[string]any) (any, bool) {
	var cur any = claims
	for _, k := range p {
		m, ok := cur.(map[string]any)
		if !ok {
			return nil, false
		}
		cur, ok = m[k]
		if !ok {
			return nil, false
		}
	}
	return cur, true
}

// Strings returns the value at the path as a list of strings: a JSON array of strings, or
// one string holding space- or comma-separated values. ok is false when the claim is absent.
func (p Path) Strings(claims map[string]any) (vals []string, ok bool) {
	v, ok := p.Lookup(claims)
	if !ok {
		return nil, false
	}
	switch x := v.(type) {
	case []any:
		for _, e := range x {
			if s, ok := e.(string); ok {
				vals = append(vals, s)
			}
		}
	case []string:
		vals = append(vals, x...)
	case string:
		vals = strings.FieldsFunc(x, func(r rune) bool { return r == ' ' || r == ',' })
	}
	return vals, true
}
