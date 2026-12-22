// SPDX-License-Identifier: MIT

package db

import (
	"context"
	"fmt"
	"testing"
)

// state is what a channel serves: the base (installs outside the rollout and anonymous
// clients), the rolling release and its percent.
func state(t *testing.T, d *DB, p *Product, slug string) string {
	t.Helper()
	r, err := d.NewResolver(context.Background(), p)
	if err != nil {
		t.Fatal(err)
	}
	c := r.Channels[slug]
	v := func(id *uint) string {
		if x := r.published(id); x != nil {
			return x.Version
		}
		return "-"
	}
	s := "base=" + v(c.Base())
	if c.Rolling() != nil {
		s += fmt.Sprintf(" rolling=%s@%d", v(c.Rolling()), c.RolloutPercent)
	}
	// Every install gets the base or the rolling release; nobody gets anything else.
	for i := 0; i < 200; i++ {
		id := fmt.Sprintf("i-%d", i)
		got := r.Resolve(id, slug, nil, nil).Release
		gv := "-"
		if got != nil {
			gv = got.Version
		}
		want := v(c.Base())
		if c.Rolling() != nil && InRollout(id, v(c.Rolling()), c.RolloutPercent) {
			want = v(c.Rolling())
		}
		if gv != want {
			t.Fatalf("%s: %s got %s, want %s", s, id, gv, want)
		}
	}
	if a := r.Anonymous(slug, false); (a == nil && v(c.Base()) != "-") || (a != nil && a.Version != v(c.Base())) {
		t.Fatalf("%s: anonymous got %v", s, a)
	}
	return s
}

func set(t *testing.T, d *DB, p *Product, v string, pct int, down bool) {
	t.Helper()
	if _, err := d.SetChannelRelease(context.Background(), actor, p, "stable", v, down, pct); err != nil {
		t.Fatalf("set %s@%d: %v", v, pct, err)
	}
}

func newProduct(t *testing.T, versions ...string) (*DB, *Product) {
	d := testDB(t)
	p, err := d.CreateProduct(context.Background(), actor, "app", "App", "")
	if err != nil {
		t.Fatal(err)
	}
	for _, v := range versions {
		publish(t, d, p, v)
	}
	return d, p
}

func expect(t *testing.T, d *DB, p *Product, want string) {
	t.Helper()
	if got := state(t, d, p, "stable"); got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

// Review I1: a new release put on mid-rollout replaces the rolling one; the base stays.
func TestRolloutReplacesRolling(t *testing.T) {
	d, p := newProduct(t, "1.0.0", "2.0.0", "3.0.0")
	set(t, d, p, "1.0.0", 100, false)
	set(t, d, p, "2.0.0", 10, false)
	expect(t, d, p, "base=1.0.0 rolling=2.0.0@10")
	set(t, d, p, "3.0.0", 10, false)
	expect(t, d, p, "base=1.0.0 rolling=3.0.0@10")
	set(t, d, p, "3.0.0", 50, false)
	expect(t, d, p, "base=1.0.0 rolling=3.0.0@50")
	// Back to the base ends the rollout.
	set(t, d, p, "1.0.0", 10, true)
	expect(t, d, p, "base=1.0.0")
	// Reaching 100 % makes the release the base; it can't be staged back down.
	set(t, d, p, "3.0.0", 20, false)
	if _, err := d.SetRollout(context.Background(), actor, p, "stable", 100); err != nil {
		t.Fatal(err)
	}
	expect(t, d, p, "base=3.0.0")
	if _, err := d.SetRollout(context.Background(), actor, p, "stable", 50); code(err) != "fully_rolled_out" {
		t.Errorf("lowering a base: %v", err)
	}
}

// Review I2, first case: yanking the rolling release gives everyone the base, never a
// release that was only ever partly rolled out.
func TestYankRolling(t *testing.T) {
	d, p := newProduct(t, "1.0.0", "2.0.0", "3.0.0")
	set(t, d, p, "1.0.0", 100, false)
	set(t, d, p, "2.0.0", 10, false)
	set(t, d, p, "3.0.0", 10, false)
	if _, err := d.YankRelease(context.Background(), actor, p, "3.0.0", "bad", false); err != nil {
		t.Fatal(err)
	}
	expect(t, d, p, "base=1.0.0")
}

// Review I2, second case: yanking the base under a rollout.
func TestYankBaseUnderRollout(t *testing.T) {
	ctx := context.Background()
	// An earlier base exists: it becomes the base again; the rollout goes on.
	d, p := newProduct(t, "0.9.0", "1.0.0", "2.0.0")
	set(t, d, p, "0.9.0", 100, false)
	set(t, d, p, "1.0.0", 100, false)
	set(t, d, p, "2.0.0", 10, false)
	if _, err := d.YankRelease(ctx, actor, p, "1.0.0", "bad", false); err != nil {
		t.Fatal(err)
	}
	expect(t, d, p, "base=0.9.0 rolling=2.0.0@10")

	// No earlier base: refused, and nothing changes...
	d, p = newProduct(t, "1.0.0", "2.0.0")
	set(t, d, p, "1.0.0", 100, false)
	set(t, d, p, "2.0.0", 10, false)
	if _, err := d.YankRelease(ctx, actor, p, "1.0.0", "bad", false); code(err) != "rollout_needs_base" {
		t.Fatalf("yank of the only base: %v", err)
	}
	if r, _ := d.Release(ctx, p.ID, "1.0.0"); r.State != StatePublished {
		t.Error("a refused yank still yanked")
	}
	expect(t, d, p, "base=1.0.0 rolling=2.0.0@10")
	// ...unless the publisher promotes the rolling release.
	if _, err := d.YankRelease(ctx, actor, p, "1.0.0", "bad", true); err != nil {
		t.Fatal(err)
	}
	expect(t, d, p, "base=2.0.0")
}

// With nothing rolling, a yanked base falls back to the most recent earlier base, not
// the highest version ever on the channel.
func TestYankFallsBackToPreviousBase(t *testing.T) {
	d, p := newProduct(t, "1.0.0", "1.5.0", "1.6.0", "2.0.0")
	set(t, d, p, "1.0.0", 100, false)
	set(t, d, p, "2.0.0", 100, false)
	set(t, d, p, "1.5.0", 100, true) // rolled back from 2.0.0
	set(t, d, p, "1.6.0", 30, false) // never reached 100 %
	set(t, d, p, "1.6.0", 100, false)
	if _, err := d.YankRelease(context.Background(), actor, p, "1.6.0", "bad", false); err != nil {
		t.Fatal(err)
	}
	expect(t, d, p, "base=1.5.0")
	if _, err := d.YankRelease(context.Background(), actor, p, "1.5.0", "bad", false); err != nil {
		t.Fatal(err)
	}
	expect(t, d, p, "base=2.0.0")
}
