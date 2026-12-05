package registry_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	registry "github.com/truvity/github-structure/pkg/registry"
)

// builtinFree is the `minimal` registry without its own `public` preset and
// with two rows, one per built-in. It declares no `presets:` at all.
func builtinFree() string {
	start := strings.Index(minimal, "presets:")
	end := strings.Index(minimal, "access:")

	body := minimal[:start] + minimal[end:]

	return strings.Replace(body, `
    repos:
      widget:
        preset: public
        access: [managers]
`, `
    repos:
      widget:
        preset: public
        access: [managers]
      gadget:
        preset: private
        access: [managers]
`, 1)
}

// privateCopy and publicCopy are the two presets three estates wrote out
// by hand: the content the library now ships.
const (
	privateCopy = `
  private:
    review: none
    default_branch: master
    allow_merge_commit: false
    allow_auto_merge: true
    delete_branch_on_merge: true
    has_issues: false
    has_wiki: false
    has_projects: false
    has_downloads: false
    actions:
      default_workflow_permissions: write
      can_approve_pull_request_reviews: true
    protection:
      enabled: true
      required_checks: [check]
      enforce_admins: false
`
	publicCopy = `
  public:
    review: none
    visibility: public
    default_branch: master
    allow_merge_commit: false
    allow_squash_merge: false
    allow_auto_merge: true
    delete_branch_on_merge: true
    has_projects: false
    has_downloads: false
    allow_forking: true
    actions:
      default_workflow_permissions: write
      can_approve_pull_request_reviews: true
    protection:
      enabled: true
      required_checks: [check]
      enforce_admins: false
`
)

func withPresets(body, presets string) string {
	return strings.Replace(body, "access:\n", "presets:"+presets+"access:\n", 1)
}

func TestRegistryWithoutPresetsGetsTheBuiltIns(t *testing.T) {
	cfg, err := load(t, builtinFree())
	require.NoError(t, err, "a registry that omits `presets:` is valid: the library ships private and public")

	for _, name := range registry.BuiltinPresetNames() {
		assert.Contains(t, cfg.Presets, name)
	}

	private, ok := cfg.ResolveRepo("acme", "gadget")
	require.True(t, ok)

	assert.Equal(t, "private", private.Visibility)
	assert.Equal(t, "master", private.DefaultBranch)
	assert.Equal(t, registry.ReviewNone, private.Review)
	assert.False(t, private.AllowMergeCommit)
	assert.True(t, private.AllowSquashMerge)
	assert.True(t, private.AllowRebaseMerge)
	assert.True(t, private.AllowAutoMerge)
	assert.True(t, private.DeleteBranchOnMerge)
	assert.False(t, private.HasIssues)
	assert.False(t, private.HasWiki)
	assert.False(t, private.HasProjects)
	assert.False(t, private.HasDownloads)
	assert.False(t, private.AllowForking)
	assert.Equal(t, registry.ResolvedActions{
		AllowedActions: "all", DefaultWorkflowPermissions: "write", CanApprovePullRequests: true,
	}, private.Actions)
	assert.True(t, private.Protection.Enabled)
	assert.Equal(t, []string{"check"}, private.Protection.RequiredChecks)
	assert.False(t, private.Protection.EnforceAdmins)
	assert.Zero(t, private.Protection.RequiredApprovals)

	public, ok := cfg.ResolveRepo("acme", "widget")
	require.True(t, ok)

	assert.Equal(t, "public", public.Visibility)
	assert.Equal(t, registry.ReviewNone, public.Review)
	assert.False(t, public.AllowSquashMerge)
	assert.False(t, public.AllowMergeCommit)
	assert.True(t, public.AllowRebaseMerge)
	assert.True(t, public.AllowForking)
	assert.True(t, public.HasIssues, "public keeps GitHub's issue tracker and wiki")
	assert.True(t, public.HasWiki)
	assert.False(t, public.HasProjects)
	assert.False(t, public.HasDownloads)
}

func TestRegistryDeclaringOneBuiltInNameStillGetsTheOther(t *testing.T) {
	body := withPresets(builtinFree(), `
  public:
    visibility: public
    default_branch: trunk
    protection: {enabled: true, required_checks: [check], enforce_admins: true}
`)

	cfg, err := load(t, body)
	require.NoError(t, err)

	widget, _ := cfg.ResolveRepo("acme", "widget")
	assert.Equal(t, "trunk", widget.DefaultBranch, "a declared preset keeps its own content")
	assert.True(t, widget.Protection.Enabled)
	assert.True(t, widget.Protection.EnforceAdmins)

	// No silent merge: what the declaration leaves unsaid is GitHub's
	// answer, not the built-in's.
	assert.True(t, widget.AllowSquashMerge, "the built-in's allow_squash_merge: false is not merged in")
	assert.True(t, widget.AllowMergeCommit)
	assert.Empty(t, widget.Review)

	gadget, _ := cfg.ResolveRepo("acme", "gadget")
	assert.Equal(t, "master", gadget.DefaultBranch, "private, undeclared, is the built-in")
}

func TestBuiltInPresetsResolveByteIdenticalToTheEstateCopies(t *testing.T) {
	// The estates' copies are refused under the built-in names, so the
	// proof declares the same bodies under other names and compares what
	// the same two rows resolve to.
	builtin, err := load(t, builtinFree())
	require.NoError(t, err)

	copies := strings.NewReplacer("  private:", "  mine-private:", "  public:", "  mine-public:")

	body := withPresets(builtinFree(), copies.Replace(privateCopy+publicCopy))
	body = strings.NewReplacer("preset: private", "preset: mine-private", "preset: public", "preset: mine-public").Replace(body)

	own, err := load(t, body)
	require.NoError(t, err)

	for _, name := range []string{"widget", "gadget"} {
		want, ok := own.ResolveRepo("acme", name)
		require.True(t, ok)

		got, ok := builtin.ResolveRepo("acme", name)
		require.True(t, ok)

		wantJSON, err := json.Marshal(want)
		require.NoError(t, err)

		gotJSON, err := json.Marshal(got)
		require.NoError(t, err)

		assert.JSONEq(t, string(wantJSON), string(gotJSON), "row %s", name)
		assert.Equal(t, want, got, "row %s", name)
	}
}

func TestACopyOfABuiltInPresetIsRefused(t *testing.T) {
	for name, tc := range map[string]struct {
		presets string
		want    string
	}{
		"private as the estates wrote it": {privateCopy, `preset "private" is a copy of the built-in`},
		"public as the estates wrote it":  {publicCopy, `preset "public" is a copy of the built-in`},
		"a copy that spells a GitHub default": {
			strings.Replace(privateCopy, "    has_issues: false\n", "    has_issues: false\n    allow_forking: false\n    allow_rebase_merge: true\n", 1),
			`preset "private" is a copy of the built-in`,
		},
		"a copy with another key order and a different spelling": {
			strings.Replace(privateCopy, "required_checks: [check]", "required_checks:\n        - check", 1),
			`preset "private" is a copy of the built-in`,
		},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := load(t, withPresets(builtinFree(), tc.presets))
			require.Error(t, err)
			assert.Contains(t, err.Error(), tc.want)
			assert.Contains(t, err.Error(), "delete it")
		})
	}
}

func TestADeviationFromABuiltInPresetIsNotACopy(t *testing.T) {
	for name, edit := range map[string]func(string) string{
		"one protection field": func(s string) string { return strings.Replace(s, "enforce_admins: false", "enforce_admins: true", 1) },
		"the review value":     func(s string) string { return strings.Replace(s, "review: none", "review: required", 1) },
		"a required check": func(s string) string {
			return strings.Replace(s, "required_checks: [check]", "required_checks: [check, lint]", 1)
		},
		"the default branch": func(s string) string { return strings.Replace(s, "default_branch: master", "default_branch: main", 1) },
	} {
		t.Run(name, func(t *testing.T) {
			_, err := load(t, withPresets(builtinFree(), edit(privateCopy)))
			require.NoError(t, err)
		})
	}
}

func TestBuiltInPresetsAreNotSharedBetweenConfigs(t *testing.T) {
	a, err := load(t, builtinFree())
	require.NoError(t, err)

	b, err := load(t, builtinFree())
	require.NoError(t, err)

	assert.NotSame(t, a.Presets["private"], b.Presets["private"])

	// Mutating one registry's built-in must not reach another's.
	*a.Presets["private"].DefaultBranch = "elsewhere"

	assert.Equal(t, "master", *b.Presets["private"].DefaultBranch)
}

func TestEntitlementScopeMayDeriveFromABuiltInPreset(t *testing.T) {
	body := builtinFree() + `
`
	body = strings.Replace(body, "      actions:\n        allowed_actions: all\n        enabled_repositories: all\n",
		"      actions:\n        allowed_actions: all\n        enabled_repositories: all\n        variables:\n"+
			"          RUNNER:\n            value: x\n            visibility: selected\n            scope:\n              derive_preset: public\n", 1)

	cfg, err := load(t, body)
	require.NoError(t, err)

	org := cfg.Orgs["acme"]
	assert.Equal(t, []string{"widget"}, cfg.ResolveEntitlementScope("acme", org.Settings.Actions.Variables["RUNNER"].Scope))
}
