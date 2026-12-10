package engine

import (
	"testing"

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

func TestRepoArgsHomepage(t *testing.T) {
	t.Parallel()

	unset := repoArgs("bar", registry.Resolved{Visibility: "public"})
	assert.Nil(t, unset.HomepageUrl, "an unset homepage is not declared, as before the field existed")

	set := repoArgs("bar", registry.Resolved{Visibility: "public", Homepage: "https://example.com/"})
	require.NotNil(t, set.HomepageUrl)
}

// A saved plan (`pulumi preview --save-plan`, then `pulumi up --plan`) cannot
// create a repository whose merge-message inputs are left to the provider:
// at apply the provider's Check fills four schema defaults and lists them
// under `__defaults`, which the plan did not record. Reproduced creating
// truvity/quota on 2026-12-10 (INF-2412). These tests pin both halves of the
// fix: the four inputs are DECLARED (so a create has nothing to default) and
// IGNORED (so no repository that exists gets a diff).
//
// The values are the terraform-provider-github schema Defaults that
// pulumi-github 6.15.0 wraps, and what GitHub holds for a new repository.
func TestRepoArgsDeclaresMergeMessageDefaults(t *testing.T) {
	t.Parallel()

	for _, visibility := range []string{"public", registry.VisibilityPrivate} {
		args := repoArgs("quota", registry.Resolved{Visibility: visibility})

		assert.Equal(t, pulumi.String("MERGE_MESSAGE"), args.MergeCommitTitle, visibility)
		assert.Equal(t, pulumi.String("PR_TITLE"), args.MergeCommitMessage, visibility)
		assert.Equal(t, pulumi.String("COMMIT_OR_PR_TITLE"), args.SquashMergeCommitTitle, visibility)
		assert.Equal(t, pulumi.String("COMMIT_MESSAGES"), args.SquashMergeCommitMessage, visibility)
	}
}

// Declared on a create, ignored afterwards: a live repository may hold a
// squash title someone set by hand, and declaring the default must not turn
// that into a diff. Every kind of row ignores all four, archived included.
func TestRepoIgnoredFieldsCoverMergeMessageDefaults(t *testing.T) {
	t.Parallel()

	want := []string{
		"mergeCommitTitle", "mergeCommitMessage",
		"squashMergeCommitTitle", "squashMergeCommitMessage",
	}

	for name, repo := range map[string]registry.Resolved{
		"public":           {Visibility: "public"},
		"private":          {Visibility: registry.VisibilityPrivate},
		"archived":         {Visibility: "public", Archived: true},
		"archived private": {Visibility: registry.VisibilityPrivate, Archived: true},
	} {
		got := repoIgnoredFields(repo)

		for _, field := range want {
			assert.Contains(t, got, field, name)
		}
	}
}

// Every input the engine declares in repoArgs but a live repository may
// hold differently must be in the ignore list, or the declaration is a
// planned write on the estate. This is the whole set the 2026-12-10 fix
// added to the args; a fifth would be caught here.
func TestRepoArgsMergeMessageInputsAreIgnored(t *testing.T) {
	t.Parallel()

	assert.ElementsMatch(t, repoCommitMessageDefaults, []string{
		"mergeCommitTitle", "mergeCommitMessage",
		"squashMergeCommitTitle", "squashMergeCommitMessage",
	})
}
