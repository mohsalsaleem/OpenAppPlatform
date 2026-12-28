package main

import (
	"encoding/json"
	"net/http"
	"os"
	"testing"
	"time"

	"github.com/mohsalsaleem/OpenAppPlatform/internal/core/host"
)

// Exercise the published baseline and candidate against the same Git state,
// journal, volumes and running Caddy, entirely inside a disposable host.
func TestLifecycleUpgrade(t *testing.T) {
	if os.Getenv("OAP_TEST_DOCKER") != "1" {
		t.Skip("needs Docker; set OAP_TEST_DOCKER=1")
	}
	const baseline = "ghcr.io/mohsalsaleem/oapd:v0.2.0@sha256:ed76b68ec5f6fd6a3d68178540c5a5645eeafa77bccc41ff6f6e844420d88544"
	h := journeyStartingWith(t, baseline)
	buildFixture(t, h)
	change := func(app, kind string, args map[string]any) {
		t.Helper()
		status, _, events := mcpChange(t, h, map[string]any{"application": app, kind: args})
		if status != "OUTCOME_STATUS_ACHIEVED" {
			t.Fatal(status, events)
		}
	}
	create := func(name string, notes bool) {
		t.Helper()
		app := journeyApp(name, h.domain(name), 1)
		components := app["components"].(map[string]any)
		for _, k := range []string{"api", "worker", "kv"} {
			delete(components, k)
		}
		routes := app["ingress"].(map[string]any)["routes"].(map[string]any)
		delete(routes, "/api")
		if !notes {
			delete(routes, "/notes")
			delete(components, "notes")
		}
		for _, k := range []string{"api_version", "kind", "name"} {
			delete(app, k)
		}
		change(name, "spec_patch", map[string]any{"merge_patch": app})
		h.serving(t, h.domain(name), "journey web v1 "+name)
	}
	boots := func(want int) {
		t.Helper()
		res, err := (&http.Client{Timeout: 5 * time.Second}).Do(h.request(h.domain("target"), "/notes"))
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		var data struct{ Boots int }
		if err := json.NewDecoder(res.Body).Decode(&data); err != nil || data.Boots != want {
			t.Fatalf("boots %d want %d: %v", data.Boots, want, err)
		}
	}
	create("neighbor", false)
	create("target", true)
	boots(1)
	t.Log("v0.2.0 served both apps")
	p := h.probe(h.domain("neighbor"), "/")
	defer func() {
		p.end()
		t.Log(p.String())
		if p.requests < 1 || p.failures != 0 {
			t.Error("neighbor interrupted")
		}
	}()
	script, err := (host.Install{ID: h.install, Oapd: "oapd:journey-test", Caddy: host.CaddyImage}).Script()
	if err != nil {
		t.Fatal(err)
	}
	if out, err := h.sh(script); err != nil {
		t.Fatal(out, err)
	}
	boots(1)
	check := func(app string) {
		result := mcpCall(t, h, "explain", map[string]any{"application": app}, false)
		if gaps, ok := result["gaps"].([]any); ok && len(gaps) > 0 {
			t.Fatal(result)
		}
	}
	check("target")
	check("neighbor")
	change("target", "scale", map[string]any{"component": "notes", "instances": 0})
	check("target")
	change("target", "scale", map[string]any{"component": "notes", "instances": 1})
	boots(2)
	change("target", "remove", map[string]any{})
	check("neighbor")
	create("target", true)
	boots(3)
	change("target", "remove", map[string]any{"delete_volumes": []string{"notes/data"}})
	create("target", true)
	boots(1)
	check("neighbor")
}
