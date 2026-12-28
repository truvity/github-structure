package engine

import (
	"testing"

	"github.com/pulumi/pulumi-github/sdk/v6/go/github"
	"github.com/pulumi/pulumi/sdk/v3/go/pulumi"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	registry "github.com/truvity/github-structure/pkg/registry"
)

// Both rules under test were learned from production, and neither was
// catchable by reading the code.
//
//   - allowForking: creating truvity/workstation on 2026-08-16 half-failed —
//     GitHub made the repo, then answered the follow-up PATCH with
//     "422 This organization does not allow private repository forking".
//     The resource errored while the repo existed, so the stack could not
//     converge: every later run re-planned the same doomed update and the
//     repo sat with no branch protection.
//   - the archived set: a PATCH to any field but `archived` 403s, which
//     wedges every repo behind it in the run.
//
// The whole imported estate hides the first one. Import records live values,
// so an imported private repo plans no write to the field and the engine
// looks correct — it only breaks the first time the engine CREATES a private
// repo rather than adopting one.
func TestRepoIgnoredFields(t *testing.T) {
	t.Parallel()

	cases := map[string]struct {
		repo        registry.Resolved
		wantContain []string
		wantAbsent  []string
	}{
		"private repo: allowForking is the org's, never ours to write": {
			repo:        registry.Resolved{Visibility: registry.VisibilityPrivate},
			wantContain: []string{fieldAutoInit, "allowForking"},
			// Not archived, so the profile's other fields stay managed.
			wantAbsent: []string{"visibility", "description", "allowAutoMerge"},
		},
		"public repo: allowForking stays managed": {
			repo:        registry.Resolved{Visibility: "public"},
			wantContain: []string{fieldAutoInit},
			// Public repos are always forkable and GitHub does not allow
			// turning that off, so the live value is the only possible one —
			// ignoring it would hide drift we can actually see.
			wantAbsent: []string{"allowForking"},
		},
		"archived: everything but archived itself": {
			repo: registry.Resolved{Visibility: "public", Archived: true},
			wantContain: []string{
				fieldAutoInit, "visibility", "description", "homepageUrl", "hasIssues", "hasWiki",
				"hasProjects", "allowAutoMerge", "allowSquashMerge",
				"allowMergeCommit", "allowRebaseMerge", "allowUpdateBranch",
				"deleteBranchOnMerge", "allowForking",
			},
			// `archived` must stay writable — it is the one field the engine
			// still owns, and ignoring it would make archival inexpressible.
			wantAbsent: []string{"archived"},
		},
		"archived AND private: both rules, no duplicate": {
			repo:        registry.Resolved{Visibility: registry.VisibilityPrivate, Archived: true},
			wantContain: []string{"allowForking", "visibility"},
			wantAbsent:  []string{"archived"},
		},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			got := repoIgnoredFields(tc.repo)

			for _, want := range tc.wantContain {
				assert.Contains(t, got, want)
			}

			for _, absent := range tc.wantAbsent {
				assert.NotContains(t, got, absent)
			}
		})
	}
}

// A private+archived repo hits both branches, which append allowForking
// twice. Pulumi tolerates it, but a duplicate is a smell that the two rules
// were written without knowing about each other — pin the dedup so a future
// third rule does not quietly multiply.
func TestRepoIgnoredFieldsHasNoDuplicates(t *testing.T) {
	t.Parallel()

	got := repoIgnoredFields(registry.Resolved{
		Visibility: registry.VisibilityPrivate,
		Archived:   true,
	})

	seen := make(map[string]int, len(got))
	for _, f := range got {
		seen[f]++
	}

	for field, n := range seen {
		assert.Equal(t, 1, n, "field %q appears %d times", field, n)
	}
}

// repoIgnoredFields above is only half the allowForking rule, and the half
// that does not apply to a create. IgnoreChanges shapes a DIFF; these tests
// pin the INPUTS, which is where the 2026-09-14 truvity/keycloak failure
// actually lived: allowForking was ignored on update and still declared on
// create, so the provider's post-POST PATCH carried it and 422'd with the
// repository already made.
func TestRepoArgsOmitsAllowForkingWhenPrivate(t *testing.T) {
	t.Parallel()

	args := repoArgs("keycloak", registry.Resolved{
		Visibility:   registry.VisibilityPrivate,
		AllowForking: false,
	})

	// Nil, not false. A declared false is still a written field, and GitHub
	// rejects the field itself on a private repository rather than
	// comparing the value.
	assert.Nil(t, args.AllowForking,
		"private repositories must not declare allowForking at all")

	// The rest of the profile stays managed — omitting one field GitHub
	// refuses must not turn into omitting the repository's settings.
	assert.NotNil(t, args.Visibility)
	assert.NotNil(t, args.AllowAutoMerge)
	assert.NotNil(t, args.DeleteBranchOnMerge)
}

func TestRepoArgsKeepsAllowForkingWhenPublic(t *testing.T) {
	t.Parallel()

	args := repoArgs("bar", registry.Resolved{
		Visibility:   "public",
		AllowForking: true,
	})

	// Public repos are always forkable and GitHub accepts the write, so the
	// field stays declared and its drift stays visible.
	assert.NotNil(t, args.AllowForking,
		"public repositories keep allowForking managed")
}

func TestRepoIgnoredFieldsSecurityAndAnalysis(t *testing.T) {
	t.Parallel()

	on := true

	unset := repoIgnoredFields(registry.Resolved{Visibility: "public"})
	assert.Equal(t, []string{fieldAutoInit}, unset, "a row that states neither setting ignores nothing new")

	got := repoIgnoredFields(registry.Resolved{Visibility: "public", SecretScanning: &on})
	assert.Contains(t, got, "securityAndAnalysis.secretScanningPushProtection")
	assert.Contains(t, got, "securityAndAnalysis.advancedSecurity")
	assert.NotContains(t, got, "securityAndAnalysis.secretScanning", "a stated setting is managed")
	assert.NotContains(t, got, "securityAndAnalysis")
}

func TestRepoArgsSecurityAndAnalysis(t *testing.T) {
	t.Parallel()

	on, off := true, false

	unset := repoArgs("bar", registry.Resolved{Visibility: "public"})
	assert.Nil(t, unset.SecurityAndAnalysis, "unset settings send no security_and_analysis property at all")

	one := repoArgs("bar", registry.Resolved{Visibility: "public", SecretScanning: &on})
	block, ok := one.SecurityAndAnalysis.(*github.RepositorySecurityAndAnalysisArgs)
	require.True(t, ok)
	assert.Equal(t, &github.RepositorySecurityAndAnalysisSecretScanningArgs{Status: pulumi.String("enabled")},
		block.SecretScanning)
	assert.Nil(t, block.SecretScanningPushProtection, "an unset setting is not declared")
	assert.Nil(t, block.AdvancedSecurity, "never declared: GitHub refuses it on a public repository")

	both := repoArgs("bar", registry.Resolved{
		Visibility: "public", SecretScanning: &off, SecretScanningPushProtection: &off,
	})
	block, ok = both.SecurityAndAnalysis.(*github.RepositorySecurityAndAnalysisArgs)
	require.True(t, ok)
	assert.Equal(t, &github.RepositorySecurityAndAnalysisSecretScanningArgs{Status: pulumi.String("disabled")},
		block.SecretScanning)
	assert.Equal(t,
		&github.RepositorySecurityAndAnalysisSecretScanningPushProtectionArgs{Status: pulumi.String("disabled")},
		block.SecretScanningPushProtection)
}

func TestRepoArgsHomepage(t *testing.T) {
	t.Parallel()

	unset := repoArgs("bar", registry.Resolved{Visibility: "public"})
	assert.Nil(t, unset.HomepageUrl, "an unset homepage is not declared, as before the field existed")

	set := repoArgs("bar", registry.Resolved{Visibility: "public", Homepage: "https://example.com/"})
	require.NotNil(t, set.HomepageUrl)
}
