// SPDX-License-Identifier: MIT

package db

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// Open opens a fresh test database: PostgreSQL when HANGAR_TEST_POSTGRES_DSN is set (the
// schema is dropped first), else a SQLite file in a temporary directory.
func testDB(t *testing.T) *DB {
	t.Helper()
	if dsn := os.Getenv("HANGAR_TEST_POSTGRES_DSN"); dsn != "" {
		d, err := Open("postgres", dsn, false)
		if err != nil {
			t.Fatal(err)
		}
		if err := d.g.Exec("DROP SCHEMA public CASCADE; CREATE SCHEMA public").Error; err != nil {
			t.Fatal(err)
		}
		if err := d.Migrate(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { d.Close() })
		return d
	}
	d, err := Open("sqlite", filepath.Join(t.TempDir(), "test.db"), true)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	return d
}

var actor = Actor{Sub: "u1", Name: "User One"}

func publish(t *testing.T, d *DB, p *Product, version string) *Release {
	t.Helper()
	ctx := context.Background()
	if _, err := d.CreateRelease(ctx, actor, p, version, "notes for "+version, nil); err != nil {
		t.Fatal(err)
	}
	if _, _, err := d.PutArtifact(ctx, actor, p, version, &Artifact{Name: "firmware.bin", Platform: "any", Role: RoleInstallable, Size: 3, SHA256: "aa" + version, ContentType: "application/octet-stream", Key: "artifacts/" + version}); err != nil {
		t.Fatal(err)
	}
	r, err := d.PublishRelease(ctx, actor, p, version)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func current(t *testing.T, d *DB, p *Product, slug string) string {
	t.Helper()
	c, err := d.Channel(context.Background(), p.ID, slug)
	if err != nil {
		t.Fatal(err)
	}
	if c.ReleaseID == nil {
		return ""
	}
	rels, _ := d.ReleasesByID(context.Background(), []uint{*c.ReleaseID})
	return rels[*c.ReleaseID].Version
}

func code(err error) string {
	var c *Conflict
	if errors.As(err, &c) {
		return c.Code
	}
	var i *Invalid
	if errors.As(err, &i) {
		return i.Code
	}
	if err != nil {
		return err.Error()
	}
	return ""
}

func TestProductChannels(t *testing.T) {
	d, ctx := testDB(t), context.Background()
	p, err := d.CreateProduct(ctx, actor, "meter", "Meter", "")
	if err != nil {
		t.Fatal(err)
	}
	chans, _ := d.Channels(ctx, p.ID)
	if len(chans) != 2 || chans[0].Slug != "stable" || chans[1].Slug != "beta" {
		t.Fatalf("channels %+v", chans)
	}
	if _, err := d.CreateProduct(ctx, actor, "meter", "Meter", ""); code(err) != "exists" {
		t.Errorf("duplicate product: %v", err)
	}
	if _, err := d.CreateProduct(ctx, actor, "keys", "", ""); code(err) != "reserved_slug" {
		t.Errorf("reserved: %v", err)
	}
	if _, err := d.CreateChannel(ctx, actor, p, "releases", ""); code(err) != "reserved_slug" {
		t.Errorf("reserved channel: %v", err)
	}
	publish(t, d, p, "1.0.0")
	if _, err := d.SetChannelRelease(ctx, actor, p, "beta", "1.0.0", false, 0); err != nil {
		t.Fatal(err)
	}
	if err := d.DeleteChannel(ctx, actor, p, "beta"); code(err) != "not_empty" {
		t.Errorf("delete non-empty channel: %v", err)
	}
	if _, err := d.DeleteProduct(ctx, actor, "meter"); code(err) != "has_releases" {
		t.Errorf("delete product with releases: %v", err)
	}
	entries, _, err := d.Audit(ctx, AuditFilter{Action: "release."}, Page{})
	if err != nil || len(entries) != 2 { // create, publish
		t.Errorf("audit %d %v", len(entries), err)
	}
}

func TestDraftRules(t *testing.T) {
	d, ctx := testDB(t), context.Background()
	p, _ := d.CreateProduct(ctx, actor, "meter", "Meter", "")
	if _, err := d.CreateRelease(ctx, actor, p, "v1", "", nil); code(err) != "bad_version" {
		t.Errorf("bad version: %v", err)
	}
	if _, err := d.CreateRelease(ctx, actor, p, "1.0.0+a", "", nil); err != nil {
		t.Fatal(err)
	}
	if _, err := d.CreateRelease(ctx, actor, p, "1.0.0+b", "", nil); code(err) != "exists" {
		t.Errorf("same version, other build: %v", err)
	}
	if _, err := d.CreateRelease(ctx, actor, p, "1.0.1", "", map[string]string{"bad key": "x"}); code(err) != "bad_requires" {
		t.Errorf("bad requires: %v", err)
	}
	if r, err := d.Release(ctx, p.ID, "1.0.0"); err != nil || r.Version != "1.0.0+a" {
		t.Errorf("lookup without build: %v %v", r, err)
	}
	if _, err := d.PublishRelease(ctx, actor, p, "1.0.0"); code(err) != "no_installable" {
		t.Errorf("publish without installable: %v", err)
	}
	art := func(name, platform, role, key string) *Artifact {
		return &Artifact{Name: name, Platform: platform, Role: role, Size: 1, SHA256: key, ContentType: "x", Key: key}
	}
	if _, _, err := d.PutArtifact(ctx, actor, p, "1.0.0", art("a.bin", "esp32", RoleInstallable, "k0")); code(err) != "unknown_platform" {
		t.Errorf("unknown platform: %v", err)
	}
	if _, err := d.CreatePlatform(ctx, actor, p, "esp32", "ESP32"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := d.PutArtifact(ctx, actor, p, "1.0.0", art("a.bin", "any", RoleInstallable, "k1")); err != nil {
		t.Fatal(err)
	}
	if _, _, err := d.PutArtifact(ctx, actor, p, "1.0.0", art("b.bin", "any", RoleInstallable, "k2")); code(err) != "platform_taken" {
		t.Errorf("second installable for a platform: %v", err)
	}
	d.PutArtifact(ctx, actor, p, "1.0.0", art("b.bin", "esp32", RoleInstallable, "k2"))
	replaced, orphans, err := d.PutArtifact(ctx, actor, p, "1.0.0", art("b.bin", "esp32", RoleExtra, "k3"))
	if err != nil || !replaced || len(orphans) != 1 || orphans[0] != "k2" {
		t.Errorf("replace: %v %v %v", replaced, orphans, err)
	}
	if err := d.DeletePlatform(ctx, actor, p, "esp32"); code(err) != "in_use" {
		t.Errorf("delete used platform: %v", err)
	}
	if _, err := d.PublishRelease(ctx, actor, p, "1.0.0"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := d.PutArtifact(ctx, actor, p, "1.0.0", art("c.bin", "any", RoleExtra, "k4")); code(err) != "not_draft" {
		t.Errorf("put on published: %v", err)
	}
	req := map[string]string{"hw": ">=B"}
	if _, err := d.UpdateRelease(ctx, actor, p, "1.0.0", nil, &req); code(err) != "not_draft" {
		t.Errorf("requires on published: %v", err)
	}
	notes := "new notes"
	if r, err := d.UpdateRelease(ctx, actor, p, "1.0.0", &notes, nil); err != nil || r.Notes != notes {
		t.Errorf("notes on published: %v", err)
	}
	if _, err := d.DeleteRelease(ctx, actor, p, "1.0.0"); code(err) != "not_draft" {
		t.Errorf("delete published: %v", err)
	}
	if a, err := d.PublicArtifact(ctx, "k1", "a.bin"); err != nil || a.Key != "k1" {
		t.Errorf("public artifact: %v", err)
	}
	if _, err := d.PublicArtifact(ctx, "k1", "other.bin"); !errors.Is(err, ErrNotFound) {
		t.Errorf("wrong name: %v", err)
	}
}

func TestDowngradeGuard(t *testing.T) {
	d, ctx := testDB(t), context.Background()
	p, _ := d.CreateProduct(ctx, actor, "meter", "Meter", "")
	publish(t, d, p, "1.0.0")
	publish(t, d, p, "1.1.0")
	if _, err := d.SetChannelRelease(ctx, actor, p, "stable", "1.1.0", false, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := d.SetChannelRelease(ctx, actor, p, "stable", "1.0.0", false, 0); code(err) != "downgrade" {
		t.Fatalf("downgrade allowed: %v", err)
	}
	if current(t, d, p, "stable") != "1.1.0" {
		t.Fatal("refused downgrade changed the channel")
	}
	if _, err := d.SetChannelRelease(ctx, actor, p, "stable", "1.0.0", true, 0); err != nil {
		t.Fatal(err)
	}
	if current(t, d, p, "stable") != "1.0.0" {
		t.Fatal("allowed downgrade didn't happen")
	}
	if _, err := d.SetChannelRelease(ctx, actor, p, "stable", "9.9.9", false, 0); code(err) != "unknown_version" {
		t.Errorf("unknown version: %v", err)
	}
	d.CreateRelease(ctx, actor, p, "2.0.0", "", nil)
	if _, err := d.SetChannelRelease(ctx, actor, p, "stable", "2.0.0", false, 0); code(err) != "not_published" {
		t.Errorf("draft on channel: %v", err)
	}
	c, _ := d.Channel(ctx, p.ID, "stable")
	h, _, err := d.ChannelHistory(ctx, c, Page{})
	if err != nil || len(h) != 2 || h[0].Version != "1.0.0" || h[0].PreviousVersion != "1.1.0" || h[1].Version != "1.1.0" {
		t.Errorf("history %+v %v", h, err)
	}
	// Setting the current release again records nothing.
	d.SetChannelRelease(ctx, actor, p, "stable", "1.0.0", false, 0)
	h, _, _ = d.ChannelHistory(ctx, c, Page{})
	if len(h) != 2 {
		t.Errorf("no-op set recorded: %d", len(h))
	}
}

func TestYankFallback(t *testing.T) {
	d, ctx := testDB(t), context.Background()
	p, _ := d.CreateProduct(ctx, actor, "meter", "Meter", "")
	for _, v := range []string{"1.0.0", "1.1.0", "1.2.0", "2.0.0"} {
		publish(t, d, p, v)
	}
	// stable: 1.0.0 -> 1.2.0 -> 1.1.0 (deliberate downgrade) -> 2.0.0. beta: only 2.0.0.
	for _, step := range []struct {
		ch, v string
		down  bool
	}{{"stable", "1.0.0", false}, {"stable", "1.2.0", false}, {"stable", "1.1.0", true}, {"stable", "2.0.0", false}, {"beta", "2.0.0", false}} {
		if _, err := d.SetChannelRelease(ctx, actor, p, step.ch, step.v, step.down, 0); err != nil {
			t.Fatal(err)
		}
	}
	// 1.2.0 is yanked first: it isn't current anywhere, so nothing moves.
	if _, err := d.YankRelease(ctx, actor, p, "1.2.0", "bad sensor driver", false); err != nil {
		t.Fatal(err)
	}
	if current(t, d, p, "stable") != "2.0.0" {
		t.Fatal("yank of a non-current release moved the channel")
	}
	r, err := d.YankRelease(ctx, actor, p, "2.0.0", "bricks devices", false)
	if err != nil || r.State != StateYanked || r.YankReason != "bricks devices" {
		t.Fatalf("yank: %v %+v", err, r)
	}
	// stable falls back to the highest still-published release it ever had (1.1.0, since
	// 1.2.0 is yanked); beta had nothing else and is emptied.
	if v := current(t, d, p, "stable"); v != "1.1.0" {
		t.Errorf("stable fell back to %q", v)
	}
	if v := current(t, d, p, "beta"); v != "" {
		t.Errorf("beta fell back to %q", v)
	}
	b, _ := d.Channel(ctx, p.ID, "beta")
	h, _, _ := d.ChannelHistory(ctx, b, Page{})
	if len(h) != 2 || h[0].Kind != PubCleared || h[0].PreviousVersion != "2.0.0" {
		t.Errorf("beta history %+v", h)
	}
	if _, err := d.YankRelease(ctx, actor, p, "2.0.0", "again", false); code(err) != "already_yanked" {
		t.Errorf("double yank: %v", err)
	}
	if _, err := d.SetChannelRelease(ctx, actor, p, "beta", "2.0.0", false, 0); code(err) != "not_published" {
		t.Errorf("yanked on channel: %v", err)
	}
	if _, err := d.PublicArtifact(ctx, "aa2.0.0", "firmware.bin"); !errors.Is(err, ErrGone) {
		t.Errorf("yanked artifact: %v", err)
	}
	pub, _ := d.PublishedReleases(ctx, p.ID)
	if len(pub) != 2 || pub[0].Version != "1.1.0" || pub[1].Version != "1.0.0" {
		t.Errorf("published %v", pub)
	}
}

func TestPaging(t *testing.T) {
	d, ctx := testDB(t), context.Background()
	p, _ := d.CreateProduct(ctx, actor, "meter", "Meter", "")
	for _, v := range []string{"1.0.0", "1.0.1", "1.0.2", "1.0.3", "1.0.4"} {
		d.CreateRelease(ctx, actor, p, v, "", nil)
	}
	var got []string
	cur := uint(0)
	for {
		rows, next, err := d.Releases(ctx, p.ID, "", Page{Limit: 2, Cursor: cur})
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range rows {
			got = append(got, r.Version)
		}
		if next == 0 {
			break
		}
		cur = next
	}
	if len(got) != 5 || got[0] != "1.0.4" || got[4] != "1.0.0" {
		t.Errorf("pages %v", got)
	}
}

func TestSessions(t *testing.T) {
	d, ctx := testDB(t), context.Background()
	id, err := d.CreateSession(ctx, &Session{Sub: "s", Name: "N"}, 3600e9, []string{"a"})
	if err != nil {
		t.Fatal(err)
	}
	s, err := d.SessionByID(ctx, id)
	if err != nil || s.Sub != "s" || SessionRoles(s)[0] != "a" || s.CSRF == "" {
		t.Fatalf("%+v %v", s, err)
	}
	d.DeleteSession(ctx, id)
	if _, err := d.SessionByID(ctx, id); !errors.Is(err, ErrNotFound) {
		t.Error("deleted session found")
	}
	st, _ := d.CreateLoginState(ctx, "v", "n", "/x", 600e9)
	if ls, err := d.TakeLoginState(ctx, st); err != nil || ls.ReturnTo != "/x" {
		t.Fatal(err)
	}
	if _, err := d.TakeLoginState(ctx, st); !errors.Is(err, ErrNotFound) {
		t.Error("login state reused")
	}
}
