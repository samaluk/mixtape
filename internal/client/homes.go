package client

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/n0mahd/mixtape/internal/core/catalog"
	"github.com/n0mahd/mixtape/internal/core/kernel"
	"github.com/n0mahd/mixtape/internal/harness"
	"github.com/n0mahd/mixtape/internal/safefs"
)

// HarnessHome is one `[[homes]]` entry in client.toml: a second home of a harness on
// this machine. Entries with the same Name on different harnesses are switched together.
type HarnessHome struct {
	Name    kernel.Slug
	Harness harness.Kind
	Dir     string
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

// planExtraHomes links skills into each `[[homes]]` folder. A home gets a link only for
// what its harness doesn't already read from a shared folder, and a switch in the home's
// own file for what it reads there but shouldn't use.
func planExtraHomes(home string, desired Desired, placed map[string][]string, managedRoots []string, cfgEdits *configComposer, plan *Plan) {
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
		planSkillDir(home, filepath.Join(dir, layout.SkillDir), want, managedRoots, plan)
		if layout.SwitchFile != "" {
			addSkillSwitches(cfgEdits, filepath.Join(dir, layout.SwitchFile), h.Harness, off)
		}
	}
}
