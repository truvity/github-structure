package engine

import (
	"encoding/json"
	"os"
	"testing"

	"github.com/pulumi/pulumi-github/sdk/v6/go/github"
	"github.com/pulumi/pulumi/sdk/v3/go/common/resource"
	"github.com/pulumi/pulumi/sdk/v3/go/pulumi"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/truvity/github-structure/pkg/registry"
)

const rulesetsGolden = "testdata/branch-rulesets-unchanged.golden.json"

// Every branch ruleset that existed before `review_bypass_apps` renders
// byte for byte what it rendered then. The golden file holds the FULL inputs
// of each resource, as the engine hands them to the provider, captured on
// the code BEFORE the field existed: a ruleset whose actors, mode or order
// moved, or which gained a key, would plan a diff on a live repository, and
// fails here. Regenerate only for a deliberate change to what these shapes
// render: UPDATE_GOLDEN=1 go test ./pkg/engine -run TestBranchRulesetRendersAreUnchanged
func TestBranchRulesetRendersAreUnchanged(t *testing.T) {
	mocks := &teamIDMocks{seen: map[string]resource.PropertyMap{}}

	installed := registry.InstalledApps{"acme-kargo-writeback": 77, "acme-releases": 88}

	err := pulumi.RunErr(func(ctx *pulumi.Context) error {
		provider, err := github.NewProvider(ctx, "gh", &github.ProviderArgs{})
		if err != nil {
			return err
		}

		sre, err := github.NewTeam(ctx, "team-sre", &github.TeamArgs{Name: pulumi.String("sre")}, pulumi.Provider(provider))
		if err != nil {
			return err
		}

		release, err := github.NewTeam(ctx, "team-release", &github.TeamArgs{Name: pulumi.String("release")}, pulumi.Provider(provider))
		if err != nil {
			return err
		}

		teams := map[string]*github.Team{"sre": sre, "release": release}

		// The review gate in the shapes the estates use: bare, with the
		// dismissal flag, with a bypass team, and carrying the checks
		// where no classic rule does.
		gates := map[string]registry.Resolved{
			"bare": {
				Review:     registry.ReviewRequired,
				Protection: registry.ResolvedProtection{Enabled: true, RequiredChecks: []string{"check"}},
			},
			"dismiss-and-team": {
				Review:             registry.ReviewRequired,
				ReviewDismissStale: true,
				ReviewBypassTeams:  []string{"release"},
				Protection:         registry.ResolvedProtection{Enabled: true, RequiredChecks: []string{"check"}},
			},
			"no-classic-rule": {
				Review:     registry.ReviewRequired,
				Protection: registry.ResolvedProtection{Enabled: false, RequiredChecks: []string{"check", "integration"}},
			},
		}

		for repo, resolved := range gates {
			if err := deployReviewGate(ctx, "gate-"+repo, installed, resolved, teams, provider); err != nil {
				return err
			}
		}

		// Hand-written rulesets that name Apps: they bypass `always`, which
		// the Kargo direct-push path depends on.
		return deployBranchRulesets(ctx, "rows", installed, []*registry.BranchRuleset{
			{
				Name:              "master-check",
				Pattern:           "~DEFAULT_BRANCH",
				RequiredApprovals: 1,
				RequiredChecks:    []string{"check"},
				BypassApps:        []string{"acme-kargo-writeback"},
				BypassOrgAdmins:   true,
				BypassTeams:       []string{"sre"},
			},
			{
				Name:              "owner-approval",
				Pattern:           "~DEFAULT_BRANCH",
				RequiredApprovals: 1,
				BypassApps:        []string{"acme-kargo-writeback", "acme-releases"},

				RequireCodeOwnerReview:    true,
				DismissStaleReviewsOnPush: true,
			},
			{
				Name:            "master-update",
				Pattern:         "~DEFAULT_BRANCH",
				RestrictUpdates: true,
				BypassApps:      []string{"acme-kargo-writeback"},
				BypassOrgAdmins: true,
				BypassTeams:     []string{"sre", "release"},
			},
		}, teams, provider)
	}, pulumi.WithMocks("proj", "stack", mocks))
	require.NoError(t, err)

	rendered := map[string]any{}

	for name, in := range mocks.seen {
		if len(name) > len("ruleset-") && name[:len("ruleset-")] == "ruleset-" {
			rendered[name] = in.Mappable()
		}
	}

	require.NotEmpty(t, rendered)

	got, err := json.MarshalIndent(rendered, "", "  ")
	require.NoError(t, err)

	got = append(got, '\n')

	if os.Getenv("UPDATE_GOLDEN") != "" {
		require.NoError(t, os.WriteFile(rulesetsGolden, got, 0o644))
	}

	want, err := os.ReadFile(rulesetsGolden)
	require.NoError(t, err, "the golden is missing: UPDATE_GOLDEN=1 writes it")
	assert.Equal(t, string(want), string(got), "an existing ruleset renders differently")
}
