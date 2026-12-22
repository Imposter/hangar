// SPDX-License-Identifier: MIT

// Package semver parses and orders Semantic Versioning 2.0.0 versions. Build metadata
// (+...) is kept but ignored for ordering, as the specification says.
package semver

import (
	"fmt"
	"strconv"
	"strings"
)

// Version is a parsed semantic version.
type Version struct {
	Major, Minor, Patch uint64
	Pre                 []string // pre-release identifiers, nil for a release
	Build               string   // build metadata without the "+", or ""
	raw                 string
}

// Parse parses a version such as 1.2.3, 1.2.3-beta.1 or 1.2.3+build.5. A leading "v" is
// not accepted: versions in Hangar are written without it.
func Parse(s string) (Version, error) {
	v := Version{raw: s}
	if s == "" || len(s) > 128 {
		return v, fmt.Errorf("invalid version %q", s)
	}
	rest := s
	if i := strings.IndexByte(rest, '+'); i >= 0 {
		v.Build = rest[i+1:]
		rest = rest[:i]
		if !validIdents(v.Build, false) {
			return v, fmt.Errorf("invalid build metadata in %q", s)
		}
	}
	if i := strings.IndexByte(rest, '-'); i >= 0 {
		pre := rest[i+1:]
		rest = rest[:i]
		if !validIdents(pre, true) {
			return v, fmt.Errorf("invalid pre-release in %q", s)
		}
		v.Pre = strings.Split(pre, ".")
	}
	parts := strings.Split(rest, ".")
	if len(parts) != 3 {
		return v, fmt.Errorf("invalid version %q: want MAJOR.MINOR.PATCH", s)
	}
	nums := make([]uint64, 3)
	for i, p := range parts {
		if !isNum(p) || (len(p) > 1 && p[0] == '0') {
			return v, fmt.Errorf("invalid version %q", s)
		}
		n, err := strconv.ParseUint(p, 10, 64)
		if err != nil {
			return v, fmt.Errorf("invalid version %q", s)
		}
		nums[i] = n
	}
	v.Major, v.Minor, v.Patch = nums[0], nums[1], nums[2]
	return v, nil
}

// MustParse is Parse that panics, for tests and constants.
func MustParse(s string) Version {
	v, err := Parse(s)
	if err != nil {
		panic(err)
	}
	return v
}

// Valid reports whether s parses.
func Valid(s string) bool { _, err := Parse(s); return err == nil }

func (v Version) String() string { return v.raw }

// Core is the version without build metadata: two versions with the same Core have the
// same precedence.
func (v Version) Core() string {
	s := fmt.Sprintf("%d.%d.%d", v.Major, v.Minor, v.Patch)
	if len(v.Pre) > 0 {
		s += "-" + strings.Join(v.Pre, ".")
	}
	return s
}

// Compare returns -1, 0 or +1 as v is lower than, equal to or higher than w in precedence.
func (v Version) Compare(w Version) int {
	if c := cmpU(v.Major, w.Major); c != 0 {
		return c
	}
	if c := cmpU(v.Minor, w.Minor); c != 0 {
		return c
	}
	if c := cmpU(v.Patch, w.Patch); c != 0 {
		return c
	}
	// A pre-release is lower than the release.
	switch {
	case len(v.Pre) == 0 && len(w.Pre) == 0:
		return 0
	case len(v.Pre) == 0:
		return 1
	case len(w.Pre) == 0:
		return -1
	}
	for i := 0; i < len(v.Pre) && i < len(w.Pre); i++ {
		a, b := v.Pre[i], w.Pre[i]
		an, bn := isNum(a), isNum(b)
		switch {
		case an && bn:
			if c := cmpNumStr(a, b); c != 0 {
				return c
			}
		case an:
			return -1 // numeric identifiers are lower than alphanumeric ones
		case bn:
			return 1
		default:
			if c := strings.Compare(a, b); c != 0 {
				return c
			}
		}
	}
	return cmpU(uint64(len(v.Pre)), uint64(len(w.Pre)))
}

// Compare parses and compares two version strings. An unparsable version is an error.
func Compare(a, b string) (int, error) {
	va, err := Parse(a)
	if err != nil {
		return 0, err
	}
	vb, err := Parse(b)
	if err != nil {
		return 0, err
	}
	return va.Compare(vb), nil
}

func cmpU(a, b uint64) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	}
	return 0
}

// cmpNumStr compares numeric identifiers of any length (no leading zeros).
func cmpNumStr(a, b string) int {
	if len(a) != len(b) {
		return cmpU(uint64(len(a)), uint64(len(b)))
	}
	return strings.Compare(a, b)
}

func isNum(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

func validIdents(s string, pre bool) bool {
	if s == "" {
		return false
	}
	for _, id := range strings.Split(s, ".") {
		if id == "" {
			return false
		}
		for i := 0; i < len(id); i++ {
			c := id[i]
			if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c == '-') {
				return false
			}
		}
		if pre && isNum(id) && len(id) > 1 && id[0] == '0' {
			return false
		}
	}
	return true
}
