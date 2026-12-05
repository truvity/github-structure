package engine

import (
	"sync"
	"testing"

	"github.com/pulumi/pulumi-github/sdk/v6/go/github"
	"github.com/pulumi/pulumi/sdk/v3/go/common/resource"
	"github.com/pulumi/pulumi/sdk/v3/go/pulumi"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/truvity/github-structure/pkg/registry"
)

// teamIDMocks captures inputs like captureMocks, and gives a team a
// numeric id, as GitHub does: the ruleset reads it back as its actor id.
type teamIDMocks struct {
	mu   sync.Mutex
	seen map[string]resource.PropertyMap
}

func (m *teamIDMocks) NewResource(a pulumi.MockResourceArgs) (string, resource.PropertyMap, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	m.seen[a.Name] = a.Inputs

	if a.TypeToken == "github:index/team:Team" {
		return "4242", a.Inputs, nil
	}

	return a.Name + "_id", a.Inputs, nil
}

func (m *teamIDMocks) Call(a pulumi.MockCallArgs) (resource.PropertyMap, error) {
	return a.Args, nil
}

// A bypass team renders as a Team actor in bypass mode pull_request, beside
// the org-admin and App actors that keep mode always: the team merges past
// the gate through a pull request, and a direct push stays refused for it.
func TestDeployBranchRulesetsBypassTeamIsPullRequestOnly(t *testing.T) {
	mocks := &teamIDMocks{seen: map[string]resource.PropertyMap{}}

	err := pulumi.RunErr(func(ctx *pulumi.Context) error {
		provider, err := github.NewProvider(ctx, "gh", &github.ProviderArgs{})
		if err != nil {
			return err
		}

		sre, err := github.NewTeam(ctx, "team-sre", &github.TeamArgs{Name: pulumi.String("sre")}, pulumi.Provider(provider))
		if err != nil {
			return err
		}

		return deployBranchRulesets(ctx, "widget",
			registry.InstalledApps{"acme-releases": 77},
			[]*registry.BranchRuleset{{
				Name:              "master-check",
				Pattern:           "~DEFAULT_BRANCH",
				RequiredApprovals: 1,
				BypassApps:        []string{"acme-releases"},
				BypassOrgAdmins:   true,
				BypassTeams:       []string{"sre"},
			}},
			map[string]*github.Team{"sre": sre},
			provider)
	}, pulumi.WithMocks("proj", "stack", mocks))
	require.NoError(t, err)

	in, ok := mocks.seen["ruleset-widget-master-check"]
	require.True(t, ok, "the ruleset is declared, keyed on repo + name; got %v", mocks.seen)

	type actor struct {
		Type string
		ID   int
		Mode string
	}

	var got []actor
	for _, v := range in["bypassActors"].ArrayValue() {
		a := v.ObjectValue()
		got = append(got, actor{a["actorType"].StringValue(), int(a["actorId"].NumberValue()), a["bypassMode"].StringValue()})
	}

	assert.Equal(t, []actor{
		{"OrganizationAdmin", 0, "always"},
		{"Integration", 77, "always"},
		{"Team", 4242, "pull_request"},
	}, got)
}

// The `review: required` gate carries review_bypass_teams as Team actors in
// bypass mode pull_request beside the org-admin bypass it always had: the
// team merges a pull request past the approval and a direct push stays
// refused. The gate used to be rendered with no teams at all, so this is the
// path that would have failed with "not deployed".
func TestDeployReviewGateBypassTeamIsPullRequestOnly(t *testing.T) {
	mocks := &teamIDMocks{seen: map[string]resource.PropertyMap{}}

	err := pulumi.RunErr(func(ctx *pulumi.Context) error {
		provider, err := github.NewProvider(ctx, "gh", &github.ProviderArgs{})
		if err != nil {
			return err
		}

		release, err := github.NewTeam(ctx, "team-release", &github.TeamArgs{Name: pulumi.String("release")}, pulumi.Provider(provider))
		if err != nil {
			return err
		}

		return deployReviewGate(ctx, "widget", nil, registry.Resolved{
			Review:            registry.ReviewRequired,
			ReviewBypassTeams: []string{"release"},
			Protection:        registry.ResolvedProtection{Enabled: true, RequiredChecks: []string{"check"}},
		}, map[string]*github.Team{"release": release}, provider)
	}, pulumi.WithMocks("proj", "stack", mocks))
	require.NoError(t, err)

	in, ok := mocks.seen["ruleset-widget-"+registry.ReviewRulesetName]
	require.True(t, ok, "the gate is declared under its live name; got %v", mocks.seen)

	var got [][2]string

	for _, v := range in["bypassActors"].ArrayValue() {
		a := v.ObjectValue()
		got = append(got, [2]string{a["actorType"].StringValue(), a["bypassMode"].StringValue()})
	}

	assert.Equal(t, [][2]string{{"OrganizationAdmin", "always"}, {"Team", "pull_request"}}, got)
}

// A team the ruleset names but the run never deployed fails the run, by
// name, instead of rendering a ruleset with that actor missing.
func TestDeployBranchRulesetsUndeployedBypassTeamFails(t *testing.T) {
	mocks := &teamIDMocks{seen: map[string]resource.PropertyMap{}}

	err := pulumi.RunErr(func(ctx *pulumi.Context) error {
		return deployBranchRulesets(ctx, "widget", nil,
			[]*registry.BranchRuleset{{
				Name:              "master-check",
				Pattern:           "~DEFAULT_BRANCH",
				RequiredApprovals: 1,
				BypassTeams:       []string{"sre"},
			}},
			nil, nil)
	}, pulumi.WithMocks("proj", "stack", mocks))
	require.Error(t, err)
	assert.Contains(t, err.Error(), `bypass team "sre" not deployed`)
}

// A ruleset with no bypass and the plain rules renders exactly the rules
// it names: deletion, non_fast_forward, a pull_request rule with no
// approvals that allows only the listed merge methods, and strict status
// checks. A non-default branch is just a pattern.
func TestDeployBranchRulesetsPlainRulesNoBypass(t *testing.T) {
	mocks := &captureMocks{seen: map[string]resource.PropertyMap{}}

	err := pulumi.RunErr(func(ctx *pulumi.Context) error {
		provider, err := github.NewProvider(ctx, "gh", &github.ProviderArgs{})
		if err != nil {
			return err
		}

		return deployBranchRulesets(ctx, "widget", nil,
			[]*registry.BranchRuleset{{
				Name:                "release-checks",
				Pattern:             "refs/heads/release",
				NoBypass:            true,
				BlockDeletion:       true,
				BlockForcePush:      true,
				RequirePullRequest:  true,
				AllowedMergeMethods: []string{"rebase"},
				RequiredChecks:      []string{"checks"},
				StrictChecks:        true,
			}},
			nil, provider)
	}, pulumi.WithMocks("proj", "stack", mocks))
	require.NoError(t, err)

	in, ok := mocks.seen["ruleset-widget-release-checks"]
	require.True(t, ok, "the ruleset is declared, keyed on repo + name; got %v", mocks.seen)

	assert.Empty(t, in["bypassActors"].ArrayValue(), "no_bypass renders no actor at all")

	refName := in["conditions"].ObjectValue()["refName"].ObjectValue()
	assert.Equal(t, "refs/heads/release", refName["includes"].ArrayValue()[0].StringValue())

	rules := in["rules"].ObjectValue()
	assert.True(t, rules["deletion"].BoolValue())
	assert.True(t, rules["nonFastForward"].BoolValue())

	pr := rules["pullRequest"].ObjectValue()
	assert.Equal(t, 0.0, pr["requiredApprovingReviewCount"].NumberValue())
	require.Len(t, pr["allowedMergeMethods"].ArrayValue(), 1)
	assert.Equal(t, "rebase", pr["allowedMergeMethods"].ArrayValue()[0].StringValue())

	checks := rules["requiredStatusChecks"].ObjectValue()
	assert.True(t, checks["strictRequiredStatusChecksPolicy"].BoolValue())
	assert.Equal(t, "checks", checks["requiredChecks"].ArrayValue()[0].ObjectValue()["context"].StringValue())
}

// A row that sets none of the plain rules renders none of them: no
// deletion, no non_fast_forward, no strict flag, no pull_request rule at
// zero approvals. The rows already deployed plan no diff.
func TestDeployBranchRulesetsPlainRulesAreOptIn(t *testing.T) {
	mocks := &captureMocks{seen: map[string]resource.PropertyMap{}}

	err := pulumi.RunErr(func(ctx *pulumi.Context) error {
		provider, err := github.NewProvider(ctx, "gh", &github.ProviderArgs{})
		if err != nil {
			return err
		}

		return deployBranchRulesets(ctx, "widget", registry.InstalledApps{"acme-releases": 77},
			[]*registry.BranchRuleset{{
				Name:           "master-check",
				Pattern:        "~DEFAULT_BRANCH",
				RequiredChecks: []string{"check"},
				BypassApps:     []string{"acme-releases"},
			}},
			nil, provider)
	}, pulumi.WithMocks("proj", "stack", mocks))
	require.NoError(t, err)

	rules := mocks.seen["ruleset-widget-master-check"]["rules"].ObjectValue()
	for _, key := range []resource.PropertyKey{"deletion", "nonFastForward", "pullRequest"} {
		_, present := rules[key]
		assert.False(t, present, "%s must not be rendered unasked", key)
	}

	checks := rules["requiredStatusChecks"].ObjectValue()
	_, strict := checks["strictRequiredStatusChecksPolicy"]
	assert.False(t, strict, "strict stays unset unless asked for")
}

// A code-owner gate renders require_code_owner_review on the pull_request
// rule beside the approval count. With an App as the only bypass actor it
// is the shape that binds organization admins too: no OrganizationAdmin
// actor is rendered, because none was named.
func TestDeployBranchRulesetsCodeOwnerReview(t *testing.T) {
	mocks := &captureMocks{seen: map[string]resource.PropertyMap{}}

	err := pulumi.RunErr(func(ctx *pulumi.Context) error {
		provider, err := github.NewProvider(ctx, "gh", &github.ProviderArgs{})
		if err != nil {
			return err
		}

		return deployBranchRulesets(ctx, "widget", registry.InstalledApps{"acme-writeback": 77},
			[]*registry.BranchRuleset{{
				Name:                   "owner-approval",
				Pattern:                "~DEFAULT_BRANCH",
				RequiredApprovals:      1,
				RequireCodeOwnerReview: true,
				BypassApps:             []string{"acme-writeback"},
			}},
			nil, provider)
	}, pulumi.WithMocks("proj", "stack", mocks))
	require.NoError(t, err)

	in, ok := mocks.seen["ruleset-widget-owner-approval"]
	require.True(t, ok, "the ruleset is declared, keyed on repo + name; got %v", mocks.seen)

	actors := in["bypassActors"].ArrayValue()
	require.Len(t, actors, 1, "the App is the only bypass")
	assert.Equal(t, "Integration", actors[0].ObjectValue()["actorType"].StringValue())

	pr := in["rules"].ObjectValue()["pullRequest"].ObjectValue()
	assert.Equal(t, 1.0, pr["requiredApprovingReviewCount"].NumberValue())
	assert.True(t, pr["requireCodeOwnerReview"].BoolValue())
}

// An approval ruleset that does not ask for code-owner review renders no
// such input at all, so every row already deployed plans no diff.
func TestDeployBranchRulesetsCodeOwnerReviewIsOptIn(t *testing.T) {
	mocks := &captureMocks{seen: map[string]resource.PropertyMap{}}

	err := pulumi.RunErr(func(ctx *pulumi.Context) error {
		provider, err := github.NewProvider(ctx, "gh", &github.ProviderArgs{})
		if err != nil {
			return err
		}

		return deployBranchRulesets(ctx, "widget", nil,
			[]*registry.BranchRuleset{{
				Name:              "pr-approval",
				Pattern:           "~DEFAULT_BRANCH",
				RequiredApprovals: 1,
				BypassOrgAdmins:   true,
			}},
			nil, provider)
	}, pulumi.WithMocks("proj", "stack", mocks))
	require.NoError(t, err)

	pr := mocks.seen["ruleset-widget-pr-approval"]["rules"].ObjectValue()["pullRequest"].ObjectValue()
	_, present := pr["requireCodeOwnerReview"]
	assert.False(t, present, "requireCodeOwnerReview must not be rendered unasked")
}

// A default-branch gate with no App: one approval, a code owner's review,
// stale approvals dismissed, no deletion or force push, and a team as the
// only bypass actor, in mode pull_request (it merges its own pull
// requests; a direct push stays refused for it). No organization-admin
// actor is rendered because none was named.
func TestDeployBranchRulesetsCodeOwnerGateWithTeamBypassOnly(t *testing.T) {
	mocks := &teamIDMocks{seen: map[string]resource.PropertyMap{}}

	err := pulumi.RunErr(func(ctx *pulumi.Context) error {
		provider, err := github.NewProvider(ctx, "gh", &github.ProviderArgs{})
		if err != nil {
			return err
		}

		sre, err := github.NewTeam(ctx, "team-sre", &github.TeamArgs{Name: pulumi.String("sre")}, pulumi.Provider(provider))
		if err != nil {
			return err
		}

		return deployBranchRulesets(ctx, "widget", nil,
			[]*registry.BranchRuleset{{
				Name:                      "default-branch",
				Pattern:                   "~DEFAULT_BRANCH",
				RequiredApprovals:         1,
				DismissStaleReviewsOnPush: true,
				RequireCodeOwnerReview:    true,
				BlockDeletion:             true,
				BlockForcePush:            true,
				BypassTeams:               []string{"sre"},
			}},
			map[string]*github.Team{"sre": sre},
			provider)
	}, pulumi.WithMocks("proj", "stack", mocks))
	require.NoError(t, err)

	in, ok := mocks.seen["ruleset-widget-default-branch"]
	require.True(t, ok, "the ruleset is declared, keyed on repo + name; got %v", mocks.seen)

	actors := in["bypassActors"].ArrayValue()
	require.Len(t, actors, 1, "the team is the only bypass actor")

	team := actors[0].ObjectValue()
	assert.Equal(t, "Team", team["actorType"].StringValue())
	assert.Equal(t, 4242.0, team["actorId"].NumberValue())
	assert.Equal(t, "pull_request", team["bypassMode"].StringValue())

	assert.Equal(t, "active", in["enforcement"].StringValue())

	rules := in["rules"].ObjectValue()
	assert.True(t, rules["deletion"].BoolValue())
	assert.True(t, rules["nonFastForward"].BoolValue())

	pr := rules["pullRequest"].ObjectValue()
	assert.Equal(t, 1.0, pr["requiredApprovingReviewCount"].NumberValue())
	assert.True(t, pr["requireCodeOwnerReview"].BoolValue())
	assert.True(t, pr["dismissStaleReviewsOnPush"].BoolValue())
}

// restrict_updates renders the update rule, with the bypass actors that
// make "engineers propose, devops and SRE merge" work: the team merges
// through a pull request (pull_request mode), the promotion App keeps its
// direct commits (always) and organization admins bypass (always).
// update_allows_fetch_and_merge rides along only when asked for.
func TestDeployBranchRulesetsRestrictUpdates(t *testing.T) {
	mocks := &teamIDMocks{seen: map[string]resource.PropertyMap{}}

	err := pulumi.RunErr(func(ctx *pulumi.Context) error {
		provider, err := github.NewProvider(ctx, "gh", &github.ProviderArgs{})
		if err != nil {
			return err
		}

		sre, err := github.NewTeam(ctx, "team-sre", &github.TeamArgs{Name: pulumi.String("sre")}, pulumi.Provider(provider))
		if err != nil {
			return err
		}

		return deployBranchRulesets(ctx, "gitops",
			registry.InstalledApps{"acme-kargo-writeback": 77},
			[]*registry.BranchRuleset{{
				Name:                      "merge-by-ops",
				Pattern:                   "~DEFAULT_BRANCH",
				RestrictUpdates:           true,
				UpdateAllowsFetchAndMerge: true,
				BypassApps:                []string{"acme-kargo-writeback"},
				BypassOrgAdmins:           true,
				BypassTeams:               []string{"sre"},
			}},
			map[string]*github.Team{"sre": sre},
			provider)
	}, pulumi.WithMocks("proj", "stack", mocks))
	require.NoError(t, err)

	in, ok := mocks.seen["ruleset-gitops-merge-by-ops"]
	require.True(t, ok, "the ruleset is declared; got %v", mocks.seen)

	rules := in["rules"].ObjectValue()
	assert.True(t, rules["update"].BoolValue())
	assert.True(t, rules["updateAllowsFetchAndMerge"].BoolValue())

	_, pr := rules["pullRequest"]
	assert.False(t, pr, "restrict_updates alone asks for no pull_request rule")

	modes := map[string]string{}
	for _, v := range in["bypassActors"].ArrayValue() {
		a := v.ObjectValue()
		modes[a["actorType"].StringValue()] = a["bypassMode"].StringValue()
	}

	assert.Equal(t, map[string]string{
		"OrganizationAdmin": "always",
		"Integration":       "always",
		"Team":              "pull_request",
	}, modes)
}

// A row that does not ask for restrict_updates renders no update rule,
// so every deployed ruleset plans no diff.
func TestDeployBranchRulesetsRestrictUpdatesIsOptIn(t *testing.T) {
	mocks := &captureMocks{seen: map[string]resource.PropertyMap{}}

	err := pulumi.RunErr(func(ctx *pulumi.Context) error {
		provider, err := github.NewProvider(ctx, "gh", &github.ProviderArgs{})
		if err != nil {
			return err
		}

		return deployBranchRulesets(ctx, "widget", registry.InstalledApps{"acme-releases": 77},
			[]*registry.BranchRuleset{{
				Name:              "approval",
				Pattern:           "~DEFAULT_BRANCH",
				RequiredApprovals: 1,
				BypassApps:        []string{"acme-releases"},
			}},
			nil, provider)
	}, pulumi.WithMocks("proj", "stack", mocks))
	require.NoError(t, err)

	rules := mocks.seen["ruleset-widget-approval"]["rules"].ObjectValue()
	for _, key := range []resource.PropertyKey{"update", "updateAllowsFetchAndMerge"} {
		_, present := rules[key]
		assert.False(t, present, "%s must not be rendered unasked", key)
	}
}
