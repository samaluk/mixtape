package client

import (
	"bytes"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/n0mahd/mixtape/internal/core/catalog"
	"github.com/n0mahd/mixtape/internal/core/kernel"
)

const homesTestPairing = "hub = \"https://hub.example\"\nclient_id = \"c\"\ntoken = \"t\"\nmachine = \"laptop\"\n"

// homesWorld is a throwaway login home with skills in Mixtape's store.
type homesWorld struct {
	t       *testing.T
	home    string
	sources string
}

func newHomesWorld(t *testing.T, dirs ...string) homesWorld {
	t.Helper()
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	w := homesWorld{t: t, home: home, sources: filepath.Join(home, ".local", "share", "mixtape", "sources")}
	for _, d := range dirs {
		if err := os.MkdirAll(filepath.Join(home, d), 0o750); err != nil {
			t.Fatal(err)
		}
	}
	return w
}

// sync plans and applies skills with the given homes-off lists, and returns the conflicts.
func (w homesWorld) sync(homesTOML string, homesOff map[string][]kernel.Slug) []string {
	w.t.Helper()
	cfg, err := ParseConfigTOML(homesTestPairing + homesTOML)
	if err != nil {
		w.t.Fatal(err)
	}
	desired := Desired{Homes: cfg.Homes}
	for _, name := range slices.Sorted(maps.Keys(homesOff)) {
		dir := filepath.Join(w.sources, "knowledge", "skills", name)
		if err := os.MkdirAll(dir, 0o750); err != nil {
			w.t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte("---\nname: "+name+"\n---\n"), 0o600); err != nil {
			w.t.Fatal(err)
		}
		desired.Skills = append(desired.Skills, DesiredSkill{
			Name: name, SourceDir: dir, Placement: catalog.Placement{HomesOff: homesOff[name]},
		})
	}
	plan := PlanMachine(w.home, desired, []string{w.sources}, nil, filepath.Join(w.home, "state"))
	if res := ApplyPlan(plan, NewKeeper(filepath.Join(w.home, "replaced"), w.home, 1)); res.Failed {
		w.t.Fatalf("apply failed: %v", res.Problems)
	}
	again := PlanMachine(w.home, desired, []string{w.sources}, nil, filepath.Join(w.home, "state"))
	if len(again.Actions) != 0 {
		w.t.Fatalf("a second pass should change nothing, got %+v", again.Actions)
	}
	return plan.Conflicts
}

func (w homesWorld) links(dir string) []string {
	w.t.Helper()
	entries, err := os.ReadDir(filepath.Join(w.home, dir))
	if err != nil && !os.IsNotExist(err) {
		w.t.Fatal(err)
	}
	out := []string{}
	for _, e := range entries {
		out = append(out, e.Name())
	}
	return out
}

func (w homesWorld) wantLinks(dir string, want ...string) {
	w.t.Helper()
	if got := w.links(dir); !slices.Equal(got, want) {
		w.t.Errorf("%s holds %v, want %v", dir, got, want)
	}
}

func (w homesWorld) read(rel string) string {
	w.t.Helper()
	b, err := os.ReadFile(filepath.Join(w.home, rel)) //nolint:gosec // test-owned path
	if err != nil && !os.IsNotExist(err) {
		w.t.Fatal(err)
	}
	return string(b)
}

const twoWorkHomes = `
[[homes]]
name = "work"
harness = "claude-code"
dir = "~/Agent Homes/work/claude"

[[homes]]
name = "work"
harness = "codex"
dir = "~/.codex-work"
`

func TestNamedHomesReceiveSkillsPerHome(t *testing.T) {
	w := newHomesWorld(t, ".claude", ".codex", "Agent Homes/work/claude", ".codex-work")
	if err := os.WriteFile(filepath.Join(w.home, ".codex-work/config.toml"), []byte("model = \"mine\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	off := map[string][]kernel.Slug{
		"everywhere": nil,
		"personal":   {"work"},
		"office":     {catalog.DefaultHomeName},
	}
	if c := w.sync(twoWorkHomes, off); len(c) != 0 {
		t.Fatalf("unexpected conflicts: %v", c)
	}
	w.wantLinks(".claude/skills", "everywhere", "personal")
	w.wantLinks("Agent Homes/work/claude/skills", "everywhere", "office")
	// Codex reads ~/.agents/skills whatever CODEX_HOME is, so the second home gets only
	// what is missing there and switches off what it shouldn't use.
	w.wantLinks(".agents/skills", "everywhere", "personal")
	w.wantLinks(".codex-work/skills", "office")
	cfg := w.read(".codex-work/config.toml")
	if !strings.HasPrefix(cfg, "model = \"mine\"\n") || strings.Count(cfg, "enabled = false") != 1 ||
		!strings.Contains(cfg, filepath.Join(w.home, ".agents/skills/personal/SKILL.md")) {
		t.Fatalf("unexpected config.toml:\n%s", cfg)
	}
	if got := w.read(".codex/config.toml"); got != "" {
		t.Fatalf("the standard Codex home should be untouched, got:\n%s", got)
	}

	// Turning everything back on removes exactly what Mixtape added.
	w.sync(twoWorkHomes, map[string][]kernel.Slug{"everywhere": nil, "personal": nil, "office": nil})
	w.wantLinks("Agent Homes/work/claude/skills", "everywhere", "office", "personal")
	w.wantLinks(".codex-work/skills")
	if got := w.read(".codex-work/config.toml"); strings.TrimSpace(got) != "model = \"mine\"" {
		t.Fatalf("config.toml not restored:\n%s", got)
	}
}

func TestNamedHomesWorkWithoutStandardFolders(t *testing.T) {
	w := newHomesWorld(t, "Agent Homes/work/claude", ".codex-work")
	if c := w.sync(twoWorkHomes, map[string][]kernel.Slug{"a": nil, "b": {"work"}}); len(c) != 0 {
		t.Fatalf("unexpected conflicts: %v", c)
	}
	w.wantLinks("Agent Homes/work/claude/skills", "a")
	w.wantLinks(".codex-work/skills", "a")
	for _, d := range []string{".claude", ".codex", ".agents"} {
		if _, err := os.Lstat(filepath.Join(w.home, d)); !os.IsNotExist(err) {
			t.Errorf("%s should not be created (err=%v)", d, err)
		}
	}
}

func TestNamedHomesLeaveOwnSkillsAndUnsafeFoldersAlone(t *testing.T) {
	w := newHomesWorld(t, ".claude", ".claude-work/skills/mine", "real")
	if err := os.Symlink(filepath.Join(w.home, "real"), filepath.Join(w.home, "linked")); err != nil {
		t.Fatal(err)
	}
	entry := func(name, dir string) string {
		return "\n[[homes]]\nname = \"" + name + "\"\nharness = \"claude-code\"\ndir = \"" + dir + "\"\n"
	}
	conflicts := w.sync(entry("work", "~/.claude-work")+entry("same", "~/.claude-work/")+entry("std", "~/.claude")+
		entry("link", "~/linked")+entry("gone", "~/gone")+entry("up", "~/real/../real")+entry("out", "/usr/local"),
		map[string][]kernel.Slug{"mine": nil, "shared": nil})
	for _, want := range []string{
		"mine is your own folder", "another home already uses it", "standard folder of claude-code",
		"behind a link", "no such folder", "holds a .. step", "outside this login's home",
	} {
		if !slices.ContainsFunc(conflicts, func(c string) bool { return strings.Contains(c, want) }) {
			t.Errorf("no conflict says %q: %v", want, conflicts)
		}
	}
	w.wantLinks(".claude-work/skills", "mine", "shared")
	if info, err := os.Lstat(filepath.Join(w.home, ".claude-work/skills/mine")); err != nil || !info.IsDir() {
		t.Fatalf("the owner's own skill was replaced: %v", err)
	}
	w.wantLinks("real")
	if _, err := os.Lstat(filepath.Join(w.home, "gone")); !os.IsNotExist(err) {
		t.Fatalf("a missing home must not be created: %v", err)
	}
}

func TestHomesConfigIsCheckedAndSurvivesSave(t *testing.T) {
	for name, bad := range map[string]string{
		"reserved name":       "name = \"default\"\nharness = \"codex\"\ndir = \"~/x\"",
		"unsupported harness": "name = \"work\"\nharness = \"cursor\"\ndir = \"~/x\"",
		"no folder":           "name = \"work\"\nharness = \"codex\"",
		"bad name":            "name = \"My Work\"\nharness = \"codex\"\ndir = \"~/x\"",
		"twice":               "name = \"work\"\nharness = \"codex\"\ndir = \"~/x\"\n[[homes]]\nname = \"work\"\nharness = \"codex\"\ndir = \"~/y\"",
	} {
		if _, err := ParseConfigTOML(homesTestPairing + "[[homes]]\n" + bad + "\n"); err == nil {
			t.Errorf("%s: expected an error", name)
		}
	}

	path := filepath.Join(t.TempDir(), "client.toml")
	if err := os.WriteFile(path, []byte(homesTestPairing+twoWorkHomes), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := LoadConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	cfg.BoardRemoteActions = true
	if err = cfg.Save(path); err != nil {
		t.Fatal(err)
	}
	after, err := LoadConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	if !after.BoardRemoteActions || !slices.Equal(after.Homes, cfg.Homes) || len(after.Homes) != 2 {
		t.Fatalf("homes changed by Save: %+v", after.Homes)
	}
}

func TestSkillsHomesCLI(t *testing.T) {
	var sent []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		reply := `{"skills":[{"name":"demo","scope":"private"}]}`
		if strings.HasSuffix(r.URL.Path, "/homes") {
			body, err := io.ReadAll(r.Body)
			if err != nil {
				t.Error(err)
			}
			sent = append(sent, r.Method+" "+r.URL.Path+" "+string(body))
			reply = `{"homes_off":["work"]}`
		}
		if _, err := io.WriteString(w, reply); err != nil {
			t.Error(err)
		}
	}))
	defer srv.Close()
	run := func(args ...string) (string, error) {
		var out bytes.Buffer
		err := RunAdminNoun(t.Context(), NewHubHTTPClient(), srv.URL, NewSecretString("t"), "skills",
			append([]string{"homes"}, args...), strings.NewReader(""), &out, io.Discard)
		return out.String(), err
	}
	if out, err := run("demo"); err != nil || out != "demo: off in work\n" {
		t.Fatalf("show: %q %v", out, err)
	}
	for _, args := range [][]string{{"demo", "--off", "work"}, {"--on=work", "demo"}, {"demo", "--reset"}} {
		if out, err := run(args...); err != nil || out != "Updated agent homes.\n" {
			t.Fatalf("%v: %q %v", args, out, err)
		}
	}
	const path = " /api/admin/skills/private/demo/homes "
	want := []string{
		"GET" + path, "POST" + path + `{"home":"work","on":false}`,
		"POST" + path + `{"home":"work","on":true}`, "POST" + path + `{"reset":true}`,
	}
	if !slices.Equal(sent, want) {
		t.Fatalf("sent %q, want %q", sent, want)
	}
	for _, args := range [][]string{{}, {"demo", "--off"}, {"demo", "--off", "a", "--on", "b"}, {"demo", "--auto", "a"}, {"demo", "more"}} {
		if _, err := run(args...); err == nil {
			t.Errorf("%v was accepted", args)
		}
	}
}
