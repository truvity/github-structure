package registry

// gates.go — named branch rulesets, and the library's own gate shapes.
//
// TWO THINGS, ONE REFERENCE. A row's `branch_rulesets:` list takes, besides
// a one-off body, the NAME of something written once:
//
//   - a ruleset the org defines under `orgs.<org>.branch_rulesets:` (the
//     key is the ruleset's display name), exactly as a row names an org tag
//     ruleset; or
//   - one of the library's GATE SHAPES, which three estates each wrote out
//     in full: `config-repo`, `gitops` and `product`.
//
// A shape is parameterised by the org alone, through `orgs.<org>.gates:`,
// and only by names: team slugs and one App slug. Never an id — the id of
// an App is GitHub's fact and is resolved from the live installations at
// deploy, as it is for every other bypass App.
//
// LANDS ON THE ROWS AT LOAD. A reference resolves into exactly the rulesets
// it stands for, before validation, so the engine, the drift check and the
// preflight read the structs they always read. The rendered NAMES are the
// names the estates' rulesets carry today (default-branch, master-update,
// master-check, owner-approval, pr-approval), because the engine keys a
// live ruleset on repository + name: adopting a shape UPDATES the live
// ruleset, and a rename would replace it, with a window in which the branch
// has no gate at all.

import (
	"fmt"
	"reflect"
	"strings"

	"go.yaml.in/yaml/v3"
)

// The gate shapes the library ships, referenced by name from a row's
// `branch_rulesets:`.
const (
	// GateConfigRepo is the gate of a configuration repository whose
	// default branch only operators merge into: a code-owner-approved
	// default-branch ruleset (SRE bypasses through a pull request) beside a
	// master-update ruleset that lets only devops, SRE and org admins update
	// the branch. Needs gates.sre_team and gates.devops_team.
	GateConfigRepo = "config-repo"
	// GateGitops is the gate of a delivery repository an App writes by
	// direct push: master-check (one approval and the `check` context) and
	// owner-approval (one code owner's approval, stale ones dismissed), the
	// write-back App bypassing both and SRE bypassing through a pull
	// request. When gates.automation_app is set it renders a third,
	// master-update (only devops, SRE, org admins and the two Apps may
	// update the branch), because that App merges the promotion pull
	// requests and an auto-merge never applies a bypass, so the App must be
	// one. Needs gates.sre_team and gates.writeback_app; also
	// gates.devops_team and gates.automation_app for master-update.
	GateGitops = "gitops"
	// GateProduct is the `review: required` gate with a bypass team: the
	// pr-approval ruleset, plus gates.release_team merging through a pull
	// request, so a standing function can merge a reviewed repository's
	// pull request without being an organization admin. Unlike the other
	// two it renders no ruleset of its own: it sets the row's `review` and
	// `review_bypass_teams`, which is what renders pr-approval, so the row
	// needs no `review:` line. Needs gates.release_team.
	GateProduct = "product"
)

// GateShapeNames are the shapes the library ships, in a fixed order.
func GateShapeNames() []string { return []string{GateConfigRepo, GateGitops, GateProduct} }

func isGateShape(name string) bool {
	for _, shape := range GateShapeNames() {
		if shape == name {
			return true
		}
	}

	return false
}

// Gates are the names an org gives the library's gate shapes. Each shape
// uses some of them (see the Gate constants) and a reference to a shape
// whose parameter is empty is refused at load.
type Gates struct {
	// SRETeam is the org team slug of the standing operations function:
	// it merges a gated pull request through a pull request, never by push.
	SRETeam string `yaml:"sre_team,omitempty"`
	// DevopsTeam is the org team slug that, with the SRE team, may update a
	// config repository's default branch.
	DevopsTeam string `yaml:"devops_team,omitempty"`
	// ReleaseTeam is the org team slug that merges a `product` repository's
	// pull request past its review gate. It may be the same team as SRETeam.
	ReleaseTeam string `yaml:"release_team,omitempty"`
	// WritebackApp is the slug of the App that writes a delivery
	// repository's default branch by direct push (a promotion tool's
	// write-back App). A slug, resolved at deploy like every bypass App.
	WritebackApp string `yaml:"writeback_app,omitempty"`
	// AutomationApp is the slug of the App that merges a delivery
	// repository's promotion pull requests. Optional: when set, the gitops
	// shape also renders master-update, with this App and the write-back
	// App bypassing it; when unset, gitops renders its two rulesets only.
	// Setting it needs devops_team, which master-update names.
	AutomationApp string `yaml:"automation_app,omitempty"`
}

// need returns the parameter's value or an error naming where to set it.
func (g *Gates) need(login, shape, key string) (string, error) {
	var v string

	if g != nil {
		switch key {
		case "sre_team":
			v = g.SRETeam
		case "devops_team":
			v = g.DevopsTeam
		case "release_team":
			v = g.ReleaseTeam
		case "writeback_app":
			v = g.WritebackApp
		case "automation_app":
			v = g.AutomationApp
		}
	}

	if v == "" {
		return "", fmt.Errorf("gate shape %q needs orgs.%s.gates.%s, which is not set", shape, login, key)
	}

	return v, nil
}

// validate holds every parameter that is set to what it must be, whether or
// not a row uses it yet: a team that does not exist is a typo that waits for
// the first reference.
func (g *Gates) validate(login string, org *Org) error {
	if g == nil {
		return nil
	}

	for _, team := range []struct{ key, slug string }{
		{"sre_team", g.SRETeam}, {"devops_team", g.DevopsTeam}, {"release_team", g.ReleaseTeam},
	} {
		if team.slug == "" {
			continue
		}

		if _, ok := org.Teams[team.slug]; !ok {
			return fmt.Errorf("org %q: gates.%s %q is not in this org's teams", login, team.key, team.slug)
		}
	}

	for _, app := range []struct{ key, slug string }{
		{"writeback_app", g.WritebackApp}, {"automation_app", g.AutomationApp},
	} {
		if app.slug == "" {
			continue
		}

		if !slugPattern.MatchString(app.slug) {
			return fmt.Errorf("org %q: gates.%s %q is not an App slug", login, app.key, app.slug)
		}

		if err := refuseAppIDSpelling(app.slug); err != nil {
			return fmt.Errorf("org %q: gates.%s: %w", login, app.key, err)
		}
	}

	if g.AutomationApp != "" && g.AutomationApp == g.WritebackApp {
		return fmt.Errorf("org %q: gates.automation_app and gates.writeback_app are the same App %q —"+
			" they are two Apps (one pushes pins, one merges promotions); name each or leave automation_app out",
			login, g.AutomationApp)
	}

	return nil
}

// renderGate renders the rulesets of a ruleset-shaped gate. The product
// shape is not one (it sets row fields) and is refused here.
func (g *Gates) renderGate(login, shape string) ([]*BranchRuleset, error) {
	switch shape {
	case GateConfigRepo:
		sre, err := g.need(login, shape, "sre_team")
		if err != nil {
			return nil, err
		}

		devops, err := g.need(login, shape, "devops_team")
		if err != nil {
			return nil, err
		}

		return []*BranchRuleset{
			{
				Name:                      "default-branch",
				Pattern:                   DefaultBranchRef,
				RequiredApprovals:         1,
				RequireCodeOwnerReview:    true,
				DismissStaleReviewsOnPush: true,
				BlockDeletion:             true,
				BlockForcePush:            true,
				BypassTeams:               []string{sre},
			},
			{
				// Only devops, SRE and org admins update the branch:
				// engineers keep push for branches and pull requests, and
				// the team bypasses go through a pull request.
				Name:            "master-update",
				Pattern:         DefaultBranchRef,
				RestrictUpdates: true,
				BypassTeams:     []string{devops, sre},
				BypassOrgAdmins: true,
			},
		}, nil
	case GateGitops:
		sre, err := g.need(login, shape, "sre_team")
		if err != nil {
			return nil, err
		}

		app, err := g.need(login, shape, "writeback_app")
		if err != nil {
			return nil, err
		}

		rulesets := []*BranchRuleset{
			{
				Name:              "master-check",
				Pattern:           DefaultBranchRef,
				RequiredApprovals: 1,
				RequiredChecks:    []string{"check"},
				BypassApps:        []string{app},
				BypassOrgAdmins:   true,
				BypassTeams:       []string{sre},
			},
			{
				// A code owner's approval, not anyone's: which paths have an
				// owner is the repository's CODEOWNERS file. No org-admin
				// bypass, by design.
				Name:                      "owner-approval",
				Pattern:                   DefaultBranchRef,
				RequiredApprovals:         1,
				RequireCodeOwnerReview:    true,
				DismissStaleReviewsOnPush: true,
				BypassApps:                []string{app},
				BypassTeams:               []string{sre},
			},
		}

		if g == nil || g.AutomationApp == "" {
			return rulesets, nil
		}

		devops, err := g.need(login, shape, "devops_team")
		if err != nil {
			return nil, fmt.Errorf("%w (gates.automation_app is set, so gitops renders master-update, which names it)", err)
		}

		// Only devops, SRE, org admins and the two Apps update the branch.
		// The write-back App keeps its direct pin commits; the automation
		// App merges the promotion pull requests, and an auto-merge never
		// applies a bypass, so it must be one.
		return append(rulesets, &BranchRuleset{
			Name:            "master-update",
			Pattern:         DefaultBranchRef,
			RestrictUpdates: true,
			BypassApps:      []string{app, g.AutomationApp},
			BypassTeams:     []string{devops, sre},
			BypassOrgAdmins: true,
		}), nil
	default:
		return nil, fmt.Errorf("gate shape %q renders no ruleset of its own", shape)
	}
}

// sameBody reports whether two branch rulesets would render the same rules:
// everything but the name, which the caller has already matched. Lists
// compare in order, as the engine renders them in order.
func (rs *BranchRuleset) sameBody(o *BranchRuleset) bool {
	a, b := *rs, *o
	a.Name, b.Name = "", ""
	a.Ref, b.Ref = "", ""

	if !sameStrings(a.RequiredChecks, b.RequiredChecks) ||
		!sameStrings(a.BypassApps, b.BypassApps) ||
		!sameStrings(a.BypassTeams, b.BypassTeams) ||
		!sameStrings(a.AllowedMergeMethods, b.AllowedMergeMethods) {
		return false
	}

	switch {
	case (a.MergeQueue == nil) != (b.MergeQueue == nil):
		return false
	case a.MergeQueue != nil && *a.MergeQueue != *b.MergeQueue:
		return false
	}

	// What is left are scalars: compare them with the lists and the queue
	// cleared (nil and empty lists are the same statement, which the
	// comparisons above already say).
	a.RequiredChecks, b.RequiredChecks = nil, nil
	a.BypassApps, b.BypassApps = nil, nil
	a.BypassTeams, b.BypassTeams = nil, nil
	a.AllowedMergeMethods, b.AllowedMergeMethods = nil, nil
	a.MergeQueue, b.MergeQueue = nil, nil

	return reflect.DeepEqual(a, b)
}

// UnmarshalYAML lets a row's `branch_rulesets:` item be either a body or
// the NAME of an org-level ruleset or a gate shape. A bare string is a
// reference; a mapping is a body, decoded strictly.
func (rs *BranchRuleset) UnmarshalYAML(n *yaml.Node) error {
	if n.Kind == yaml.ScalarNode {
		if n.Value == "" {
			return fmt.Errorf("branch_rulesets: an empty name references nothing")
		}

		*rs = BranchRuleset{Ref: n.Value}

		return nil
	}

	if n.Kind != yaml.MappingNode {
		return fmt.Errorf("branch_rulesets: each item is a ruleset body or the name of an org-level one")
	}

	// A custom unmarshaller decodes through yaml.Node, which does not
	// inherit the loader's KnownFields, so the keys are held to the type by
	// hand, nested structs (merge_queue) included: a typo in a ruleset that
	// loaded silently would be the one field this file never rejects.
	if err := strictFields(n, reflect.TypeOf(BranchRuleset{}), ""); err != nil {
		return fmt.Errorf("branch_rulesets: %w", err)
	}

	// A named type with no methods, so Decode does not recurse into this
	// function.
	type body BranchRuleset

	var b body
	if err := n.Decode(&b); err != nil {
		return err
	}

	*rs = BranchRuleset(b)

	return nil
}

// strictFields refuses a mapping key the struct type has no yaml field for,
// recursing into struct-valued fields.
func strictFields(n *yaml.Node, t reflect.Type, path string) error {
	if n.Kind == yaml.AliasNode && n.Alias != nil {
		n = n.Alias
	}

	if n.Kind != yaml.MappingNode {
		return nil
	}

	fields := yamlFields(t)

	for i := 0; i+1 < len(n.Content); i += 2 {
		key := n.Content[i].Value
		if key == "<<" {
			continue
		}

		ft, ok := fields[key]
		if !ok {
			return fmt.Errorf("field %s%s not found in type registry.%s", path, key, t.Name())
		}

		if ft.Kind() == reflect.Pointer {
			ft = ft.Elem()
		}

		if ft.Kind() == reflect.Struct {
			if err := strictFields(n.Content[i+1], ft, path+key+"."); err != nil {
				return err
			}
		}
	}

	return nil
}

// yamlFields maps each YAML key of a struct type to its field's type.
func yamlFields(t reflect.Type) map[string]reflect.Type {
	out := map[string]reflect.Type{}

	for i := range t.NumField() {
		f := t.Field(i)

		name, _, _ := strings.Cut(f.Tag.Get("yaml"), ",")
		if name == "-" || !f.IsExported() {
			continue
		}

		if name == "" {
			name = strings.ToLower(f.Name)
		}

		out[name] = f.Type
	}

	return out
}

// resolveBranchRulesetRefs turns every by-name reference in a row's
// branch_rulesets into the ruleset(s) it stands for, and gives each org
// definition its name from its key. After this no BranchRuleset carries a
// Ref and the engine sees rows exactly as it did when every body was
// written inline.
//
// It also refuses the copies: a row body identical to the org's under the
// same name, or to what a gate shape renders under that shape's name. That
// is the duplication this exists to end. A body that DIFFERS is a one-off
// that shares a display name, which stays allowed for the reason the tag
// rulesets allow it: the name is the key of a live resource, and a forced
// rename would replace it.
func (c *Config) resolveBranchRulesetRefs() error {
	for _, login := range c.SortedOrgs() {
		org := c.Orgs[login]

		if err := org.Gates.validate(login, org); err != nil {
			return err
		}

		for _, name := range sortedKeys(org.BranchRulesets) {
			def := org.BranchRulesets[name]
			if def == nil {
				return fmt.Errorf("org %q: branch_rulesets %q: empty definition", login, name)
			}

			switch {
			case def.Ref != "":
				return fmt.Errorf("org %q: branch_rulesets %q: an org-level ruleset is a body, not a reference", login, name)
			case def.Name != "" && def.Name != name:
				return fmt.Errorf("org %q: branch_rulesets %q: name %q disagrees with the key — the key IS the name; drop the field",
					login, name, def.Name)
			case isGateShape(name):
				return fmt.Errorf("org %q: branch_rulesets %q: that is a built-in gate shape — a reference to it"+
					" would be ambiguous; name this ruleset otherwise", login, name)
			}

			def.Name = name
		}

		shapeBodies := map[string][]*BranchRuleset{}

		for _, shape := range GateShapeNames() {
			rendered, err := org.Gates.renderGate(login, shape)
			if err != nil {
				continue // a shape the org gave no parameters for has no body to copy
			}

			for _, rs := range rendered {
				shapeBodies[rs.Name] = append(shapeBodies[rs.Name], rs)
			}
		}

		for _, repoName := range org.SortedRepos() {
			if err := c.resolveRowBranchRulesets(login, repoName, org, shapeBodies); err != nil {
				return err
			}
		}
	}

	return nil
}

func (c *Config) resolveRowBranchRulesets(login, repoName string, org *Org, shapeBodies map[string][]*BranchRuleset) error {
	repo := org.Repos[repoName]
	if repo == nil || len(repo.BranchRulesets) == 0 {
		return nil
	}

	resolved := make([]*BranchRuleset, 0, len(repo.BranchRulesets))
	seenRefs := map[string]bool{}

	for _, rs := range repo.BranchRulesets {
		if rs == nil {
			resolved = append(resolved, rs)

			continue
		}

		if rs.Ref == "" {
			if def, defined := org.BranchRulesets[rs.Name]; defined && def.sameBody(rs) {
				return fmt.Errorf("org %q repo %q: branch ruleset %q is a copy of the org-level one —"+
					" reference it by name instead of writing the body again", login, repoName, rs.Name)
			}

			for _, shape := range shapeBodies[rs.Name] {
				if shape.sameBody(rs) {
					return fmt.Errorf("org %q repo %q: branch ruleset %q is a copy of what a built-in gate shape renders —"+
						" reference the shape (%s) by name instead of writing the body again",
						login, repoName, rs.Name, strings.Join(GateShapeNames(), ", "))
				}
			}

			resolved = append(resolved, rs)

			continue
		}

		if seenRefs[rs.Ref] {
			return fmt.Errorf("org %q repo %q: branch_rulesets references %q twice", login, repoName, rs.Ref)
		}

		seenRefs[rs.Ref] = true

		switch {
		case rs.Ref == GateProduct:
			if err := applyProductGate(login, repoName, org, repo); err != nil {
				return err
			}
		case isGateShape(rs.Ref):
			rendered, err := org.Gates.renderGate(login, rs.Ref)
			if err != nil {
				return fmt.Errorf("org %q repo %q: branch_rulesets: %w", login, repoName, err)
			}

			resolved = append(resolved, rendered...)
		default:
			def, ok := org.BranchRulesets[rs.Ref]
			if !ok {
				return fmt.Errorf("org %q repo %q: branch_rulesets references %q, which the org does not define"+
					" and is not a built-in gate shape (%s)", login, repoName, rs.Ref, strings.Join(GateShapeNames(), ", "))
			}

			copied := *def
			resolved = append(resolved, &copied)
		}
	}

	if len(resolved) == 0 {
		// Only `product` was referenced: the row has no ruleset of its own.
		resolved = nil
	}

	repo.BranchRulesets = resolved

	return nil
}

// applyProductGate is the `product` shape: the review gate with a bypass
// team, landed on the row as the two fields that render it.
func applyProductGate(login, repoName string, org *Org, repo *Repo) error {
	team, err := org.Gates.need(login, GateProduct, "release_team")
	if err != nil {
		return fmt.Errorf("org %q repo %q: branch_rulesets: %w", login, repoName, err)
	}

	switch {
	case repo.Archived:
		return fmt.Errorf("org %q repo %q: archived, so the %q gate does nothing — an archived repository is"+
			" read-only and takes no pull requests. Delete the reference, or unarchive", login, repoName, GateProduct)
	case repo.Review == ReviewNone:
		return fmt.Errorf("org %q repo %q: the %q gate IS `review: %s` with a bypass team, and the row says `review: %s` —"+
			" drop one of them", login, repoName, GateProduct, ReviewRequired, ReviewNone)
	case repo.ReviewBypassTeams != nil:
		return fmt.Errorf("org %q repo %q: the %q gate names its bypass team (gates.release_team) and the row"+
			" also writes review_bypass_teams — keep one", login, repoName, GateProduct)
	}

	repo.Review = ReviewRequired
	repo.ReviewBypassTeams = []string{team}

	return nil
}
