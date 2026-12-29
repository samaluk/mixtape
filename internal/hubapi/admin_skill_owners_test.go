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

func TestAdminSkillOwners(t *testing.T) {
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
		{`{"owner":"GitHub.com/Acme","on":true}`, `"only_owners":["github.com/acme"]`},
		{`{"owner":"gitlab.example.com/team","on":true}`, `"only_owners":["github.com/acme","gitlab.example.com/team"]`},
		{`{"owner":"github.com/acme","on":false}`, `"only_owners":["gitlab.example.com/team"]`},
		{`{"reset":true}`, `"only_owners":[]`},
	} {
		if code, body := call(http.MethodPost, skill+"/owners", step.body); code != http.StatusOK {
			t.Fatalf("POST %s: %d %s", step.body, code, body)
		}
		if code, body := call(http.MethodGet, skill+"/owners", ""); code != http.StatusOK || !strings.Contains(body, step.want) {
			t.Fatalf("after %s: %d %s, want %s", step.body, code, body, step.want)
		}
	}
	if b, err := os.ReadFile(filepath.Join(th.knowledge, catalog.PlacementsFile)); err == nil && strings.Contains(string(b), "only-owners") { // #nosec G304 -- test temp path
		t.Fatalf("reset left only-owners behind:\n%s", b)
	}
	for _, body := range []string{`{}`, `{"owner":"github.com/acme"}`, `{"owner":"acme","on":true}`, `{"owner":"github.com/acme/repo","on":true}`} {
		if code, _ := call(http.MethodPost, skill+"/owners", body); code < 400 {
			t.Errorf("POST %s was accepted (%d)", body, code)
		}
	}
	if code, _ := call(http.MethodGet, "/api/admin/skills/private/nope/owners", ""); code != http.StatusNotFound {
		t.Errorf("unknown skill: %d, want 404", code)
	}
	if rec := th.do(newReq(http.MethodGet, skill+"/owners", nil)); rec.Code != http.StatusUnauthorized && rec.Code != http.StatusForbidden {
		t.Errorf("no token: %d, want a refusal", rec.Code)
	}
}
