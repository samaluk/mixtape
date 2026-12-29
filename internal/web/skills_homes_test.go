package web_test

import (
	"encoding/json"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/n0mahd/mixtape/internal/core/catalog"
	"github.com/n0mahd/mixtape/internal/core/kernel"
	"github.com/n0mahd/mixtape/internal/hubapi"
)

func TestWebAndDesktopSkillHomesUI(t *testing.T) {
	env := newTestHub(t)
	env.enrolAndSignIn()

	// Create a global skill via Web Hub.
	r, body := env.postForm("/skills/new", url.Values{
		"name":    {"demo"},
		"scope":   {"global"},
		"content": {"---\nname: demo\ndescription: Demo skill.\n---\n\nDemo body.\n"},
	})
	if r.StatusCode != http.StatusOK && r.StatusCode != http.StatusSeeOther {
		t.Fatalf("create skill: status=%d body=%s", r.StatusCode, body)
	}

	// Register a paired client reporting a named "work" home for Claude Code and Codex.
	paired, err := env.state.Writer.Clients.Pair("laptop", "dev", "")
	if err != nil {
		t.Fatalf("pair client: %v", err)
	}
	rep := catalog.Report{
		At: 100,
		Homes: []catalog.ReportedHome{
			{Name: "work", Harness: kernel.HarnessClaudeCode},
			{Name: "work", Harness: kernel.HarnessCodex},
		},
	}
	if _, recErr := env.state.Writer.Clients.Record(paired.ID, &rep, hubapi.ClientBuild{}); recErr != nil {
		t.Fatalf("record report: %v", recErr)
	}

	// 1. Web Hub skill detail shows the Agent homes accordion with default + work.
	r, body = env.do(http.MethodGet, "/skills/private/demo", nil, nil)
	if r.StatusCode != http.StatusOK || !strings.Contains(body, `id="homes-slot"`) || !strings.Contains(body, "Agent homes") || !strings.Contains(body, ">work<") {
		t.Fatalf("GET /skills/private/demo missing homes controls: status=%d", r.StatusCode)
	}

	// 2. Toggle "work" off via Web Hub POST /skills/private/demo/homes.
	r, body = env.postForm("/skills/private/demo/homes", url.Values{
		"agent_home": {"work"},
		"on":         {"false"},
	})
	if r.StatusCode != http.StatusOK {
		t.Fatalf("POST /skills/private/demo/homes: status=%d body=%s", r.StatusCode, body)
	}

	// Verify mixtape/homes.toml holds the exclusion and mixtape/placements.toml does NOT hold homes-off.
	homesBytes, err := os.ReadFile(filepath.Join(env.state.Sources.Knowledge, catalog.HomesFile)) // #nosec G304 -- test temp path
	if err != nil || !strings.Contains(string(homesBytes), `off = ["work"]`) {
		t.Fatalf("expected work off in homes.toml, err=%v body=%s", err, homesBytes)
	}
	if pBytes, pErr := os.ReadFile(filepath.Join(env.state.Sources.Knowledge, catalog.PlacementsFile)); pErr == nil && strings.Contains(string(pBytes), "homes-off") { // #nosec G304 -- test temp path
		t.Fatalf("placements.toml should stay backward compatible (no homes-off):\n%s", pBytes)
	}

	// 3. Desktop /api/ui/screen exposes the skill-homes aside section with reset button.
	r, screenBody := env.do(http.MethodGet, "/api/ui/screen?path=/skills/private/demo", nil, nil)
	if r.StatusCode != http.StatusOK || !strings.Contains(screenBody, `"id":"skill-homes"`) || !strings.Contains(screenBody, `"Use in all homes"`) {
		t.Fatalf("GET /api/ui/screen skill-homes: status=%d body=%s", r.StatusCode, screenBody)
	}

	// 4. Desktop /api/ui/action resets homes back to all-on and removes mixtape/homes.toml.
	payload, mErr := json.Marshal(map[string]any{
		"action": "skill_homes",
		"target": "private/demo",
		"payload": map[string]any{
			"home":  "private",
			"name":  "demo",
			"reset": true,
		},
	})
	if mErr != nil {
		t.Fatalf("marshal payload: %v", mErr)
	}
	actCode, _, actBody := env.doUIRequest(http.MethodPost, "/api/ui/action", string(payload), true, true)
	if actCode != http.StatusOK {
		t.Fatalf("POST /api/ui/action skill_homes reset: status=%d body=%s", actCode, actBody)
	}
	if _, stErr := os.Stat(filepath.Join(env.state.Sources.Knowledge, catalog.HomesFile)); !os.IsNotExist(stErr) {
		t.Fatalf("expected homes.toml removed after reset, got %v", stErr)
	}
}
