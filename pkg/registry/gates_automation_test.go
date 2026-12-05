package registry_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// gates.automation_app: the gitops shape also renders master-update.

const (
	gatesOrgAutomation = gatesOrg + "      automation_app: example-automation\n"

	inlineMasterUpdateWithApps = `          - name: master-update
            pattern: ~DEFAULT_BRANCH
            restrict_updates: true
            bypass_apps: [example-writeback, example-automation]
            bypass_teams: [role-devops, role-sre]
            bypass_org_admins: true
`
)

func TestGateGitopsWithAutomationAppRendersMasterUpdateToo(t *testing.T) {
	inline, err := load(t, gateRegistry("", row("gitops", inlineGitops+inlineMasterUpdateWithApps)))
	require.NoError(t, err)

	shaped, err := load(t, gateRegistry(gatesOrgAutomation, row("gitops", "        branch_rulesets: [gitops]\n")))
	require.NoError(t, err)

	resolvedLike(t, inline, shaped, "gitops")

	got := shaped.Orgs["acme"].Repos["gitops"].BranchRulesets
	require.Len(t, got, 3)
	assert.Equal(t, []string{"master-check", "owner-approval", "master-update"}, []string{got[0].Name, got[1].Name, got[2].Name},
		"the live names, in the order the estates write them")
}

func TestGateGitopsWithoutAutomationAppRendersTwoRulesetsOnly(t *testing.T) {
	cfg, err := load(t, gateRegistry(gatesOrg, row("gitops", "        branch_rulesets: [gitops]\n")))
	require.NoError(t, err)
	assert.Len(t, cfg.Orgs["acme"].Repos["gitops"].BranchRulesets, 2)
}

func TestGateAutomationAppDoesNotChangeOtherShapes(t *testing.T) {
	plain, err := load(t, gateRegistry(gatesOrg, row("nexus", "        branch_rulesets: [config-repo]\n")))
	require.NoError(t, err)

	with, err := load(t, gateRegistry(gatesOrgAutomation, row("nexus", "        branch_rulesets: [config-repo]\n")))
	require.NoError(t, err)

	assert.Equal(t, plain.Orgs["acme"].Repos, with.Orgs["acme"].Repos)
}

func TestGateAutomationAppRefusals(t *testing.T) {
	for name, tc := range map[string]struct {
		org  string
		repo string
		want string
	}{
		"gitops with automation_app but no devops_team": {
			strings.Replace(gatesOrgAutomation, "      devops_team: role-devops\n", "", 1),
			row("a", "        branch_rulesets: [gitops]\n"),
			`gate shape "gitops" needs orgs.acme.gates.devops_team, which is not set (gates.automation_app is set`,
		},
		"automation_app spelled as an id": {strings.Replace(gatesOrgAutomation, "example-automation", "4597170", 1), row("a", ""),
			`gates.automation_app`},
		"automation_app that is no slug": {strings.Replace(gatesOrgAutomation, "example-automation", "not a slug", 1), row("a", ""),
			`gates.automation_app "not a slug" is not an App slug`},
		"automation_app the same as writeback_app": {strings.Replace(gatesOrgAutomation, "example-automation", "example-writeback", 1), row("a", ""),
			`gates.automation_app and gates.writeback_app are the same App`},
		"gitops beside config-repo, which both render master-update": {gatesOrgAutomation,
			row("a", "        branch_rulesets: [config-repo, gitops]\n"),
			`branch ruleset "master-update" declared twice`},
		"a row copy of the master-update gitops renders": {gatesOrgAutomation,
			row("a", "        branch_rulesets:\n"+inlineMasterUpdateWithApps),
			`branch ruleset "master-update" is a copy of what a built-in gate shape renders`},
		// config-repo and gitops both render a master-update; a body equal
		// to the config-repo one is a copy even though gitops has that name.
		"a row copy of config-repo's master-update while gitops has the name too": {gatesOrgAutomation,
			row("a", `        branch_rulesets:
          - name: master-update
            pattern: ~DEFAULT_BRANCH
            restrict_updates: true
            bypass_teams: [role-devops, role-sre]
            bypass_org_admins: true
`),
			`is a copy of what a built-in gate shape renders`},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := load(t, gateRegistry(tc.org, tc.repo))
			require.Error(t, err)
			assert.Contains(t, err.Error(), tc.want)
		})
	}
}
