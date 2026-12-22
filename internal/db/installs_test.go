// SPDX-License-Identifier: MIT

package db

import (
	"context"
	"errors"
	"fmt"
	"testing"
)

func TestSelectArtifact(t *testing.T) {
	a := func(pl, role string) *Artifact { return &Artifact{Name: pl + role, Platform: pl, Role: role} }
	arts := []*Artifact{a("linux", RoleInstallable), a("windows", RoleInstallable), a("any", RoleExtra)}
	if x, err := SelectArtifact(arts, "windows"); err != nil || x.Platform != "windows" {
		t.Errorf("windows: %v %v", x, err)
	}
	if _, err := SelectArtifact(arts, "macos"); !errors.Is(err, ErrNoArtifact) {
		t.Errorf("macos: %v", err)
	}
	var pr *ErrPlatformRequired
	if _, err := SelectArtifact(arts, ""); !errors.As(err, &pr) || fmt.Sprint(pr.Platforms) != "[linux windows]" {
		t.Errorf("no platform: %v", err)
	}
	if x, err := SelectArtifact(arts[:1], ""); err != nil || x.Platform != "linux" {
		t.Errorf("only one: %v %v", x, err)
	}
	if x, err := SelectArtifact(append(arts, a("any", RoleInstallable)), ""); err != nil || x.Platform != "any" {
		t.Errorf("any: %v %v", x, err)
	}
	if _, err := SelectArtifact(arts[2:], ""); !errors.Is(err, ErrNoArtifact) {
		t.Errorf("extra only: %v", err)
	}
}

func TestRolloutBucketing(t *testing.T) {
	// The bucket is fnv1a64 over "id/version", mod 10000, and stable across calls.
	if Bucket("a", "1.0.0") != Bucket("a", "1.0.0") {
		t.Fatal("unstable bucket")
	}
	// fnv1a64("") is the offset basis; check one known value: fnv1a64("a/1") computed by hand
	// from the reference algorithm.
	var h uint64 = 14695981039346656037
	for _, c := range []byte("dev-1/2.0.0") {
		h ^= uint64(c)
		h *= 1099511628211
	}
	if Bucket("dev-1", "2.0.0") != h%10000 {
		t.Fatal("bucket is not fnv1a64 mod 10000")
	}
	// Raising the percent never removes anyone, and the share is about right.
	in := map[string]bool{}
	prev := 0
	for _, pct := range []int{1, 5, 10, 25, 50, 100} {
		n := 0
		for i := 0; i < 20000; i++ {
			id := fmt.Sprintf("install-%d", i)
			ok := InRollout(id, "1.2.0", pct)
			if in[id] && !ok {
				t.Fatalf("%s dropped out at %d%%", id, pct)
			}
			if ok {
				in[id] = true
				n++
			}
		}
		if n < prev {
			t.Fatalf("fewer installs at %d%%", pct)
		}
		prev = n
		share := float64(n) / 20000 * 100
		if share < float64(pct)*0.8-0.5 || share > float64(pct)*1.2+0.5 {
			t.Errorf("%d%%: %.2f%% of installs", pct, share)
		}
	}
}

func TestResolutionOrder(t *testing.T) {
	d, ctx := testDB(t), context.Background()
	p, _ := d.CreateProduct(ctx, actor, "app", "App", "")
	for _, v := range []string{"1.0.0", "1.1.0", "2.0.0-beta.1", "0.9.0"} {
		publish(t, d, p, v)
	}
	d.SetChannelRelease(ctx, actor, p, "stable", "1.0.0", false, 0)
	d.SetChannelRelease(ctx, actor, p, "stable", "1.1.0", false, 0)
	d.SetChannelRelease(ctx, actor, p, "beta", "2.0.0-beta.1", false, 0)
	r, err := d.NewResolver(ctx, p)
	if err != nil {
		t.Fatal(err)
	}
	s := func(v string) *string { return &v }
	cases := []struct {
		name               string
		requested          string
		assigned, pinned   *string
		channel, version   string
		pinned_, assigned_ bool
		pinInvalid         bool
	}{
		{"default", "", nil, nil, "stable", "1.1.0", false, false, false},
		{"requested", "beta", nil, nil, "beta", "2.0.0-beta.1", false, false, false},
		{"unknown request uses default", "nightly", nil, nil, "stable", "1.1.0", false, false, false},
		{"assigned beats requested", "beta", s("stable"), nil, "stable", "1.1.0", false, true, false},
		{"pin beats all", "beta", s("stable"), s("0.9.0"), "stable", "0.9.0", true, true, false},
		{"invalid pin falls through", "beta", nil, s("7.0.0"), "beta", "2.0.0-beta.1", false, false, true},
	}
	for _, c := range cases {
		res := r.Resolve("x", c.requested, c.assigned, c.pinned)
		got := ""
		if res.Release != nil {
			got = res.Release.Version
		}
		if res.Channel != c.channel || got != c.version || res.Pinned != c.pinned_ || res.Assigned != c.assigned_ || res.PinInvalid != c.pinInvalid {
			t.Errorf("%s: %+v (version %s)", c.name, res, got)
		}
	}
	// A yanked pin is invalid.
	d.YankRelease(ctx, actor, p, "0.9.0", "bad", false)
	r, _ = d.NewResolver(ctx, p)
	if res := r.Resolve("x", "", nil, s("0.9.0")); !res.PinInvalid || res.Release.Version != "1.1.0" {
		t.Errorf("yanked pin: %+v", res)
	}
}

func TestStagedRollout(t *testing.T) {
	d, ctx := testDB(t), context.Background()
	p, _ := d.CreateProduct(ctx, actor, "app", "App", "")
	publish(t, d, p, "1.0.0")
	publish(t, d, p, "1.1.0")
	d.SetChannelRelease(ctx, actor, p, "stable", "1.0.0", false, 0)
	if _, err := d.SetChannelRelease(ctx, actor, p, "stable", "1.1.0", false, 10); err != nil {
		t.Fatal(err)
	}
	r, _ := d.NewResolver(ctx, p)
	newer := 0
	for i := 0; i < 1000; i++ {
		id := fmt.Sprintf("i%d", i)
		res := r.Resolve(id, "", nil, nil)
		want := "1.0.0"
		if InRollout(id, "1.1.0", 10) {
			want = "1.1.0"
			newer++
		}
		if res.Release.Version != want || res.InRollout != (want == "1.1.0") {
			t.Fatalf("%s got %s", id, res.Release.Version)
		}
	}
	if newer < 50 || newer > 150 {
		t.Errorf("%d of 1000 in a 10%% rollout", newer)
	}
	if x := r.Anonymous("stable", false); x.Version != "1.0.0" {
		t.Errorf("anonymous during rollout: %s", x.Version)
	}
	if x := r.Anonymous("stable", true); x.Version != "1.1.0" {
		t.Errorf("anonymous follow-new: %s", x.Version)
	}
	if _, err := d.SetRollout(ctx, actor, p, "stable", 0); code(err) != "bad_percent" {
		t.Errorf("percent 0: %v", err)
	}
	d.SetRollout(ctx, actor, p, "stable", 100)
	r, _ = d.NewResolver(ctx, p)
	if x := r.Anonymous("stable", false); x.Version != "1.1.0" {
		t.Errorf("anonymous at 100%%: %s", x.Version)
	}
	if _, err := d.SetRollout(ctx, actor, p, "beta", 50); code(err) != "empty_channel" {
		t.Errorf("rollout on empty channel: %v", err)
	}
}

func TestInstalls(t *testing.T) {
	d, ctx := testDB(t), context.Background()
	p, _ := d.CreateProduct(ctx, actor, "app", "App", "")
	publish(t, d, p, "1.0.0")
	if _, err := d.TouchInstall(ctx, p, "i1", Contact{}, false); !errors.Is(err, ErrNotFound) {
		t.Errorf("no auto-register: %v", err)
	}
	in, err := d.TouchInstall(ctx, p, "i1", Contact{Requested: "beta", Version: "0.9.0", Platform: "any", Facts: map[string]string{"hw": "B"}, IP: "10.0.0.0"}, true)
	if err != nil || in.RequestedChannel != "beta" || in.Facts != `{"hw":"B"}` {
		t.Fatalf("%+v %v", in, err)
	}
	d.TouchInstall(ctx, p, "i1", Contact{Version: "0.9.0"}, true) // nothing new: no event
	d.ReportInstall(ctx, p, "i1", Report{Version: "1.0.0", Result: ResultOK, Detail: "fine"}, true)
	in, _ = d.Install(ctx, p.ID, "i1")
	if in.Version != "1.0.0" || in.LastResult != ResultOK || in.LastResultVersion != "1.0.0" {
		t.Errorf("after report %+v", in)
	}
	ev, _ := d.InstallEvents(ctx, in)
	if len(ev) != 2 || ev[0].Kind != EventReport || ev[1].Kind != EventCheckin {
		t.Errorf("events %d", len(ev))
	}
	for i := 0; i < 120; i++ {
		d.ReportInstall(ctx, p, "i1", Report{Version: "1.0.0", Result: ResultFailed}, true)
	}
	if ev, _ = d.InstallEvents(ctx, in); len(ev) != 100 {
		t.Errorf("history kept %d", len(ev))
	}
	pin := "1.0.0"
	if _, err := d.PatchInstall(ctx, actor, p, "i1", InstallPatch{PinnedVersion: &Set{Value: &pin}, Tags: &[]string{"lab", "lab", "a"}}); err != nil {
		t.Fatal(err)
	}
	in, _ = d.Install(ctx, p.ID, "i1")
	if *in.PinnedVersion != "1.0.0" || in.Tags != `["a","lab"]` {
		t.Errorf("patched %+v", in)
	}
	bad := "3.0.0"
	if _, err := d.PatchInstall(ctx, actor, p, "i1", InstallPatch{PinnedVersion: &Set{Value: &bad}}); code(err) != "unknown_version" {
		t.Errorf("bad pin: %v", err)
	}
	d.TouchInstall(ctx, p, "i2", Contact{Platform: "any"}, true)
	beta := "beta"
	n, err := d.BulkPatchInstalls(ctx, actor, p, []string{"i1", "i2", "nope"}, InstallPatch{AssignedChannel: &Set{Value: &beta}, PinnedVersion: &Set{}, RemoveTags: []string{"lab"}})
	if err != nil || n != 2 {
		t.Fatalf("bulk %d %v", n, err)
	}
	in, _ = d.Install(ctx, p.ID, "i1")
	if in.PinnedVersion != nil || *in.AssignedChannel != "beta" || in.Tags != `["a"]` {
		t.Errorf("bulk result %+v", in)
	}
	list, _, err := d.Installs(ctx, p, InstallFilter{Channel: "beta", Tag: "a"}, Page{})
	if err != nil || len(list) != 1 || list[0].InstallID != "i1" {
		t.Errorf("filtered %v %v", list, err)
	}
	list, _, _ = d.Installs(ctx, p, InstallFilter{Query: "I2"}, Page{})
	if len(list) != 1 {
		t.Errorf("query %v", list)
	}
	d.SetChannelRelease(ctx, actor, p, "beta", "1.0.0", false, 0)
	r, _ := d.NewResolver(ctx, p)
	c, err := d.CountInstalls(ctx, r)
	if err != nil || c.Total != 2 || c.ByChannel["beta"] != 2 || c.OnCurrent["beta"] != 1 || c.Seen24h != 2 {
		t.Errorf("counts %+v %v", c, err)
	}
	if err := d.DeleteInstall(ctx, actor, p, "i1"); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Install(ctx, p.ID, "i1"); !errors.Is(err, ErrNotFound) {
		t.Error("deleted install found")
	}
}
