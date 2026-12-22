// SPDX-License-Identifier: MIT

package semver

import (
	"sort"
	"testing"
)

func TestOrdering(t *testing.T) {
	// The precedence example from semver.org, lowest first.
	order := []string{
		"1.0.0-alpha", "1.0.0-alpha.1", "1.0.0-alpha.beta", "1.0.0-beta", "1.0.0-beta.2",
		"1.0.0-beta.11", "1.0.0-rc.1", "1.0.0", "1.0.1", "1.1.0-0", "1.1.0", "1.10.0", "2.0.0",
		"10.0.0-1", "10.0.0-x",
	}
	for i := range order {
		for j := range order {
			c, err := Compare(order[i], order[j])
			if err != nil {
				t.Fatal(err)
			}
			want := 0
			if i < j {
				want = -1
			} else if i > j {
				want = 1
			}
			if c != want {
				t.Errorf("Compare(%s, %s) = %d, want %d", order[i], order[j], c, want)
			}
		}
	}
	shuffled := []string{"2.0.0", "1.0.0-beta.11", "1.0.0", "1.0.0-alpha"}
	sort.Slice(shuffled, func(a, b int) bool { return MustParse(shuffled[a]).Compare(MustParse(shuffled[b])) < 0 })
	if shuffled[0] != "1.0.0-alpha" || shuffled[3] != "2.0.0" {
		t.Errorf("sorted %v", shuffled)
	}
}

func TestBuildMetadataIgnored(t *testing.T) {
	a, b := MustParse("1.2.3+build.1"), MustParse("1.2.3+build.2")
	if a.Compare(b) != 0 {
		t.Error("build metadata changed precedence")
	}
	if a.Build != "build.1" || a.String() != "1.2.3+build.1" || a.Core() != "1.2.3" {
		t.Errorf("parsed %+v", a)
	}
	if MustParse("1.2.3-rc.1+x").Core() != "1.2.3-rc.1" {
		t.Error("core")
	}
}

func TestInvalid(t *testing.T) {
	for _, s := range []string{"", "1", "1.2", "v1.2.3", "01.2.3", "1.2.3-", "1.2.3-01", "1.2.3+", "1.2.3-a..b", "1.2.3.4", "1.2.-3", "1.2.3-é", "a.b.c"} {
		if Valid(s) {
			t.Errorf("%q accepted", s)
		}
	}
	for _, s := range []string{"0.0.0", "1.2.3-0", "1.2.3-0a", "1.2.3+001", "1.0.0-x-y.z--"} {
		if !Valid(s) {
			t.Errorf("%q refused", s)
		}
	}
}
