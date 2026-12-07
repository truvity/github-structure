package registry_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	registry "github.com/truvity/github-structure/pkg/registry"
)

// The gate shapes and the org's named branch rulesets resolve, at load,
// into exactly the rows they replace. The proof is the same as for every
// other thing written once: the Config an estate gets from a reference is
// indistinguishable from the one where every body was written inline, so
// adopting one changes nothing the engine applies, the rendered names
// included (the engine keys a live ruleset on repository + name).

const gatesOrg = `    gates:
      sre_team: role-sre
      devops_team: role-devops
      release_team: role-release
      writeback_app: example-writeback
`

// gateRegistry is the `minimal` registry without presets (the built-ins
// apply), with the three platform teams added, `orgExtra` laid before the
// org's repos and `repos` as its rows.
func gateRegistry(orgExtra, repos string) string {
	body := builtinFree()

	body = strings.Replace(body, "    teams:\n      management:\n        privacy: closed\n",
		"    teams:\n      management:\n        privacy: closed\n"+
			"      role-sre:\n        privacy: closed\n"+
			"      role-devops:\n        privacy: closed\n"+
			"      role-release:\n        privacy: closed\n", 1)

	rows := `    repos:
      widget:
        preset: public
        access: [managers]
      gadget:
        preset: private
        access: [managers]
`
	if !strings.Contains(body, rows) {
		panic("gateRegistry: the base registry changed shape")
	}

	return strings.Replace(body, rows, orgExtra+"    repos:\n"+repos, 1)
}

func row(name, extra string) string {
	return "      " + name + ":\n        preset: private\n" + extra
}

const (
	inlineConfigRepo = `        branch_rulesets:
          - name: default-branch
            pattern: ~DEFAULT_BRANCH
            required_approvals: 1
            require_code_owner_review: true
            dismiss_stale_reviews_on_push: true
            block_deletion: true
            block_force_push: true
            bypass_teams: [role-sre]
          - name: master-update
            pattern: ~DEFAULT_BRANCH
            restrict_updates: true
            bypass_teams: [role-devops, role-sre]
            bypass_org_admins: true
`
	inlineGitops = `        branch_rulesets:
          - name: master-check
            pattern: ~DEFAULT_BRANCH
            required_approvals: 1
            required_checks: [check]
            bypass_apps: [example-writeback]
            bypass_org_admins: true
            bypass_teams: [role-sre]
          - name: owner-approval
            pattern: ~DEFAULT_BRANCH
            required_approvals: 1
            require_code_owner_review: true
            dismiss_stale_reviews_on_push: true
            bypass_apps: [example-writeback]
            bypass_teams: [role-sre]
`
)

// resolvedLike asserts two registries hold the same rows, resolved the
// same, down to the JSON a resolved-state dump prints.
func resolvedLike(t *testing.T, want, got *registry.Config, repos ...string) {
	t.Helper()

	assert.Equal(t, want.Orgs["acme"].Repos, got.Orgs["acme"].Repos, "the engine must see the rows it always saw")

	for _, name := range repos {
		w, ok := want.ResolveRepo("acme", name)
		require.True(t, ok)

		g, ok := got.ResolveRepo("acme", name)
		require.True(t, ok)

		wj, err := json.Marshal(w)
		require.NoError(t, err)

		gj, err := json.Marshal(g)
		require.NoError(t, err)

		assert.Equal(t, string(wj), string(gj), "resolved state of %s", name)
	}
}

func TestGateConfigRepoResolvesLikeInlineBodies(t *testing.T) {
	inline, err := load(t, gateRegistry("", row("nexus", inlineConfigRepo)))
	require.NoError(t, err)

	shaped, err := load(t, gateRegistry(gatesOrg, row("nexus", "        branch_rulesets: [config-repo]\n")))
	require.NoError(t, err)

	resolvedLike(t, inline, shaped, "nexus")

	got := shaped.Orgs["acme"].Repos["nexus"].BranchRulesets
	require.Len(t, got, 2)
	assert.Equal(t, []string{"default-branch", "master-update"}, []string{got[0].Name, got[1].Name},
		"the names are the live ones: a different name would replace the live ruleset")

	for _, rs := range got {
		assert.Empty(t, rs.Ref, "a loaded Config never carries a reference")
	}
}

func TestGateGitopsResolvesLikeInlineBodies(t *testing.T) {
	inline, err := load(t, gateRegistry("", row("gitops", inlineGitops)))
	require.NoError(t, err)

	shaped, err := load(t, gateRegistry(gatesOrg, row("gitops", "        branch_rulesets: [gitops]\n")))
	require.NoError(t, err)

	resolvedLike(t, inline, shaped, "gitops")

	got := shaped.Orgs["acme"].Repos["gitops"].BranchRulesets
	require.Len(t, got, 2)
	assert.Equal(t, []string{"master-check", "owner-approval"}, []string{got[0].Name, got[1].Name})
}

func TestGateShapeBesideAOneOffKeepsRowOrder(t *testing.T) {
	// The gitops row's own master-update (it names two Apps) stays inline
	// beside the shape; the shape's rulesets land where the reference sat.
	oneOff := `          - name: master-update
            pattern: ~DEFAULT_BRANCH
            restrict_updates: true
            bypass_apps: [example-writeback, example-automation]
            bypass_teams: [role-devops, role-sre]
            bypass_org_admins: true
`

	inline, err := load(t, gateRegistry("", row("gitops", inlineGitops+oneOff)))
	require.NoError(t, err)

	shaped, err := load(t, gateRegistry(gatesOrg, row("gitops", "        branch_rulesets:\n          - gitops\n"+oneOff)))
	require.NoError(t, err)

	resolvedLike(t, inline, shaped, "gitops")
}

func TestGateProductResolvesLikeReviewRequiredWithABypassTeam(t *testing.T) {
	inline, err := load(t, gateRegistry("", row("service", "        review: required\n        review_bypass_teams: [role-release]\n")))
	require.NoError(t, err)

	shaped, err := load(t, gateRegistry(gatesOrg, row("service", "        branch_rulesets: [product]\n")))
	require.NoError(t, err)

	resolvedLike(t, inline, shaped, "service")

	got, _ := shaped.ResolveRepo("acme", "service")
	assert.Equal(t, registry.ReviewRequired, got.Review)
	assert.Equal(t, []string{"role-release"}, got.ReviewBypassTeams)
	assert.Empty(t, shaped.Orgs["acme"].Repos["service"].BranchRulesets, "product renders pr-approval through the review gate, not as a row")

	gate := registry.ReviewGate(got)
	require.NotNil(t, gate)
	assert.Equal(t, registry.ReviewRulesetName, gate.Name, "the live name: adopting updates the ruleset, never replaces it")
	assert.Equal(t, []string{"role-release"}, gate.BypassTeams)
	assert.True(t, gate.BypassOrgAdmins, "the org admins keep their bypass")
}

func TestGateProductMayRepeatReviewRequiredOnTheRow(t *testing.T) {
	_, err := load(t, gateRegistry(gatesOrg, row("service", "        review: required\n        branch_rulesets: [product]\n")))
	require.NoError(t, err)
}

func TestNamedBranchRulesetResolvesLikeAnInlineOne(t *testing.T) {
	named := `    branch_rulesets:
      default-branch:
        pattern: ~DEFAULT_BRANCH
        required_approvals: 1
        dismiss_stale_reviews_on_push: true
        require_code_owner_review: true
        bypass_teams: [role-sre]
`
	inline := `        branch_rulesets:
          - name: default-branch
            pattern: ~DEFAULT_BRANCH
            required_approvals: 1
            dismiss_stale_reviews_on_push: true
            require_code_owner_review: true
            bypass_teams: [role-sre]
`

	want, err := load(t, gateRegistry("", row("a", inline)+row("b", inline)))
	require.NoError(t, err)

	got, err := load(t, gateRegistry(named, row("a", "        branch_rulesets: [default-branch]\n")+
		row("b", "        branch_rulesets: [default-branch]\n")))
	require.NoError(t, err)

	resolvedLike(t, want, got, "a", "b")

	org := got.Orgs["acme"]
	assert.Equal(t, "default-branch", org.BranchRulesets["default-branch"].Name, "the key is the name")
	assert.NotSame(t, org.Repos["a"].BranchRulesets[0], org.Repos["b"].BranchRulesets[0], "one struct per row, never aliased")
	assert.NotSame(t, org.BranchRulesets["default-branch"], org.Repos["a"].BranchRulesets[0])
}

func TestNamedBranchRulesetKeyMayRepeatItsName(t *testing.T) {
	named := `    branch_rulesets:
      guard:
        name: guard
        pattern: ~DEFAULT_BRANCH
        required_approvals: 1
        bypass_teams: [role-sre]
`
	_, err := load(t, gateRegistry(named, row("a", "        branch_rulesets: [guard]\n")))
	require.NoError(t, err)
}

func TestAnInlineBodyDifferingFromTheNamedOneIsAOneOff(t *testing.T) {
	named := `    branch_rulesets:
      guard:
        pattern: ~DEFAULT_BRANCH
        required_approvals: 1
        bypass_teams: [role-sre]
`
	oneOff := `        branch_rulesets:
          - name: guard
            pattern: ~DEFAULT_BRANCH
            required_approvals: 2
            bypass_teams: [role-sre]
`

	cfg, err := load(t, gateRegistry(named, row("a", oneOff)))
	require.NoError(t, err, "a deliberate deviation keeps its live name instead of forcing a replacement")
	assert.Equal(t, 2, cfg.Orgs["acme"].Repos["a"].BranchRulesets[0].RequiredApprovals)
}

func TestAnInlineBodyDifferingFromAShapeUnderItsNameIsAOneOff(t *testing.T) {
	// An estate's default-branch has no block_deletion/block_force_push:
	// until that estate adopts the shape its row is a deviation, not a copy.
	oneOff := `        branch_rulesets:
          - name: default-branch
            pattern: ~DEFAULT_BRANCH
            required_approvals: 1
            dismiss_stale_reviews_on_push: true
            require_code_owner_review: true
            bypass_teams: [role-sre]
`

	_, err := load(t, gateRegistry(gatesOrg, row("nexus", oneOff)))
	require.NoError(t, err)
}

func TestBranchRulesetRefusals(t *testing.T) {
	const useShape = "        branch_rulesets: [config-repo]\n"

	for name, tc := range map[string]struct {
		org  string
		repo string
		want string
	}{
		// A reference whose parameter is missing.
		"config-repo without gates": {"", row("a", useShape),
			`gate shape "config-repo" needs orgs.acme.gates.sre_team`},
		"config-repo without devops_team": {strings.Replace(gatesOrg, "      devops_team: role-devops\n", "", 1), row("a", useShape),
			`gate shape "config-repo" needs orgs.acme.gates.devops_team, which is not set`},
		"gitops without writeback_app": {strings.Replace(gatesOrg, "      writeback_app: example-writeback\n", "", 1),
			row("a", "        branch_rulesets: [gitops]\n"),
			`gate shape "gitops" needs orgs.acme.gates.writeback_app, which is not set`},
		"gitops without sre_team": {strings.Replace(gatesOrg, "      sre_team: role-sre\n", "", 1),
			row("a", "        branch_rulesets: [gitops]\n"),
			`gate shape "gitops" needs orgs.acme.gates.sre_team`},
		"product without release_team": {strings.Replace(gatesOrg, "      release_team: role-release\n", "", 1),
			row("a", "        branch_rulesets: [product]\n"),
			`gate shape "product" needs orgs.acme.gates.release_team, which is not set`},

		// The parameters themselves.
		"a gates team the org lacks": {strings.Replace(gatesOrg, "role-sre", "role-nobody", 1), row("a", ""),
			`gates.sre_team "role-nobody" is not in this org's teams`},
		"a gates release team the org lacks": {strings.Replace(gatesOrg, "role-release", "role-nobody", 1), row("a", ""),
			`gates.release_team "role-nobody" is not in this org's teams`},
		"a gates App spelled as an id": {strings.Replace(gatesOrg, "example-writeback", "4597170", 1), row("a", ""),
			`gates.writeback_app`},
		"a gates App that is no slug": {strings.Replace(gatesOrg, "example-writeback", "not a slug", 1), row("a", ""),
			`gates.writeback_app "not a slug" is not an App slug`},
		"an unknown gates key": {strings.Replace(gatesOrg, "sre_team:", "sre_squad:", 1), row("a", ""),
			`sre_squad`},

		// What a row may reference.
		"an unknown reference": {gatesOrg, row("a", "        branch_rulesets: [nowhere]\n"),
			`references "nowhere", which the org does not define and is not a built-in gate shape`},
		"a reference listed twice": {gatesOrg, row("a", "        branch_rulesets: [config-repo, config-repo]\n"),
			`references "config-repo" twice`},
		"a shape and a one-off of the same name": {gatesOrg, row("a", "        branch_rulesets:\n          - config-repo\n"+`          - name: master-update
            pattern: ~DEFAULT_BRANCH
            restrict_updates: true
            bypass_org_admins: true
`), `branch ruleset "master-update" declared twice`},
		"two inline rulesets of one name": {"", row("a", `        branch_rulesets:
          - {name: x, pattern: ~DEFAULT_BRANCH, required_checks: [check], bypass_org_admins: true}
          - {name: x, pattern: ~DEFAULT_BRANCH, block_deletion: true, bypass_org_admins: true}
`), `branch ruleset "x" declared twice`},

		// The copies.
		"a copy of an org ruleset": {`    branch_rulesets:
      guard: {pattern: ~DEFAULT_BRANCH, required_approvals: 1, bypass_org_admins: true}
`, row("a", `        branch_rulesets:
          - {name: guard, pattern: ~DEFAULT_BRANCH, required_approvals: 1, bypass_org_admins: true}
`), `branch ruleset "guard" is a copy of the org-level one`},
		"a copy of a shape's ruleset": {gatesOrg, row("a", `        branch_rulesets:
          - name: master-check
            pattern: ~DEFAULT_BRANCH
            required_approvals: 1
            required_checks: [check]
            bypass_apps: [example-writeback]
            bypass_org_admins: true
            bypass_teams: [role-sre]
`), `branch ruleset "master-check" is a copy of what a built-in gate shape renders`},

		// The org's own definitions.
		"an org ruleset named like a shape": {`    branch_rulesets:
      config-repo: {pattern: ~DEFAULT_BRANCH, block_deletion: true, bypass_org_admins: true}
`, row("a", ""), `"config-repo": that is a built-in gate shape`},
		"an org ruleset whose name disagrees with its key": {`    branch_rulesets:
      guard: {name: other, pattern: ~DEFAULT_BRANCH, block_deletion: true, bypass_org_admins: true}
`, row("a", ""), `name "other" disagrees with the key`},
		"an org ruleset that is a reference": {`    branch_rulesets:
      guard: config-repo
`, row("a", ""), `an org-level ruleset is a body, not a reference`},
		"an empty org ruleset": {`    branch_rulesets:
      guard:
`, row("a", ""), `empty definition`},
		"an org ruleset with no bypass": {`    branch_rulesets:
      guard: {pattern: ~DEFAULT_BRANCH, block_deletion: true}
`, row("a", ""), `org "acme" branch_rulesets: branch ruleset "guard": a bypass is required`},
		"an org ruleset naming an unknown team": {`    branch_rulesets:
      guard: {pattern: ~DEFAULT_BRANCH, block_deletion: true, bypass_teams: [role-nobody]}
`, row("a", ""), `branch ruleset "guard": bypass team "role-nobody" is not in this org's teams`},
		"an org ruleset naming an App by id": {`    branch_rulesets:
      guard: {pattern: ~DEFAULT_BRANCH, block_deletion: true, bypass_apps: ["123"]}
`, row("a", ""), `looks like a GitHub App database id`},
		"an org ruleset with no pattern": {`    branch_rulesets:
      guard: {block_deletion: true, bypass_org_admins: true}
`, row("a", ""), `branch ruleset "guard": pattern is required`},
		"an org ruleset enforcing nothing": {`    branch_rulesets:
      guard: {pattern: ~DEFAULT_BRANCH, bypass_org_admins: true}
`, row("a", ""), `a ruleset enforcing nothing is noise`},

		// A body is read strictly, nested keys included.
		"a typo in a row body": {"", row("a", `        branch_rulesets:
          - {name: x, pattern: ~DEFAULT_BRANCH, block_deletion: true, bypass_org_admin: true}
`), `field bypass_org_admin not found`},
		"a typo in an org body": {`    branch_rulesets:
      guard: {pattern: ~DEFAULT_BRANCH, block_deletion: true, bypass_org_admin: true}
`, row("a", ""), `field bypass_org_admin not found`},
		"a typo inside a merge queue": {"", row("a", `        branch_rulesets:
          - name: x
            pattern: ~DEFAULT_BRANCH
            bypass_org_admins: true
            merge_queue: {merge_methd: SQUASH}
`), `field merge_queue.merge_methd not found`},
		"a reference written as a list": {"", row("a", "        branch_rulesets:\n          - [x]\n"),
			`each item is a ruleset body or the name of an org-level one`},
		"an empty reference": {"", row("a", "        branch_rulesets:\n          - \"\"\n"),
			`an empty name references nothing`},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := load(t, gateRegistry(tc.org, tc.repo))
			require.Error(t, err)
			assert.Contains(t, err.Error(), tc.want)
		})
	}
}

func TestProductGateRefusals(t *testing.T) {
	for name, tc := range map[string]struct {
		repo string
		want string
	}{
		"beside review: none": {
			"        review: none\n        branch_rulesets: [product]\n",
			`the "product" gate IS ` + "`review: required`" + ` with a bypass team, and the row says ` + "`review: none`",
		},
		"beside review_bypass_teams": {
			"        review_bypass_teams: [role-sre]\n        branch_rulesets: [product]\n",
			`the "product" gate names its bypass team (gates.release_team)`,
		},
		"on an archived row": {
			"        archived: true\n        branch_rulesets: [product]\n",
			`archived, so the "product" gate does nothing`,
		},
		"twice": {
			"        branch_rulesets: [product, product]\n",
			`references "product" twice`,
		},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := load(t, gateRegistry(gatesOrg, row("a", tc.repo)))
			require.Error(t, err)
			assert.Contains(t, err.Error(), tc.want)
		})
	}
}

// ── review_bypass_teams ────────────────────────────────────────────────

func TestReviewBypassTeamsRefusals(t *testing.T) {
	for name, tc := range map[string]struct {
		repo string
		want string
	}{
		"without review: required": {
			"        review_bypass_teams: [role-sre]\n",
			`review_bypass_teams [role-sre] but review is "none"`,
		},
		"beside review: none": {
			"        review: none\n        review_bypass_teams: [role-sre]\n",
			`review_bypass_teams [role-sre] but review is "none"`,
		},
		"a team the org lacks": {
			"        review: required\n        review_bypass_teams: [role-nobody]\n",
			`review_bypass_teams: team "role-nobody" is not in this org's teams`,
		},
		"a team listed twice": {
			"        review: required\n        review_bypass_teams: [role-sre, role-sre]\n",
			`review_bypass_teams: "role-sre" is listed twice`,
		},
		"a name that is no slug": {
			"        review: required\n        review_bypass_teams: [\"not a slug\"]\n",
			`review_bypass_teams: "not a slug" is not a team slug`,
		},
		"in overrides": {
			"        review: required\n        reason: r\n        overrides:\n          review_bypass_teams: [role-sre]\n",
			`review_bypass_teams belongs on the repository row, not in overrides`,
		},
		"on an archived row": {
			"        archived: true\n        review_bypass_teams: [role-sre]\n",
			`archived, so review_bypass_teams does nothing`,
		},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := load(t, gateRegistry("", row("a", tc.repo)))
			require.Error(t, err)
			assert.Contains(t, err.Error(), tc.want)
		})
	}
}

func TestReviewBypassTeamsOnAPreset(t *testing.T) {
	preset := `
  reviewed:
    review: required
    review_bypass_teams: [role-release]
    protection: {enabled: true, required_checks: [check]}
`
	body := withPresets(gateRegistry("", row("inherits", "")+row("opts-out", "")+row("own", "")), preset)
	body = strings.Replace(body, "      inherits:\n        preset: private\n", "      inherits:\n        preset: reviewed\n", 1)
	body = strings.Replace(body, "      opts-out:\n        preset: private\n", "      opts-out:\n        preset: reviewed\n        review_bypass_teams: []\n", 1)
	body = strings.Replace(body, "      own:\n        preset: private\n", "      own:\n        preset: reviewed\n        review_bypass_teams: [role-sre]\n", 1)

	cfg, err := load(t, body)
	require.NoError(t, err)

	inherits, _ := cfg.ResolveRepo("acme", "inherits")
	assert.Equal(t, []string{"role-release"}, inherits.ReviewBypassTeams, "silence inherits the preset's")

	optsOut, _ := cfg.ResolveRepo("acme", "opts-out")
	assert.Empty(t, optsOut.ReviewBypassTeams, "an explicit empty list opts out, deliberately")
	assert.Nil(t, registry.ReviewGate(optsOut).BypassTeams)

	own, _ := cfg.ResolveRepo("acme", "own")
	assert.Equal(t, []string{"role-sre"}, own.ReviewBypassTeams, "the row wins")
}

func TestReviewBypassTeamsOnAPresetRefusals(t *testing.T) {
	for name, tc := range map[string]struct {
		preset string
		want   string
	}{
		"without review: required": {`
  reviewed:
    review: none
    review_bypass_teams: [role-release]
`, `preset "reviewed": review_bypass_teams needs`},
		"with no review at all": {`
  reviewed:
    review_bypass_teams: [role-release]
`, `preset "reviewed": review_bypass_teams needs`},
		"a team listed twice": {`
  reviewed:
    review: required
    review_bypass_teams: [role-release, role-release]
`, `preset "reviewed": review_bypass_teams: "role-release" is listed twice`},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := load(t, withPresets(gateRegistry("", row("a", "")), tc.preset))
			require.Error(t, err)
			assert.Contains(t, err.Error(), tc.want)
		})
	}
}

func TestReviewGateCarriesTheBypassTeamsWithoutAliasing(t *testing.T) {
	r := registry.Resolved{Review: registry.ReviewRequired, ReviewBypassTeams: []string{"role-release"}}

	gate := registry.ReviewGate(r)
	require.NotNil(t, gate)
	assert.Equal(t, []string{"role-release"}, gate.BypassTeams)

	gate.BypassTeams[0] = "changed"

	assert.Equal(t, []string{"role-release"}, r.ReviewBypassTeams, "the gate is a copy; resolving must not be writable through it")
}

func TestReviewGateWithoutBypassTeamsIsAsItWas(t *testing.T) {
	gate := registry.ReviewGate(registry.Resolved{Review: registry.ReviewRequired})
	require.NotNil(t, gate)
	assert.Empty(t, gate.BypassTeams)
	assert.True(t, gate.BypassOrgAdmins)
}

func TestResolvedStateOmitsBypassTeamsWhereNoneAreNamed(t *testing.T) {
	cfg, err := load(t, gateRegistry("", row("a", "        review: required\n")))
	require.NoError(t, err)

	got, _ := cfg.ResolveRepo("acme", "a")

	out, err := json.Marshal(got)
	require.NoError(t, err)
	assert.NotContains(t, string(out), "ReviewBypassTeams", "an estate that names none dumps the state it always dumped")
}

// ── review_bypass_apps ─────────────────────────────────────────────────

func TestReviewBypassAppsRefusals(t *testing.T) {
	for name, tc := range map[string]struct {
		repo string
		want string
	}{
		"without review: required": {
			"        review_bypass_apps: [ci-bot]\n",
			`review_bypass_apps [ci-bot] but review is "none"`,
		},
		"beside review: none": {
			"        review: none\n        review_bypass_apps: [ci-bot]\n",
			`review_bypass_apps [ci-bot] but review is "none"`,
		},
		"an App listed twice": {
			"        review: required\n        review_bypass_apps: [ci-bot, ci-bot]\n",
			`review_bypass_apps: "ci-bot" is listed twice`,
		},
		"a name that is no slug": {
			"        review: required\n        review_bypass_apps: [\"not a slug\"]\n",
			`review_bypass_apps: "not a slug" is not an App slug`,
		},
		"a database id, which bypass_apps refuses too": {
			"        review: required\n        review_bypass_apps: [\"4597170\"]\n",
			`looks like a GitHub App database id`,
		},
		"in overrides": {
			"        review: required\n        reason: r\n        overrides:\n          review_bypass_apps: [ci-bot]\n",
			`review_bypass_apps belongs on the repository row, not in overrides`,
		},
		"on an archived row": {
			"        archived: true\n        review_bypass_apps: [ci-bot]\n",
			`archived, so review_bypass_apps does nothing`,
		},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := load(t, gateRegistry("", row("a", tc.repo)))
			require.Error(t, err)
			assert.Contains(t, err.Error(), tc.want)
		})
	}
}

func TestReviewBypassAppsOnARow(t *testing.T) {
	rows := row("a", "        review: required\n        review_bypass_apps: [ci-bot, other-bot]\n") +
		row("b", "        review: required\n")

	cfg, err := load(t, gateRegistry("", rows))
	require.NoError(t, err)

	a, _ := cfg.ResolveRepo("acme", "a")
	assert.Equal(t, []string{"ci-bot", "other-bot"}, a.ReviewBypassApps)

	gate := registry.ReviewGate(a)
	require.NotNil(t, gate)
	assert.Equal(t, []string{"ci-bot", "other-bot"}, gate.BypassAppsPullRequest, "the gate carries them in the pull_request list")
	assert.Empty(t, gate.BypassApps, "never in bypass_apps, whose mode is always")

	b, _ := cfg.ResolveRepo("acme", "b")
	assert.Empty(t, b.ReviewBypassApps)
	assert.Nil(t, registry.ReviewGate(b).BypassAppsPullRequest)
}

func TestReviewBypassAppsOnAPreset(t *testing.T) {
	preset := `
  reviewed:
    review: required
    review_bypass_apps: [ci-bot]
    protection: {enabled: true, required_checks: [check]}
`
	body := withPresets(gateRegistry("", row("inherits", "")+row("opts-out", "")+row("own", "")), preset)
	body = strings.Replace(body, "      inherits:\n        preset: private\n", "      inherits:\n        preset: reviewed\n", 1)
	body = strings.Replace(body, "      opts-out:\n        preset: private\n", "      opts-out:\n        preset: reviewed\n        review_bypass_apps: []\n", 1)
	body = strings.Replace(body, "      own:\n        preset: private\n", "      own:\n        preset: reviewed\n        review_bypass_apps: [other-bot]\n", 1)

	cfg, err := load(t, body)
	require.NoError(t, err)

	inherits, _ := cfg.ResolveRepo("acme", "inherits")
	assert.Equal(t, []string{"ci-bot"}, inherits.ReviewBypassApps, "silence inherits the preset's")

	optsOut, _ := cfg.ResolveRepo("acme", "opts-out")
	assert.Empty(t, optsOut.ReviewBypassApps, "an explicit empty list opts out, deliberately")
	assert.Nil(t, registry.ReviewGate(optsOut).BypassAppsPullRequest)

	own, _ := cfg.ResolveRepo("acme", "own")
	assert.Equal(t, []string{"other-bot"}, own.ReviewBypassApps, "the row wins")
}

func TestReviewBypassAppsOnAPresetRefusals(t *testing.T) {
	for name, tc := range map[string]struct {
		preset string
		want   string
	}{
		"without review: required": {`
  reviewed:
    review: none
    review_bypass_apps: [ci-bot]
`, `preset "reviewed": review_bypass_apps needs`},
		"with no review at all": {`
  reviewed:
    review_bypass_apps: [ci-bot]
`, `preset "reviewed": review_bypass_apps needs`},
		"an App listed twice": {`
  reviewed:
    review: required
    review_bypass_apps: [ci-bot, ci-bot]
`, `preset "reviewed": review_bypass_apps: "ci-bot" is listed twice`},
		"a name that is no slug": {`
  reviewed:
    review: required
    review_bypass_apps: ["not a slug"]
`, `preset "reviewed": review_bypass_apps: "not a slug" is not an App slug`},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := load(t, withPresets(gateRegistry("", row("a", "")), tc.preset))
			require.Error(t, err)
			assert.Contains(t, err.Error(), tc.want)
		})
	}
}

func TestReviewGateCarriesTheBypassAppsWithoutAliasing(t *testing.T) {
	r := registry.Resolved{Review: registry.ReviewRequired, ReviewBypassApps: []string{"ci-bot"}}

	gate := registry.ReviewGate(r)
	require.NotNil(t, gate)

	gate.BypassAppsPullRequest[0] = "changed"

	assert.Equal(t, []string{"ci-bot"}, r.ReviewBypassApps, "the gate is a copy; resolving must not be writable through it")
}

func TestReviewBypassAppsHasNoYAMLKeyOnARuleset(t *testing.T) {
	// BypassAppsPullRequest is the gate's own list; a hand-written ruleset
	// cannot set it, so every ruleset already in use renders as it did.
	rows := "        branch_rulesets:\n          - name: x\n            pattern: ~DEFAULT_BRANCH\n" +
		"            required_approvals: 1\n            bypass_org_admins: true\n            bypass_apps_pull_request: [ci-bot]\n"

	_, err := load(t, gateRegistry("", row("a", rows)))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "bypass_apps_pull_request")
}

func TestResolvedStateOmitsBypassAppsWhereNoneAreNamed(t *testing.T) {
	cfg, err := load(t, gateRegistry("", row("a", "        review: required\n")))
	require.NoError(t, err)

	got, _ := cfg.ResolveRepo("acme", "a")

	out, err := json.Marshal(got)
	require.NoError(t, err)
	assert.NotContains(t, string(out), "ReviewBypassApps", "an estate that names none dumps the state it always dumped")
}

func TestGateShapeNamesAreFixed(t *testing.T) {
	assert.Equal(t, []string{"config-repo", "gitops", "product"}, registry.GateShapeNames())
}
