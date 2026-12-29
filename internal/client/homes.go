package client

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/n0mahd/mixtape/internal/core/catalog"
	"github.com/n0mahd/mixtape/internal/core/kernel"
	"github.com/n0mahd/mixtape/internal/harness"
	"github.com/n0mahd/mixtape/internal/safefs"
)

// HarnessHome is one `[[homes]]` entry in client.toml: an alternate home of a harness on
// this machine. Entries with the same Name across harnesses are switched together.
type HarnessHome struct {
	Name    kernel.Slug
	Harness harness.Kind
	Dir     string
}

// ManagedHome is recorded in state.json so Mixtape can cleanly remove its links and
// settings from a home directory after the owner removes its `[[homes]]` entry.
type ManagedHome struct {
	Harness string `json:"harness"`
	Dir     string `json:"dir"`
}

// BuildReportedHomes returns the non-secret summary of configured extra homes sent in Report.
func BuildReportedHomes(homes []HarnessHome) []catalog.ReportedHome {
	if len(homes) == 0 {
		return nil
	}
	out := make([]catalog.ReportedHome, 0, len(homes))
	for _, h := range homes {
		out = append(out, catalog.ReportedHome{
			Name:    h.Name,
			Harness: toCoreHarness(h.Harness),
		})
	}
	slices.SortFunc(out, func(a, b catalog.ReportedHome) int {
		if c := strings.Compare(string(a.Name), string(b.Name)); c != 0 {
			return c
		}
		return strings.Compare(a.Harness.ID(), b.Harness.ID())
	})
	return out
}

// managedHomesFromConfig converts active [[homes]] entries into state.json ManagedHome records.
func managedHomesFromConfig(homes []HarnessHome) []ManagedHome {
	if len(homes) == 0 {
		return nil
	}
	out := make([]ManagedHome, 0, len(homes))
	for _, h := range homes {
		out = append(out, ManagedHome{
			Harness: toCoreHarness(h.Harness).ID(),
			Dir:     h.Dir,
		})
	}
	return out
}

// previousHomesFromState converts saved state.json ManagedHome records back into HarnessHome entries.
func previousHomesFromState(saved []ManagedHome) []HarnessHome {
	if len(saved) == 0 {
		return nil
	}
	out := make([]HarnessHome, 0, len(saved))
	for _, m := range saved {
		kind, ok := homeHarness(m.Harness)
		if !ok || strings.TrimSpace(m.Dir) == "" {
			continue
		}
		out = append(out, HarnessHome{
			Name:    "removed",
			Harness: kind,
			Dir:     m.Dir,
		})
	}
	return out
}

func parseHarnessHomes(entries []map[string]string) ([]HarnessHome, error) {
	var out []HarnessHome
	for i, raw := range entries {
		field := func(key string) string { return strings.TrimSpace(unquoteTOMLString(raw[key])) }
		name, err := kernel.NewSlug(field("name"))
		if err != nil {
			return nil, fmt.Errorf("homes[%d].name: %w", i, err)
		}
		if name == catalog.DefaultHomeName {
			return nil, fmt.Errorf("homes[%d].name: %q means each agent's standard folder; pick another name", i, name)
		}
		id := field("harness")
		kind, ok := homeHarness(id)
		if !ok {
			return nil, fmt.Errorf("homes[%d].harness: Mixtape can't use a second home for %q", i, id)
		}
		dir := field("dir")
		if dir == "" {
			return nil, fmt.Errorf("homes[%d].dir is required", i)
		}
		if slices.ContainsFunc(out, func(h HarnessHome) bool { return h.Name == name && h.Harness == kind }) {
			return nil, fmt.Errorf("homes[%d]: %s already has a home named %q", i, id, name)
		}
		out = append(out, HarnessHome{Name: name, Harness: kind, Dir: dir})
	}
	return out, nil
}

func homeHarness(id string) (harness.Kind, bool) {
	for _, l := range harness.Layouts() {
		if toCoreHarness(l.Kind).ID() == id {
			_, ok := harness.HomeLayoutFor(l.Kind)
			return l.Kind, ok
		}
	}
	return 0, false
}

// checkedHomeDir returns the folder of h, or why Mixtape won't write there.
func checkedHomeDir(home string, h HarnessHome) (string, error) {
	if slices.Contains(strings.Split(filepath.ToSlash(h.Dir), "/"), "..") {
		return "", errors.New("it holds a .. step")
	}
	dir, ok := expandHome(home, h.Dir)
	if !ok {
		return "", errors.New("it needs a full path or one starting with ~/")
	}
	dir = filepath.Clean(dir)
	if !strings.HasPrefix(dir, filepath.Clean(home)+string(filepath.Separator)) {
		return "", errors.New("it is outside this login's home")
	}
	if err := safefs.CheckNoSymlinksAlong(dir); err != nil {
		return "", errors.New("it is behind a link")
	}
	info, err := os.Lstat(dir)
	if err != nil || !info.IsDir() {
		return "", errors.New("there is no such folder")
	}
	for _, l := range harness.Layouts() {
		if l.Marker == "" {
			continue
		}
		std, sErr := os.Stat(filepath.Join(home, filepath.FromSlash(l.Marker)))
		if sErr == nil && os.SameFile(info, std) {
			return "", fmt.Errorf("it is the standard folder of %s", toCoreHarness(l.Kind).ID())
		}
	}
	return dir, nil
}

func pickHomeSwitchPath(dir string, files []string) string {
	if len(files) == 0 {
		return ""
	}
	for _, rel := range files {
		p := filepath.Join(dir, filepath.FromSlash(rel))
		if _, err := os.Lstat(p); err == nil {
			return p
		}
	}
	return filepath.Join(dir, filepath.FromSlash(files[0]))
}

func pickHomeMCPPath(dir string, layout harness.HomeLayout) string {
	if layout.MCPConfig == "" {
		return ""
	}
	if layout.MCPConfigAlt != "" {
		alt := filepath.Join(dir, filepath.FromSlash(layout.MCPConfigAlt))
		if _, err := os.Lstat(alt); err == nil {
			return alt
		}
	}
	return filepath.Join(dir, filepath.FromSlash(layout.MCPConfig))
}

func homeMCPKnownFile(stateDir string, kind harness.Kind, dir string) string {
	if stateDir == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(toCoreHarness(kind).ID() + ":" + filepath.Clean(dir)))
	return filepath.Join(stateDir, "mcp-known-"+toCoreHarness(kind).ID()+"-"+hex.EncodeToString(sum[:8])+".json")
}

// planExtraHomes reconciles skills, switches, instructions, hooks, commands, and MCP
// servers in every active `[[homes]]` entry, and cleans up Mixtape-managed entries in
// any previously managed home removed from `[[homes]]`.
func planExtraHomes(home string, desired Desired, placed map[string][]string, managedRoots []string, stateDir string, cfgEdits *configComposer, plan *Plan) {
	var seen []os.FileInfo
	for _, h := range desired.Homes {
		layout, ok := harness.HomeLayoutFor(h.Harness)
		if !ok {
			continue
		}
		dir, err := checkedHomeDir(home, h)
		var info os.FileInfo
		if err == nil {
			info, err = os.Lstat(dir)
		}
		if err == nil && slices.ContainsFunc(seen, func(s os.FileInfo) bool { return os.SameFile(s, info) }) {
			err = errors.New("another home already uses it")
		}
		if err != nil {
			plan.Conflicts = append(plan.Conflicts, fmt.Sprintf("the %s home %s (%s) was left alone: %v", toCoreHarness(h.Harness).ID(), h.Name, h.Dir, err))
			continue
		}
		seen = append(seen, info)

		// 1. Skills and per-skill off switches.
		if !desired.PlacementsInvalid {
			want := make(map[string]string)
			var off []harness.SwitchOff
			for _, sk := range desired.Skills {
				if !sk.Placement.Global() {
					continue
				}
				shared := ""
				for _, d := range layout.SharedSkillDirs {
					if slices.Contains(placed[sk.Name], d) {
						shared = d
						break
					}
				}
				wanted := sk.Placement.Wants(toCoreHarness(h.Harness)) && sk.Placement.InHome(h.Name)
				switch {
				case wanted && shared == "":
					want[sk.Name] = sk.SourceDir
				case !wanted && shared != "":
					off = append(off, harness.SwitchOffAt(sk.Name, filepath.Join(home, filepath.FromSlash(shared), sk.Name, "SKILL.md")))
				}
			}
			planSkillDir(home, filepath.Join(dir, filepath.FromSlash(layout.SkillDir)), want, managedRoots, plan)
			if swPath := pickHomeSwitchPath(dir, layout.SwitchFiles); swPath != "" {
				addSkillSwitches(cfgEdits, swPath, h.Harness, off)
			}
		}

		// 2. Global instructions.
		if layout.InstructionFile != "" && desired.InstructionsSrc != "" {
			if !desired.Placements.Instructions.InstructionGlobalOff(toCoreHarness(h.Harness)) {
				planInstructionAt(home, h.Harness, filepath.Join(dir, filepath.FromSlash(layout.InstructionFile)), desired, managedRoots, plan)
			} else {
				planInstructionCleanupAt(home, h.Harness, filepath.Join(dir, filepath.FromSlash(layout.InstructionFile)), managedRoots, plan)
			}
		}

		// 3. Hooks (and Claude Code's AGENTS.md option).
		if layout.HasHookConfig {
			planHooksAt(h.Harness, HookFileFor(h.Harness, filepath.Join(dir, filepath.FromSlash(layout.HookConfig))), desired, cfgEdits)
		}

		// 4. Slash commands.
		if !desired.PlacementsInvalid && layout.CommandDir != "" && len(desired.Commands) > 0 {
			planCommandsAt(home, filepath.Join(dir, filepath.FromSlash(layout.CommandDir)), layout.CommandFormat, desired, plan)
		}

		// 5. MCP servers.
		if desired.MCP != nil && layout.MCPConfig != "" {
			planHomeMCPAt(home, h.Harness, pickHomeMCPPath(dir, layout), *desired.MCP, managedRoots, homeMCPKnownFile(stateDir, h.Harness, dir), cfgEdits, plan)
		}
	}

	// Clean up any previously managed home removed from [[homes]].
	for _, prev := range desired.PreviousHomes {
		layout, ok := harness.HomeLayoutFor(prev.Harness)
		if !ok {
			continue
		}
		dir, err := checkedHomeDir(home, prev)
		if err != nil {
			continue
		}
		info, lErr := os.Lstat(dir)
		if lErr != nil {
			continue
		}
		if slices.ContainsFunc(seen, func(s os.FileInfo) bool { return os.SameFile(s, info) }) {
			continue
		}
		seen = append(seen, info)

		planSkillDir(home, filepath.Join(dir, filepath.FromSlash(layout.SkillDir)), nil, managedRoots, plan)
		if swPath := pickHomeSwitchPath(dir, layout.SwitchFiles); swPath != "" {
			addSkillSwitches(cfgEdits, swPath, prev.Harness, nil)
		}
		if layout.InstructionFile != "" {
			planInstructionCleanupAt(home, prev.Harness, filepath.Join(dir, filepath.FromSlash(layout.InstructionFile)), managedRoots, plan)
		}
		if layout.HasHookConfig {
			emptyDesired := Desired{Machine: desired.Machine}
			planHooksAt(prev.Harness, HookFileFor(prev.Harness, filepath.Join(dir, filepath.FromSlash(layout.HookConfig))), emptyDesired, cfgEdits)
		}
		if layout.CommandDir != "" {
			planCommandsCleanupAt(home, filepath.Join(dir, filepath.FromSlash(layout.CommandDir)), managedRoots, plan)
		}
		if layout.MCPConfig != "" {
			emptyMCP := MCPDesired{Machine: desired.Machine}
			planHomeMCPAt(home, prev.Harness, pickHomeMCPPath(dir, layout), emptyMCP, managedRoots, homeMCPKnownFile(stateDir, prev.Harness, dir), cfgEdits, plan)
		}
	}
}

func planInstructionAt(home string, kind harness.Kind, absPath string, desired Desired, managedRoots []string, plan *Plan) {
	cur := readInstructionFile(absPath)
	var act harness.InstructionAction
	if kind == harness.HarnessClaudeCode && strings.HasSuffix(absPath, "CLAUDE.md") {
		act = harness.PlanClaudeMD(absPath, cur, desired.InstructionsSrc, desired.Instructions, managedRoots, home)
	} else {
		act = harness.PlanInstructionLink(absPath, cur, desired.InstructionsSrc, desired.Instructions, managedRoots)
	}
	switch act.Kind {
	case harness.InstructionKeep:
	case harness.InstructionCreateLink:
		plan.Actions = append(plan.Actions, Action{
			Kind:        ActionSymlink,
			Path:        absPath,
			Target:      act.Target,
			Description: fmt.Sprintf("link %s → %s", DisplayPath(home, absPath), DisplayPath(home, act.Target)),
		})
	case harness.InstructionReplaceLink:
		plan.Actions = append(plan.Actions, Action{
			Kind:        ActionSymlink,
			Path:        absPath,
			Target:      act.To,
			Description: fmt.Sprintf("repoint %s from %s to %s", DisplayPath(home, absPath), DisplayPath(home, act.From), DisplayPath(home, act.To)),
		})
	case harness.InstructionReplaceFileWithLink:
		plan.Actions = append(plan.Actions, Action{
			Kind:        ActionSymlink,
			Path:        absPath,
			Target:      act.Target,
			Description: fmt.Sprintf("replace %s with a link to %s (all its text is there)", DisplayPath(home, absPath), DisplayPath(home, act.Target)),
		})
	case harness.InstructionWrite:
		var exp []byte
		hasExp := cur.Kind == harness.InstructionRegular
		if hasExp {
			exp = []byte(cur.Text)
		}
		plan.Actions = append(plan.Actions, Action{
			Kind:        ActionWriteFile,
			Path:        absPath,
			Bytes:       act.Bytes,
			Expected:    exp,
			HasExpected: hasExp,
			Mode:        0o644,
			KeepBefore:  hasExp,
			Description: fmt.Sprintf("write %s (add the import of the global instructions)", DisplayPath(home, absPath)),
		})
	case harness.InstructionActionConflict:
		msg := fmt.Sprintf("%s has text that isn't in the global instructions, so Mixtape kept it unlinked; Use Global instead on the hub's Instructions page adds that text first", DisplayPath(home, absPath))
		plan.Conflicts = append(plan.Conflicts, msg)
		plan.LeftAlone = append(plan.LeftAlone, msg)
	}
}

func planInstructionCleanupAt(home string, kind harness.Kind, absPath string, managedRoots []string, plan *Plan) {
	cur := readInstructionFile(absPath)
	switch cur.Kind {
	case harness.InstructionMissing:
		return
	case harness.InstructionLink:
		if isUnderAnyRoot(cur.Target, managedRoots) {
			plan.Actions = append(plan.Actions, Action{
				Kind:        ActionRemoveLink,
				Path:        absPath,
				Description: fmt.Sprintf("remove link %s (it pointed at %s)", DisplayPath(home, absPath), DisplayPath(home, cur.Target)),
			})
		}
	case harness.InstructionRegular:
		if kind != harness.HarnessClaudeCode {
			return
		}
		// Remove Mixtape-managed `@<managed-root>/...` import lines from CLAUDE.md.
		lines := strings.Split(cur.Text, "\n")
		kept := make([]string, 0, len(lines))
		removed := false
		for _, line := range lines {
			trimmed := strings.TrimSpace(line)
			if target, ok := strings.CutPrefix(trimmed, "@"); ok {
				expanded := target
				if exp, okExp := expandHome(home, target); okExp {
					expanded = exp
				}
				if isUnderAnyRoot(expanded, managedRoots) {
					removed = true
					continue
				}
			}
			kept = append(kept, line)
		}
		if !removed {
			return
		}
		next := strings.TrimLeft(strings.Join(kept, "\n"), "\n")
		if strings.TrimSpace(next) == "" {
			plan.Actions = append(plan.Actions, Action{
				Kind:        ActionRemoveFile,
				Path:        absPath,
				Expected:    []byte(cur.Text),
				HasExpected: true,
				Description: fmt.Sprintf("remove %s (Mixtape's global instructions import)", DisplayPath(home, absPath)),
			})
			return
		}
		plan.Actions = append(plan.Actions, Action{
			Kind:        ActionWriteFile,
			Path:        absPath,
			Bytes:       []byte(next),
			Expected:    []byte(cur.Text),
			HasExpected: true,
			Mode:        0o644,
			Description: fmt.Sprintf("update %s (remove Mixtape's global instructions import)", DisplayPath(home, absPath)),
		})
	}
}

func planHooksAt(kind harness.Kind, absPath string, desired Desired, cfgEdits *configComposer) {
	coreKind := toCoreHarness(kind)
	var wanted []harness.ManagedHook
	for _, spec := range desired.Hooks {
		if len(spec.Harnesses) > 0 && !slices.Contains(spec.Harnesses, coreKind) {
			continue
		}
		hk := spec.Hook
		if (hk.Event == harness.HookPreToolUse || hk.Event == harness.HookPostToolUse) && len(spec.MatcherByHarness) > 0 {
			if m, ok := spec.MatcherByHarness[coreKind]; ok && m != "" {
				hk.Matcher = m
				hk.HasMatcher = true
			}
		}
		wanted = append(wanted, hk)
	}
	var renderFn func([]byte) (harness.Change, error)
	switch kind {
	case harness.HarnessClaudeCode, harness.HarnessGrok:
		renderFn = func(cur []byte) (harness.Change, error) {
			if len(cur) == 0 && len(wanted) == 0 {
				return harness.Unchanged(), nil
			}
			return harness.ClaudeHookSettings(cur, wanted)
		}
	case harness.HarnessCodex:
		renderFn = func(cur []byte) (harness.Change, error) {
			if len(cur) == 0 && len(wanted) == 0 {
				return harness.Unchanged(), nil
			}
			return harness.CodexHooks(cur, wanted)
		}
	case harness.HarnessCopilot:
		renderFn = func(cur []byte) (harness.Change, error) {
			if len(cur) == 0 && len(wanted) == 0 {
				return harness.Unchanged(), nil
			}
			return harness.CopilotHooks(cur, wanted)
		}
	case harness.HarnessOpenCode, harness.HarnessPi, harness.HarnessAntigravity,
		harness.HarnessAmp, harness.HarnessMuse, harness.HarnessCursor,
		harness.HarnessKiro, harness.HarnessT3, harness.HarnessHerdr,
		harness.HarnessClaudeDesktop:
	}
	if renderFn != nil {
		cfgEdits.add(absPath, configStep{
			what:   "hooks",
			wanted: len(wanted) > 0,
			render: renderFn,
		})
	}
	if kind == harness.HarnessClaudeCode && desired.HasClaudeAgentsMD {
		choice := desired.ClaudeAgentsMD
		cfgEdits.add(absPath, configStep{
			what:   "Claude Code's AGENTS.md option",
			wanted: true,
			render: func(cur []byte) (harness.Change, error) {
				return harness.ClaudeAgentsMDSetting(cur, choice)
			},
		})
	}
}

func planCommandsAt(home, absDir string, format harness.DefFormat, desired Desired, plan *Plan) {
	for _, d := range desired.Commands {
		if d.Def == nil {
			continue
		}
		rendered := harness.RenderDefinition(harness.DefKindCommand, format, d.Name, d.Def)
		dst := filepath.Join(absDir, format.EntryName(d.Name))
		switch rendered.Kind {
		case harness.RenderedStore:
			if d.SourcePath == "" {
				continue
			}
			if curTarget, lerr := os.Readlink(dst); lerr == nil && curTarget == d.SourcePath {
				continue
			}
			if info, lerr := os.Lstat(dst); lerr == nil && info.Mode()&fs.ModeSymlink == 0 {
				msg := fmt.Sprintf("%s isn't a file Mixtape made, so it was left alone", DisplayPath(home, dst))
				plan.Conflicts = append(plan.Conflicts, msg)
				plan.LeftAlone = append(plan.LeftAlone, msg)
				continue
			}
			plan.Actions = append(plan.Actions, Action{
				Kind:        ActionSymlink,
				Path:        dst,
				Target:      d.SourcePath,
				Description: fmt.Sprintf("link %s → %s", DisplayPath(home, dst), DisplayPath(home, d.SourcePath)),
			})
		case harness.RenderedFile:
			cur, readErr := safefs.ReadBoundedRegular(dst, 2*1024*1024)
			if readErr == nil && bytes.Equal(cur, rendered.Bytes) {
				continue
			}
			plan.Actions = append(plan.Actions, Action{
				Kind:        ActionWriteFile,
				Path:        dst,
				Bytes:       rendered.Bytes,
				Expected:    cur,
				HasExpected: readErr == nil,
				Mode:        0o644,
				Description: fmt.Sprintf("write %s", DisplayPath(home, dst)),
			})
		case harness.RenderedSkip:
		}
	}
}

func planCommandsCleanupAt(home, absDir string, managedRoots []string, plan *Plan) {
	entries, err := os.ReadDir(absDir)
	if err != nil {
		return
	}
	for _, e := range entries {
		p := filepath.Join(absDir, e.Name())
		info, lErr := os.Lstat(p)
		if lErr != nil || info.Mode()&fs.ModeSymlink == 0 {
			continue
		}
		target, rErr := os.Readlink(p)
		if rErr != nil {
			continue
		}
		if isUnderAnyRoot(target, managedRoots) {
			plan.Actions = append(plan.Actions, Action{
				Kind:        ActionRemoveLink,
				Path:        p,
				Description: fmt.Sprintf("remove link %s (it pointed at %s)", DisplayPath(home, p), DisplayPath(home, target)),
			})
		}
	}
}

func planHomeMCPAt(home string, kind harness.Kind, absPath string, mcp MCPDesired, managedRoots []string, knownPath string, cfgEdits *configComposer, plan *Plan) {
	mxtpBin := resolveMxtpBinary(home)
	repoRoots := append(slices.Clone(managedRoots), filepath.Join(home, "Knowledge"))
	coreKind := toCoreHarness(kind)

	var entries []harness.MCPEntry
	for _, srv := range mcp.Local {
		if !srv.AllowsMachine(mcp.Machine) || !srv.Wants(coreKind) {
			continue
		}
		missingReq := false
		for _, r := range srv.Requires {
			if _, err := os.Stat(catalog.ExpandHome(r, home)); err != nil {
				missingReq = true
				break
			}
		}
		if missingReq {
			continue
		}
		fromRepo := false
		for _, p := range catalog.PathsNamed(srv, home) {
			if isUnderAnyRoot(p, repoRoots) {
				fromRepo = true
				break
			}
		}
		if fromRepo {
			continue
		}
		slug, err := harness.NewSlug(srv.Name.String())
		if err != nil {
			continue
		}
		args := make([]string, len(srv.Args))
		for i, a := range srv.Args {
			args[i] = catalog.ExpandHome(a, home)
		}
		env := make(map[string]string, len(srv.Env))
		for k, v := range srv.Env {
			env[k] = catalog.ExpandHome(v, home)
		}
		entries = append(entries, harness.MCPEntry{
			Name:    slug,
			Command: catalog.ExpandHome(srv.Command, home),
			Args:    args,
			Env:     env,
		})
	}
	if mcp.Access != nil {
		appendGatewayEntries(kind, coreKind, mcp, mxtpBin, &entries)
	}

	if kind == harness.HarnessClaudeCode {
		planClaudeMCPPlugin(home, absPath, entries, plan)
		return
	}

	known := loadKnownMCP(knownPath)
	entriesCopy := slices.Clone(entries)
	var leave map[string]struct{}
	if mcp.Access == nil && len(mcp.Gateway) > 0 {
		leave = make(map[string]struct{})
		leave[harness.BuiltinServer] = struct{}{}
		leave[catalog.UnifiedGatewayEntry] = struct{}{}
		for _, gs := range mcp.Gateway {
			leave[gs.Name.String()] = struct{}{}
		}
	}

	cfgEdits.add(absPath, configStep{
		what:   "MCP servers",
		wanted: len(entriesCopy) > 0,
		render: func(cur []byte) (harness.Change, error) {
			if len(cur) == 0 && len(entriesCopy) == 0 {
				return harness.Unchanged(), nil
			}
			res, err := harness.RenderMCPKnown(kind, cur, entriesCopy, leave, known)
			if err != nil {
				return harness.Unchanged(), err
			}
			for _, name := range res.HandMade {
				msg := fmt.Sprintf("MCP server %s is set up by hand in %s, so Mixtape left it alone; remove it there to let Mixtape manage it", name, DisplayPath(home, absPath))
				plan.Conflicts = append(plan.Conflicts, msg)
				plan.LeftAlone = append(plan.LeftAlone, msg)
			}
			return res.Change, nil
		},
		after: func(changed bool) {
			if !changed || knownPath == "" {
				return
			}
			nextKnown := make(harness.Known)
			for _, e := range entriesCopy {
				fp := harness.Fingerprint(e)
				fps := nextKnown[e.Name.String()]
				if fps == nil {
					fps = map[string]struct{}{}
					nextKnown[e.Name.String()] = fps
				}
				fps[fp] = struct{}{}
			}
			if kb, mErr := marshalKnownMCP(nextKnown); mErr == nil {
				plan.Actions = append(plan.Actions, Action{
					Kind:        ActionWriteFile,
					Path:        knownPath,
					Bytes:       kb,
					Mode:        0o600,
					Description: fmt.Sprintf("write %s (record Mixtape's MCP servers)", DisplayPath(home, knownPath)),
				})
			}
		},
	})
}

// HomeCLIEntry is the JSON shape returned by `mxtp homes list --json`.
type HomeCLIEntry struct {
	Name    string `json:"name"`
	Harness string `json:"harness"`
	Dir     string `json:"dir"`
	EnvVar  string `json:"env_var"`
}

// RunHomesCLI manages `[[homes]]` entries in ~/.config/mixtape/client.toml:
// `mxtp homes list [--json]`, `mxtp homes add <name> <harness> <dir>`,
// `mxtp homes remove <name> <harness>`.
func RunHomesCLI(paths Paths, args []string, stdout io.Writer) error {
	if len(args) == 0 {
		args = []string{"list"}
	}
	sub := args[0]
	rest := args[1:]
	switch sub {
	case "list":
		asJSON := len(rest) == 1 && rest[0] == "--json"
		if len(rest) > 0 && !asJSON {
			return errors.New("usage: mxtp homes list [--json]")
		}
		cfg, err := LoadConfig(paths.Config)
		if err != nil {
			return err
		}
		entries := make([]HomeCLIEntry, 0, len(cfg.Homes))
		for _, h := range cfg.Homes {
			envVar := ""
			if l, ok := harness.HomeLayoutFor(h.Harness); ok {
				envVar = l.EnvVar
			}
			entries = append(entries, HomeCLIEntry{
				Name:    string(h.Name),
				Harness: toCoreHarness(h.Harness).ID(),
				Dir:     h.Dir,
				EnvVar:  envVar,
			})
		}
		if asJSON {
			b, mErr := json.MarshalIndent(entries, "", "  ")
			if mErr != nil {
				return mErr
			}
			writeLine(stdout, string(b))
			return nil
		}
		if len(entries) == 0 {
			writeLine(stdout, "No extra agent homes configured in client.toml.")
			return nil
		}
		for _, e := range entries {
			writeFmt(stdout, "%s  %s  %s (%s)\n", e.Name, e.Harness, e.Dir, e.EnvVar)
		}
		return nil

	case "add":
		if len(rest) != 3 {
			return errors.New("usage: mxtp homes add <name> <agent> <dir>")
		}
		name, err := kernel.NewSlug(strings.TrimSpace(rest[0]))
		if err != nil {
			return err
		}
		if name == catalog.DefaultHomeName {
			return fmt.Errorf("%q means each agent's standard folder; pick another name", name)
		}
		kind, ok := homeHarness(strings.TrimSpace(rest[1]))
		if !ok {
			return fmt.Errorf("agent %q does not support a second home", rest[1])
		}
		dir := strings.TrimSpace(rest[2])
		cand := HarnessHome{Name: name, Harness: kind, Dir: dir}
		if _, cErr := checkedHomeDir(paths.Home, cand); cErr != nil {
			return fmt.Errorf("can't use %s: %w", dir, cErr)
		}
		cfg, err := LoadConfig(paths.Config)
		if err != nil {
			return err
		}
		replaced := false
		for i := range cfg.Homes {
			if cfg.Homes[i].Name == name && cfg.Homes[i].Harness == kind {
				cfg.Homes[i].Dir = dir
				replaced = true
				break
			}
		}
		if !replaced {
			cfg.Homes = append(cfg.Homes, cand)
		}
		if err := cfg.Save(paths.Config); err != nil {
			return err
		}
		writeFmt(stdout, "Saved %s home %s (%s). Run `mxtp run` to sync it.\n", toCoreHarness(kind).ID(), name, dir)
		return nil

	case "remove":
		if len(rest) != 2 {
			return errors.New("usage: mxtp homes remove <name> <agent>")
		}
		name, err := kernel.NewSlug(strings.TrimSpace(rest[0]))
		if err != nil {
			return err
		}
		kind, ok := homeHarness(strings.TrimSpace(rest[1]))
		if !ok {
			return fmt.Errorf("unknown agent %q", rest[1])
		}
		cfg, err := LoadConfig(paths.Config)
		if err != nil {
			return err
		}
		before := len(cfg.Homes)
		cfg.Homes = slices.DeleteFunc(cfg.Homes, func(h HarnessHome) bool {
			return h.Name == name && h.Harness == kind
		})
		if len(cfg.Homes) == before {
			return fmt.Errorf("no %s home named %q in client.toml", toCoreHarness(kind).ID(), name)
		}
		if err := cfg.Save(paths.Config); err != nil {
			return err
		}
		writeFmt(stdout, "Removed %s home %s. The next `mxtp run` cleans up Mixtape's links and settings there.\n", toCoreHarness(kind).ID(), name)
		return nil

	default:
		return errors.New("usage: mxtp homes list [--json] | add <name> <agent> <dir> | remove <name> <agent>")
	}
}
