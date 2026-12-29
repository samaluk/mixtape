package harness

// HomeLayout describes an alternate home folder of a harness, chosen through the
// harness's own environment variable. All relative paths are inside that home folder.
type HomeLayout struct {
	// EnvVar is the harness's environment variable that selects this home.
	EnvVar string
	// SkillDir is where the harness loads this home's skills from.
	SkillDir string
	// SwitchFiles lists candidate per-skill switch files in precedence order
	// (first existing is edited, else SwitchFiles[0] is created). Empty when
	// the harness reads no shared folder and skills are omitted by not linking them.
	SwitchFiles []string
	// SharedSkillDirs are folders under $HOME the harness reads whichever home it uses.
	SharedSkillDirs []string
	// InstructionFile is the global instructions file relative to the home folder.
	InstructionFile string
	// HookConfig is the hooks file (or directory for Copilot) relative to the home folder.
	HookConfig    string
	HasHookConfig bool
	// CommandDir is the slash-command directory relative to the home folder.
	CommandDir string
	// CommandFormat is the definition format used in CommandDir.
	CommandFormat DefFormat
	// MCPConfig is the MCP configuration path (or Claude plugin dir) relative to the home folder.
	MCPConfig string
	// MCPConfigAlt is an optional existing alternate MCP config path (e.g. opencode.json).
	MCPConfigAlt string
}

// HomeLayoutFor returns how kind lays out an alternate home, if Mixtape supports one.
func HomeLayoutFor(kind Kind) (HomeLayout, bool) {
	switch kind {
	case HarnessClaudeCode:
		return HomeLayout{
			EnvVar:          "CLAUDE_CONFIG_DIR",
			SkillDir:        "skills",
			InstructionFile: "CLAUDE.md",
			HookConfig:      "settings.json",
			HasHookConfig:   true,
			CommandDir:      "commands",
			CommandFormat:   DefFormatClaude,
			MCPConfig:       "skills/" + ClaudePluginName,
		}, true
	case HarnessCodex:
		return HomeLayout{
			EnvVar:          "CODEX_HOME",
			SkillDir:        "skills",
			SwitchFiles:     []string{"config.toml"},
			SharedSkillDirs: []string{".agents/skills"},
			InstructionFile: "AGENTS.md",
			HookConfig:      "hooks.json",
			HasHookConfig:   true,
			MCPConfig:       "config.toml",
		}, true
	case HarnessOpenCode:
		return HomeLayout{
			EnvVar:          "OPENCODE_CONFIG_DIR",
			SkillDir:        "skills",
			SwitchFiles:     []string{"opencode.jsonc", "opencode.json"},
			SharedSkillDirs: []string{".claude/skills", ".agents/skills"},
			InstructionFile: "AGENTS.md",
			CommandDir:      "commands",
			CommandFormat:   DefFormatOpenCode,
			MCPConfig:       "opencode.jsonc",
			MCPConfigAlt:    "opencode.json",
		}, true
	case HarnessPi:
		return HomeLayout{
			EnvVar:          "PI_CODING_AGENT_DIR",
			SkillDir:        "skills",
			SwitchFiles:     []string{"settings.json"},
			SharedSkillDirs: []string{".agents/skills"},
			InstructionFile: "AGENTS.md",
			CommandDir:      "prompts",
			CommandFormat:   DefFormatClaude,
			MCPConfig:       "mcp.json",
		}, true
	case HarnessCopilot:
		return HomeLayout{
			EnvVar:          "COPILOT_HOME",
			SkillDir:        "skills",
			SwitchFiles:     []string{"settings.json"},
			SharedSkillDirs: []string{".agents/skills"},
			InstructionFile: "copilot-instructions.md",
			HookConfig:      "hooks",
			HasHookConfig:   true,
		}, true
	case HarnessKiro:
		return HomeLayout{
			EnvVar:          "KIRO_HOME",
			SkillDir:        "skills",
			InstructionFile: "steering/AGENTS.md",
		}, true
	case HarnessAntigravity, HarnessAmp, HarnessMuse, HarnessGrok,
		HarnessCursor, HarnessT3, HarnessHerdr, HarnessClaudeDesktop:
	}
	return HomeLayout{}, false
}

// SupportedHomeHarnesses returns every harness that supports [[homes]] in canonical order.
func SupportedHomeHarnesses() []Kind {
	var out []Kind
	for _, l := range allLayouts {
		if _, ok := HomeLayoutFor(l.Kind); ok {
			out = append(out, l.Kind)
		}
	}
	return out
}
