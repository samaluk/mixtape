package client

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/n0mahd/mixtape/internal/core/catalog"
	"github.com/n0mahd/mixtape/internal/crypto"
)

func initFakeGitRepo(t *testing.T, dir, origin string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(dir, ".git", "info"), 0o750); err != nil {
		t.Fatal(err)
	}
	cfg := "[remote \"origin\"]\n\turl = " + origin + "\n"
	if err := os.WriteFile(filepath.Join(dir, ".git", "config"), []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestDiscoverCheckoutsNestedAndOwners(t *testing.T) {
	root := t.TempDir()
	direct := filepath.Join(root, "direct-repo")
	nested := filepath.Join(root, "work", "service-api")
	deep := filepath.Join(root, "src", "github.com", "acme-web")
	tooDeep := filepath.Join(root, "a", "b", "c", "too-deep")
	otherOrg := filepath.Join(root, "personal", "notes")
	submod := filepath.Join(nested, "sub", "inner")

	initFakeGitRepo(t, direct, "git@github.com:Example/Direct.git")
	initFakeGitRepo(t, nested, "https://github.com/Acme/service-api.git")
	initFakeGitRepo(t, deep, "git@github.com:acme/web.git")
	initFakeGitRepo(t, tooDeep, "https://github.com/acme/too-deep.git")
	initFakeGitRepo(t, otherOrg, "https://github.com/someone/notes.git")
	initFakeGitRepo(t, submod, "https://github.com/acme/inner.git")

	projects := []crypto.ProjectRef{
		{Name: "direct", Remote: "https://github.com/Example/Direct.git"},
	}
	found := DiscoverCheckoutsWithOwners([]string{root}, projects, []string{"github.com/acme"})
	if len(found) != 3 {
		t.Fatalf("got %d checkouts (%+v), want 3 (direct, nested, deep)", len(found), found)
	}
	var dirs []string
	for _, co := range found {
		dirs = append(dirs, co.Dir)
		if co.Dir == direct && co.Name != "direct" {
			t.Fatalf("direct checkout Name = %q, want direct", co.Name)
		}
		if (co.Dir == nested || co.Dir == deep) && co.Name != "" {
			t.Fatalf("owner-only checkout %s should have empty Name, got %q", co.Dir, co.Name)
		}
	}
	for _, want := range []string{direct, nested, deep} {
		if !slices.Contains(dirs, want) {
			t.Fatalf("missing expected checkout %s in %v", want, dirs)
		}
	}
	for _, unwant := range []string{tooDeep, otherOrg, submod} {
		if slices.Contains(dirs, unwant) {
			t.Fatalf("unexpected checkout %s in %v", unwant, dirs)
		}
	}
}

func TestPlanOwnerScopedSkills(t *testing.T) {
	home := t.TempDir()
	for _, d := range []string{
		filepath.Join(home, ".claude"),
		filepath.Join(home, ".codex"),
	} {
		if err := os.MkdirAll(d, 0o750); err != nil {
			t.Fatal(err)
		}
	}
	sources := filepath.Join(home, ".local", "share", "mixtape", "sources")
	orgSkill := filepath.Join(sources, "knowledge", "skills", "org-style")
	shadowSkill := filepath.Join(sources, "knowledge", "skills", "local-win")
	for _, d := range []string{orgSkill, shadowSkill} {
		if err := os.MkdirAll(d, 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(d, "SKILL.md"), []byte("---\nname: x\n---\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	devRoot := filepath.Join(home, "dev")
	acmeRepo := filepath.Join(devRoot, "acme", "billing")
	otherRepo := filepath.Join(devRoot, "personal", "blog")
	initFakeGitRepo(t, acmeRepo, "git@github.com:Acme/billing.git")
	initFakeGitRepo(t, otherRepo, "git@github.com:other/blog.git")
	// Add a repo-owned skill with the same name as shadowSkill to prove shadowing wins.
	repoOwn := filepath.Join(acmeRepo, ".agents", "skills", "local-win")
	if err := os.MkdirAll(repoOwn, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repoOwn, "SKILL.md"), []byte("---\nname: local-win\n---\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	desired := Desired{
		Machine: "laptop",
		Skills: []DesiredSkill{
			{
				Name:      "org-style",
				SourceDir: orgSkill,
				Placement: catalog.Placement{OnlyOwners: []string{"github.com/acme"}},
			},
			{
				Name:      "local-win",
				SourceDir: shadowSkill,
				Placement: catalog.Placement{OnlyOwners: []string{"github.com/acme"}},
			},
		},
	}

	checkouts := DiscoverCheckoutsWithOwners([]string{devRoot}, nil, DesiredOwners(desired))
	if len(checkouts) != 1 || checkouts[0].Dir != acmeRepo {
		t.Fatalf("unexpected checkouts: %+v", checkouts)
	}

	plan := PlanMachine(home, desired, []string{sources}, checkouts, filepath.Join(home, ".local", "state"))
	if len(plan.Conflicts) != 1 || !strings.Contains(plan.Conflicts[0], "local-win") {
		t.Fatalf("expected 1 shadow conflict for local-win, got: %v", plan.Conflicts)
	}

	var linkedClaude, linkedAgents, wroteExclude bool
	for _, act := range plan.Actions {
		rel, err := filepath.Rel(home, act.Path)
		if err != nil {
			t.Fatal(err)
		}
		rel = filepath.ToSlash(rel)
		if strings.HasPrefix(rel, ".claude/skills/") || strings.HasPrefix(rel, ".agents/skills/") {
			t.Fatalf("owner-scoped skill should not link globally: %s", rel)
		}
		switch rel {
		case "dev/acme/billing/.claude/skills/org-style":
			linkedClaude = true
		case "dev/acme/billing/.agents/skills/org-style":
			linkedAgents = true
		case "dev/acme/billing/.git/info/exclude":
			wroteExclude = strings.Contains(string(act.Bytes), "/.claude/skills/org-style") &&
				strings.Contains(string(act.Bytes), "/.agents/skills/org-style")
		}
	}
	if !linkedClaude || !linkedAgents || !wroteExclude {
		t.Fatalf("expected org-style linked and excluded (claude=%v agents=%v exclude=%v); actions=%+v",
			linkedClaude, linkedAgents, wroteExclude, plan.Actions)
	}
}

func TestSkillsOwnersCLI(t *testing.T) {
	var sent []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		reply := `{"skills":[{"name":"demo","scope":"private"}]}`
		if strings.HasSuffix(r.URL.Path, "/owners") {
			body, err := io.ReadAll(r.Body)
			if err != nil {
				t.Error(err)
			}
			sent = append(sent, r.Method+" "+r.URL.Path+" "+string(body))
			reply = `{"only_owners":["github.com/acme"]}`
		}
		if _, err := io.WriteString(w, reply); err != nil {
			t.Error(err)
		}
	}))
	defer srv.Close()

	run := func(args ...string) (string, error) {
		var out bytes.Buffer
		err := RunAdminNoun(t.Context(), NewHubHTTPClient(), srv.URL, NewSecretString("t"), "skills",
			append([]string{"owners"}, args...), strings.NewReader(""), &out, io.Discard)
		return out.String(), err
	}
	if out, err := run("demo"); err != nil || out != "demo: only in github.com/acme\n" {
		t.Fatalf("show: %q %v", out, err)
	}
	for _, args := range [][]string{{"demo", "--add", "github.com/acme"}, {"--remove=github.com/acme", "demo"}, {"demo", "--reset"}} {
		if out, err := run(args...); err != nil || out != "Updated owner limits.\n" {
			t.Fatalf("%v: %q %v", args, out, err)
		}
	}
	const path = " /api/admin/skills/private/demo/owners "
	want := []string{
		"GET" + path,
		"POST" + path + `{"on":true,"owner":"github.com/acme"}`,
		"POST" + path + `{"on":false,"owner":"github.com/acme"}`,
		"POST" + path + `{"reset":true}`,
	}
	if !slices.Equal(sent, want) {
		t.Fatalf("requests:\ngot  %q\nwant %q", sent, want)
	}
}
