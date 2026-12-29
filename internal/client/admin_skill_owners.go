package client

import (
	"context"
	"errors"
	"fmt"
	"strings"
)

// runSkillsOwners shows or changes which git remote owners a global skill is limited to:
// `mxtp skills owners <name> [--add host/owner | --remove host/owner | --reset] [--public] [--json]`.
func (r *adminRunner) runSkillsOwners(ctx context.Context, raw []string) error {
	a := parsedAdminArgs{values: map[string]string{}, flags: map[string]bool{}}
	var body map[string]any
	for len(raw) > 0 {
		word := raw[0]
		raw = raw[1:]
		flag, val, hasVal := strings.Cut(word, "=")
		switch {
		case flag == "--json" || flag == "--public":
			a.flags[flag] = true
		case flag == "--add" || flag == "--remove" || flag == "--reset":
			if body != nil {
				return errors.New("pick one of --add, --remove, or --reset")
			}
			if flag == "--reset" {
				body = map[string]any{"reset": true}
				continue
			}
			if !hasVal {
				if len(raw) == 0 {
					return fmt.Errorf("%s needs an owner (for example github.com/acme)", flag)
				}
				val, raw = raw[0], raw[1:]
			}
			body = map[string]any{"owner": val, "on": flag == "--add"}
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
	path := fmt.Sprintf("/api/admin/skills/%s/%s/owners", scope, name)
	if body != nil {
		v, postErr := r.http.AdminCall(ctx, r.hub, r.token, "POST", path, body)
		if postErr != nil {
			return postErr
		}
		return r.printResp(a, v, "Updated owner limits.")
	}
	v, err := r.http.AdminCall(ctx, r.hub, r.token, "GET", path, nil)
	if err != nil {
		return err
	}
	if a.isJSON() {
		return writePrettyJSON(r.stdout, v)
	}
	if owners := jsonStrList(v["only_owners"]); len(owners) > 0 {
		writeFmt(r.stdout, "%s: only in %s\n", name, strings.Join(owners, ", "))
	} else {
		writeFmt(r.stdout, "%s: not limited to any git owner.\n", name)
	}
	return nil
}
