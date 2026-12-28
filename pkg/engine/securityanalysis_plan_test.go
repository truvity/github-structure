package engine

import (
	"encoding/json"
	"testing"

	"github.com/pulumi/pulumi-github/sdk/v6/go/github"
	"github.com/pulumi/pulumi/sdk/v3/go/common/apitype"
	"github.com/pulumi/pulumi/sdk/v3/go/pulumi"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// What the engine and the real provider plan for the secret scanning
// settings, with the harness of rename_plan_test.go: preview only, a state
// seeded by hand, a fake GitHub on 127.0.0.1. Local only, like that file.

const repoType = "github:index/repository:Repository"

// liveAnalysis is what a read of a repository with both features on returns.
func liveAnalysis() map[string]any {
	return map[string]any{
		"secretScanning":               map[string]any{"status": "enabled"},
		"secretScanningPushProtection": map[string]any{"status": "enabled"},
	}
}

// setAnalysis rewrites the seeded repository's state: the outputs GitHub
// would have read back, and, when given, the inputs a previous run wrote.
func (h *harness) setAnalysis(inputs any, advanced bool) {
	h.t.Helper()

	exported, err := h.stack.Export(h.t.Context())
	require.NoError(h.t, err)

	var d apitype.DeploymentV3
	require.NoError(h.t, json.Unmarshal(exported.Deployment, &d))

	found := false

	for i := range d.Resources {
		r := &d.Resources[i]
		if string(r.Type) != repoType {
			continue
		}

		found = true
		live := liveAnalysis()
		if advanced {
			live["advancedSecurity"] = map[string]any{"status": "enabled"}
		}

		r.Outputs["securityAndAnalysis"] = live

		if inputs != nil {
			r.Inputs["securityAndAnalysis"] = inputs
		}
	}

	require.True(h.t, found)
	require.NoError(h.t, h.importState(d.Resources))
}

// A create with one block stated plans: the ignored paths of the blocks it
// does not state are absent, and that is no error.
func TestSecurityAndAnalysisPlanCreate(t *testing.T) {
	on := true

	h := newHarness(t)
	reg, orgCfg := renameRegistry(t, oldRepo)
	orgCfg.Repos[oldRepo].SecretScanning = &on

	_, planned, err := h.preview(h.program(reg, orgCfg, liveWith("", nil), nil))
	require.NoError(t, err)

	block, ok := planned[h.urn(repoType, "repo-"+oldRepo)].Inputs["securityAndAnalysis"].(map[string]any)
	require.True(t, ok)
	assert.Contains(t, block, "secretScanning")
	assert.NotContains(t, block, "secretScanningPushProtection")
}

// transformAnalysis is what a consumer wrote before the row fields existed.
func transformAnalysis(args *pulumi.ResourceTransformationArgs) *pulumi.ResourceTransformationResult {
	props, ok := args.Props.(*github.RepositoryArgs)
	if !ok {
		return nil
	}

	props.SecurityAndAnalysis = &github.RepositorySecurityAndAnalysisArgs{
		SecretScanning: &github.RepositorySecurityAndAnalysisSecretScanningArgs{Status: pulumi.String("enabled")},
		SecretScanningPushProtection: &github.RepositorySecurityAndAnalysisSecretScanningPushProtectionArgs{
			Status: pulumi.String("enabled"),
		},
	}

	return &pulumi.ResourceTransformationResult{Props: props, Opts: args.Opts}
}

func TestSecurityAndAnalysisPlan(t *testing.T) {
	on, off := true, false

	for name, tc := range map[string]struct {
		// transformed seeds the inputs the transformation wrote.
		transformed bool
		// applied seeds the inputs an earlier run of these row fields wrote.
		applied bool
		// advanced makes the read return advancedSecurity too.
		advanced       bool
		scanning, push *bool
		wantRepo       string
	}{
		"unset, live on":                  {wantRepo: "same"},
		"unset after the transformation":  {transformed: true, wantRepo: "same"},
		"row replaces the transformation": {transformed: true, scanning: &on, push: &on, wantRepo: "same"},
		"row states what is live":         {scanning: &on, push: &on, wantRepo: "same"},
		// The blocks a row does not state are ignored, or each would plan
		// an update on every run.
		"row states scanning only":    {scanning: &on, wantRepo: "same"},
		"row changes scanning only":   {scanning: &off, wantRepo: "update"},
		"and the run after that":      {applied: true, scanning: &on, wantRepo: "same"},
		"row changes push protection": {scanning: &on, push: &off, wantRepo: "update"},
		"advanced, unset":             {advanced: true, wantRepo: "same"},
		"advanced, row states both":   {advanced: true, scanning: &on, push: &on, wantRepo: "same"},
		"advanced, applied before":    {advanced: true, applied: true, scanning: &on, push: &on, wantRepo: "same"},
	} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t)
			reg, orgCfg := renameRegistry(t, oldRepo)
			h.seedState(reg, orgCfg, oldRepo)

			live := liveWith(oldRepo, rowSlugs(reg, orgCfg, oldRepo))

			var written any

			if tc.transformed {
				_, planned, err := h.preview(h.program(reg, orgCfg, live, transformAnalysis))
				require.NoError(t, err)

				written = planned[h.urn(repoType, "repo-"+oldRepo)].Inputs["securityAndAnalysis"]
				require.NotNil(t, written)
			}

			orgCfg.Repos[oldRepo].SecretScanning = tc.scanning
			orgCfg.Repos[oldRepo].SecretScanningPushProtection = tc.push

			if tc.applied {
				_, planned, err := h.preview(h.program(reg, orgCfg, live, nil))
				require.NoError(t, err)

				written = planned[h.urn(repoType, "repo-"+oldRepo)].Inputs["securityAndAnalysis"]
				require.NotNil(t, written)
			}

			h.setAnalysis(written, tc.advanced)

			steps, _, err := h.preview(h.program(reg, orgCfg, live, nil))
			require.NoError(t, err)

			for _, s := range steps {
				want := "same"
				if s.Name == "repo-"+oldRepo {
					want = tc.wantRepo
				}

				assert.Equal(t, want, s.Op, "%s", s.Name)
			}

			assert.NotEmpty(t, steps)
			assert.Empty(t, h.gh.writes())
		})
	}
}
