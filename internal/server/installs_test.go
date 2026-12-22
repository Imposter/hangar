// SPDX-License-Identifier: MIT

package server

import (
	"fmt"
	"strings"
	"testing"

	"github.com/Imposter/hangar/internal/db"
)

func TestInstallFlow(t *testing.T) {
	e := newEnv(t, "")
	e.must(201, e.req("POST", "/api/v1/products", map[string]any{"slug": "thermo"}))
	for _, pl := range []string{"esp32s3", "esp32c3"} {
		e.must(201, e.req("POST", "/api/v1/products/thermo/platforms", map[string]any{"slug": pl}))
	}
	e.release("thermo", "1.0.0", map[string][]byte{"esp32s3": []byte("s3 v1"), "esp32c3": []byte("c3 v1")})
	e.release("thermo", "1.1.0", map[string][]byte{"esp32s3": []byte("s3 v1.1"), "esp32c3": []byte("c3 v1.1")})
	e.release("thermo", "2.0.0-beta.1", map[string][]byte{"esp32s3": []byte("s3 v2b")})
	e.must(200, e.req("PUT", "/api/v1/products/thermo/channels/stable/release", map[string]any{"version": "1.0.0"}))
	e.must(200, e.req("PUT", "/api/v1/products/thermo/channels/beta/release", map[string]any{"version": "2.0.0-beta.1"}))

	// Several installables and no "any": the platform is required.
	r := e.must(400, e.req("GET", "/v1/thermo/stable/manifest.json", nil))
	if m := r.json(t); m["error"] != "platform_required" || fmt.Sprint(m["platforms"]) != "[esp32c3 esp32s3]" {
		t.Errorf("platform_required: %s", r.body)
	}
	if m := e.must(404, e.req("GET", "/v1/thermo/beta/manifest.json?platform=esp32c3", nil)).json(t); m["error"] != "no_artifact" {
		t.Errorf("no_artifact: %v", m)
	}

	inst := "/v1/thermo/installs/aa:bb:cc:01/manifest.json"
	// First contact registers the install and records what it says.
	m := e.must(200, e.req("GET", inst+"?platform=esp32s3&current=0.9.0&req.hw=B", nil)).json(t)
	if m["version"] != "1.0.0" || m["install_channel"] != "stable" || m["channel"] != "stable" || m["pinned"] != nil {
		t.Errorf("install manifest %v", m)
	}
	// The requested channel; the stored platform is used when platform= is left out.
	r = e.must(200, e.req("GET", inst+"?channel=beta", nil))
	if m = r.json(t); m["version"] != "2.0.0-beta.1" || m["install_channel"] != "beta" || m["platform"] != "esp32s3" {
		t.Errorf("requested beta %v", m)
	}
	if !strings.Contains(r.h.Get("Cache-Control"), "no-cache") {
		t.Errorf("install cache-control %q", r.h.Get("Cache-Control"))
	}
	e.must(304, e.req("GET", inst+"?channel=beta", nil, "If-None-Match", r.h.Get("ETag")))
	e.must(204, e.req("GET", inst+"?channel=beta&current=2.0.0-beta.1", nil))
	e.must(400, e.req("GET", "/v1/thermo/installs/bad id/manifest.json", nil))

	// An admin assignment overrides the request.
	in := e.must(200, e.req("PATCH", "/api/v1/products/thermo/installs/aa:bb:cc:01", map[string]any{"assigned_channel": "stable", "name": "Kitchen", "tags": []string{"lab"}})).json(t)
	if in["effective_channel"] != "stable" || in["assigned"] != true || in["requested_channel"] != "beta" || fmt.Sprint(in["facts"]) != "map[hw:B]" {
		t.Errorf("assigned %v", in)
	}
	if m = e.must(200, e.req("GET", inst+"?channel=beta", nil)).json(t); m["install_channel"] != "stable" {
		t.Errorf("assignment ignored %v", m)
	}
	// A pin below what it runs: an intentional downgrade.
	e.must(400, e.req("PATCH", "/api/v1/products/thermo/installs/aa:bb:cc:01", map[string]any{"pinned_version": "9.9.9"}))
	e.must(200, e.req("PATCH", "/api/v1/products/thermo/installs/aa:bb:cc:01", map[string]any{"pinned_version": "1.0.0"}))
	m = e.must(200, e.req("GET", inst+"?current=1.1.0", nil)).json(t)
	if m["version"] != "1.0.0" || m["pinned"] != true || m["downgrade"] != true {
		t.Errorf("pinned downgrade %v", m)
	}
	e.must(204, e.req("GET", inst+"?current=1.0.0", nil))
	if m = e.must(200, e.req("GET", inst+"?current=0.5.0", nil)).json(t); m["downgrade"] != nil {
		t.Errorf("pin above current marked downgrade: %v", m)
	}
	// Clearing with null.
	in = e.must(200, e.req("PATCH", "/api/v1/products/thermo/installs/aa:bb:cc:01", map[string]any{"pinned_version": nil, "assigned_channel": nil})).json(t)
	if in["pinned_version"] != nil || in["assigned_channel"] != nil || in["effective_channel"] != "beta" || in["name"] != "Kitchen" {
		t.Errorf("cleared %v", in)
	}

	// Reports.
	e.must(400, e.req("POST", "/v1/thermo/installs/aa:bb:cc:01/report", map[string]any{"version": "2.0.0-beta.1", "result": "great"}))
	e.must(202, e.req("POST", "/v1/thermo/installs/aa:bb:cc:01/report", map[string]any{"version": "2.0.0-beta.1", "result": "ok", "detail": "booted", "platform": "esp32s3"}))
	in = e.must(200, e.req("GET", "/api/v1/products/thermo/installs/aa:bb:cc:01", nil)).json(t)
	hist := in["history"].([]any)
	if in["version"] != "2.0.0-beta.1" || in["last_result"] != "ok" || in["update_pending"] != false || hist[0].(map[string]any)["kind"] != "report" {
		t.Errorf("after report %v", in)
	}
	if ip, _ := in["last_ip"].(string); !strings.HasSuffix(ip, "/24") {
		t.Errorf("stored IP %q not truncated", ip)
	}

	// A staged rollout on stable: installs outside it keep 1.0.0.
	e.must(200, e.req("PUT", "/api/v1/products/thermo/channels/stable/release", map[string]any{"version": "1.1.0", "rollout_percent": 10}))
	in10, out10 := 0, 0
	for i := 0; i < 60; i++ {
		id := fmt.Sprintf("dev-%d", i)
		m := e.must(200, e.req("GET", "/v1/thermo/installs/"+id+"/manifest.json?platform=esp32c3", nil)).json(t)
		want := "1.0.0"
		if db.InRollout(id, "1.1.0", 10) {
			want, in10 = "1.1.0", in10+1
		} else {
			out10++
		}
		if m["version"] != want {
			t.Fatalf("%s got %v, want %s", id, m["version"], want)
		}
	}
	if out10 == 0 {
		t.Error("everyone is in a 10% rollout")
	}
	// Anonymous clients stay on the previous release until 100 %.
	if m = e.must(200, e.req("GET", "/v1/thermo/stable/manifest.json?platform=esp32c3", nil)).json(t); m["version"] != "1.0.0" {
		t.Errorf("anonymous during rollout %v", m["version"])
	}
	ch := e.must(200, e.req("PATCH", "/api/v1/products/thermo/channels/stable/rollout", map[string]any{"percent": 100})).json(t)
	if ch["rollout_percent"] != 100.0 || ch["previous_version"] != nil || ch["current"].(map[string]any)["version"] != "1.1.0" {
		t.Errorf("rollout channel %v", ch)
	}
	e.must(400, e.req("PATCH", "/api/v1/products/thermo/channels/stable/rollout", map[string]any{"percent": 0}))
	if m = e.must(200, e.req("GET", "/v1/thermo/stable/manifest.json?platform=esp32c3", nil)).json(t); m["version"] != "1.1.0" {
		t.Errorf("anonymous at 100%% %v", m["version"])
	}

	// Lists, filters, bulk, counts.
	page1 := e.must(200, e.req("GET", "/api/v1/products/thermo/installs?limit=10", nil)).json(t)
	if len(page1["items"].([]any)) != 10 || page1["next_cursor"] == nil {
		t.Errorf("install page %v", page1["next_cursor"])
	}
	beta := e.must(200, e.req("GET", "/api/v1/products/thermo/installs?channel=beta&seen_within=1d", nil)).json(t)["items"].([]any)
	if len(beta) != 1 {
		t.Errorf("beta filter: %d", len(beta))
	}
	e.must(400, e.req("GET", "/api/v1/products/thermo/installs?seen_within=soon", nil))
	b := e.must(200, e.req("POST", "/api/v1/products/thermo/installs/bulk", map[string]any{"ids": []string{"dev-1", "dev-2", "nope"}, "set": map[string]any{"assigned_channel": "beta", "add_tags": []string{"canary"}}})).json(t)
	if b["updated"] != 2.0 {
		t.Errorf("bulk %v", b)
	}
	tagged := e.must(200, e.req("GET", "/api/v1/products/thermo/installs?tag=canary", nil)).json(t)["items"].([]any)
	if len(tagged) != 2 {
		t.Errorf("tag filter %d", len(tagged))
	}
	p := e.must(200, e.req("GET", "/api/v1/products/thermo", nil)).json(t)
	st := p["stats"].(map[string]any)
	if st["total"] != 61.0 || st["by_channel"].(map[string]any)["beta"] != 3.0 || st["by_platform"].(map[string]any)["esp32c3"] != 60.0 {
		t.Errorf("stats %v", st)
	}
	e.must(204, e.req("DELETE", "/api/v1/products/thermo/installs/dev-1", nil))
	e.must(404, e.req("GET", "/api/v1/products/thermo/installs/dev-1", nil))

	// An install key.
	key := e.must(201, e.req("POST", "/api/v1/products/thermo/install-key", nil)).json(t)["key"].(string)
	e.must(401, e.req("GET", inst, nil))
	e.must(401, e.req("GET", inst, nil, "X-Hangar-Install-Key", "wrong"))
	e.must(401, e.req("POST", "/v1/thermo/installs/aa:bb:cc:01/report", map[string]any{"result": "ok"}))
	e.must(200, e.req("GET", inst, nil, "X-Hangar-Install-Key", key))
	if p := e.must(200, e.req("GET", "/api/v1/products/thermo", nil)).json(t); p["install_key"] != true {
		t.Error("install_key flag")
	}
	e.must(204, e.req("DELETE", "/api/v1/products/thermo/install-key", nil))
	e.must(200, e.req("GET", inst, nil))

	// Without auto-register, unknown installs get the plain channel manifest and aren't stored.
	e.must(200, e.req("PATCH", "/api/v1/products/thermo", map[string]any{"auto_register": false}))
	if m = e.must(200, e.req("GET", "/v1/thermo/installs/stranger/manifest.json?platform=esp32s3&channel=beta", nil)).json(t); m["version"] != "2.0.0-beta.1" || m["install_channel"] != nil {
		t.Errorf("unregistered %v", m)
	}
	e.must(404, e.req("GET", "/api/v1/products/thermo/installs/stranger", nil))
	if r := e.must(202, e.req("POST", "/v1/thermo/installs/stranger/report", map[string]any{"result": "failed"})); r.json(t)["stored"] != false {
		t.Errorf("unregistered report %s", r.body)
	}

	// Every change is audited.
	a := e.must(200, e.req("GET", "/api/v1/audit?action=install.", nil)).json(t)["items"].([]any)
	if len(a) < 5 {
		t.Errorf("install audit entries: %d", len(a))
	}
}
