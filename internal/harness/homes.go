package harness

// HomeLayout describes a second home of a harness: a folder a login starts it with
// through the harness's own environment variable. Paths are relative to that folder.
type HomeLayout struct {
	// EnvVar is the harness's own setting that chooses the home.
	EnvVar string
	// SkillDir is where the harness loads this home's skills from.
	SkillDir string
	// SwitchFile holds this home's per-skill switches. It is empty when the harness
	// reads no shared folder, because then a skill is left out by not linking it.
	SwitchFile string
	// SharedSkillDirs are folders under $HOME the harness reads whichever home it uses.
	SharedSkillDirs []string
}

// HomeLayoutFor returns how kind lays out a second home, if Mixtape supports one.
func HomeLayoutFor(kind Kind) (HomeLayout, bool) {
	switch kind {
	case HarnessClaudeCode:
		return HomeLayout{EnvVar: "CLAUDE_CONFIG_DIR", SkillDir: "skills"}, true
	case HarnessCodex:
		return HomeLayout{
			EnvVar:          "CODEX_HOME",
			SkillDir:        "skills",
			SwitchFile:      "config.toml",
			SharedSkillDirs: []string{".agents/skills"},
		}, true
	case HarnessOpenCode, HarnessPi, HarnessAntigravity, HarnessAmp, HarnessMuse, HarnessGrok,
		HarnessCursor, HarnessCopilot, HarnessKiro, HarnessT3, HarnessHerdr, HarnessClaudeDesktop:
	}
	return HomeLayout{}, false
}
