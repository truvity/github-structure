package engine

import (
	"testing"

	"github.com/pulumi/pulumi-github/sdk/v6/go/github"
	"github.com/pulumi/pulumi/sdk/v3/go/common/resource"
	"github.com/pulumi/pulumi/sdk/v3/go/pulumi"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/truvity/github-structure/pkg/registry"
)

type renderedActor struct {
	Type string
	ID   int
	Mode string
}

func actorsOf(in resource.PropertyMap) []renderedActor {
	var got []renderedActor

	for _, v := range in["bypassActors"].ArrayValue() {
		a := v.ObjectValue()
		got = append(got, renderedActor{a["actorType"].StringValue(), int(a["actorId"].NumberValue()), a["bypassMode"].StringValue()})
	}

	return got
}

// An App named by review_bypass_apps rides the `pr-approval` gate as an
// Integration actor in bypass mode pull_request, not `always`: it merges a
// pull request past the approval and cannot push the branch. Rendered after
// the org-admin bypass and before the teams.
func TestDeployReviewGateBypassAppIsPullRequestOnly(t *testing.T) {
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

		return deployReviewGate(ctx, "widget", registry.InstalledApps{"acme-releases": 88, "acme-other": 99}, registry.Resolved{
			Review:            registry.ReviewRequired,
			ReviewBypassApps:  []string{"acme-releases"},
			ReviewBypassTeams: []string{"release"},
			Protection:        registry.ResolvedProtection{Enabled: true, RequiredChecks: []string{"check"}},
		}, map[string]*github.Team{"release": release}, provider)
	}, pulumi.WithMocks("proj", "stack", mocks))
	require.NoError(t, err)

	in, ok := mocks.seen["ruleset-widget-"+registry.ReviewRulesetName]
	require.True(t, ok, "the gate is declared under its live name; got %v", mocks.seen)

	assert.Equal(t, []renderedActor{
		{"OrganizationAdmin", 0, "always"},
		{"Integration", 88, "pull_request"},
		{"Team", 4242, "pull_request"},
	}, actorsOf(in))
}

// A ruleset that carries both lists renders the `always` Apps (a promotion
// App's direct commits depend on it) first, then the pull_request Apps, in
// the order OrganizationAdmin, always-Apps, pull_request-Apps, Teams.
func TestDeployBranchRulesetsAppModesAndOrder(t *testing.T) {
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
			registry.InstalledApps{"acme-kargo-writeback": 77, "acme-releases": 88},
			[]*registry.BranchRuleset{{
				Name:                  "master-check",
				Pattern:               "~DEFAULT_BRANCH",
				RequiredApprovals:     1,
				BypassApps:            []string{"acme-kargo-writeback"},
				BypassAppsPullRequest: []string{"acme-releases"},
				BypassOrgAdmins:       true,
				BypassTeams:           []string{"sre"},
			}},
			map[string]*github.Team{"sre": sre}, provider)
	}, pulumi.WithMocks("proj", "stack", mocks))
	require.NoError(t, err)

	assert.Equal(t, []renderedActor{
		{"OrganizationAdmin", 0, "always"},
		{"Integration", 77, "always"},
		{"Integration", 88, "pull_request"},
		{"Team", 4242, "pull_request"},
	}, actorsOf(mocks.seen["ruleset-widget-master-check"]))
}

// The same App named in bypass_apps keeps its `always` mode: review_bypass_apps
// changes the gate only, never a ruleset row.
func TestDeployBranchRulesetsBypassAppsStayAlways(t *testing.T) {
	mocks := &captureMocks{seen: map[string]resource.PropertyMap{}}

	err := pulumi.RunErr(func(ctx *pulumi.Context) error {
		provider, err := github.NewProvider(ctx, "gh", &github.ProviderArgs{})
		if err != nil {
			return err
		}

		return deployBranchRulesets(ctx, "gitops", registry.InstalledApps{"acme-kargo-writeback": 77},
			[]*registry.BranchRuleset{{
				Name:           "master-check",
				Pattern:        "~DEFAULT_BRANCH",
				RequiredChecks: []string{"check"},
				BypassApps:     []string{"acme-kargo-writeback"},
			}}, nil, provider)
	}, pulumi.WithMocks("proj", "stack", mocks))
	require.NoError(t, err)

	assert.Equal(t, []renderedActor{{"Integration", 77, "always"}}, actorsOf(mocks.seen["ruleset-gitops-master-check"]))
}

// A review gate that names no App renders exactly the actors it always did.
func TestDeployReviewGateWithoutBypassAppsRendersNone(t *testing.T) {
	mocks := &captureMocks{seen: map[string]resource.PropertyMap{}}

	err := pulumi.RunErr(func(ctx *pulumi.Context) error {
		provider, err := github.NewProvider(ctx, "gh", &github.ProviderArgs{})
		if err != nil {
			return err
		}

		return deployReviewGate(ctx, "widget", registry.InstalledApps{"acme-releases": 88}, registry.Resolved{
			Review:     registry.ReviewRequired,
			Protection: registry.ResolvedProtection{Enabled: true, RequiredChecks: []string{"check"}},
		}, nil, provider)
	}, pulumi.WithMocks("proj", "stack", mocks))
	require.NoError(t, err)

	assert.Equal(t, []renderedActor{{"OrganizationAdmin", 0, "always"}}, actorsOf(mocks.seen["ruleset-widget-"+registry.ReviewRulesetName]))
}

// A bypass App the org has not installed fails the run, by name, rather
// than rendering a gate with that actor missing: the gate would stay, the
// bypass would not.
func TestDeployReviewGateBypassAppNotInstalledFails(t *testing.T) {
	mocks := &captureMocks{seen: map[string]resource.PropertyMap{}}

	err := pulumi.RunErr(func(ctx *pulumi.Context) error {
		provider, err := github.NewProvider(ctx, "gh", &github.ProviderArgs{})
		if err != nil {
			return err
		}

		return deployReviewGate(ctx, "widget", registry.InstalledApps{}, registry.Resolved{
			Review:           registry.ReviewRequired,
			ReviewBypassApps: []string{"acme-releases"},
			Protection:       registry.ResolvedProtection{Enabled: true},
		}, nil, provider)
	}, pulumi.WithMocks("proj", "stack", mocks))
	require.Error(t, err)
	assert.Contains(t, err.Error(), `bypass app "acme-releases" is not installed on this organization`)
}

// The installations read (which needs an extra App permission) must also
// happen where only the review gate names an App: no ruleset row does.
func TestNamesReviewBypassApps(t *testing.T) {
	t.Parallel()

	cfg := &registry.Config{Presets: map[string]*registry.RepoSettings{
		"plain":    {},
		"reviewed": {Review: ptr(registry.ReviewRequired), ReviewBypassApps: &[]string{"acme-releases"}},
	}}

	cases := map[string]struct {
		repos map[string]*registry.Repo
		want  bool
	}{
		"no review at all": {
			repos: map[string]*registry.Repo{"widget": {Preset: "plain"}},
		},
		"a gate with no App": {
			repos: map[string]*registry.Repo{"widget": {Preset: "plain", Review: registry.ReviewRequired}},
		},
		"the row names one": {
			repos: map[string]*registry.Repo{"widget": {Preset: "plain", Review: registry.ReviewRequired, ReviewBypassApps: []string{"acme-releases"}}},
			want:  true,
		},
		"the preset names one": {
			repos: map[string]*registry.Repo{"widget": {Preset: "reviewed"}},
			want:  true,
		},
		"the row opts out of the preset's": {
			repos: map[string]*registry.Repo{"widget": {Preset: "reviewed", ReviewBypassApps: []string{}}},
		},
		"an archived row renders no gate": {
			repos: map[string]*registry.Repo{"widget": {Preset: "reviewed", Archived: true}},
		},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, tc.want, namesReviewBypassApps(cfg, &registry.Org{Repos: tc.repos}))
		})
	}

	assert.False(t, namesReviewBypassApps(nil, &registry.Org{Repos: map[string]*registry.Repo{"widget": {Preset: "reviewed"}}}))
}

func ptr[T any](v T) *T { return &v }
