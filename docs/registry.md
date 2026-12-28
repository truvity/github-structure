# The registry file, field by field

`registry.Load(fsys)` reads `github.yaml` from the root of the given
`fs.FS` (an `embed.FS` in the consuming estate) and rejects unknown keys
— a typo is an error, never a silently-ignored setting.

```yaml
profiles:            # shared, top-level — the whole point
  <profile-name>:    # e.g. public, private
    review: none|required   # the default branch's REVIEW gate, for every
                            # repo on this preset (see below). The one
                            # optional field: omit it where the class's
                            # gate is still hand-spelled in `protection`.
    visibility: public|private
    has_issues: …    # ONLY WHAT DIFFERS from GitHub's own new-repository
                     # defaults — a preset is a diff (see below)
    actions: {allowed_actions: …, default_workflow_permissions: …, …}
    protection:
      enabled: true|false          # false = NO rule at all (a different
                                   # state from an empty rule)
      required_checks: [check]     # non-strict recommended: strict
                                   # serialises merges for no safety gain
      enforce_admins: …
      required_approvals: 0|N      # 0 = no review block AT ALL (GitHub
                                   # distinguishes it from "zero approvals")
      …
    teams:           # DIRECT team→repo grants only; effective/inherited
      <team>: pull|triage|push|maintain|admin   # access is NOT declared

orgs:
  <login>:
    default_access: [bundle, …]   # bundles every repo here gets unless
                                  # its row decides for itself; `access: []`
                                  # on a row opts out
    engine_credentials:           # where YOUR estate keeps the engine
      ssm_prefix: …               # App's credentials for THIS org —
                                  # exactly one source. Either an
                                  # SSM-shaped prefix (one parameter per
                                  # field)…
      openbao:                    # …or one OpenBAO/Vault KV v2 secret
        namespace: …              # (optional; empty = root)
        mount: kv                 # the KV v2 mount
        path: …                   # the secret, with no `data/` segment
                                  # The property/parameter NAMES inside
                                  # are your estate's convention; the
                                  # library declares the place only.
    settings: {…}                 # org-level toggles
    owners: [login, …]            # asserted (promote-only) + drift-checked
    team_defaults:                # what a team row inherits for the
      privacy: closed             # fields it leaves unsaid; a row that
      notifications: enabled      # writes the field keeps what it wrote
    teams:
      <slug>: {privacy: …, parent: …}   # existence/nesting — NEVER members
    tag_rulesets:                 # NAMED bodies, written once, that a
      <name>:                     # row references by name below
        {pattern: refs/tags/…, bypass_teams: […], bypass_apps: […]}
                                  # also rules: […] and no_bypass: true,
                                  # see "A tag ruleset's rules" below
    branch_rulesets:              # NAMED branch rulesets, written once; a
      <name>:                     # row references one by name below. The
        {pattern: ~DEFAULT_BRANCH, …}  # body is a row's, minus `name`
    gates:                        # what the library's gate shapes
      sre_team: <team slug>       # (config-repo, gitops, product) are
      devops_team: <team slug>    # parameterised by: teams and one App,
      release_team: <team slug>   # by slug, never an id
      writeback_app: <App slug>
      automation_app: <App slug>  # optional; gitops also renders master-update
    checks_waived:                # waivers grouped by REASON: the text
      <reason>: [<name>, …]       # once, the repositories as a list
    repos:
      <name>:                     # letters, digits, . _ -; may start with
                                  # ONE dot (`.github`), never `.` or `..`
        profile: <profile-name>
        review: none|required     # this repo's gate, overriding its
                                  # preset's. No reason: required — which
                                  # repos need a reviewed merge is a fact
                                  # about them, not a settings deviation.
        review_bypass_teams: [<team>]  # optional; org teams that merge past
                                  # the review: required gate through a pull
                                  # request (bypass mode pull_request). Also
                                  # allowed on a profile; the row wins, []
                                  # opts out. Refused without review: required.
        review_bypass_apps: [<app>]  # optional; App slugs that merge past
                                  # the review: required gate through a pull
                                  # request (bypass mode pull_request, not
                                  # always). Also allowed on a profile; the
                                  # row wins, [] opts out. Refused without
                                  # review: required.
        review_dismiss_stale: true  # optional; the review: required gate
                                  # dismisses an approval when commits are
                                  # pushed. Also allowed on a profile; the
                                  # row wins, false opts out. Refused
                                  # without review: required.
        description: …            # optional; written to GitHub
        homepage: https://…       # optional; absolute https URL, written
                                  # to GitHub. Unset = empty, as before
        security_configuration: <name>  # optional; a key of the org's
                                  # security_configurations. Not an engine
                                  # input: reconciled by `github-structure
                                  # security-configurations` (see README).
                                  # The org's
                                  # default_security_configuration fills it
        immutable_releases: true  # optional; true|false. Unset = not
                                  # managed (never read or written). Not an
                                  # engine input: `immutable-releases
                                  # plan|apply` and `drift` (see below)
        secret_scanning: true     # optional; true|false. Unset = not
        secret_scanning_push_protection: true
                                  # managed, nothing sent (see below)
        archived: true            # read-only rows: repo + nothing else
        checks_waived: >-         # free text, MUST carry its exit
          New repo, no CI yet. Exit: delete when ci.yaml reports
          `check` on PRs and master.
        overrides:                # sparse; each block carries reason:
          reason: …               # the decision that made it deliberate
          protection: {…}
        tag_rulesets:             # bypass_teams reference declared teams
          - <name>                # …the org's named ruleset of that name
          - {name: …, pattern: refs/tags/…, bypass_teams: […],
             bypass_apps: […],     # …or a one-off body. App SLUGS, live
             exclude: [refs/tags/…],  # optional: refs the pattern matches but the ruleset leaves out
             rules: [creation],    # optional: any of creation, update, deletion; default all three
             no_bypass: true}      # optional: no bypass actor at all (instead of bypass_teams)
        workflow_only_tags:       # tags only the repo's own release
          - deploy/pulumi/v*      # workflow may write (see below)
        branch_rulesets:          # one-off bodies, the NAME of an org ruleset,
          - config-repo           # or a built-in gate shape (see below)
          - {name: …, pattern: ~DEFAULT_BRANCH, …}
        variables:                # the repo's own Actions variables:
          RELEASE_ROLE_ARN: arn:...:role/<name>       # NAME: plain value (see below)
        environments:             # deployment environments (see below)
          production:
            branches: [main]
            tags: ["v*"]
            reviewer_teams: [team-release]
            prevent_self_review: true
    runner_groups:                # the org's Actions runner groups (see below)
      stable:
        visibility: all           # all | selected | private
      stable-pilot:
        visibility: selected
        repos: [widget]           # in-scope rows; only with visibility: selected
```

Sharp edges the schema enforces (each learned, not designed):

- A waiver on a no-checks profile is rejected — it has no cause.
- A waiver on an archived repository is rejected — no branch, no effect.
- `required_approvals: 0` renders NO review block: sending a zero-count
  block would turn reviews ON.
- Protection `enabled: false` creates no resource — deliberately
  distinct from an empty rule.
- Team grants list only DIRECT grants. GitHub's per-repo team listing
  reports EFFECTIVE access including inheritance; declaring those
  would CREATE direct grants that did not exist.
- Fields GitHub owns in a given org state (e.g. `allow_forking` where
  the org forbids private forking) are excluded from writes —
  `repoIgnoredFields` in pkg/engine records each, with tests naming why.

## A preset is a diff against GitHub's defaults

A preset states what is true of YOUR estate. Anything it does not
mention is GitHub's own answer for a new repository — private, `main`,
all three merge buttons, no auto-merge, read-only workflow token, no
branch protection rule.

```yaml
presets:
  private:                       # ~10 lines, not 33
    default_branch: master
    allow_merge_commit: false
    allow_auto_merge: true
    delete_branch_on_merge: true
    has_wiki: false
    actions: {default_workflow_permissions: write}
    protection: {enabled: true, required_checks: [check], enforce_admins: true}
```

**Every field is still applied.** Resolution is base → preset →
overrides, and the resolved state sets all 33 — so nothing is left
unmanaged, which is the property the old "state every field" rule
existed to protect. What changed is only which of them a human writes
down.

**The base is a constant, not a lookup.** It is what GitHub creates a
repository with, asserted in the library rather than fetched. If GitHub
changes a default tomorrow, nothing your estate applies moves: the
engine still sets every field from the resolved state, and the resolved
state still comes from the table. Being wrong about an entry therefore
costs a preset that reads as if it inherits one thing while inheriting
another — visible in the resolved state — not a live setting that
silently drifts.

**One level only.** Base → preset. A preset cannot extend another
preset: a chain is a thing you have to unwind in your head to know what
a repository gets, and eleven presets taught that lesson once already.

## Built-in presets: `private` and `public`

The library ships the two presets every estate wrote the same way, so an
estate need not write them at all. A registry that omits `presets:`, or
omits one of the two names, gets the built-in:

```yaml
presets:
  private:                         # a repository of closed code
    review: none
    default_branch: master
    allow_merge_commit: false      # squash and rebase stay on
    allow_auto_merge: true
    delete_branch_on_merge: true
    has_issues: false
    has_wiki: false
    has_projects: false
    has_downloads: false
    actions: {default_workflow_permissions: write, can_approve_pull_request_reviews: true}
    protection: {enabled: true, required_checks: [check], enforce_admins: false}
  public:                          # as private, minus what only closed code needs
    review: none
    visibility: public
    default_branch: master
    allow_merge_commit: false
    allow_squash_merge: false      # rebase is the one merge button
    allow_auto_merge: true
    delete_branch_on_merge: true
    has_projects: false
    has_downloads: false
    allow_forking: true
    actions: {default_workflow_permissions: write, can_approve_pull_request_reviews: true}
    protection: {enabled: true, required_checks: [check], enforce_admins: false}
```

(Those are the built-ins' content, shown as a registry would spell it. You
do not write them, and the second block does not state `has_issues` or
`has_wiki`: `public` leaves GitHub's answer, on.)

- **A declaration keeps its own, whole.** A registry that declares a preset
  under one of these names uses what it declared and nothing of the
  built-in: no field is merged in, so what it leaves unsaid is GitHub's
  default, as for any preset. A preset never extends another.
- **An exact copy is refused**, as a copy of an org tag ruleset is: the load
  error says the preset is a copy of the built-in and to delete it. "Copy" is
  judged on the meaning, over GitHub's defaults, so a copy that also spells
  a field GitHub already defaults to (`allow_forking: false`) is still one;
  a preset that differs in any one value (`enforce_admins: true`, another
  required check) is a deviation, and stays.
- The resolved state of an estate that drops its copies is byte-identical;
  `derive_preset: public` and a fragment ceiling's `presets: [private]`
  find the built-ins as they find declared ones.

## Written once at the org, landed on the rows at load

Things an estate would otherwise write per row are written once at
the org. Each resolves **at load** into exactly the rows it replaces, so
resolution, entitlements, drift and preflight see one effective row —
the structs they always saw — and an estate that adopts any of them
changes nothing it applies. The resolved state before and after is the
proof, and it still shows every grant, waiver and ruleset per repository.

**`default_access`** is the grant nearly every repository gets:

```yaml
orgs:
  example:
    default_access: [platform]
    repos:
      ordinary: {preset: private}                  # inherits [platform]
      special:  {preset: private, access: [other]} # its own bundles
      alone:    {preset: private, access: []}      # opts out, deliberately
```

Silence inherits; an **explicit empty list** opts out. The asymmetry is
the feature — a row that means "no grants" has to say so, so it reads as
a decision rather than a forgotten key.

**A named tag ruleset** is a body under the org's `tag_rulesets:`, keyed
by the ruleset's display name; a row's `tag_rulesets:` list then names
it. The key *is* the name: a row referencing `release-tags` renders a
ruleset called `release-tags`, which matters because the engine keys the
live resource on repo + name, so renaming is a replacement with an
unprotected window. A row may still write a one-off body — even under a
name the org defines, when its rule deliberately differs, since a forced
rename would replace the live ruleset. What it may not write is a COPY:
a body identical to the org's under the same name is refused, with the
reference as the fix.

```yaml
orgs:
  example:
    tag_rulesets:
      release-tags:
        pattern: refs/tags/v*
        bypass_teams: [role-release]
        bypass_apps: [ci-automation]
    repos:
      library:  {preset: public, tag_rulesets: [release-tags]}
      another:  {preset: public, tag_rulesets: [release-tags]}
      oddity:                                     # a one-off stays inline
        preset: public
        tag_rulesets:
          - {name: project-tags, pattern: "refs/tags/*/v*", bypass_teams: [role-release]}
```

A tag ruleset's optional `exclude:` lists ref patterns the ruleset leaves
out although its `pattern` matches them, rendered as the ruleset's
`ref_name.exclude`. Each starts with `refs/tags/`; one that equals the
pattern or repeats is refused. `pattern: refs/tags/v*` with
`exclude: [refs/tags/v*-*]` gates stable tags only, and a second ruleset
with `pattern: refs/tags/v*-rc.*` can gate release candidates, leaving
other pre-release (test) tags to anyone with push access. Without the
key the exclude list is empty, as it always was. A changed exclude
updates the same ruleset in place (rulesets are keyed on repository and
name), so the tags are never ungated during a deploy. `drift` compares
bypass actors and the restricted acts (see below); a hand change to a
ruleset's patterns shows in the engine's refresh preview, as before.

**A tag ruleset's rules** are the acts it restricts. By default a ruleset
restricts all three (`creation`, `update`, `deletion`) of the tags its
pattern matches, to its bypass actors. `rules:` narrows that to any
non-empty subset, written in any order, so two common shapes can be
declared instead of kept by hand:

```yaml
    tag_rulesets:
      - name: v2-tags-create          # who may CREATE a release tag
        pattern: refs/tags/v2.*
        rules: [creation]
        bypass_teams: [release-team]
      - name: v2-tags-immutable       # a tag nobody can move or delete
        pattern: refs/tags/v2.*
        rules: [update, deletion]
        no_bypass: true
```

- An act the ruleset does not name is not restricted by it: with
  `rules: [creation]`, anyone with push access may still move or delete a
  matching tag, unless another ruleset restricts that.
- A row without `rules:` renders exactly what it always did, so no existing
  ruleset changes. An empty list, an unknown act or a repeated one is a
  load error. `rules:` is part of a ruleset's body: an org-level named
  ruleset carries it to every row that references it, and a row whose body
  differs from the org's only in `rules:` is a one-off, not a copy.
- `no_bypass: true` declares that nobody bypasses the ruleset: no team, no
  App, no organization admin. It is the same word and meaning as on a
  branch ruleset, and it is refused beside `bypass_teams`, `bypass_apps` or
  `bypass_org_admins`. Without it a ruleset still needs at least one bypass
  team, as before: a ruleset nobody can step over is more often a forgotten
  field than a decision. `no_bypass` with `creation` among the rules (or
  with no `rules:`, which means all three) freezes the namespace: nobody
  can create a matching tag at all. That is allowed, because it is the
  statement the field makes.
- The drift check compares the acts the live ruleset restricts with the
  declared ones (only the three above), as it compares the bypass actors,
  so a rule removed or added by hand is reported.
- **Adopting a ruleset that was made by hand** stays a one-off
  `pulumi import` (the engine never check-then-imports a ruleset; see
  [docs/safety.md](safety.md)). Import it under the engine's resource name
  `ruleset-<repository>-<ruleset name>` with the id `<repository>:<ruleset
  id>` (`github:index/repositoryRuleset:RepositoryRuleset`), then run the
  preview: it should show no change once the row matches the live ruleset.

**Immutable releases** are a row's `immutable_releases: true | false`, the
repository's setting that makes a published release's tag and assets
unchangeable. It is not a Pulumi resource: the provider has none, so it is
reconciled over REST by `pkg/app` (`GET`, `PUT` and `DELETE
/repos/{owner}/{repo}/immutable-releases`), the same way the org variables
are.

- **Unset means not managed.** A row without the field is never read,
  compared or written, whatever GitHub says. `false` is a decision and is
  applied, which is why the field is a pointer in the schema.
- `immutable-releases plan` previews: one `repo <name>: immutable_releases:
  <live> -> <declared>` line per repository that differs, nothing written.
  `immutable-releases apply` plans again and writes only those, `PUT` for
  on and `DELETE` for off; a second run writes nothing.
- `drift` reports the same difference as `repo <name>: immutable_releases:
  registry="true" live="false"`. A repository GitHub answers 404 for
  (missing, or a token without admin read) is printed as not visible, not
  counted as drift; a missing repository is already reported by the
  repo-settings check.
- An organization that enforces the setting on makes a declared `false`
  impossible: the plan marks the line blocked and `apply` refuses the whole
  plan before writing.
- Refused at load on an archived repository, which GitHub does not write.
- It needs administration rights on the repositories. The engine's App is
  not asked for them: the reconciler runs on the operator's own `gh`
  credentials, like the entitlement reconciler.

**Secret scanning** is two row fields, `secret_scanning: true | false` and
`secret_scanning_push_protection: true | false`: the repository's
`security_and_analysis` settings of the same names (`enabled` /
`disabled`), written by the engine on the repository resource. **Once a row
states one of them, the engine ignores changes to the repository's other
`securityAndAnalysis` blocks:** without that, a block GitHub reads back and
the row does not state plans an update on every run.

- A row from a fragment may set `true` only; `false` belongs in the main
  registry file.
- **Unset means not managed.** A row with neither field declares no
  `securityAndAnalysis` property, and GitHub's values stay. A row with one
  field declares that block only. Removing a field stops managing the
  setting and does not change it.
- They are row fields only, not preset or override fields. Both are refused
  on an archived repository, and `secret_scanning_push_protection: true`
  with `secret_scanning: false` is refused. (GitHub's documentation does not
  state that dependency in those words; the library refuses the
  contradiction.)
- `drift` does not compare them. The organization's
  `..._for_new_repositories` settings are separate and unchanged.
- Changing them needs admin rights on the repository, or the organization's
  owner or security manager role
  ([REST: update a repository](https://docs.github.com/en/rest/repos/repos#update-a-repository)).
- **Public repositories** have secret scanning for free. **Private and
  internal** repositories need GitHub Secret Protection, sold to GitHub Team
  and Enterprise Cloud organizations, for both secret scanning and push
  protection
  ([about secret scanning](https://docs.github.com/en/code-security/secret-scanning/introduction/about-secret-scanning),
  [about push protection](https://docs.github.com/en/code-security/concepts/secret-security/about-push-protection)).
  The library does not check the licence. **Not verified:** what the API
  answers when `enabled` is written without it, and whether a repository
  being created is left behind by that failure. Declare these fields on a
  private repository only where the product is enabled.
- Do not state them for a repository attached to an **enforced** code
  security configuration that covers them: GitHub refuses per-repository
  writes to such settings (see the README).
- **On a repository that already exists,** declare what is live. A row that
  states values GitHub already holds, one field or both, plans nothing
  (checked with a preview against the real provider and a stand-in for
  GitHub, on a repository already in state; adoption by import was not
  checked).

**Moving from a transformation.** If a Pulumi transformation sets
`SecurityAndAnalysis` today, add the two fields to the row with the same
values and remove the transformation in the same change. When the
transformation set exactly these two blocks, the preview shows no change
(checked as above). The row cannot express the provider's other blocks
(advanced security, code security, AI detection, non-provider patterns). A
transformation that sets those must keep doing so **without** the row
fields, because of the rule above.

**Workflow-only tags** are a row's `workflow_only_tags:` — relative tag
names (`deploy/pulumi/v*`, rendered as `refs/tags/deploy/pulumi/v*`) that
only the repository's own release workflow may create, update or delete.
It renders ONE tag ruleset named `workflow-only-tags` (creation, update
and deletion, active) whose only bypass actor is the built-in GitHub
Actions integration (`Integration`, App id 15368, `bypass_mode: always`).
No team, no organization admin.

```yaml
      service:
        preset: public
        workflow_only_tags: [deploy/pulumi/v*, sdk/v*]
```

- **The workflow must tag with `GITHUB_TOKEN`.** That token is the
  integration's identity. A token minted for another App, or a personal
  access token, is refused by this ruleset — by design.
- The id is a pinned constant (`registry.GitHubActionsAppID`), not a
  `bypass_apps` slug: that field resolves against the org's
  installations, and the built-in integration is not one. Numeric ids
  stay refused in `bypass_apps`.
- The ruleset is exempt from the at-least-one-bypass-team rule that
  `tag_rulesets` rows answer to. That rule exists so a ruleset is never
  one nobody can bypass; the release workflow can always bypass this
  one, and a team here would be a hole in the very thing it is for.
- Refused at load: an empty list; duplicates; a pattern that could match
  a root release tag (`v*`, `*`, `**`, `v1.*`, …), so a manual signed
  `v1.2.3` tag stays possible; a pattern that overlaps the include
  pattern of any of the repository's `tag_rulesets` (root `v*` rulesets
  keep their own team-bypass shape); a `tag_rulesets` row named
  `workflow-only-tags`; any of it on an archived repository. Patterns
  take literal text, `?`, `*` (not across `/`) and `**`.
- The drift check expects the ruleset to exist and its bypass set to be
  exactly the integration.

**Environments** are a row's `environments:`, a map from the name a
workflow writes after `environment:` to what gates a job that names it:

```yaml
      service:
        preset: private
        environments:
          dev: {}                       # any ref may deploy, nobody reviews
          stage: {branches: [main], tags: ["v*"]}
          production:
            branches: [main]
            tags: ["v*"]
            reviewer_teams: [team-release]   # org team slugs, at most six
            prevent_self_review: true
```

- `branches` and `tags` are the deployment policy: patterns relative to
  `refs/heads/` and `refs/tags/` (`main`, `release/*`, `v*`; no `refs/`
  prefix). Both empty means any ref may deploy. Each pattern renders one
  `RepositoryEnvironmentDeploymentPolicy`; the environment then allows
  custom policies only.
- `reviewer_teams` are team slugs of the org, each resolved to its numeric
  id, who must approve a job before it runs (one of them is enough).
  Reviewers need at least read access to the repository.
  `prevent_self_review` stops the person who triggered a job from approving
  it and needs a reviewer to mean anything.
- The name is exact: letters, digits, `.`, `-`, `_`. A cloud trust can pin
  it, so no space, slash or wildcard is allowed. Patterns of `*` or `**`
  are refused: they allow every ref, which is the same as no policy.
- **Import, never recreate.** An environment that is live is imported
  (`repo:environment`), a live policy of the same kind and pattern is
  imported (`repo:environment:id`); anything else is created. Reading them
  needs the engine App's repository permission **Environments: read and
  write**; without it the run stops and says so, and a repository that
  declares no environments never asks.
- **Retained on delete.** Dropping an environment or a pattern from the row
  stops the engine managing it and deletes nothing: deleting an
  environment deletes its secrets and variables with it, which this stack
  never held. An environment the row does not name is left alone (the
  engine adds and adopts, it does not enumerate), so retiring one is a
  manual deletion after its last workflow has moved.
- Not compared by the drift check: a policy added or an environment edited
  by hand shows up in the next preview, not in `drift`.
- Refused at load: a name that is not exact; an empty, duplicate,
  whitespace or `refs/`-qualified pattern; a reviewer team the org does not
  have, listed twice, or more than six; `prevent_self_review` without a
  reviewer; any of it on an archived repository.

**Waivers by reason** are the org's `checks_waived:` — a map from the
reason to the repositories it covers. It is the same fact as the row's
`checks_waived:`, landed on each row at load, so `Org.ChecksWaived()`,
the preflight's stale-waiver guard and the archived-repository refusal
keep working unchanged. A repository is waived once: named on its row
*and* here, or under two reasons, is refused. A row keeps its own
`checks_waived:` for a reason that is its alone.

```yaml
orgs:
  example:
    checks_waived:
      "no workflow here reports `check` yet": [alpha, beta, gamma]
      "the workflows here deploy; none reports `check`": [delta]
```

**Variables** are a row's `variables:`, a map from the name of an Actions
variable of the repository to its plain value:

```yaml
      landing:
        preset: private
        variables:
          RELEASE_ROLE_ARN: arn:<partition>:iam::<account>:role/release-landing
          DEPLOY_REGION: eu-central-1
```

The engine renders one `github.ActionsVariable` per entry, so a new
repository needs no `gh variable set`. The organization's variables are a
different thing (`settings.actions.variables`, above).

- **Import, never recreate.** A variable that is live (set by hand, or by an
  earlier run) is imported (`repo:NAME`); anything else is created. Without
  the import the create fails with a conflict. A changed value is an
  in-place update. Reading the live variables needs the engine App's
  repository permission **Variables: read and write**; without it the run
  stops and says so, and a repository that declares no variables never asks.
- **Dropping a variable from the row deletes it** (unlike an environment,
  which is retained: a variable holds nothing but the value the row still
  has). A variable the row does not name is left alone: the engine adds and
  adopts, it does not enumerate.
- **Names** are letters, digits and underscore, not starting with a digit
  and not `GITHUB_`; GitHub keeps them in upper case, so the engine declares
  them so, and two names that differ only by case are refused. A value is
  not empty and at most 48 KB.
- **Plain, not secret.** A variable is clear text for everyone who can read
  the repository, and the registry is a file in git. A name containing
  `SECRET`, `TOKEN`, `PASSWORD` or `KEY` (any case) is refused, because it
  promises a secret. The one exception is a value that is an ARN
  (`arn:...`): an ARN names a thing and does not open it, so
  `RELEASE_ROLE_ARN` or `AWS_KMS_KEY_ARN` may hold one. The rule is blunt on
  purpose; a value that really is a secret belongs in a secret, which this
  registry does not manage.
- The state re-key moves the resources with a renamed repository. The drift
  check does not compare variables: one changed by hand shows up in the next
  preview, not in `drift`.
- Refused at load: a name or value that breaks the rules above; any
  variable on an archived repository.

**Team defaults** fill `privacy` and `notifications` where a team's row
leaves them unsaid; a row that writes the field keeps what it wrote.
Applied before validation, so an inherited `secret` on a nested team is
refused exactly as a written one would be.

**A named branch ruleset** is a body under the org's `branch_rulesets:`,
keyed by the ruleset's display name, that a row's `branch_rulesets:` list
names, exactly as for a tag ruleset (the key is the name; a one-off body
under the same name stays allowed when it differs; a body that is an exact
copy is refused, with the reference as the fix). The body is a row's body
without `name`, held to the same rules whether or not any row references it.
The same name twice in one repository is refused, as the engine keys a live
ruleset on repository and name.

```yaml
orgs:
  example:
    branch_rulesets:
      default-branch:
        pattern: ~DEFAULT_BRANCH
        required_approvals: 1
        dismiss_stale_reviews_on_push: true
        bypass_teams: [role-sre]
    repos:
      one:   {preset: private, branch_rulesets: [default-branch]}
      other: {preset: private, branch_rulesets: [default-branch]}
```

**Gate shapes** are bodies the library ships, referenced the same way and
parameterised by the org alone. The parameters are `orgs.<org>.gates:`, team
slugs and one App slug (never an id: the App resolves from the live
installations at deploy, as every bypass App does):

```yaml
orgs:
  example:
    gates:
      sre_team: role-sre            # the team that merges through a pull request
      devops_team: role-devops
      release_team: role-release    # may be the same slug as sre_team
      writeback_app: example-writeback   # the App that direct-pushes a delivery repo
      automation_app: example-automation # optional: the App that merges its promotion PRs
    repos:
      infra:    {preset: private, branch_rulesets: [config-repo]}
      delivery: {preset: private, branch_rulesets: [gitops]}
      service:  {preset: private, branch_rulesets: [product]}
```

| shape | renders | needs |
| -- | -- | -- |
| `config-repo` | `default-branch`: `~DEFAULT_BRANCH`, one approval, code owner's review, stale approvals dismissed, deletion and force push blocked, `bypass_teams: [sre_team]`. `master-update`: `restrict_updates`, `bypass_teams: [devops_team, sre_team]`, `bypass_org_admins`. | `sre_team`, `devops_team` |
| `gitops` | `master-check`: one approval and the `check` context, `bypass_apps: [writeback_app]`, `bypass_org_admins`, `bypass_teams: [sre_team]`. `owner-approval`: one code owner's approval, stale approvals dismissed, `bypass_apps: [writeback_app]`, `bypass_teams: [sre_team]`, no org-admin bypass. With `gates.automation_app` set, also `master-update`: `restrict_updates`, `bypass_apps: [writeback_app, automation_app]`, `bypass_teams: [devops_team, sre_team]`, `bypass_org_admins`. | `sre_team`, `writeback_app`; with `automation_app` also `devops_team` |
| `product` | the `review: required` gate with a bypass team: sets the row's `review: required` and `review_bypass_teams: [release_team]`, which renders `pr-approval` (see below). The row needs no `review:` line. | `release_team` |

- **The rendered names are the live names**, on purpose: `default-branch`,
  `master-update`, `master-check`, `owner-approval`, `pr-approval`. The
  engine keys a ruleset on repository + name, so adopting a shape UPDATES
  the live ruleset; a different name would replace it, with a window in
  which the branch has no gate at all.
- **A parameter that is missing is a load error** naming the shape and the
  key (`gate shape "gitops" needs orgs.example.gates.writeback_app`), and a
  `gates:` team the org does not have, or an App written as an id, is
  refused whether or not a row uses it. A shape name is reserved: an org
  ruleset under `config-repo`, `gitops` or `product` is refused.
- **`gates.automation_app` is optional, and decides whether `gitops`
  renders `master-update`.** Unset, `gitops` renders its two rulesets only
  (a repository that wants no update restriction). Set, a third follows,
  named `master-update` as live: only devops, SRE, org admins and the two
  Apps update the branch, the write-back App keeping its direct pin commits
  and the automation App merging the promotion pull requests (an auto-merge
  never applies a bypass, so that App must be one). The two Apps must differ.
  `config-repo` also renders a `master-update` (Apps-less), so a row cannot
  reference both when `automation_app` is set: the same name twice is
  refused.
- **A shape lands next to one-offs, in the order written.** A row body
  that is an exact copy of what a shape renders under its name is refused,
  as a copy of an org ruleset is; one that differs (a `default-branch`
  without the deletion and force-push rules) is a one-off and stays until
  its estate adopts the shape.
- **Adopting `config-repo` adds two rules where a row lacks them.** Its
  `default-branch` blocks deletion and force push; a row that wrote the same
  ruleset without `block_deletion` and `block_force_push` gains both on the
  first apply (an update of the live ruleset, never a replacement).
- `product` is refused beside `review: none`, beside `review_bypass_teams`
  (the shape names the team) and on an archived row.
- A fragment's row may reference an org ruleset or a shape like it may an
  org tag ruleset; the Apps and teams they name are the provider's choice,
  not held to the fragment's ceiling.

## Runner groups — which repositories a group's runners take jobs from

```yaml
runner_groups:
  stable:                       # every private repository of the org
    visibility: all
  stable-pilot:                 # named repositories only
    visibility: selected
    repos: [dms, docs]
  release:                      # optional: named workflows only
    visibility: selected
    repos: [widget]
    restricted_to_workflows: true
    selected_workflows:
      - acme/widget/.github/workflows/release.yaml@refs/heads/master
```

The engine renders one `github.ActionsRunnerGroup` per entry, so a runner
group is code and changing one needs no `gh api -X PATCH`.

- **Import, never recreate.** A group that is live (made by hand, or by an
  earlier run) is imported by its numeric id; anything else is created. A
  changed setting is an in-place update. Reading the live groups needs the
  engine App's organization permission **Self-hosted runners
  (`organization_self_hosted_runners`): read and write**; without it the run
  stops and says so, and an org that declares no group never asks.
- **`repos`** are in-scope rows, rendered as the ids of the repositories the
  same run declares, so a repository created in a run is in its group in
  that run. `allows_public_repositories` defaults to `false`.
- **Retained on delete.** Dropping a row stops managing the group and leaves
  it on GitHub: deleting a group moves its runners to the Default group,
  where they take jobs from every repository. An organization owner deletes
  a group on purpose. A group the registry does not name is left alone.
- **The Default group** is GitHub's own (made with the organization, never
  deleted or renamed) and is refused as a row, in any case.
- **Workflows.** `restricted_to_workflows: true` needs `selected_workflows`,
  and `selected_workflows` needs the restriction (GitHub ignores the list
  without it). The list renders in the row's order.
- Refused at load: an unknown visibility; `repos` on a visibility other
  than `selected`; a repository that is not an in-scope row, or listed
  twice. Not allowed in a fragment: groups are the organization's.

## `review` — one field decides how a pull request becomes a merge

| `review` | what the engine renders | how automation merges |
| -- | -- | -- |
| `none` | classic protection: the resolved `required_checks`, **no** approval block | GitHub's own auto-merge, on green |
| `required` | a `pr-approval` ruleset on `~DEFAULT_BRANCH`: one approving review, organization admins bypass | an App with `pull_requests: write` approves, then auto-merge on green |

One approving review counts whether it comes from a person or from a
GitHub App: GitHub folds an App's review into `reviewDecision` the same
way. That is why `required` needs no `bypass_apps` — automation that
used to step OVER the gate now satisfies it, and the approval is a
review anyone can read instead of an exemption nobody sees. An App that
must still merge its own pull request past the gate is named in
`review_bypass_apps`, which bypasses through a pull request only.

`required` is a ruleset rather than classic protection for one reason:
only a ruleset carries the organization-admin bypass. Classic protection
either exempts admins from everything (`enforce_admins: false`) or from
nothing.

Where the checks live: classic protection, unless the repo has no
classic rule at all (`protection.enabled: false`), in which case the
rendered ruleset carries them. Exactly one resource enforces a context —
two would be two rules to keep in step, and a ruleset check is
bypassable where a classic one is not.

Sharp edges, all enforced by the loader:

- The field has ONE spelling per repo. `review` next to a non-zero
  `required_approvals`, next to `pull_request_bypassers`, or next to a
  hand-written approval ruleset is rejected — including the case where
  the value comes from the preset and the number from an override, which
  would otherwise drop an approval requirement silently.
- The one exception: under `review: none`, a hand-written
  `branch_rulesets` row may require approvals when it says something the
  `required` gate has no spelling for, by naming at least one of
  `bypass_apps`, `bypass_teams` or `require_code_owner_review`:
  - `bypass_apps` is the shape for a default branch that an App writes
    by direct push (gitops' Kargo promotion App): there is no pull
    request to approve, and the `required` gate carries no App bypass.
  - `bypass_teams` is a team, instead of the organization admins, that
    merges its own pull requests past the gate (bypass mode
    `pull_request`; a direct push stays refused for it).
  - `require_code_owner_review: true` adds the CODEOWNERS approval,
    which the `required` gate does not carry.

  A row that names none of the three must say `review: required`
  instead. A full default-branch gate with no App, for example:

  ```yaml
  review: none
  branch_rulesets:
    - name: default-branch
      pattern: ~DEFAULT_BRANCH
      required_approvals: 1
      dismiss_stale_reviews_on_push: true
      require_code_owner_review: true
      block_deletion: true
      block_force_push: true
      bypass_teams: [maintainers]
  ```
- It lives on the repository ROW, never in `overrides:`.
- `review_bypass_teams: [team]` (row, or profile with the row winning; `[]`
  opts a row out of a profile's) lets the named org teams merge a pull
  request past the `review: required` gate without being organization
  admins: a standing function (release, SRE) that merges a reviewed
  repository's pull requests itself. The teams ride the `pr-approval`
  ruleset in bypass mode `pull_request`, as a branch ruleset's
  `bypass_teams` do: the bypass is the merge of a pull request anyone can
  read, and a direct push to the branch stays refused for the team. The
  organization-admin bypass stays. A team the org does not declare, one
  listed twice, a value without `review: required`, in `overrides:` or on
  an archived repository is a load error; `github-drift` compares the
  actors as for any ruleset. The `product` gate shape sets it from
  `gates.release_team`.
- `review_bypass_apps: [app]` (row, or profile with the row winning; `[]`
  opts a row out of a profile's) is `review_bypass_teams` for Apps: the
  named Apps may merge a pull request past the `review: required` gate
  without being organization admins, for an automation (a release bot)
  that merges its own reviewed-gate pull requests. The Apps ride the
  `pr-approval` ruleset as Integration actors in bypass mode
  `pull_request`, **not `always`**: the App's bypass is the merge of a pull
  request anyone can read, and a direct push to the branch stays refused
  for it. This differs from a branch ruleset's `bypass_apps`, which stay
  `always` (a promotion App's direct commits depend on it) and are
  unchanged. Actors render in the order organization admins, `bypass_apps`
  (`always`), `review_bypass_apps` (`pull_request`), teams. The values are
  App **slugs**, resolved against the Apps INSTALLED on the organization at
  deploy exactly as `bypass_apps` are: an all-digits name is a load error,
  and a name with no live installation stops the deploy, naming the App.
  Naming one makes the engine read the installations (the
  `organization_administration: read` permission `bypass_apps` asks for).
  An App listed twice, a value without `review: required`, in `overrides:`
  or on an archived repository is a load error; `github-drift` compares the
  actors as for any ruleset. A row that says nothing renders the gate as it
  always did.
- `review_dismiss_stale: true` (row, or profile with the row winning)
  adds `dismiss_stale_reviews_on_push` to the rendered ruleset: pushing
  new commits to a pull request dismisses its approvals. Unset renders
  nothing extra. It is its own key rather than
  `protection.dismiss_stale_reviews`, which is classic protection's
  approval block — the very block `review` zeroes — so reusing it would
  turn dismissal on for any registry that carries it there today. The
  loader refuses it without `review: required`, in `overrides:` and on
  an archived repository, and `github-drift` compares the live flag both
  ways. A hand-written `branch_rulesets` row takes the same setting as
  `dismiss_stale_reviews_on_push: true`.
- It is rejected on an archived repository: no branch, no pull requests.
- The rendered ruleset is named `pr-approval`, which is what hand-written
  approval rulesets were already called — so adopting the field UPDATES
  the live ruleset instead of replacing it. A ruleset replacement has a
  window with no gate at all.
- A repo whose rendered rule requires a context nothing has ever
  produced is refused by `preflight` (`checkUnreportedChecks`), with
  `checks_waived:` as the written escape. The opposite direction —
  a waiver whose context now reports — was already refused.

## Bypass semantics — pick the mechanism by what must stay automatic

Three ways to let an actor through a gate, and they are NOT
interchangeable (each learned on 2026-08-26):

- **Classic `pull_request_bypassers`** exempts the actor's PRs from the
  review requirement entirely — the ONLY shape **auto-merge** can ride:
  an armed PR completes on green checks alone. A ruleset bypass never
  does this.
- **Ruleset bypass actors** (`bypass_apps`, `bypass_org_admins`,
  `bypass_teams`) permit
  a *deliberate, audit-visible act* — the "bypass rules" button, or a
  bot pushing a tag. Right for release acts; wrong for anything that
  must complete unattended on a PR.

  `bypass_apps` takes App **slugs**, resolved against the Apps INSTALLED
  on the organization (`GET /orgs/{org}/installations`) at deploy. The
  database id is GitHub's fact about an App: written into a file it is
  hand-copied, unreadable, and stale the moment the App is recreated —
  stale silently, which is the failure mode that matters. Two refusals
  keep it honest: an all-digits name is a LOAD error (the field's old
  spelling), and a name with no live installation stops the DEPLOY,
  naming the App. Never an actor that quietly goes missing — a dropped
  bypass says nothing until the act it permits is refused. Resolution is
  org-scoped because the installation list is: an App installed on a
  sibling organization does not resolve here.

  The reading costs the engine App `organization_administration: read`,
  and it is asked for only where some ruleset names a bypass App.

  A branch ruleset also takes `bypass_teams`: org team slugs whose
  members merge a pull request past the ruleset (its approvals and its
  checks) without being organization admins, for a standing function
  that owns the repository. Teams render in bypass mode `pull_request`,
  not `always`: the bypass is the merge of a pull request anyone can
  read, and a direct push to the branch stays refused for the team. A
  slug the org does not declare is a LOAD error.
  A branch ruleset can also be declared with NO bypass, deliberately:
  `no_bypass: true`. That is the shape for a branch classic protection
  cannot carry (it covers the default branch only), such as a release
  line, and it is refused beside any `bypass_*` field. A row that names
  neither is still an error — a forgotten bypass is more often a mistake
  than a decision. Beside it, a branch ruleset takes the rules that need
  no actor, each rendered only when set: `block_deletion` (the `deletion`
  rule), `block_force_push` (`non_fast_forward`), `require_pull_request`
  (the `pull_request` rule with no approvals — `required_approvals: 0`
  alone never emits it, so a checks-only ruleset can still be
  direct-pushed), `allowed_merge_methods` (`merge`, `squash`, `rebase`;
  needs the pull-request rule) and `strict_checks` (the branch must be up
  to date before a pull request merges; needs `required_checks`).
  `require_code_owner_review: true` requires an approval from a code
  owner (the repository's CODEOWNERS file) for the paths a pull request
  changes. It is a setting of the pull-request rule too, so it needs
  `required_approvals` or `require_pull_request`, and like every rule of
  a ruleset its bypass actors skip it: a code-owner gate meant to bind
  organization admins names an App bypass and no `bypass_org_admins`.
  Classic protection's `protection.require_code_owner_reviews` is a
  different key on the other mechanism, and `review` zeroes it.
  `restrict_updates: true` adds the `update` rule: only the ruleset's
  bypass actors may update the branch, so only they can merge into it or
  push to it. Everyone else can still push other branches, open pull
  requests against it and approve them, but not merge them. It is the
  shape for "engineers propose, devops and SRE merge" on a company's
  nexus or gitops. The bypass modes make it work: `bypass_teams` bypass in
  `pull_request` mode, so a team's members merge through a pull request
  and still cannot push the branch directly; `bypass_apps` bypass
  `always`, so a promotion App (Kargo's write-back) keeps its direct
  commits; `bypass_org_admins` bypass `always`. It needs a bypass, so it is
  refused beside `no_bypass`. `update_allows_fetch_and_merge: true` sets
  the rule's parameter of that name (a fork's "Sync fork" may still update
  the branch) and is refused without `restrict_updates`.
- **`enforce_admins: false`** is the blunt escape hatch: admins ignore
  the whole classic rule set. Prefer the two above.

Provider spellings that cost a failed apply each:

- `pull_request_bypassers` entries are **actor refs**: `/login` for a
  user, `org/team-slug` for a team. A bare login fails GraphQL node
  resolution at apply time.
- Ruleset App actors use the App's **database id** (the number in the
  App settings URL), not the node id.
- `OrganizationAdmin` ruleset actors must be declared with
  `actor_id: 0` — GitHub ignores the documented `1` on write and
  returns 0 on read, so any other spelling is a perpetual diff.

## Organization Actions variables and secrets

Both are declared under `settings.actions`, and the split between them
is one of custody:

- a **variable**'s value is not a secret — runner labels, bucket names,
  in-cluster URLs — so the registry holds it and
  `ReconcileOrgVariables` writes it. Name, value, visibility and
  membership are all owned here;
- a **secret** is declared by NAME, visibility and scope only. Its value
  is never read, written or known by this code: a registry that could
  write one would first need somewhere to read it from, which is a key
  custody problem it should not create. Put the source in a comment
  beside the row, so the inventory says who to ask.

Neither is a Pulumi resource. The structure engine authenticates as the
structure App, and GitHub gates the org variables API behind the
separate `organization_actions_variables` permission — which an App
cannot be granted through any API, only a console edit plus an
installation approval. Giving the engine the value while this
reconciler keeps the membership would also put two writers with two
identities on one object. `pkg/app/entitlements.go` carries the whole
argument.

### Entitlement scopes — derived, never hand-kept

A `selected`-visibility org variable or secret carries a `scope`: a
profile-wide rule plus explicit additions, resolved to the repo list at
apply time.

```yaml
settings:
  actions:
    variables:
      RENOVATE_CLIENT_ID:
        value: "123456"
        visibility: selected
        scope:
          derive_preset: public    # every non-archived repo on the `public` preset
          repos: [workstation]     # explicit additions beyond the rule
    secrets:
      RENOVATE_APP_PRIVATE_KEY:    # names + scope only — values NEVER live here
        visibility: selected
        scope:
          derive_preset: public
```

A secret may also say `adopt: overwrite`:

```yaml
    secrets:
      RENOVATE_APP_PRIVATE_KEY:
        adopt: overwrite           # the only value; leave the key out for none
```

The field is for the sluis org-settings controller, which a vendor's
org-settings renderer feeds from this registry ([sluis ADR
0082](https://github.com/truvity/sluis/blob/master/docs/decisions/0082-the-github-controller-adopts-an-organisation-setting-it-did-not-create-on-a-match.md)).
This library reads, writes and deletes no secret, so for it the field only
loads and is checked: any value but `overwrite` is refused at load.

- Without it, a secret GitHub already holds that the controller did not write
  stays *held*: its value cannot be read, so a match cannot be shown.
- With it, the controller's next `enforce` pass writes the declared value
  over GitHub's and records the name. Its `report` pass says `would adopt:
  overwrite` first, so read the report before moving the organisation to
  `enforce`.
- It is one-shot. Once the controller has the name on record the field does
  nothing, and the controller's report flags it as stale: take it out then.
- **Dropping an adopted secret from the registry deletes it on GitHub**,
  under the controller's removal rules (including its `removal held` guard
  on a mass removal). Adoption is the one way the controller's reach over
  what it may delete grows; keep a secret the organisation still needs.
- Secrets only. An org variable or a security configuration GitHub already
  holds is adopted by the controller when its value (or settings) match
  exactly, with no field here; one that differs is held until GitHub or
  the registry is made to match.

Why derived: a hand-kept list is the entitlement dead zone. Workflows on
unentitled repos "skip cleanly" — renovate silently never ran on seven
repos (found twice: two repos 2026-08-25, seven more
2026-08-27) and nothing noticed, because a missing entitlement looks
exactly like a quiet day. Under a derived rule, new repos matching the
profile are entitled at birth by the next reconcile, and every hand
mutation surfaces as drift.

The mechanics live in `pkg/app`: `ReconcileOrgVariables` (create or
correct a variable's value and visibility, sending the resolved
membership with it so a PATCH is never a partial write),
`ReconcileEntitlementScopes` (idempotent set-semantics PUTs — GitHub's
selected-repositories endpoint replaces the whole list, so there is no
delete window) and, for drift, `CheckOrgVariables` plus
`CheckEntitlementScopes`.

Three refusals are deliberate:

- nothing here DELETES a variable or a secret. A live one that no row
  declares is reported by `CheckOrgVariables` and a human decides —
  removing something every CI job reads must not be reachable from an
  editing slip;
- creating a `selected` variable with no declared scope is an error, not
  an empty list. A variable nobody may read makes its workflows *skip*,
  which reads as a quiet day;
- a declared subject that is not live is a FINDING, not a failed run.
  Returning it as an error ended the drift run at its first stale row
  and hid every finding behind it.

Known third surface NOT yet covered: GitHub **App installation**
repository lists. The API to read or edit another App's installation
membership requires credentials this tooling deliberately does not hold
(org-owner UI, or user-to-server grants beyond the CLI token) — the
renovate App's own selected list was the third layer of the same dead
zone. Until that grows an API story, App installs stay a checklist item
in the estate's safety runbook.

## Layering a company's rows over the provider's registry

The provider's `github.yaml` stays the file `registry.Load` reads, and
nothing below changes how it loads. When a company has to own rows inside
an org the provider manages, each side keeps one writer per row:
`registry.Compose(provider fs.FS, fragments ...Fragment)` lays one
fragment per org over the provider's file, and the merged result goes
through the same validation as a `Load`. Without fragments the result is
exactly what `Load` returns.

**The ceiling.** An org opts in with a `fragment_ceiling:` beside its other
keys. An org without one accepts no fragment.

```yaml
orgs:
  acme:
    fragment_ceiling:
      presets: [private]          # the profiles a fragment's rows may name
      access: [devs]              # the access bundles they may name
      bypass_apps: [release-bot]  # the Apps their rulesets may bypass
      max_team_permission: push   # the strongest grant to a team (required)
      public_repos: false         # whether a row may be public (default false)
      reserved:                   # names kept even where nothing is declared yet
        repos: [infra]
        teams: [platform]
        variables: [RUNNER_LABELS]
```

**What a fragment may carry.** `default_access`, `settings`,
`team_defaults`, `tag_rulesets`, `checks_waived`, `teams`, `repos` and
`variables` (merged into the org's `settings.actions.variables`). The org
singletons (`settings`, `default_access`, `team_defaults`) only where the
provider has not set them. It may not carry `engine_credentials`,
`owners`, `runner_groups`, `security_configurations`,
`default_security_configuration` or `company`; each is refused by name. A
fragment file is the same strict YAML with an `org:` key
(`registry.ParseFragment(owner, data)`). Its repository rows may set
`secret_scanning` and `secret_scanning_push_protection` to `true` only.

**What is refused.** A repository, team, variable or named tag ruleset
the provider declares or reserves, compared without regard to case as
GitHub does (`Infra` is the provider's `infra`), and two rows of one kind
in the merged result that differ only by case; a preset, access bundle or bypass App
outside the ceiling; a team permission above the maximum; a public
repository where `public_repos` is false (through the preset or through an
override); a team parent that is not a team of the fragment (a parent
passes access down, and across owners that would lend it); a waiver for a
repository the fragment does not own; a second fragment for the same org; a
fragment for an org the registry lacks or one with no ceiling. Every
violation is named with its key path, all at once:

```text
org "acme": fragment owner "globex": repos.gadget: provider-owned (reserved); repos.gadget.tag_rulesets[0].bypass_apps[0] "x" outside ceiling
```

A refusal returns no config, so a caller keeps its last good pin.

**Outside the ceiling: bypass teams and org-admin bypass.** The ceiling
bounds bypass Apps. A ruleset's `bypass_teams`, `bypass_org_admins` and
`protection.pull_request_bypassers` are not held to the fragment's own
teams (a `bypass_teams` entry only has to be a team of the merged org, as
in `Load`). They widen who may merge on the fragment's own repositories,
not on the provider's. A provider that wants
them limited to the fragment's own teams adds that to the ceiling.

**Who wrote a row.** `Repo`, `Team` and org-variable rows carry a
read-only `Owner`: empty for the provider's own rows, the fragment's owner
label for the rest. It changes nothing downstream: the resolved row, the
resource names and the URNs are the ones the same rows give written inline.

**Validating before the provider does.** `Config.Boundary(org)` exports
the ceiling and the reserved names (the explicit ones together with every
name the provider declares) as JSON. It carries names only: no credentials
path, no owner, no variable value. A company decodes it and runs
`registry.ValidateFragment(boundary, fragment)`, which is the check
`Compose` runs, so the refusal is the same words in both places.

**Doing it from a command line.** Neither side has to write Go for this.
The provider's tool (`cli.Run`) gains `boundary`, which prints an org's
boundary as JSON, to be published wherever the company's CI can read it:

```sh
githubctl --org acme boundary > boundary.json
```

A company's CI then holds its fragment file to that file with the
`github-structure` command, which needs no registry, no token and no
network:

```sh
github-structure validate-fragment --owner globex --boundary boundary.json github-fragment.yaml
```

It prints `org "acme": fragment owner "globex": ok` and exits 0, or names
every violation with its key path and exits 1, in the words `Compose` uses.
`--owner` is the label of whoever wrote the file (it is not a YAML key). The
boundary file is read strictly: a file that is not the output of `boundary`
is refused rather than half-read. Where the tool is configured with the
registry itself, `validate-fragment` without `--boundary` uses the
fragment's own org from it. The boundary is a snapshot: validate against the
current one, since a later `Compose` holds the fragment to the registry as
it is then.
