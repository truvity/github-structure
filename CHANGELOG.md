# Changelog

Notable changes to this library. The release itself is the git tag (Go
module versioning); this file is the prose a consumer needs before
taking a new one.

## v0.40.1

### Fixed

- **A saved plan can now create a new repository.** `pulumi up --plan` refused to create `truvity/quota` on 2026-12-10 with `properties changed: =+__defaults[...]`: the provider fills `mergeCommitTitle`, `mergeCommitMessage`, `squashMergeCommitTitle` and `squashMergeCommitMessage` with schema defaults when it creates a repository, and the plan the preview saved had not recorded them (INF-2412). The engine now declares the four at the values GitHub gives a new repository (`MERGE_MESSAGE`, `PR_TITLE`, `COMMIT_OR_PR_TITLE`, `COMMIT_MESSAGES`) and ignores them once the repository exists, so no existing repository plans a diff, whatever it holds. A deployment environment got the same treatment for `canAdminsBypass` (declared `true`, then ignored), the one other input a create filled with a non-falsy default. **Adoption:** nothing to change; an estate that only imports sees no diff.

## v0.40.0

### Added

- **A row's `review_bypass_apps: [app]` (also on a preset) lets Apps merge past the `review: required` gate without being org admins.** It is `review_bypass_teams` for Apps (ticket D-2337: a release bot merges a reviewed-gate pull request). The Apps ride the `pr-approval` ruleset as Integration actors in bypass mode `pull_request`, **not `always`**: the App merges a pull request and a direct push stays refused for it, and the org-admin bypass stays. A branch ruleset's `bypass_apps` keep rendering `always` (a promotion App's direct commits depend on it); the gate's Apps are a separate list on the ruleset (`BypassAppsPullRequest`, no YAML key), rendered after the `always` Apps and before the teams. The values are App slugs, resolved against the org's installed Apps at deploy like `bypass_apps` (an all-digits name is refused at load, an App with no installation stops the deploy naming it); naming one makes the engine read the installations, which `bypass_apps` already needs. The row wins over the preset, `[]` opts out; it is refused without `review: required`, in `overrides:`, listed twice, and on an archived row. `github-drift` compares the gate's Apps with the live actors. **Adoption:** nothing to change; a row that says nothing renders the gate as before, which a golden test of the existing rulesets proves.

## v0.39.0

### Added

- **An org Actions secret takes `adopt: overwrite`** (`settings.actions.secrets.<NAME>.adopt`), the field the sluis org-settings controller reads to take over a secret GitHub already holds and the controller did not write (sluis ADR 0082 D3, [sluis#2058](https://github.com/truvity/sluis/issues/2058)). With it the controller's next `enforce` pass writes the declared value over GitHub's; without it such a secret stays held, because its value cannot be compared. The library reads, writes and deletes no secret, so the field only loads, where the strict loader refused it before; `overwrite` is its only value and any other is refused at load, naming the secret. **A secret adopted this way is fully managed: dropping it from the registry later deletes it on GitHub**, under the controller's removal rules (`removal held` included). Variables and security configurations have no field: the controller adopts them on an exact match. `registry.AdoptOverwrite` names the value. **Adoption:** nothing to change; a secret without the key says nothing, and the field is one-shot, so take it out once the controller reports it stale.

## v0.38.0

**Breaking for a pin bump:** a registry that still declares `presets: private` or `public` as an exact copy of the built-in fails to load on v0.38.0. Delete the `private`/`public` preset copies in the same pull request that bumps the pin; the resolved state stays byte-identical.

### Added

- **The library ships the presets `private` and `public`.** Three estates carried the same two presets line for line; a registry that omits `presets:` (or omits one of these names) now gets the built-in, with exactly the content the estates wrote (`private`: `review: none`, `master`, no merge commit, auto-merge, branch deleted on merge, no issues, wiki, projects or downloads, a write workflow token that may approve, protection with `check` required and no `enforce_admins`; `public`: the same minus the closed-code lines, `visibility: public`, rebase only, forking on). `registry.BuiltinPresetNames()` lists them. **A declaration of the same name keeps its own, whole** (nothing is merged from the built-in), **and an exact copy of the built-in is refused at load**, judged on what the preset means over GitHub's defaults, with "delete it" as the fix. **Adoption:** delete the `private:` and `public:` blocks from `presets:` (and `presets:` itself when nothing else is left); the resolved state is byte-identical. An estate that upgrades without deleting them fails to load, naming the preset: that is the signal, not a regression.
- **A row's `review_bypass_teams: [team]` (also on a preset) lets org teams merge past the `review: required` gate without being org admins.** The teams ride the `pr-approval` ruleset in bypass mode `pull_request`, as a branch ruleset's `bypass_teams` do, so a direct push stays refused for them and the org-admin bypass stays (ticket D-2337: a standing function merges a reviewed-gate pull request). The row wins over the preset, `[]` opts out; it is refused without `review: required`, for a team the org lacks, listed twice, in `overrides:` and on an archived row. The engine now passes its deployed teams to the gate. **Adoption:** nothing to change; a row that says nothing renders the gate as before.
- **An org's `branch_rulesets:` holds named branch rulesets, referenced by name from a row's `branch_rulesets:`, exactly as `tag_rulesets` are.** The key is the name, the body is a row's minus `name`, a one-off body under the same name stays allowed when it differs, and an exact copy is refused with the reference as the fix. It lands on the rows at load, so the engine, drift and preflight see the same structs. The loader now also refuses the same ruleset name twice in one repository (the engine keys a live ruleset on repository and name). **Adoption:** nothing to change; define a ruleset once and replace the copies by its name.
- **The library ships three gate shapes, `config-repo`, `gitops` and `product`, referenced by name from a row's `branch_rulesets:` and parameterised by an org's `gates:`** (`sre_team`, `devops_team`, `release_team`, `writeback_app`: team slugs and one App slug, never ids). `config-repo` renders `default-branch` and `master-update`; `gitops` renders `master-check` and `owner-approval`, and also `master-update` when the org sets the optional `gates.automation_app` (the App that merges promotion pull requests; the write-back App and it bypass, with `devops_team` and `sre_team` in pull-request mode and the org admins); `product` is the `review: required` gate with `gates.release_team` as `review_bypass_teams`. The names are the live ones, so adopting a shape updates the live rulesets and never replaces them. A reference whose parameter is missing, a `gates:` team the org lacks and a row body that is an exact copy of a shape's are refused at load. `registry.GateShapeNames()` lists them. **Adoption:** add `gates:`, replace the matching row rulesets by the shape name. **`config-repo`'s `default-branch` blocks deletion and force push:** a row that wrote it without `block_deletion` and `block_force_push` gains both rules on the first apply, an update in place.

## v0.37.1

### Fixed

- **The preflight no longer refuses a ruleset delete on a live repository.** It refused every plain delete of a repository ruleset, as the guard against the archival wedge (the delete answers 403 once the repository is archived). That also stopped ordinary changes the preview shows, such as a row moving from one org ruleset to another (truvity/artifacts to `release-tags-bot`, 2026-11-30, which needed a hand `pulumi state delete`). A plain delete now passes when the ruleset's `repository` (from state) is a declared, unarchived row. A ruleset of an archived or removed row, one with no repository in state, every replacement, and every branch protection delete stay refused. **Adoption:** nothing to change.

## v0.37.0

### Added

- **A tag ruleset takes `bypass_apps_only: true`:** only the Apps of `bypass_apps` bypass it, with no team and no org admin. It is the shape of a repository whose release tags only its release bot pushes (the release pull request merges, Auto Release tags it). Without the key a tag ruleset still needs a bypass team, because an App key can rotate away; the key says the choice is deliberate, as `no_bypass: true` does. The loader refuses it without an App, beside `bypass_teams` or `bypass_org_admins`, and beside `no_bypass`. **Adoption:** nothing to change. A repository moves to a bot-only ruleset under a new name (for example `release-tags-bot`); the engine creates the new ruleset before it deletes the old one.

## v0.36.0

### Added

- **A security configuration takes `private_vulnerability_reporting:`** (`enabled`, `disabled` or `not_set`, the sluis org-settings controller's values), so a vendor's org-settings renderer can pass it to the controller and a `.github` repository's `SECURITY.md` can point to GitHub's private report button. The engine writes no security configuration itself; the field only loads, where the strict loader refused it before. **Adoption:** nothing to change; a configuration without the key says nothing about it.

## v0.35.1

### Fixed

- **A repository whose only commits are small files is no longer read as empty.** The engine skips the settings GitHub refuses on a repository with no commits (Actions workflow permissions among them) and took "no commits" from `size == 0`. GitHub counts `size` in kilobytes and recomputes it lazily, so a repository whose first commit is one small file, such as a `.github` repository with a `SECURITY.md`, reads 0 for hours or for good, and its skipped settings were never planned. A size of 0 is now confirmed by the branch list (`GET /repos/{owner}/{repo}/branches?per_page=1`): no branch means empty. **Adoption:** nothing to change. The call needs `contents: read`, which the engine App already has; a repository with a size costs no extra call.

## v0.35.0

### Added

- **A branch ruleset takes `restrict_updates:` (and `update_allows_fetch_and_merge:`).** `restrict_updates: true` renders GitHub's `update` rule on the branch: only the ruleset's bypass actors may update it, so only they can merge a pull request into it or push to it, while everyone else may still push other branches and open and approve pull requests. With the bypass modes the engine already renders, a team in `bypass_teams` merges through a pull request (`pull_request` mode) and still cannot push directly, an App in `bypass_apps` keeps its direct commits (`always`, for a promotion App such as Kargo's write-back) and `bypass_org_admins` bypass `always`. It is the shape for "engineers propose, devops and SRE merge". `update_allows_fetch_and_merge: true` sets the update rule's parameter of that name. The loader refuses `restrict_updates` beside `no_bypass` (nobody could update the branch) and `update_allows_fetch_and_merge` without `restrict_updates`; a ruleset with only `restrict_updates` and a bypass counts as enforcing something. **Adoption:** nothing to change; a row that sets neither key renders the same inputs and plans no diff.

### Changed

- **A repository name may start with one dot**, so an org can declare its community-health repository `.github` (GitHub serves its `SECURITY.md` and other default files to every repository that has none) or `.github-private`. The dot must be followed by a letter or digit: `.`, `..` and `.-x` stay refused. Org logins, team slugs and App names keep the old rule. **Adoption:** nothing to change.

## v0.34.0

### Added

- **An org's `runner_groups:` is rendered as `github.ActionsRunnerGroup`.** The schema existed and was validated, but nothing was declared from it; a runner group was changed by hand with `gh api`. The engine now declares one resource per row: `visibility`, `allows_public_repositories`, `restricted_to_workflows`, `selected_workflows`, and, for `visibility: selected`, the ids of the `repos` (the `RepoId` outputs of the repositories the same run declares, so a repository created in a run is in its group in that run). **Import, never recreate:** a live group is imported by its numeric id, anything else is created, a changed setting is an in-place update. Live groups are read once per org that declares some (`GET /orgs/{org}/actions/runner-groups`, paged), and an unreadable answer stops the run and names the permission. **Retained on delete:** dropping a row leaves the group on GitHub (deleting one moves its runners to the Default group, open to every repository); a group the registry does not name is left alone. The loader now also refuses a row for GitHub's `Default` group (any case), a repository listed twice in one group, and `selected_workflows` without `restricted_to_workflows: true`. **Adoption:** nothing to change unless the org declares `runner_groups`. An org that does needs the engine App's organization permission **Self-hosted runners (`organization_self_hosted_runners`): read and write**, granted in the App's settings and approved on the installation before the first apply; the run stops and names it when it is missing. Write the rows to match the live groups exactly (`gh api orgs/<org>/actions/runner-groups`, and `/runner-groups/<id>/repositories` for a selected group) so the first apply only imports.

## v0.33.0

### Added

- **`engine.DeployWithResult` returns each declared repository's numeric id.** It takes `Deploy`'s arguments and returns an `engine.Result` whose `RepoIDs` maps a repository's name to the `RepoId` output of the `github.Repository` the run declared, one entry per row, archived rows included. A stack that exports repository ids (for an OIDC subject that names the repository id, say) can take them from the resource: a repository created in this run has its id in this run, where reading the API from the program finds it only on the next run. `Deploy` is unchanged and now wraps `DeployWithResult`. **Adoption:** nothing to change; a caller that wants the ids switches to `DeployWithResult`.

## v0.32.0

### Added

- **A repository row's `variables:` declares its Actions variables, rendered as `github.ActionsVariable`.** A map from the variable's name (`RELEASE_ROLE_ARN`) to its plain value; the engine declares one resource per entry, so a repository's variables are code and a new repository needs no `gh variable set`. **Import, never recreate:** a variable that is live is imported (`repo:NAME`), anything else is created, and a changed value is an in-place update. Live variables are read once per repository that declares some (`GET /repos/{owner}/{repo}/actions/variables`, paged), and an unreadable answer stops the run and names the permission. **Dropping an entry deletes the variable** (an environment is retained, a variable holds only the value the row still has); a variable the row does not name is left alone. **Values are plain, not secret:** the loader refuses a name containing `SECRET`, `TOKEN`, `PASSWORD` or `KEY` (any case) unless the value is an ARN, which names a thing and does not open it (`RELEASE_ROLE_ARN`, `AWS_KMS_KEY_ARN`). It also refuses a name GitHub refuses (characters other than letters, digits and underscore, a leading digit, the `GITHUB_` prefix), two names that differ only by case, an empty value, one over 48 KB, and any variable on an archived repository. The names are declared in upper case, as GitHub keeps them. The state re-key moves `variable-<repo>-<NAME>` with a renamed repository. The drift check does not compare variables. **Adoption:** nothing to change unless a row declares `variables`. A row that does needs the engine App's repository permission **Variables: read and write**; the run stops and names it when it is missing, and a repository that declares none never asks.

## v0.31.0

### Added

- **A tag ruleset takes `rules:` and `no_bypass:`.** `rules:` is any non-empty subset of `creation`, `update` and `deletion`, the acts the ruleset restricts; without it a ruleset restricts all three, so every existing ruleset renders the same inputs and plans no diff. `[creation]` declares who may create a release tag, `[update, deletion]` a tag nobody can move or delete. `no_bypass: true` is the explicit form of a ruleset with no bypass actor at all (`bypass_actors` renders as an empty list): until now a tag ruleset needed at least one bypass team, and the loader still refuses a row that names none and no `no_bypass`. It is the same word and meaning as on a branch ruleset, and is refused beside `bypass_teams`, `bypass_apps` or `bypass_org_admins`. The loader also refuses an empty `rules`, an unknown act and a repeated one. Both keys are part of a ruleset's body, so an org-level named ruleset carries them to every row that references it, and a row that differs from the org's body only in them is a one-off, not a copy. `drift` now compares the acts a declared tag ruleset restricts with the live ones (only the three above; GitHub leaving the rules out is reported as not visible), beside the bypass actors it always compared. **Adoption:** nothing to change unless a ruleset declares the keys; `docs/registry.md` shows the import id form for adopting a ruleset made by hand.
- **A repository row's `immutable_releases: true | false`, reconciled over REST.** The setting that makes a published release's tag and assets unchangeable has no Pulumi resource, so it follows the engine's pattern for a setting outside the provider: `GET`, `PUT` and `DELETE /repos/{owner}/{repo}/immutable-releases` in `pkg/app`. **Unset means not managed:** a row without the field is never read, compared or written; `false` is a decision and is applied. `pkg/cli` gains `immutable-releases plan` (the preview: one `repo <name>: immutable_releases: off -> on` line per repository that differs, nothing written) and `immutable-releases apply` (writes only those, so a second run writes nothing); `drift` gains a step that reports a repository whose live value differs from its row, and prints one GitHub would not let the token read as not visible. A declared `false` under an organization that enforces the setting on is shown as blocked, and `apply` refuses the whole plan before writing. The loader refuses the field on an archived repository. New library functions: `app.PlanImmutableReleases`, `app.ApplyImmutableReleases` and `app.CheckImmutableReleases`. **Adoption:** nothing to change unless a row declares the field. A row that does needs credentials with administration rights on the repository for the `gh` the command runs under; the engine's App is not asked for any.

## v0.30.0

### Changed

- **`review: none` accepts a hand-written approval ruleset that names `bypass_teams` or `require_code_owner_review`, not only `bypass_apps`.** The loader refused an approval ruleset (`required_approvals > 0`) beside `review: none` unless it named a bypass App, on the reasoning that anything else is `review: required`. Two things `required` cannot say were therefore unwritable without an App: a code owner's review, and a team, not the organization admins, that merges its own pull requests past the gate. The row now loads when it names at least one of `bypass_apps`, `bypass_teams` or `require_code_owner_review`, and is refused, with the three named, when it names none. Nothing else changes: `bypass_teams` already rendered as a `Team` actor in bypass mode `pull_request` (a direct push stays refused for the team), `require_code_owner_review` as the `pull_request` rule's flag, and `github-drift` already compared both. A row beside `review: required` is refused as before. Every registry that loaded before renders and plans exactly as before; the change only admits rows that were errors.

## v0.29.0

### Added

- **A tag ruleset takes `exclude:`, the ref patterns it leaves out.** A `tag_rulesets` body (inline or named) may list `exclude: [refs/tags/…]`; the engine renders them as the ruleset's `ref_name.exclude`, which until now was always empty. `pattern: refs/tags/v*` with `exclude: [refs/tags/v*-*]` gates stable tags only, and a second ruleset can gate `refs/tags/v*-rc.*`, leaving test tags to anyone with push access (trust-form/wallet design D12). The loader refuses an exclude that does not start with `refs/tags/`, one equal to the pattern, and a repeated one. A ruleset without the key renders the empty list it always did, so no existing ruleset changes. A changed exclude is an in-place update of the same ruleset (keyed on repository and name), never a replace. **Adoption:** nothing to change unless a ruleset declares `exclude`.

## v0.28.0

### Added

- **A repository row's `environments:` declares its deployment environments.** A map from the environment name a workflow writes after `environment:` to `branches` and `tags` (the deployment policy), `reviewer_teams` (org team slugs that must approve a job) and `prevent_self_review`. The engine renders one `RepositoryEnvironment` per entry and one `RepositoryEnvironmentDeploymentPolicy` per branch or tag pattern. An environment that is live is imported (`repo:environment`), a live policy of the same kind and pattern is imported (`repo:environment:id`), anything else is created. Both are retained on delete: dropping an entry from the row stops the engine managing it and deletes nothing, because deleting an environment deletes its secrets and variables with it. An environment the row does not name is left alone. The state re-key moves the new resources with a renamed repository. The loader refuses an inexact name, an empty, duplicate, whitespace or `refs/`-qualified pattern, `*` or `**` (they allow every ref), a reviewer team the org does not have, more than six reviewers, `prevent_self_review` without a reviewer, and environments on an archived repository. **Adoption:** nothing to change unless a row declares environments. A row that does needs the engine App's repository permission **Environments: read and write**; the run stops and names it when it is missing, and a repository that declares none never asks. The drift check does not compare environments.

## v0.27.0

### Changed

- **`drift` reports a field the token cannot read as not visible, not as drift.** GitHub leaves a repository's merge settings (`allow_auto_merge`, `allow_squash_merge`, `allow_merge_commit`, `allow_rebase_merge`, `delete_branch_on_merge`, `allow_update_branch`) and a ruleset's `bypass_actors` out of its answer to a token that may not read them, such as a read-only App installation token. Drift read the missing settings as `false` and the missing actors as none, so every such repository and ruleset showed up as drift. A field that is left out is now one line per repository or ruleset, `<subject>: <fields>: not visible to this token, not compared`. It is printed and not counted: a run with nothing else is clean and its summary says how many lines were not compared, and a run with real drift counts only the drift. The fields GitHub does send are compared as before, and an empty `bypass_actors` list is still compared. **Adoption:** nothing to change for a caller with an admin token. A caller that reads with a narrower token now gets a clean exit where it got a false failure.

## v0.26.2 — 2026-11-11

- Dependency updates.

## v0.26.1 — 2026-11-09

- Dependency updates.

## v0.26.0 — 2026-11-07

### Changed

- **`preflight` no longer refuses a required check that is still running on the default branch's tip.** The guard that refuses a repository whose rule requires a context nothing has reported read the tip's check runs as final: a merge started the repository's CI, and until the required context's run existed the guard refused every deploy for as long as that CI took, with a message pointing at `checks_waived` for a workflow that was already running. A tip with a queued, waiting or in-progress check run is now "not yet known": the guard reads the commit before it (further back while those are pending too, up to ten) and takes the nearest commit whose CI has finished as the answer. If that yields nothing, the refusal says CI is still running and to run `preflight` again afterwards, and does not mention `checks_waived`. The second window, the latest pull request, now reads the latest pull request **into the default branch**, not the latest overall, so a newer pull request into another branch no longer hides a missing context. **Adoption:** nothing to change; a context that has really never reported, on a tip whose runs have all finished, refuses as before with the same message. A repository whose only pull requests target other branches and whose CI reports the required context only on pull requests now refuses, where it passed by accident.

## v0.25.0 — 2026-11-06

### Added

- **`boundary` and `validate-fragment`: the ceiling out, the check in a company's CI.** `cli.Run` gains `boundary`, which prints `--org`'s boundary (`Config.Boundary`) as JSON, and `validate-fragment --owner <label> [--boundary <file>] <fragment.yaml>`, which parses the fragment as the registry's strict YAML and runs `registry.ValidateFragment`: it prints `ok` and exits 0, or names every violation with its key path (`repos.gadget: provider-owned (reserved)`) and exits 1; a file that cannot be read or parsed is exit 1 and a missing `--owner` or file argument is exit 2. With `--boundary` the check needs no registry; without it, the configured registry supplies the fragment's org. The `github-structure` command gains `validate-fragment` for a company that has the boundary file and nothing else: no registry, no token, no network. Nothing else changes: an estate that wired `cli.Run` gets two new command names and no other difference.

### Changed

- **`just prove-rename` runs the Pulumi-tier rename proof.** The proof in `pkg/engine/rename_plan_test.go` (a real `pulumi preview` against a fake GitHub, with the shipped `staterename.Rekey`) stays local-only: CI has no `pulumi` CLI. The recipe runs it and fails when the CLI is missing or any test skipped, instead of passing a skipped proof. `docs/safety.md` says so. No library, registry or command changes.

## v0.24.0 — 2026-11-06

### Added

- **`registry.Compose`: a company's rows inside an org the provider manages, under a ceiling the provider sets.** `Compose(provider, fragments...)` reads the provider's `github.yaml` like `Load` and lays one `Fragment` per org over it: teams, repositories, Actions variables, named tag rulesets, waivers, and the org singletons (`settings`, `default_access`, `team_defaults`) the provider has left unset. An org opts in with a `fragment_ceiling:` (the presets, access bundles and bypass Apps a fragment may name, a required `max_team_permission`, `public_repos`, and `reserved:` repository, team and variable names); an org without one accepts no fragment. A fragment may not carry `engine_credentials`, `owners`, `runner_groups`, `security_configurations`, `default_security_configuration` or `company`. A repository, team, variable or tag ruleset the provider declares or reserves, a value outside the ceiling, a public repository without `public_repos`, a team parent outside the fragment, a second fragment for an org, and a fragment for an unknown org or one with no ceiling are all refused, every violation at once with its key path (`org "acme": fragment owner "globex": repos.gadget: provider-owned (reserved); ...`), and a refusal returns no config. Names are compared without regard to case, as GitHub does, so `Infra` collides with the provider's `infra`, and two rows of one kind that differ only by case are refused. `Repo`, `Team` and org-variable rows gain a read-only `Owner` (empty for the provider's own rows); resolved output, resource names and URNs are unchanged. `Config.Boundary(org)` exports the ceiling and the reserved names as JSON (names only, no values), `registry.ValidateFragment(boundary, fragment)` is the check `Compose` runs so a company validates first in the same words, and `registry.ParseFragment` reads a fragment file in the registry's strict YAML. Default off: `Load` is unchanged, `Compose` without fragments returns what `Load` returns, and moving rows from the provider's file into a fragment resolves to the same output.

## v0.23.0 — 2026-11-06

### Added

- **`pkg/staterename`: the state re-key for a renamed repository, as a library function.** `staterename.Rekey(state, org, cfg, from, to)` takes the output of `pulumi stack export` (or its `deployment` object) and returns the state with the row's resources under the new name: URNs, every reference to them (dependencies, property dependencies, parent, deletedWith, aliases, provider), ids, import ids, and the name as a whole token in inputs and outputs. Free text (a description, a topic, a homepage, a ref pattern) is left alone. The row's resources are derived from the registry row with the engine's naming, so it refuses a state with a resource missing, a resource the row does not declare, or the target name already present, and it names every problem at once. Running it twice changes nothing, and swapping the names is the rollback. `staterename.ResourceNames` exposes the derivation. Until now the re-key existed only inside a test file that needs the `pulumi` CLI and skips in CI; the proof in `pkg/engine/rename_plan_test.go` now runs the shipped function, and a CI-run test compares the names it derives with the ones the engine declares. Nothing else changes: no existing registry, state or plan is affected.

- **`state rename-repo <old> <new>`: the operator command for a repository rename.** `cli.Run` gains `state rename-repo`, which exports the stack that `Config.Stack` selects, re-keys it with `staterename.Rekey` and prints every resource that moves and how many references follow. It is a dry run; `--apply` first saves the state it read to a new file (`--backup-dir`, default a private directory under the user cache directory, never the working directory, which may be a checkout; mode 0600; a directory inside a git work tree is used with a warning), then imports the re-keyed one. A second `--apply` finds nothing to do; swapping the names (with the registry reverted) rolls back. An estate that wired `cli.Run` gets the command without a change; one with no `Config.Stack` gets the same clear error `preflight` gives. Nothing else changes.

### Changed

- **`preflight` refuses a rename-shaped plan, team grants included.** A plan that creates the resources of a declared repository row (`repo-`, `actions-`, `workflow-perms-`, `protection-`, `ruleset-<repo>-<name>`, `grant-<team>-<repo>`) and deletes the same kind of resource of a repository the registry no longer declares is a renamed row whose state was not re-keyed. It is refused, naming each pair and pointing to `state rename-repo <old> <new>`. The other guards did not cover it when it was made of team grants (neither irreplaceable nor guarded), and a grant delete can strip a team's access. **Adoption:** a plan that really removes one repository and adds another in the same run is refused the same way; pass `preflight --allow-recreate <repository>` (repeatable; `preflight.Opts.AllowRecreate` in the library; either name of the pair matches). Nothing else in the plan or the state changes. A consumer taking this release is therefore not a zero-diff bump for its pipeline: run `preflight` once on each stack before relying on it, and expect a refusal only where a plan really pairs a removed repository with an added one. `state rename-repo`, named in the refusal, ships in the same release.

## v0.22.1 — 2026-11-06

### Changed

- `github.com/klauspost/compress` v1.20.3, which fixes GO-2026-6865 (a panic decoding two-block frames).

## v0.22.0 — 2026-11-05

### Added

- **`require_code_owner_review` on branch rulesets.** A `branch_rulesets` row can now require an approval from a code owner (the repository's CODEOWNERS file), rendered as `require_code_owner_review` on the ruleset's `pull_request` rule. Until now code-owner review existed only as classic protection's `protection.require_code_owner_reviews`, which `review` zeroes and which cannot name an App bypass. Combined with `bypass_apps` and no `bypass_org_admins`, it is a gate organization admins cannot step over while an App still writes the branch by direct push. The loader refuses it on a row with no pull-request rule (no `required_approvals` and no `require_pull_request`), where it would be dropped silently. `github-drift` compares the live flag in both directions, as it does for `dismiss_stale_reviews_on_push`. Unset renders exactly the inputs it always did, so no existing registry plans a diff.

## v0.21.0 — 2026-11-04

### Added

- **Plain rules, `no_bypass` and pull-request settings on branch rulesets.** A `branch_rulesets` row can now say a ruleset nobody bypasses, and render the rules that need no actor: `block_deletion` (the `deletion` rule), `block_force_push` (`non_fast_forward`), `require_pull_request` (the `pull_request` rule with no approvals, which `required_approvals: 0` never emitted), `allowed_merge_methods` (any of `merge`, `squash`, `rebase`, a setting of the pull_request rule) and `strict_checks` (`strict_required_status_checks_policy` on the required checks). `no_bypass: true` is the explicit form of "no bypass actors": a row that names no bypass and no `no_bypass` is still refused, and `no_bypass` beside a `bypass_*` field is refused too. It is the shape for a non-default branch, which classic protection cannot carry, such as a release line (`pattern: refs/heads/<branch>`). The loader also refuses `allowed_merge_methods` without a pull-request rule, an unknown method, and `strict_checks` without `required_checks`. Every field is opt-in and rendered only when set, so existing rows render the same inputs and plan no diff. Like every branch ruleset the resource is create-only, with no check-then-import: a ruleset already live under that name is adopted once, by hand, with `pulumi import`.

## v0.20.0 — 2026-11-03

### Added

- **`bypass_teams` on branch rulesets.** A `branch_rulesets` row takes org team slugs whose members may merge a pull request past the ruleset (its approvals and its checks) without being organization admins: a standing function that owns the repository, such as SRE. A team renders as a `Team` bypass actor in mode `pull_request`, not `always`, so it bypasses through a pull request only and a direct push to the branch stays refused for it; the org-admin and App actors keep `always`. A team counts as the ruleset's required bypass. The loader refuses a slug that is not in the org's `teams`, and `github-drift` compares the declared teams with the live actors the way it does for tag rulesets. A row that does not set the field renders the same inputs as before, so no existing registry plans a diff.

## v0.19.0 — 2026-10-29

### Changed

- **`review: none` accepts a hand-written approval ruleset that names `bypass_apps`.** Until now the loader refused any `branch_rulesets` row with `required_approvals > 0` beside any `review` value. It still refuses one beside `review: required`, which renders that gate itself. Under `review: none` it is now accepted when the row names at least one bypass App, and refused without one, because then `review: required` says the same thing. The shape is for a default branch that an App writes by direct push (a Kargo promotion App): such writes have no pull request to approve, and the `required` gate has no App bypass. No rendering changes, so registries that loaded before plan no diff.

## v0.18.0 — 2026-10-28

### Added

- **`pkg/cli`: the operator command line, as a package an estate wires instead of copies.** `cli.Run(ctx, cli.Config{...}, args)` provides `drift` (every read-only comparison of the registry against live GitHub, in a fixed order, one line per finding, a summary line when clean, non-zero on any drift), `entitlements apply` (declared Actions variables first, then selected-repo scopes; the order is load-bearing, see the doc comment) and `preflight` (selects the structure stack and hands it to `pkg/preflight`). Particulars are `Config` inputs: `Registry` (an `fs.FS` holding `github.yaml`), `DefaultOrg`, `TeamFillable` (which teams a roster refills), `Stack` (how the org's already-initialised stack is selected; nil disables `preflight` with a clear error), and `Extra` commands that receive the org and the loaded registry. Standard-library `flag`, like `cmd/github-structure`; `--org` goes before the command. Exit codes: 0 success, 1 failure or drift, 2 usage. No new dependency.

## v0.17.0 — 2026-10-27

### Added

- **`review_dismiss_stale`: the `review: required` gate can dismiss approvals on push.** A repository row (or a profile, row wins) takes an optional `review_dismiss_stale: true`, rendered as the `pr-approval` ruleset's `dismiss_stale_reviews_on_push`; an explicit `false` on a row opts out of a profile's `true`. Hand-written `branch_rulesets` entries take the same setting as `dismiss_stale_reviews_on_push: true`. Unset renders exactly the inputs it always did, so no existing repository plans a diff. The loader refuses it without `review: required` (nothing carries it), in `overrides:`, and on an archived repository. It is a separate key from `protection.dismiss_stale_reviews` on purpose: that one belongs to classic protection's approval block, which `review` zeroes, so it is ignored wherever a gate is set and reusing it would silently switch dismissal on for any registry that already carries it there. `github-drift` now compares the live rule's dismissal flag in both directions, so a hand-enabled dismissal the registry does not declare is reported, and a deploy that would remove it is no surprise.

## v0.16.4 — 2026-10-26

- Dependency updates.

## v0.16.3 — 2026-10-21

- Dependency updates.

## v0.16.2 — 2026-10-19

- Dependency updates.

## v0.16.1 — 2026-10-16

### Fixed

- **The preflight refuses planned repository ruleset deletes, like branch protection.** Archiving a repository plans a delete of its `ruleset-<repo>-<name>` rulesets; against the archived repository it answers 403 and wedges the stack. The message points at the same remedy: drop the entries from state first.

## v0.16.0 — 2026-10-15

### Added

- **Code security configuration attachments, reconciled over REST.** Repository rows take an optional `security_configuration:` and an org takes an optional `default_security_configuration:`, each naming a key of the org's `security_configurations:` inventory (the loader refuses a name the inventory lacks). Neither is read by the Pulumi engine: the provider has no resource for them, and an enforced configuration refuses per-repository writes, so a Pulumi resource could be created but never deleted. New package `pkg/seccfg` provides `Plan(ctx, client, org, desired)` and `Apply(ctx, client, plan)` (the plan type is `ChangeSet`): names are resolved to ids, current attachments compared, and `Apply` makes one `attach` call per target configuration. It **never detaches**; repositories not in the desired set are reported as unmanaged, and an unknown configuration or repository is a plan error before any write. `Org.SecurityConfigurationAssignments()` turns a registry org into the desired map (archived repositories take only an explicit value).
- **`github-structure security-configurations plan|apply`** (`cmd/github-structure`), reading `--registry <github.yaml>` or `--desired <file>`, token from `GH_TOKEN`/`GITHUB_TOKEN`. `plan` is read-only; `apply` refuses without `--confirm`. No adoption step: unset behaves exactly as before.

## v0.15.0 — 2026-10-06

### Added

- **`engine.LoadCredentials`: read an org's engine App credentials from the place its registry row names.** An `openbao` credential is one pushed KV secret (`engine.KV`, opened by the estate's `CredentialSources.OpenKV`), an `ssm_prefix` credential is three mirrored parameters (`CredentialSources.ReadParameter`). Exactly the registry's one source is used and a missing or half-written secret stops the run, naming the org, the place and the property. `engine.CredentialsFromKV` is the pure mapping. Moved out of an estate's deploy glue; the estate supplies only how to reach each store and the three property names.

## v0.14.1 — 2026-10-05

- Dependency updates.

## v0.14.0 — 2026-10-05

### Added

- **`merge_queue:` on a branch ruleset.** Adds the "require merge queue"
  rule (`merge_method`, `grouping_strategy`, `max_entries_to_build`,
  `max_entries_to_merge`, `min_entries_to_merge`,
  `min_entries_to_merge_wait_minutes`, `check_response_timeout_minutes`;
  all optional, GitHub's defaults except `merge_method`, which defaults
  to SQUASH). A ruleset may now carry only the queue. Bypass actors still
  skip it. Required status checks still apply to the merge group, so the
  repository's workflows need a `merge_group:` trigger.

- Repository rows take an optional `workflow_only_tags:` list of relative tag patterns (`deploy/pulumi/v*`). It renders one tag ruleset, `workflow-only-tags` (creation, update, deletion), whose only bypass actor is the built-in GitHub Actions integration (pinned App id 15368), so only the repository's own release workflow can write those tags. **The workflow must create them with `GITHUB_TOKEN`**: an App token or a personal access token is refused. The ruleset is exempt from the bypass-team requirement (its bypass is the workflow). The loader refuses empty lists, duplicates, patterns that could match a root release tag (`v*`, `*`), overlap with the repository's `tag_rulesets`, and a `tag_rulesets` row named `workflow-only-tags`. The engine declares the ruleset and the drift check expects its bypass set to be exactly the integration. Unset behaves exactly as before.

## v0.13.1 — 2026-10-05

- Dependency updates.

## v0.13.0 — 2026-10-03

### Added

- Repository rows take an optional `homepage:` (an absolute `https://` URL), written to the repository's homepage. It is a row field like `description`, not a preset or override field. Unset behaves exactly as before: nothing is declared. The resolved state carries `Homepage` only when set.

## v0.12.2

- Leak hygiene: the preflight test fixtures and Go tests use neutral Pulumi project, team and repository names.
- README gains `Status`, `Consumers` and `Neighbours` and links the policy component contract; `renovate.json` extends the shared preset; ci-workflows pins moved to v3.13.1.
- The entries below accumulated under an `Unreleased` heading and shipped across v0.11.0 to v0.12.1; they are filed here so every tag has a heading.

### Added

- **Said once: named tag rulesets, waivers by reason, team defaults.**
  Three more places where an estate wrote one decision many times.

  - `tag_rulesets:` at the **org** level is a map of ruleset bodies
    keyed by display name; a row's `tag_rulesets:` list may name one
    instead of carrying a body (`tag_rulesets: [release-tags]`). A row
    may not write a body under a name the org defines. The key is the
    name, on purpose: the engine keys the live ruleset on repo + name,
    so this is a reference, never a rename.
  - `checks_waived:` at the **org** level maps a reason to the
    repositories it covers. Same fact as the row field, landed on each
    row at load; a repository named twice (row and list, or two
    reasons) is refused.
  - `team_defaults:` on an org fills `privacy` and `notifications` where
    a team row leaves them unsaid.

  All three resolve at load into the rows they replace: `Org.Repos[…]`,
  `Org.Teams[…]` and `Org.ChecksWaived()` read exactly as before, and an
  estate that adopts them produces a byte-identical resolved state.
  Nothing to do on upgrade; nothing changes for a file that uses none of
  them.

  One behavioural note for Go callers: a `TagRuleset` decoded from YAML
  now goes through `UnmarshalYAML` (a bare string is a reference), and
  `Validate()` on a hand-built `Config` refuses an unresolved reference —
  `Load` is what resolves them.

### Changed

- Documentation only: `docs/doctrine.md` described the model two
  releases ago — "a profile must set every field" and an approval gate
  spelled as a `required_approvals: 0` override, both retired by 0.9.0
  and 0.10.0. It now describes presets as diffs and `review:`, and says
  each thing in one place: the *why* in doctrine, the schema in
  registry, the guards and their incidents in safety.

## v0.10.0 — 2026-09-21

### Added

- **A preset is a diff against GitHub's defaults.** A preset used to have
  to state all 33 settings fields; it now states only what differs from
  what GitHub creates a repository with. `private` goes from 33 lines to
  about ten, and reads as what is true of the estate rather than as a
  transcription.

  The property the old rule protected is kept, and by the same means:
  resolution is base → preset → overrides, so every field is still set
  and still applied, and nothing is left unmanaged. The base is a
  CONSTANT in the library, not a live lookup — if GitHub changes a
  default, nothing an estate applies moves.

  Existing presets are unaffected: a complete preset resolves exactly as
  before. Nothing to do on upgrade.

- **`default_access` on an organization.** The access bundles every
  repository in that org gets unless its row decides for itself. For an
  estate that grants the same teams nearly everywhere, this is one
  decision instead of one copy per row.

  Silence inherits; an explicit `access: []` on a row opts out. Applied
  at load, so resolution, entitlements and drift see one effective row,
  and the resolved state still shows every grant per repository. A
  `default_access` naming an undeclared bundle fails the load even if no
  row inherits it today.

## v0.9.0 — 2026-09-21

### Changed

- **BREAKING (registry schema).** The `apps:` block is gone, and
  `app_prefix:` with it. A ruleset's `bypass_apps` still takes App
  names — now the App's **slug**, resolved against the Apps INSTALLED
  on the organization (`GET /orgs/{org}/installations`) when the engine
  deploys, instead of against a row in this file.

  Why: the block's one load-bearing job was turning a name into a
  database id, and the id is GitHub's fact about an App, not the
  registry's. Held in a file it was hand-copied, unreadable at the
  point of use, and stale the moment an App was recreated. The rest of
  the block was inventory: an App's existence, its key, its
  installation and its permissions belong to whoever holds that key,
  and a second description of them here could only disagree.

  Migrating: delete `apps:` and `app_prefix:` from every org. Leave
  every `bypass_apps:` list exactly as it is — the names already match
  the App slugs, and nothing a ruleset renders changes. A file that
  still carries either key **fails to load**, naming the org: a retired
  block that loaded silently would read as "still managed here".

  The engine App needs `organization_administration: read` on any
  organization whose rulesets name a bypass App. It is asked for
  nowhere else — an estate whose rules name none never needs it.

  Go callers: `Org.BypassAppIDs` becomes
  `registry.InstalledApps.BypassAppIDs` (`InstalledApps` is
  `map[slug]id`). `app.InstalledAppIDs(ctx, client, org)` reads that
  map as the App; `CheckBypassSurfaces` reads it through `gh` for
  itself. Removed: `registry.App`, `Org.Apps`, `Org.AppPrefix`,
  `Org.SortedApps`, `Org.OwnedApps`, `Config.AppPrefixFor`,
  `registry.InstallAll`/`InstallSelected`, and `app.CheckApps` (App
  rows to compare against no longer exist — the other drift checks are
  unchanged).

- **BREAKING (registry schema).** `bypass_apps`, on both
  `tag_rulesets` and `branch_rulesets`, now takes GitHub App **names**
  — keys of the same organization's `apps` map — instead of App
  database ids. The loader reads each id back out of the App's own row,
  with no API call, so what the engine renders is unchanged for every
  ruleset whose named App is the one the id pointed at.

  Why: an App's database id is a fact the registry already states once,
  on the App's row. Repeated inside a ruleset it was hand-looked-up,
  unreadable at the point of use, and stale the moment an App was
  recreated — and a stale bypass actor announces itself only by
  refusing a release act.

  Migrating: replace each id with the name of the `apps` row that
  carries it, and add a row for any App that has none (an App held
  outside this registry belongs in an `external: true` row — it is
  inventory either way). Ids are not accepted during a transition: a
  field that takes both keeps the habit alive. A numeric entry is
  rejected with a message saying so.

  Go callers: see the entry above — the resolver moved from
  `Org.BypassAppIDs` to `registry.InstalledApps.BypassAppIDs` in the
  same release, and `apps` rows are no longer where a name resolves.

### Added

- A bypass App name that does not resolve is refused, never dropped.
  The spelling half runs at **load**: an all-digits name is rejected as
  the field's old id spelling. The existence half runs at **deploy**,
  where live GitHub can answer it — a name with no installation on the
  organization stops the deploy and names the App. Neither was
  expressible before, and their absence is what let a bypass list drift
  out of date in silence: the gate stays, the actor goes, and nothing
  says so until the release act it permits is refused.
