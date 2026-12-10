# The safety model — every guard, and the incident that earned it

This library's posture: **the engine must not be able to do the worst
thing by accident.** Pulumi will cheerfully plan a replace that destroys
state it does not know exists; GitHub will cheerfully accept it. The
guards below run as a preflight over `pulumi preview` and refuse the
plan before it reaches an apply. Each exists because something happened.

## Guard: no replaces of irreplaceable resources

Some resource types hold real state OUTSIDE the stack:

- **Teams.** Membership lives in whatever system fills teams — not in
  this stack. A replace deletes the team and creates a new one with the
  same slug; every diff afterwards reads clean while the members are
  simply gone.
- **Branch protections / rulesets.** A replace leaves a window with no
  protection at all, and the follow-up diff is clean.

The preflight scans the preview's operation list for replace-shaped ops
(`replace`, `create-replacement`, `delete-replaced`, …) on these types
and refuses the whole deploy.

*The incident:* on 2026-08-07 the source estate's engine emptied all 12
teams of one organization and broke CI org-wide for four days.
`protect: true` was set on every one of them and did not stop it —
Pulumi's protect stops DELETES, not REPLACES, and a replace is a delete
wearing a create's clothes. The preflight is the fix; protect stays as
defence-in-depth.

## Guard: stale waivers fail the deploy

`checks_waived:` says "this repo's CI hasn't landed yet". The preflight
probes the repository's default branch for check runs; once the waived
context actually reports, the waiver has outlived its cause and the
deploy refuses to run until the waiver is deleted. Exceptions may
exist; they may not be forgotten.

*Wrinkle that made this subtle:* a repository that does not exist yet
answers 404 to the probe. The first engine-created repository was
blocked by its own waiver — the guard read 404 as failure instead of
as "no commits, no checks". 404 is information.

## Guard: a required context nothing produces fails the deploy

The same probe, the other way round. A repository whose rendered rule
requires a context that has never reported on its default branch is a
merge gate no pull request can pass — and it reads as "CI has not run
yet" rather than as a failure, so nobody goes looking. Three repositories
sat unmergeable in exactly that way before the guard existed; the
`checks_waived:` escape was bought by the same afternoon.

So the preflight refuses a repo that requires a context nothing produces,
and `checks_waived:` — with its exit condition in writing — is the only
way past. ANY of the required contexts reporting clears the repo: the
question is whether the workflow exists, not whether it passed. A repo
that does not exist yet answers 404 and is skipped, for the reason above.

*Two windows, not one.* The default branch alone is not evidence: a CI
contract whose fan-in job runs on `pull_request` only reports nothing
under that name on master. Four repositories were in exactly that shape,
and a branch-only probe called every one of them broken — so the guard
falls back to the head of the most recently updated pull request into
the default branch, where a required context is actually satisfied (a
newer pull request into some other branch says nothing about this
branch's rule). A repository that has never had a pull request reports
nothing in either window, which is the honest answer.

*A tip still running its CI has not reported yet, which is not "never".*
Merging to a registered repository's default branch starts its CI, and
until the required context's check run exists the tip reports nothing
under that name. Read literally, the guard refused every deploy for as
long as that CI took, and told the operator to add a waiver for a
workflow that was already running. So when the tip has a check run that
is queued, waiting or in progress, the guard looks at the commit before
it (and further back while those are pending too, up to ten); the
nearest commit whose CI has finished is where the answer is. If that
yields nothing, the refusal says CI is still running and to run
preflight again when it has finished, and does not point at a waiver.
A tip whose runs have all finished is never looked behind, so a context
that has really never reported still refuses with the waiver message.

*And an empty repository answers 422, not 404.* "No commit found for SHA"
is the same class of answer — there is nothing there yet — but it is
spelled differently, and reading it as failure refused a whole
organization's preflight because one declared repository had never been
pushed to. Both sentinels are skipped, in both waiver guards.

## Guard: no unfillable team left required

A team whose membership source cannot fill it (no roster mapping, no
sync) but which holds grants is a standing outage waiting for its first
removal. The preflight refuses to leave such a team empty-but-granted.

## Guard: imported IDs must match

Every imported resource's ID is compared against state before an apply.
An ID mismatch means the state and the live object have diverged in a
way an apply would "fix" destructively.

## Import-first adoption — and the check-then-import trap

The engine ADOPTS what exists: when live state shows a resource, it is
imported rather than created, so the first preview over an existing
estate is a zero diff and nothing is ever recreated for being unknown.

One exception, learned the hard way: **branch protection is never
check-then-imported.** Import is safe only for a resource the stack has
never managed. Once the stack CREATES a rule, the next run finds it
live, flips to the import branch, and asks to import a resource already
in state without an import ID — which Pulumi satisfies by REPLACING it.
The delete half removes the branch's protection, and the following diff
reads clean. On 2026-07-29 two repositories in the source estate were
found with no protection at all while the stack reported no drift.

## Renaming a repository row is a state operation, not a registry edit

Every per-repository resource is named after the repository:
`repo-<name>`, `actions-<name>`, `workflow-perms-<name>`,
`protection-<name>`, `ruleset-<name>-<ruleset>` and
`grant-<team>-<name>`. The name is part of each URN, so renaming the row
and nothing else plans a create of every one of them under the new name
and a delete of every one under the old. The repository's delete is
refused only because it is protected. Its protection, rulesets and grants
are not protected.

The route that plans nothing is, in this order:

1. Rename the repository on GitHub (`gh repo rename`). The repository id,
   node id, history and rulesets stay.
2. Rename the row in the registry.
3. Re-key the state with `staterename.Rekey`, the one implementation of
   this step (`pkg/staterename`). It is a pure transform of the output of
   `pulumi stack export`. The operator command is `state rename-repo <old>
   <new>` in `pkg/cli` (a dry run that prints every move; `--apply` saves
   the state it read to a private file in `--backup-dir` (default: the user
   cache directory, under the tool's name, never the working directory, which
   may be a checkout; a directory inside a git work tree is used with a
   warning), then imports the
   new one through the stack `Config.Stack` selects). A consumer with its
   own pipeline can call `staterename.Rekey` directly. What it does: move every URN that carries the old name to the new
   name, including every reference to those URNs in other resources'
   `dependencies`, `propertyDependencies`, `parent` and `deletedWith`.
   Then move the name as a whole token (`<org>/<old>`, `<team-id>:<old>`,
   `.../<old>.git`) in the same resources' ids, import ids, inputs and
   outputs, and leave free text such as the description alone. Keep the
   resources in dependency order: each after everything it refers to.
   It derives the row's resources from the registry and refuses a state
   that does not match: a missing resource, one the row does not declare,
   or the target name already present. Running it twice changes nothing,
   and swapping the two names is the rollback.
4. `pulumi preview --refresh` must plan no create, delete, replace or
   update. Only then deploy.

Each of the four re-keyed parts is needed:

- **URNs.** Without them, the plan deletes and creates.
- **References.** A real state carries dependency edges: the Actions
  settings, workflow permissions and branch protection depend on the
  repository, and the grants and the rulesets' team bypass actors on the
  teams. A reference left on an old URN makes `pulumi stack import`
  refuse the state ("refers to missing resource"). Do not take its
  suggested `--force`: it imports the dangling edges.
- **Import ids.** Check-then-import declares the new name. An old import
  id makes it an import-replacement of the repository and of its team
  grants.
- **Outputs.** A grant's `repository` forces a new grant. A stale one
  replaces every grant, and the other settings update.

The ids are not visible to a preview without refresh. They matter for
every read and write afterwards, because a stale id resolves through
GitHub's redirect from the old name. That works only until a repository
with the old name exists again.

The preflight refuses the plan that skips step 3. When a created resource
belongs to a declared row and a deleted resource of the same kind (the same
type, ruleset name or team) belongs to a repository the registry no longer
declares, the plan is rename-shaped, and the refusal says to re-key the
state with `state rename-repo <old> <new>` instead. The check covers
resources the other guards do not: a team grant is neither irreplaceable
nor guarded, so a plan that deleted only grants passed, and a grant delete
can strip a team's access when GitHub redirects the old name to the renamed
repository. A repository removed in the same run that another is added
looks the same by name, so the refusal can be overridden per repository:
`preflight --allow-recreate <repository>`, repeatable, matching either name
of the pair. The scope is repositories; a team rename is not covered.

There is deliberately no `renamed_from` field that would alias the old
names. With this provider, aliases alone are not a rename:

- **Before the GitHub rename.** The repository, its Actions settings and
  its rulesets do update in place. But every team grant is replaced. The
  delete addresses the old name, and if GitHub redirects that to the
  renamed repository, the team is left with no access. The workflow
  permissions also drop out of state.
- **After the GitHub rename.** The import id mismatch replaces the
  repository.

`pkg/engine/rename_plan_test.go` demonstrates each of these statements
against the real Pulumi engine and the real provider. It runs
`pulumi preview` on a local backend, with the provider pointed at a fake
GitHub that accepts no write. Its seeded state carries the dependency edges the
engine records, and the test checks that an update writes back the same
edges. It needs the `pulumi` CLI on `PATH` and skips without it. CI has
no `pulumi` CLI, so CI does not enforce these statements: the proof is
local-only by decision, because a CI job would have to download the CLI and
the provider plugin on every run. Run `just prove-rename` when the engine,
the provider, `staterename.Rekey` or the test changes. The recipe fails if
there is no CLI or if any test skipped, where a bare `go test` reports a
pass for a skipped proof. Its re-key is the
shipped `staterename.Rekey`, so the proof is about the function operators
run. What CI does enforce is the pure tier: `pkg/staterename` re-keys a
golden state, round-trips it, and refuses each unsafe state, and a test in
`pkg/engine` declares a row under mocks and compares the resource names
with the ones the re-key derives.

## The create path is the untested path

Every resource in an adopted estate was imported, so the create branches
barely run. The source estate's log so far:

1. A new repo's own waiver blocked its creation (the 404-probe bug
   above).
2. The create half-failed on a field GitHub refuses for that org state
   (`allow_forking` on a private-forking-disabled org) and wedged the
   stack: the repo existed while its resource erred, so every later run
   re-planned the same doomed update. Fields GitHub owns in a given
   state are excluded from writes (`repoIgnoredFields`), with tests
   recording why each entry is there.
3. The Actions-settings resources took the repository as a plain string
   — no dependency edge — and raced their repository's creation;
   creating three repositories at once, one race was lost (PUT answered
   404 seconds after the create returned). Both now take the
   repository resource's own output, so the edge exists.

4. A saved plan (`preview --save-plan`, `up --plan`) refused to create
   `truvity/quota` (2026-12-10): the provider fills a create's schema
   defaults at apply and lists them under `__defaults`, which the plan had
   not recorded. The four merge-message inputs of a repository, and an
   environment's `canAdminsBypass`, are now declared by the engine and
   ignored once the resource exists (`repoCommitMessageDefaults`,
   INF-2412). Any new resource type needs the same check: a schema default
   that is not false, zero or empty must be declared.

Expect a fifth. When an apply half-fails: check whether the resource
exists live while erroring in state — that combination is a wedge, and
it needs the declaration fixed, not a retry.

## Drift checks: the questions a plan cannot answer

A Pulumi plan compares registry to state. Two failure modes live outside
that comparison, so `pkg/app` probes GitHub directly:

- **Undeclared active repositories.** A repo created in GitHub and never
  added to the registry is managed by nobody — and no count assertion
  can notice it, because the missing row was never counted. (How the
  source estate shipped a public repo that sat on the wrong auto-merge
  setting for days, with nothing red anywhere.)
- **Undeclared owners.** Owner is the widest grant GitHub has; the
  engine can only promote, so an owner added out-of-band is visible in
  no plan. The drift check reports them and a human decides.

## Operational rules that pair with the guards

- **Deploy only through a preflight-gated command** (make the preflight
  a hard dependency of your deploy recipe, so a refused plan never
  reaches Pulumi).
- **After any apply, validate with `pulumi preview --refresh`**: state
  is re-read from GitHub, and anything accidentally destroyed shows up
  as drift. Zero is the only acceptable answer.
- **If an apply half-fails, do not re-run and hope** (see above).
- **Never apply a refresh plan you have not read.** `up --refresh`
  reconciles state to live — including hand-added things the registry
  does not know. On 2026-08-26 an unread refresh plan would have
  removed a hand-added App bypass from a tag ruleset and silently
  broken a weekly auto-release. Read the diff; if it wants to remove
  something live, the fix is usually to DECLARE it, not to apply.
- **Interrupted runs leave a stale state lock.** Ctrl+C kills Pulumi
  before it releases the backend lock; every later command then fails
  with "the stack is currently locked". Recover with
  `pulumi cancel --stack <s> --yes` — run it from the Pulumi project
  directory, or it cannot even find its backend.
- **Out-of-band protection edits invalidate state node IDs.** Deleting
  and recreating a branch protection rule via the REST API gives it a
  new GraphQL node id; the next apply fails with "Could not resolve to
  a node…". Recover with a targeted
  `pulumi refresh --target <protection-urn>`; if the follow-up create
  then hits "Name already protected: <branch>", delete the live rule
  once and let the engine recreate it as declared.
- **Refresh passes take minutes, not seconds** — one GitHub API read
  per resource. A silent multi-minute `--refresh` is working, not hung;
  a frozen single connection beyond ~5 minutes is wedged and safe to
  SIGINT (which releases the lock cleanly).
- **A run stuck "queued" with zero jobs: check githubstatus BEFORE
  debugging your own YAML.** On 2026-08-26 a GitHub database-primary
  failure left every run estate-wide planned-but-unassigned for an
  hour — and an hour of workflow archaeology produced a confident,
  wrong "found it" (a cosmetic naming inconsistency) before the status
  page was consulted. The tell that it is them, not you: workflows you
  have not touched queue jobless too. Post-recovery, runs that were
  queued mid-outage may fail with "waiting for a runner" without ever
  running a step — re-dispatch those; they need no fix.
