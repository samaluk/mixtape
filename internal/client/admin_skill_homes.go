package client

import (
	"context"
	"errors"
	"fmt"
	"strings"
)

// runSkillsHomes shows or changes which agent homes a global skill is off for:
// `mxtp skills homes <name> [--off H | --on H | --reset] [--public] [--json]`.
func (r *adminRunner) runSkillsHomes(ctx context.Context, raw []string) error {
	a := parsedAdminArgs{values: map[string]string{}, flags: map[string]bool{}}
	var body map[string]any
	for len(raw) > 0 {
		word := raw[0]
		raw = raw[1:]
		flag, val, hasVal := strings.Cut(word, "=")
		switch {
		case flag == "--json" || flag == "--public":
			a.flags[flag] = true
		case flag == "--off" || flag == "--on" || flag == "--reset":
			if body != nil {
				return errors.New("pick one of --off, --on, or --reset")
			}
			if flag == "--reset" {
				body = map[string]any{"reset": true}
				continue
			}
			if !hasVal {
				if len(raw) == 0 {
					return fmt.Errorf("%s needs a home name", flag)
				}
				val, raw = raw[0], raw[1:]
			}
			body = map[string]any{"home": val, "on": flag == "--on"}
		case strings.HasPrefix(flag, "--"):
			return fmt.Errorf("%s isn't an option here", flag)
		default:
			a.words = append(a.words, word)
		}
	}
	if len(a.words) != 1 {
		return errors.New("name one skill")
	}
	name, err := safeSeg(a.words[0], "skill")
	if err != nil {
		return err
	}
	scope, err := r.resolveSkillHome(ctx, a, name)
	if err != nil {
		return err
	}
	path := fmt.Sprintf("/api/admin/skills/%s/%s/homes", scope, name)
	if body != nil {
		v, postErr := r.http.AdminCall(ctx, r.hub, r.token, "POST", path, body)
		if postErr != nil {
			return postErr
		}
		return r.printResp(a, v, "Updated agent homes.")
	}
	v, err := r.http.AdminCall(ctx, r.hub, r.token, "GET", path, nil)
	if err != nil {
		return err
	}
	if a.isJSON() {
		return writePrettyJSON(r.stdout, v)
	}
	if off := jsonStrList(v["homes_off"]); len(off) > 0 {
		writeFmt(r.stdout, "%s: off in %s\n", name, strings.Join(off, ", "))
	} else {
		writeFmt(r.stdout, "%s: on in every agent home.\n", name)
	}
	return nil
}
