package client

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/n0mahd/mixtape/internal/core/catalog"
	"github.com/n0mahd/mixtape/internal/core/kernel"
	"github.com/n0mahd/mixtape/internal/harness"
)

func TestConfigSkillsOnlyRoundTrip(t *testing.T) {
	home := t.TempDir()
	path := filepath.Join(home, "client.toml")

	cfg := Config{
		Hub:        "https://hub.example.ts.net:7443",
		ClientID:   "cid",
		Token:      NewSecretString("tok"),
		Machine:    "laptop",
		SkillsOnly: true,
	}
	if err := cfg.Save(path); err != nil {
		t.Fatalf("save: %v", err)
	}
	raw, err := os.ReadFile(path) // #nosec G304 -- test temp path
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if !strings.Contains(string(raw), "skills_only = true\n") {
		t.Fatalf("expected skills_only = true in saved config:\n%s", raw)
	}

	loaded, err := LoadConfig(path)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if !loaded.SkillsOnly {
		t.Fatalf("expected SkillsOnly=true after reload")
	}

	cfg.SkillsOnly = false
	if err = cfg.Save(path); err != nil {
		t.Fatalf("save false: %v", err)
	}
	raw, err = os.ReadFile(path) // #nosec G304 -- test temp path
	if err != nil {
		t.Fatalf("read false: %v", err)
	}
	if strings.Contains(string(raw), "skills_only") {
		t.Fatalf("expected skills_only omitted when false:\n%s", raw)
	}
}

func TestPlanMachineSkillsOnlySkipsNonSkillTargets(t *testing.T) {
	home := t.TempDir()
	for _, dir := range []string{
		filepath.Join(home, ".claude"),
		filepath.Join(home, ".codex"),
		filepath.Join(home, ".t3", "userdata"),
	} {
		if err := os.MkdirAll(dir, 0o750); err != nil {
			t.Fatal(err)
		}
	}

	sources := filepath.Join(home, ".local", "share", "mixtape", "sources")
	skillA := filepath.Join(sources, "knowledge", "skills", "deploy")
	skillB := filepath.Join(sources, "knowledge", "skills", "review")
	instrSrc := filepath.Join(sources, "knowledge", "AGENTS.md")
	cmdSrc := filepath.Join(sources, "knowledge", "commands", "ship.md")
	memDir := filepath.Join(sources, "knowledge", "memory", "projects", "demo")
	for _, d := range []string{skillA, skillB, filepath.Dir(cmdSrc), memDir} {
		if err := os.MkdirAll(d, 0o750); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(skillA, "SKILL.md"), []byte("---\nname: deploy\n---\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(skillB, "SKILL.md"), []byte("---\nname: review\n---\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(instrSrc, []byte("# Global instructions\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cmdSrc, []byte("ship it\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	projDir := filepath.Join(home, "Projects", "demo")
	if err := os.MkdirAll(filepath.Join(projDir, ".git", "info"), 0o750); err != nil {
		t.Fatal(err)
	}
	demoSlug := kernel.Slug("demo")
	onlyDemo := []kernel.Slug{demoSlug}

	auditSlug, err := harness.NewSlug("audit")
	if err != nil {
		t.Fatal(err)
	}
	desired := Desired{
		SkillsOnly: true,
		Machine:    "laptop",
		Skills: []DesiredSkill{
			{
				Name:      "deploy",
				SourceDir: skillA,
				Placement: catalog.Placement{Off: []kernel.HarnessKind{kernel.HarnessCodex}},
			},
			{
				Name:      "review",
				SourceDir: skillB,
				Placement: catalog.Placement{OnlyProjects: &onlyDemo},
			},
		},
		Instructions:    "# Global instructions\n",
		InstructionsSrc: instrSrc,
		Hooks: []HookSpec{
			{
				Hook: harness.ManagedHook{
					Name:   auditSlug,
					Event:  harness.HookPreToolUse,
					Script: "/usr/bin/true",
				},
			},
		},
		Commands: []DesiredDef{
			{
				Kind:       harness.DefKindCommand,
				Name:       "ship",
				SourcePath: cmdSrc,
				Text:       "ship it\n",
			},
		},
		MCP: &MCPDesired{
			Machine: "laptop",
			Local: []catalog.LocalServer{
				{
					Name:    kernel.Slug("demo-mcp"),
					Command: "/usr/bin/true",
				},
			},
		},
		T3Themes: []DesiredT3Theme{
			{Filename: "mixtape.json", Bytes: []byte(`{"name":"mixtape"}`)},
		},
	}

	checkouts := []Checkout{{Name: "demo", Dir: projDir}}
	memStore := MemoryStore{Dir: filepath.Join(sources, "knowledge")}
	stateDir := filepath.Join(home, ".local", "state", "mixtape-client")

	plan := PlanMachineWithMemory(home, desired, []string{sources}, checkouts, stateDir, memStore)
	if len(plan.Conflicts) != 0 {
		t.Fatalf("unexpected conflicts: %v", plan.Conflicts)
	}

	var linkedHomeDeploy, linkedProjReview bool
	for _, act := range plan.Actions {
		rel, err := filepath.Rel(home, act.Path)
		if err != nil {
			t.Fatalf("rel %s: %v", act.Path, err)
		}
		rel = filepath.ToSlash(rel)
		switch {
		case strings.HasSuffix(rel, "CLAUDE.md"),
			strings.HasSuffix(rel, "AGENTS.md"),
			strings.Contains(rel, "hooks"),
			strings.Contains(rel, "commands"),
			strings.Contains(rel, "mixtape-mcp"),
			strings.Contains(rel, ".t3/"),
			strings.Contains(rel, "/memory"),
			rel == ".claude/settings.json":
			t.Fatalf("skills_only should not touch %s (%s)", rel, act.Description)
		case rel == ".claude/skills/deploy":
			linkedHomeDeploy = true
		case rel == "Projects/demo/.claude/skills/review" || rel == "Projects/demo/.agents/skills/review":
			linkedProjReview = true
		}
	}
	if !linkedHomeDeploy {
		t.Fatalf("expected deploy linked for Claude Code; actions: %+v", plan.Actions)
	}
	if !linkedProjReview {
		t.Fatalf("expected project-scoped review skill linked in checkout; actions: %+v", plan.Actions)
	}
}
