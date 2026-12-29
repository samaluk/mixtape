package hubapi

import (
	"bytes"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/n0mahd/mixtape/internal/core/catalog"
)

func TestAdminSkillHomes(t *testing.T) {
	th := newTestHub(t, Access{Mode: AccessModePasskeyOnly})
	call := func(method, path, body string) (int, string) {
		req := newReq(method, path, bytes.NewReader([]byte(body)))
		req.Header.Set("Authorization", "Bearer "+th.cliToken)
		req.Header.Set("Content-Type", "application/json")
		rec := th.do(req)
		return rec.Code, rec.Body.String()
	}
	const skill = "/api/admin/skills/private/demo"
	if code, body := call(http.MethodPut, skill, `{"content":"---\nname: demo\ndescription: Demo.\n---\n\nDemo.\n"}`); code != http.StatusOK {
		t.Fatalf("PUT skill: %d %s", code, body)
	}
	for _, step := range []struct{ body, want string }{
		{`{"home":"work","on":false}`, `"homes_off":["work"]`},
		{`{"home":"default","on":false}`, `"homes_off":["default","work"]`},
		{`{"home":"work","on":true}`, `"homes_off":["default"]`},
		{`{"reset":true}`, `"homes_off":[]`},
	} {
		if code, body := call(http.MethodPost, skill+"/homes", step.body); code != http.StatusOK {
			t.Fatalf("POST %s: %d %s", step.body, code, body)
		}
		if code, body := call(http.MethodGet, skill+"/homes", ""); code != http.StatusOK || !strings.Contains(body, step.want) {
			t.Fatalf("after %s: %d %s, want %s", step.body, code, body, step.want)
		}
	}
	if _, err := os.Stat(filepath.Join(th.knowledge, catalog.HomesFile)); !os.IsNotExist(err) {
		t.Fatalf("reset left %s behind: %v", catalog.HomesFile, err)
	}
	if b, err := os.ReadFile(filepath.Join(th.knowledge, catalog.PlacementsFile)); err == nil && strings.Contains(string(b), "homes-off") { // #nosec G304 -- test temp path
		t.Fatalf("placements.toml should not hold homes-off:\n%s", b)
	}
	for _, body := range []string{`{}`, `{"home":"work"}`, `{"home":"../x","on":false}`} {
		if code, _ := call(http.MethodPost, skill+"/homes", body); code < 400 {
			t.Errorf("POST %s was accepted (%d)", body, code)
		}
	}
	if code, _ := call(http.MethodGet, "/api/admin/skills/private/nope/homes", ""); code != http.StatusNotFound {
		t.Errorf("unknown skill: %d, want 404", code)
	}
	if rec := th.do(newReq(http.MethodGet, skill+"/homes", nil)); rec.Code != http.StatusUnauthorized && rec.Code != http.StatusForbidden {
		t.Errorf("no token: %d, want a refusal", rec.Code)
	}
}
