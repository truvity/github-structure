// Package registry loads and validates the GitHub plane registry — one
// YAML file (github.yaml at the root of the fs.FS handed to Load)
// describing every org the structure engine owns: org settings, teams,
// repos (a settings profile plus per-repo overrides with reasons), and
// the Actions runner groups ARC registers scale sets against.
//
// The registry is DESIRED STATE for everything Pulumi can apply and
// INVENTORY for the few things it cannot. GitHub Apps are neither: an
// App's existence, its key and its installation belong to whoever holds
// that key, so the registry names an App where a rule references one
// (ruleset bypass actors) and resolves the name against the
// organization's LIVE installations at deploy — see InstalledApps.
//
// Company-agnosticism is the design constraint. Profiles are top-level
// and shared, so a second org is a new
// `orgs:` key referencing the same `public`/`private` profiles — never
// new code.
package registry

import (
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"regexp"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"
)

// Team permission levels, in ascending order of power. These are the
// values GitHub accepts for a team's permission on a repository.
const (
	PermPull     = "pull"
	PermTriage   = "triage"
	PermPush     = "push"
	PermMaintain = "maintain"
	PermAdmin    = "admin"
)

// Repository visibility values.
const (
	VisibilityPublic  = "public"
	VisibilityPrivate = "private"
)

// Review values — the default branch's REVIEW gate, the one field that
// decides how a pull request becomes a merge. Everything else about the
// gate (which contexts must pass) stays in `protection`.
const (
	// ReviewNone asks for no approving review: the default branch is
	// gated by its required checks alone, and an automated pull request
	// completes on green through GitHub's own auto-merge. The one
	// exception is a hand-written branch ruleset that requires approvals
	// AND says what the `required` gate cannot: bypass_apps (an App that
	// direct-pushes the default branch), bypass_teams (a team that merges
	// its own pull requests) or require_code_owner_review.
	ReviewNone = "none"
	// ReviewRequired asks for one approving review — from a human or
	// from an App with pull_requests: write, both of which GitHub counts
	// towards reviewDecision. It is rendered as a RULESET rather than
	// classic protection because only a ruleset can carry the
	// organization-admin bypass (see BranchRuleset.BypassOrgAdmins).
	ReviewRequired = "required"
	// ReviewRulesetName is the display name of the ruleset `required`
	// renders. It is the name the estate's hand-written approval
	// rulesets already carry, on purpose: the engine keys a ruleset
	// resource on repo + name, so adopting the field UPDATES the live
	// ruleset instead of replacing it — and a ruleset replacement has a
	// window with no gate at all.
	ReviewRulesetName = "pr-approval"
)

// Team privacy values. GitHub calls a visible team "closed" and a hidden
// one "secret"; nested teams must be closed.
const (
	PrivacyClosed = "closed"
	PrivacySecret = "secret"
)

// AdoptOverwrite is the one value of an org secret's `adopt`: the sluis
// org-settings controller takes over a secret GitHub already holds by writing
// the document's value over it.
const AdoptOverwrite = "overwrite"

// Team notification settings.
const (
	NotificationsEnabled  = "enabled"
	NotificationsDisabled = "disabled"
)

// Actions allowed-actions policy values.
const (
	ActionsAll             = "all"
	ActionsLocalOnly       = "local_only"
	ActionsSelected        = "selected"
	WorkflowPermissionRead = "read"
	WorkflowPermissionWrit = "write"
)

// Runner-group visibility values.
const (
	RunnerVisibilityAll      = "all"
	RunnerVisibilitySelected = "selected"
	RunnerVisibilityPrivate  = "private"

	// runnerGroupDefault is the runner group GitHub makes with every
	// organization; it is not the registry's to declare.
	runnerGroupDefault = "Default"
)

var (
	// slugPattern covers org logins, team slugs and App names.
	slugPattern = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]*$`)

	// repoNamePattern is slugPattern plus ONE leading dot, for the org's
	// community-health repositories: `.github` (default SECURITY.md and
	// friends) and `.github-private`. GitHub allows such names; `.` and
	// `..` stay refused, because a dot must be followed by a letter or digit.
	repoNamePattern = regexp.MustCompile(`^\.?[a-zA-Z0-9][a-zA-Z0-9._-]*$`)

	validPermissions = map[string]bool{
		PermPull: true, PermTriage: true, PermPush: true,
		PermMaintain: true, PermAdmin: true,
	}

	validVisibility = map[string]bool{
		VisibilityPublic: true, VisibilityPrivate: true,
	}

	validPrivacy = map[string]bool{
		PrivacyClosed: true, PrivacySecret: true,
	}

	validReview = map[string]bool{
		ReviewNone: true, ReviewRequired: true,
	}

	validNotifications = map[string]bool{
		NotificationsEnabled: true, NotificationsDisabled: true,
	}

	validAllowedActions = map[string]bool{
		ActionsAll: true, ActionsLocalOnly: true, ActionsSelected: true,
	}

	validWorkflowPermissions = map[string]bool{
		WorkflowPermissionRead: true, WorkflowPermissionWrit: true,
	}

	validRunnerVisibility = map[string]bool{
		RunnerVisibilityAll: true, RunnerVisibilitySelected: true, RunnerVisibilityPrivate: true,
	}
)

type (
	// Config is the whole registry.
	Config struct {
		// Presets are the shared repo SETTINGS vocabulary — how a repo
		// behaves and how its branches are protected. Every repo row names
		// exactly one; per-repo overrides layer on top. Presets carry no
		// team grants: see Access.
		//
		// `private` and `public` are the library's own (builtin.go): a
		// registry that does not declare one gets it, a registry that
		// declares one keeps its own whole, and an exact copy of a
		// built-in is refused.
		Presets map[string]*RepoSettings `yaml:"presets"`
		// Access is the shared GRANTS vocabulary, deliberately a separate
		// axis from Presets. Bundling the two meant a repo inherited its
		// grants from whichever settings profile it named, so changing a
		// repo's protection policy silently changed who could read it —
		// collapsing two profiles that differed only in protection would
		// have handed marketing and a product team access to the board's
		// repository. Split, that class of mistake is unavailable.
		Access map[string]map[string]string `yaml:"access"`
		// Orgs maps a GitHub org login to its desired structure.
		Orgs map[string]*Org `yaml:"orgs"`
	}

	// Org is one GitHub organization.
	Org struct {
		// Company links this org to a cfg/companies.yaml row. Truvity is
		// the incumbent and has no code there; other orgs must name one.
		Company string `yaml:"company,omitempty"`
		// FragmentCeiling lets a company bring rows of its own into this
		// org (see Compose) and says how far they may go. Absent, the org
		// accepts no fragment, which is every org today. Read by Compose
		// and Config.Boundary; the engine never sees it.
		FragmentCeiling *FragmentCeiling `yaml:"fragment_ceiling,omitempty"`
		// EngineCredentials says WHERE the credentials of the App this
		// engine acts as, for this org, are kept — the caller reads
		// them from there and hands engine.Credentials to Deploy. It is
		// per-org because each org has its own engine App, and those
		// Apps need not live in the same store: an estate moving from
		// one secret store to another moves one org at a time, and the
		// half-migrated state has to be declarable.
		EngineCredentials *EngineCredentials `yaml:"engine_credentials"`
		// Settings are the org-level toggles.
		Settings *OrgSettings `yaml:"settings"`
		// Owners are the organization's owners (GitHub's `admin` org
		// role), by login. This is the half of a contract the roster
		// service already keeps its side of: it renders owners from
		// CURRENT state and never computes them, because "owners are
		// registry-pinned and change by reviewed infrastructure
		// commit". This registry is that pin.
		//
		// ASSERTED, NOT RECONCILED. Each login gets its own resource,
		// so the engine can promote a listed login but can never
		// demote one you forgot to list — a full-set model here would
		// make "omitted the block" mean "remove every owner", which is
		// the accident neither service may have. Divergence between
		// live and declared is reported by `githubctl drift`, where a
		// human decides, exactly as org variables work.
		//
		// Removing a login from this list DEMOTES them to member; it
		// does not evict them from the org (DowngradeOnDestroy).
		Owners []string `yaml:"owners,omitempty"`
		// Teams are the org's teams, keyed by slug. Membership is NOT
		// modeled here — that is the roster service's territory;
		// this engine owns structure only.
		// DefaultAccess are the access bundles every repository in this
		// org gets unless its row says otherwise. It exists because an
		// estate-wide grant written per row is fifty copies of one
		// decision: trust-form grants the same three teams push on all
		// but one of its repositories, and fifty copies can drift while
		// one cannot.
		//
		// A row OPTS OUT with an explicit empty list (`access: []`), and
		// overrides by naming its own bundles. Absent means inherit —
		// which is why this is applied at load: everything downstream
		// (resolution, entitlements, drift) then sees one effective row,
		// and the resolved state still shows every grant per repository,
		// so the inheritance is readable where it matters.
		DefaultAccess []string `yaml:"default_access,omitempty"`
		// TagRulesets are the org's NAMED tag rulesets: a body written
		// once, keyed by the ruleset's display name, that a repository
		// row references by that name inside its own `tag_rulesets:`
		// list. Eight repositories carrying the same release gate used
		// to be eight copies of it, each with the comment explaining the
		// bypass App; the copies drifted in wording and nowhere else,
		// which is the tell that they were one decision.
		//
		// A row may still write a ruleset inline — that is what a
		// one-off is — and it may even share a display name with an
		// org-level one, because the name is the key of a live
		// per-repository resource and a forced rename would replace it.
		// What it may not do is write a COPY: a body identical to the
		// org's under the same name is refused, with the reference as
		// the fix.
		// Resolved at load into an ordinary row ruleset, so the engine,
		// drift and preflight see the same struct they always did.
		TagRulesets map[string]*TagRuleset `yaml:"tag_rulesets,omitempty"`
		// BranchRulesets are the org's NAMED branch rulesets: a body written
		// once, keyed by the ruleset's display name (the key IS the name),
		// that a repository row references by that name inside its own
		// `branch_rulesets:` list — exactly as TagRulesets works, and for
		// the same reason: the same gate copied onto a dozen rows is one
		// decision with a dozen chances to drift. A row may still write a
		// one-off body, and a body identical to the org's under the same
		// name is refused as a copy. Resolved at load into an ordinary row
		// ruleset, so the engine, drift and preflight see the structs they
		// always did. See gates.go for the library's own named shapes.
		BranchRulesets map[string]*BranchRuleset `yaml:"branch_rulesets,omitempty"`
		// Gates are the names the library's built-in gate shapes
		// (config-repo, gitops, product) are parameterised by: two team
		// slugs, a release team and one App slug, never ids. A row that
		// references a shape needs the parameters the shape uses, and the
		// loader refuses a reference whose parameter is missing. See
		// gates.go.
		Gates *Gates `yaml:"gates,omitempty"`
		// Waivers are `checks_waived`, grouped by reason: the reason
		// text once, and the repositories it covers as a list. It is the
		// same fact as the row field — a repo whose CI does not report
		// yet — and lands on each row at load, so ChecksWaived(),
		// preflight's stale-waiver guard and the archived-repo refusal
		// all keep working on the row.
		//
		// It exists because sixty rows carrying the identical sentence
		// is not sixty decisions, it is one decision with sixty names,
		// and an exception listed in one place is an exception somebody
		// revisits. A row may still carry its own `checks_waived:` for a
		// reason that is its alone; a repo named here AND on its row is
		// refused, as is a repo named under two reasons.
		Waivers map[string][]string `yaml:"checks_waived,omitempty"`
		// TeamDefaults fill a team's privacy and notification setting
		// where the team's row leaves them unsaid. Twenty-one of
		// twenty-one teams saying `privacy: closed` is a policy, not
		// twenty-one choices; the row keeps the right to differ.
		TeamDefaults *TeamDefaults `yaml:"team_defaults,omitempty"`

		Teams map[string]*Team `yaml:"teams"`
		// Repos are the in-scope repositories, keyed by name.
		Repos map[string]*Repo `yaml:"repos"`
		// RunnerGroups are the Actions runner groups ARC targets.
		RunnerGroups map[string]*RunnerGroup `yaml:"runner_groups,omitempty"`
		// SecurityConfigurations is INVENTORY, never desired state: the
		// provider has no resource for code security configurations, and
		// an enforced one makes GitHub reject per-repository writes to
		// the settings it covers. Recorded so the registry still answers
		// "who owns Dependabot alerts". See
		// docs/operations/github-security-configurations.md.
		SecurityConfigurations map[string]*SecurityConfiguration `yaml:"security_configurations,omitempty"`
		// DefaultSecurityConfiguration names the configuration (a key of
		// SecurityConfigurations) every non-archived repository is
		// attached to unless its row says otherwise. Empty: no default.
		// Read by the attachment reconciler (pkg/seccfg), never by the
		// Pulumi engine.
		DefaultSecurityConfiguration string `yaml:"default_security_configuration,omitempty"`
	}

	// SecurityConfiguration is one org-level code security configuration.
	// The engine writes none of it (the Pulumi provider has no resource):
	// a vendor's org-settings renderer passes these fields to the sluis
	// org-settings controller, which creates and attaches the
	// configuration, and the values are the controller's
	// (`enabled`, `disabled`, `not_set`; `enforced`, `unenforced`).
	SecurityConfiguration struct {
		Enforcement               string `yaml:"enforcement"`
		DependabotAlerts          string `yaml:"dependabot_alerts"`
		DependabotSecurityUpdates string `yaml:"dependabot_security_updates"`
		// PrivateVulnerabilityReporting lets anyone report a vulnerability
		// to the repository's maintainers privately (the "Report a
		// vulnerability" button of a repository's Security tab), which an
		// org's SECURITY.md can then point to. Empty: not said.
		PrivateVulnerabilityReporting string `yaml:"private_vulnerability_reporting,omitempty"`
		AppliesTo                     string `yaml:"applies_to"`
	}

	// OrgSettings are the org-level toggles the engine owns.
	//
	// The remaining cosmetic fields (description, blog, location) stay
	// absent: they are null today and managing null invites diff noise
	// (D9). DisplayName is the exception — see its comment.
	OrgSettings struct {
		// DisplayName is the organization's profile name — the "Name"
		// field in the UI, NOT the URL slug (that is the immutable
		// `login`). Empty means unmanaged, which is what D9 asked for
		// while it was null.
		//
		// Setting it is also what stops Pulumi auto-naming the resource
		// and pushing a generated string like "org-truvity-1fd213c" onto
		// the organization.
		DisplayName string `yaml:"display_name,omitempty"`
		// Billing is deliberately NOT here (decided 2026-07-31): it is
		// the IT team's, managed in the GitHub UI. The provider's
		// settings resource requires the field, so the engine passes the
		// org's live value through and never diffs it.
		DefaultRepositoryPermission          string `yaml:"default_repository_permission"`
		MembersCanCreateRepositories         bool   `yaml:"members_can_create_repositories"`
		MembersCanCreatePublicRepositories   bool   `yaml:"members_can_create_public_repositories"`
		MembersCanCreatePrivateRepositories  bool   `yaml:"members_can_create_private_repositories"`
		MembersCanCreateInternalRepositories bool   `yaml:"members_can_create_internal_repositories"`
		MembersCanCreatePages                bool   `yaml:"members_can_create_pages"`
		MembersCanCreatePublicPages          bool   `yaml:"members_can_create_public_pages"`
		MembersCanCreatePrivatePages         bool   `yaml:"members_can_create_private_pages"`
		MembersCanForkPrivateRepositories    bool   `yaml:"members_can_fork_private_repositories"`
		WebCommitSignoffRequired             bool   `yaml:"web_commit_signoff_required"`
		HasOrganizationProjects              bool   `yaml:"has_organization_projects"`
		HasRepositoryProjects                bool   `yaml:"has_repository_projects"`
		DependabotAlertsEnabledForNewRepos   bool   `yaml:"dependabot_alerts_enabled_for_new_repositories"`
		DependabotSecurityUpdatesForNewRepos bool   `yaml:"dependabot_security_updates_enabled_for_new_repositories"`
		DependencyGraphEnabledForNewRepos    bool   `yaml:"dependency_graph_enabled_for_new_repositories"`
		AdvancedSecurityEnabledForNewRepos   bool   `yaml:"advanced_security_enabled_for_new_repositories"`
		SecretScanningForNewRepos            bool   `yaml:"secret_scanning_enabled_for_new_repositories"`
		SecretScanningPushProtForNewRepos    bool   `yaml:"secret_scanning_push_protection_enabled_for_new_repositories"`
		// Actions is the ORG-level Actions policy — the ceiling every
		// repository's own policy sits under (the "Actions org
		// permissions" setting). Readable only through the App: a human token
		// with read:org gets 403.
		Actions *OrgActions `yaml:"actions"`
	}

	// OrgActions is the organization's GitHub Actions policy.
	OrgActions struct {
		AllowedActions             string `yaml:"allowed_actions"`
		EnabledRepositories        string `yaml:"enabled_repositories"`
		ShaPinningRequired         bool   `yaml:"sha_pinning_required"`
		DefaultWorkflowPermissions string `yaml:"default_workflow_permissions"`
		CanApprovePullRequests     bool   `yaml:"can_approve_pull_request_reviews"`
		// Variables are org-level Actions variables: the particulars a
		// PUBLIC shared workflow must never contain (runner labels, bucket
		// names, in-cluster URLs). The workflow reads them from the
		// caller's context, so the same public code serves both orgs
		// without either one's estate appearing in it.
		Variables map[string]*OrgVariable `yaml:"variables,omitempty"`
		// Secrets are org-level Actions secrets, declared by NAME and
		// scope only — values live in 1Password and reach GitHub by
		// hand or by the secrets-mirror, never through this registry.
		// Declaring them exists for the scope: a selected-visibility
		// secret whose repository list is hand-kept is the entitlement
		// dead zone (renovate silently never ran on seven
		// repos because nothing owned the list).
		Secrets map[string]*OrgSecret `yaml:"secrets,omitempty"`
	}

	// OrgSecret is one org-level Actions secret: name and scope, no value.
	OrgSecret struct {
		// Visibility is private | selected | all, defaulting to PRIVATE.
		Visibility string `yaml:"visibility,omitempty"`
		// Scope declares the selected-repo membership (visibility
		// `selected` only).
		Scope *EntitlementScope `yaml:"scope,omitempty"`
		// Adopt, when AdoptOverwrite, tells the sluis org-settings
		// controller to take over a secret GitHub already holds and the
		// controller did not write: its next enforce pass writes the
		// document's value over GitHub's (sluis ADR 0082 D3). Empty: a
		// secret GitHub holds stays held, because its value cannot be
		// compared. A vendor's org-settings renderer passes the field to
		// the controller; this library reads, writes and deletes no
		// secret, so the field only loads and is checked. Dropping the
		// name from the registry later removes the adopted secret from
		// GitHub (ADR 0082 D7). Secrets only: a variable or a security
		// configuration is adopted on an exact match, with no field.
		Adopt string `yaml:"adopt,omitempty"`
	}

	// EntitlementScope is a DERIVED selected-repo set: a profile-wide
	// rule plus explicit additions, never a hand-kept full list. New
	// repos matching the rule are entitled at birth by the next
	// reconcile; hand mutations show up as drift.
	EntitlementScope struct {
		// DerivePreset entitles every non-archived repo carrying this
		// profile (e.g. "public").
		DerivePreset string `yaml:"derive_preset,omitempty"`
		// Repos are explicit additions beyond the rule.
		Repos []string `yaml:"repos,omitempty"`
	}

	// OrgVariable is one org-level Actions variable.
	OrgVariable struct {
		// Owner is who wrote the row (see Team.Owner).
		Owner string `yaml:"-"`
		Value string `yaml:"value"`
		// Visibility is private | selected | all, defaulting to PRIVATE —
		// the safe end. A variable naming internal infrastructure that
		// drifts to `all` becomes readable by any public repository's
		// workflow, which is exactly the leak the public shared workflow
		// exists to avoid. `selected` additionally carries a repository
		// list that is NOT modeled here; the drift check reports the
		// visibility, not the membership.
		Visibility string `yaml:"visibility,omitempty"`
		// Scope declares the selected-repo membership (visibility
		// `selected` only) — derived + explicit, reconciled by
		// idempotent PUTs and drift-checked.
		Scope *EntitlementScope `yaml:"scope,omitempty"`
	}

	// Team is one org team. Nesting is expressed by Parent (a team slug).
	Team struct {
		// Owner is who wrote the row: empty for the provider's own file,
		// a fragment's owner label otherwise. Set by Compose; it is not
		// a YAML key.
		Owner         string `yaml:"-"`
		Name          string `yaml:"name,omitempty"`
		Description   string `yaml:"description,omitempty"`
		Privacy       string `yaml:"privacy,omitempty"`
		Parent        string `yaml:"parent,omitempty"`
		Notifications string `yaml:"notifications,omitempty"`
	}

	// TeamDefaults are the values a team row inherits for the fields it
	// leaves empty (see Org.TeamDefaults). Only the two settings every
	// team must answer: a name, a description and a parent are each
	// team's own.
	TeamDefaults struct {
		Privacy       string `yaml:"privacy,omitempty"`
		Notifications string `yaml:"notifications,omitempty"`
	}

	// Repo is one repository row: a profile reference plus the deviations
	// that survived the keep-or-fix review.
	Repo struct {
		// Owner is who wrote the row (see Team.Owner).
		Owner string `yaml:"-"`
		// Preset names a key in Config.Presets.
		Preset string `yaml:"preset"`
		// Access names keys in Config.Access. Effective grants are the
		// union of these bundles, with the repo's own Teams winning on
		// conflict. A repo that should not have a grant simply does not
		// list the bundle — removal is expressible, which it was not when
		// grants rode on the settings profile.
		Access []string `yaml:"access,omitempty"`
		// Description is the repo blurb; empty means unmanaged.
		Description string `yaml:"description,omitempty"`
		// Homepage is the repo's homepage URL, a per-repo fact like
		// Description and so a row field, not a preset or override
		// field. Empty (or absent) means the field is declared empty,
		// exactly as before the field existed; otherwise an absolute
		// https URL.
		Homepage string `yaml:"homepage,omitempty"`
		// SecurityConfiguration names the code security configuration
		// (a key of the org's security_configurations) this repository
		// is attached to, overriding the org default. Empty: the default,
		// or unmanaged when there is none. Not an engine input: the
		// attachment is reconciled over REST by pkg/seccfg.
		SecurityConfiguration string `yaml:"security_configuration,omitempty"`
		// ImmutableReleases is the repository's immutable-releases
		// setting: true turns it on, false turns it off, and unset (nil)
		// means NOT MANAGED: nothing reads it, drift ignores it and no
		// command ever writes it. A pointer, because "unset" and "false"
		// are different statements: false is a decision to have the
		// setting off, and is applied.
		//
		// Not an engine input: the Pulumi GitHub provider has no resource
		// for it, so it is reconciled over REST by pkg/app
		// (`immutable-releases plan|apply`) and compared by `drift`.
		// Refused on an archived repository, which GitHub will not write.
		ImmutableReleases *bool `yaml:"immutable_releases,omitempty"`
		// SecretScanning and SecretScanningPushProtection are the
		// repository's security_and_analysis settings of the same names:
		// true declares "enabled", false "disabled", and unset (nil) is
		// NOT MANAGED, so the engine sends nothing and GitHub's value
		// stays. Row fields, not preset or override fields. Refused on an
		// archived repository, and push protection true with scanning
		// false is refused. See docs/registry.md for what GitHub requires.
		SecretScanning               *bool `yaml:"secret_scanning,omitempty"`
		SecretScanningPushProtection *bool `yaml:"secret_scanning_push_protection,omitempty"`
		// Teams are grants ADDED to this repo's access bundles, or upgrades
		// of one. Removal is expressed by not listing the bundle, which is
		// the whole point of splitting access from presets: it used to be
		// inexpressible, and that forced sensitive repositories onto
		// bespoke profiles whose real purpose was the grant list.
		Teams map[string]string `yaml:"teams,omitempty"`
		// TagRulesets are repository rulesets targeting tags: each
		// restricts creation, update and deletion of refs matching its
		// pattern to the listed bypass teams. This is how a release act
		// (a {project}/v* tag) gets an owner: push access to the repo no
		// longer implies the right to cut a release.
		//
		// Per-repo and raw (not part of the profile/override merge):
		// which tag namespaces exist is a property of the repo's release
		// contract, not of its settings tier.
		TagRulesets []*TagRuleset `yaml:"tag_rulesets,omitempty"`
		// WorkflowOnlyTags are tag name patterns relative to refs/tags/
		// (`deploy/pulumi/v*`) that only the repository's own release
		// workflow may create, update or delete: the built-in GitHub
		// Actions integration acting with GITHUB_TOKEN. Renders ONE tag
		// ruleset named `workflow-only-tags` whose only bypass actor is
		// that integration. A token from an App or a PAT is refused by
		// it. Exempt from the bypass-team requirement of tag_rulesets;
		// see validateWorkflowOnlyTags. Patterns that could match a root
		// release tag (v*) are refused.
		WorkflowOnlyTags []string `yaml:"workflow_only_tags,omitempty"`
		// Environments are the repository's deployment environments by
		// name (`production`): each restricts which branches and tags may
		// deploy to it and which team must approve a job before it runs.
		// The engine adopts an environment that exists and creates one
		// that does not; an environment the row does not name is left
		// alone, so retiring one is a manual deletion after its last
		// workflow has moved. See Environment.
		Environments map[string]Environment `yaml:"environments,omitempty"`
		// Variables are the repository's own Actions variables, by name
		// (`RELEASE_ROLE_ARN`), with their plain values. The engine
		// declares one github.ActionsVariable each: a variable that is
		// live is imported, one that is not is created, a changed value
		// is an in-place update, and one dropped from the row is
		// deleted. A variable the row does not name is left alone.
		//
		// Values are plain text: names that read as a secret (SECRET,
		// TOKEN, PASSWORD, KEY) are refused unless the value is an AWS
		// ARN. Organization-level variables are Settings.Actions.Variables.
		Variables map[string]string `yaml:"variables,omitempty"`
		// BranchRulesets are repository rulesets targeting branches —
		// today expressing exactly one shape: a pull-request approval
		// requirement that named GitHub Apps may bypass. This exists
		// because classic protection cannot carry an App bypass under
		// the engine's App auth at all: referencing an App actor fails
		// with "Resource not accessible by integration" on write AND
		// wedges refresh once set via REST (observed 2026-08-15, D11).
		// Rulesets take Integration bypass actors by database ID over
		// REST — the same machinery the tag rulesets already use.
		BranchRulesets []*BranchRuleset `yaml:"branch_rulesets,omitempty"`
		// Review is this repository's review gate — `none` or
		// `required` — overriding the preset's. Empty inherits the
		// preset, and a preset that states neither leaves the approval
		// knobs in `protection` where they were hand-spelled: the
		// pre-review shape, still supported for the one gate the
		// two-value vocabulary cannot say (named human bypassers, which
		// only classic protection can express).
		//
		// It sits on the ROW, not in `overrides:`, because it is not a
		// settings deviation needing a keep-or-fix justification. Which
		// repositories require a reviewed merge is a first-class fact
		// about the repository; demanding a `reason:` for each would
		// bury the one field that decides merge mechanics in prose.
		Review string `yaml:"review,omitempty"`
		// ReviewDismissStale makes the `review: required` gate dismiss
		// an approval when new commits are pushed to the pull request
		// (the ruleset's dismiss_stale_reviews_on_push). Unset inherits
		// the preset's; both unset is false, the shape every gate had
		// before the field existed. An explicit false on a row opts it
		// out of a preset that sets true.
		//
		// A row field beside `review`, for the same reason `review`
		// is one: it is half of what the gate IS, not a settings
		// deviation. It is NOT `protection.dismiss_stale_reviews` —
		// that one belongs to classic protection's approval block,
		// which `review` zeroes, so it is dead letter wherever a gate
		// is set and reusing it would silently switch dismissal on for
		// any estate already carrying it there. Setting this without
		// `review: required` is refused: there is no gate to carry it.
		ReviewDismissStale *bool `yaml:"review_dismiss_stale,omitempty"`
		// ReviewBypassTeams are org team slugs whose members may merge a
		// pull request past the `review: required` gate without being
		// organization admins: a standing function (release, SRE) that
		// merges a reviewed-gate repository's pull requests itself. They
		// ride the `pr-approval` ruleset the gate renders, in bypass mode
		// `pull_request`, so a direct push stays refused for them and the
		// bypass is a merge anyone can read — the semantics of
		// BranchRuleset.BypassTeams. Unset inherits the preset's; an
		// explicit empty list opts out of a preset that names some. Refused
		// without `review: required`, in `overrides:`, and on an archived
		// repository, for the reasons review_dismiss_stale is.
		ReviewBypassTeams []string `yaml:"review_bypass_teams,omitempty"`
		// ReviewBypassApps are App slugs that may merge a pull request
		// past the `review: required` gate: an automation (a release bot)
		// that merges a reviewed-gate repository's pull requests itself
		// without being an organization admin. Like ReviewBypassTeams they
		// ride the `pr-approval` ruleset in bypass mode `pull_request`, NOT
		// `always`: the App bypasses through a pull request only, so a
		// direct push stays refused for it. (A branch ruleset's
		// `bypass_apps` stay `always`, which a promotion App's direct
		// commits depend on; see BranchRuleset.BypassAppsPullRequest.) Each
		// slug is resolved against the Apps INSTALLED on the org at deploy,
		// as `bypass_apps` are. Unset inherits the preset's; an explicit
		// empty list opts out of a preset that names some. Refused without
		// `review: required`, in `overrides:`, on an archived repository
		// and for a slug listed twice, for the reasons review_bypass_teams
		// is.
		ReviewBypassApps []string `yaml:"review_bypass_apps,omitempty"`
		// ChecksWaived suspends the profile's required status checks for
		// this repo, and its value is the reason.
		//
		// This exists because the failure mode is silent and total:
		// requiring a check context that no workflow produces blocks
		// EVERY pull request, forever. A repo whose CI has not landed
		// yet therefore needs an explicit, per-repo escape — while the
		// profile keeps stating the intent, so the exception is visible
		// as an exception rather than as a profile that asks for
		// nothing.
		//
		// Lifting it is deleting one line. Waiving checks a profile does
		// not require is rejected, so a waiver cannot outlive its cause.
		ChecksWaived string `yaml:"checks_waived,omitempty"`
		// Overrides are per-repo settings deviations. Every override is a
		// documented decision (see the snapshot's D-table); Reason says
		// which, so a future reader knows whether it is permanent.
		Overrides *RepoSettings `yaml:"overrides,omitempty"`
		// Reason explains the overrides. Required when Overrides is set.
		Reason string `yaml:"reason,omitempty"`
		// Archived retires the repository: read-only on GitHub, and here
		// reduced to a single owned attribute.
		//
		// GitHub rejects settings writes on an archived repository, so
		// the engine declares NOTHING else for one — no Actions
		// permissions, no workflow permissions, no branch protection —
		// and ignores every settings input on the repository itself.
		// Only `archived` is owned; the rest is frozen at whatever it
		// held on the way in.
		//
		// This is what keeps a retirement expressible. Before it existed
		// the only options were to leave a live row that 403s on every
		// run — the trap that wedged the engine during an
		// sdk-python adoption — or to drop the row and hand-archive,
		// which puts the repo outside the registry and leaves a
		// protected orphan in state. See
		// docs/operations/github-repo-archival.md.
		//
		// Reversible: clear the flag and the row resumes full
		// management, because unarchiving is itself a settings write the
		// provider makes before any other.
		Archived bool `yaml:"archived,omitempty"`
	}

	// BranchRuleset is one branch-target ruleset row: a PR approval
	// gate with App, org-admin or team bypass (see the field comment on
	// Repo).
	BranchRuleset struct {
		// Name is the ruleset's display name, unique within the repo.
		Name string `yaml:"name"`
		// Pattern is the ref pattern (e.g. ~DEFAULT_BRANCH).
		Pattern string `yaml:"pattern"`
		// RequiredApprovals is the PR review count the ruleset enforces.
		RequiredApprovals int `yaml:"required_approvals"`
		// RequiredChecks are status-check context names the ruleset
		// requires. Unlike classic protection's required_checks, a
		// ruleset's bypass_actors DO skip these — the one way to let a
		// specific App direct-push without CI (the Kargo promotion
		// writer, gitops). Leave empty to require no checks.
		RequiredChecks []string `yaml:"required_checks,omitempty"`
		// BypassApps are the slugs of Apps allowed to bypass — how an
		// automation merges its own green PRs. Each name is resolved
		// against the Apps INSTALLED on the same org, by
		// InstalledApps.BypassAppIDs, into the GitHub App database id
		// the REST API wants.
		//
		// Names, not ids, because an id is GitHub's fact about an App,
		// not the registry's. Written out here it is hand-copied,
		// unreadable, and stale the moment an App is recreated — and a
		// stale bypass does not announce itself, it refuses one release
		// act.
		BypassApps []string `yaml:"bypass_apps"`
		// BypassAppsPullRequest are the slugs of Apps that bypass through a
		// pull request only: bypass mode `pull_request`, where BypassApps
		// render `always`. It is set by ReviewGate from `review_bypass_apps`
		// and by nothing else: it has no YAML key, so a hand-written ruleset
		// cannot carry it and every ruleset already in use renders as it
		// did. Resolved to ids like BypassApps; rendered after them and
		// before BypassTeams.
		BypassAppsPullRequest []string `yaml:"-"`
		// BypassOrgAdmins lets organization admins merge without the
		// review. Rulesets, unlike classic protection, do NOT exempt
		// admins implicitly: moving bar's approval gate into a ruleset
		// (D11) silently removed the admin bypass the repo had relied
		// on, blocking its own maintainers' PRs. Set this to keep the
		// pre-ruleset behavior explicit rather than accidental.
		BypassOrgAdmins bool `yaml:"bypass_org_admins,omitempty"`
		// BypassTeams are org team slugs whose members may merge a pull
		// request past this ruleset (its approvals and its checks)
		// without being organization admins — a standing function that
		// owns the repository, such as SRE. Rendered with bypass mode
		// `pull_request`, not `always`: the team bypasses through a pull
		// request only, so a direct push to the branch stays refused for
		// it and the merge stays a pull request anyone can read.
		BypassTeams []string `yaml:"bypass_teams,omitempty"`
		// DismissStaleReviewsOnPush dismisses an approval when new
		// commits are pushed to the pull request. It only applies where
		// the ruleset requires approvals (RequiredApprovals > 0): the
		// pull_request rule is not emitted otherwise. For the
		// synthesised `review: required` gate it comes from
		// `review_dismiss_stale`.
		DismissStaleReviewsOnPush bool `yaml:"dismiss_stale_reviews_on_push,omitempty"`
		// RequireCodeOwnerReview requires an approving review from a
		// code owner (the repository's CODEOWNERS file) for every path a
		// pull request changes (require_code_owner_review). It is a
		// setting of the pull_request rule, so it needs
		// RequiredApprovals > 0 or RequirePullRequest. Bypass actors
		// still skip it, like every other rule of the ruleset: a
		// ruleset meant to bind admins too names no bypass_org_admins.
		RequireCodeOwnerReview bool `yaml:"require_code_owner_review,omitempty"`
		// NoBypass declares, deliberately, that nobody bypasses this
		// ruleset: not an App, not an organization admin, not a team.
		// Without it a row naming no bypass is refused, because a gate
		// nobody can step over usually belongs in classic protection or
		// is a forgotten field. It is the shape for a non-default
		// branch, which classic protection (default branch only) cannot
		// carry. Mutually exclusive with every bypass_* field.
		NoBypass bool `yaml:"no_bypass,omitempty"`
		// RequirePullRequest adds the pull_request rule even where no
		// approvals are required (RequiredApprovals 0): the branch then
		// takes changes through pull requests only, with no review
		// count. Implied by RequiredApprovals > 0.
		RequirePullRequest bool `yaml:"require_pull_request,omitempty"`
		// AllowedMergeMethods restricts how a pull request may land:
		// any of merge, squash, rebase. Empty leaves the provider's
		// default (all three) alone. It is a setting of the
		// pull_request rule, so it needs RequiredApprovals > 0 or
		// RequirePullRequest.
		AllowedMergeMethods []string `yaml:"allowed_merge_methods,omitempty"`
		// StrictChecks makes the required status checks strict: a pull
		// request must be up to date with the branch before it merges
		// (strict_required_status_checks_policy). Needs RequiredChecks.
		StrictChecks bool `yaml:"strict_checks,omitempty"`
		// BlockDeletion adds the deletion rule: the branch cannot be
		// deleted.
		BlockDeletion bool `yaml:"block_deletion,omitempty"`
		// BlockForcePush adds the non_fast_forward rule: the branch
		// cannot be force-pushed.
		BlockForcePush bool `yaml:"block_force_push,omitempty"`
		// RestrictUpdates adds the update rule: only the ruleset's bypass
		// actors may update the matching branch, so only they can merge a
		// pull request into it or push to it. Everyone else may still push
		// other branches and open pull requests against it, and approve
		// them, but not merge them. The shape for "engineers propose,
		// devops and SRE merge" on a company's nexus or gitops.
		//
		// The bypass modes matter here: a team bypasses in `pull_request`
		// mode (BypassTeams), so its members merge through a pull request
		// and still cannot push the branch directly; an App bypasses in
		// `always` mode (BypassApps), so a promotion App such as Kargo's
		// write-back keeps its direct commits; organization admins bypass
		// `always`. A row with restrict_updates therefore needs a bypass:
		// no_bypass would freeze the branch for everybody.
		RestrictUpdates bool `yaml:"restrict_updates,omitempty"`
		// UpdateAllowsFetchAndMerge sets the update rule's
		// update_allows_fetch_and_merge: a fork's "Sync fork" (fetch and
		// merge from upstream) may still update the branch. It only means
		// something with RestrictUpdates, and matters only for forks.
		UpdateAllowsFetchAndMerge bool `yaml:"update_allows_fetch_and_merge,omitempty"`
		// MergeQueue, when present, adds the "require merge queue" rule:
		// pull requests reach the branch only through GitHub's merge
		// queue, which builds each entry on top of the ones ahead of it
		// and runs the required checks on that merge group. Bypass actors
		// still skip it, like every other rule of the ruleset.
		MergeQueue *MergeQueue `yaml:"merge_queue,omitempty"`
		// Ref is the name a row wrote INSTEAD of a body — `branch_rulesets:
		// [config-repo]` — pointing at an org-level named ruleset or at one
		// of the library's gate shapes. Set by UnmarshalYAML when the list
		// item is a bare string; replaced by the ruleset(s) it names at
		// load, so it is never set on a Config that Load returned.
		Ref string `yaml:"-"`
	}

	// MergeQueue is the merge-queue rule's settings. An omitted field takes
	// GitHub's own default, written out explicitly at deploy so the
	// ruleset never shows a perpetual diff against what the API returns.
	MergeQueue struct {
		// MergeMethod is MERGE, SQUASH or REBASE. Default SQUASH here
		// (GitHub's default is MERGE): the estate squash-merges.
		MergeMethod string `yaml:"merge_method,omitempty"`
		// GroupingStrategy is ALLGREEN or HEADGREEN. Default ALLGREEN.
		GroupingStrategy string `yaml:"grouping_strategy,omitempty"`
		// MaxEntriesToBuild is how many entries run checks at once. Default 5.
		MaxEntriesToBuild int `yaml:"max_entries_to_build,omitempty"`
		// MaxEntriesToMerge is the largest group merged together. Default 5.
		MaxEntriesToMerge int `yaml:"max_entries_to_merge,omitempty"`
		// MinEntriesToMerge is the smallest group merged together. Default 1.
		MinEntriesToMerge int `yaml:"min_entries_to_merge,omitempty"`
		// MinEntriesToMergeWaitMinutes is how long a smaller group waits
		// for MinEntriesToMerge. Default 5.
		MinEntriesToMergeWaitMinutes int `yaml:"min_entries_to_merge_wait_minutes,omitempty"`
		// CheckResponseTimeoutMinutes is how long a required check may
		// take before it counts as failed. Default 60.
		CheckResponseTimeoutMinutes int `yaml:"check_response_timeout_minutes,omitempty"`
	}

	// TagRuleset is one tag-protection ruleset row on a repository.
	TagRuleset struct {
		// Name is the ruleset's display name, unique within the repo.
		Name string `yaml:"name"`
		// Pattern is the fnmatch ref pattern the ruleset covers; it must
		// start with refs/tags/ (this type expresses tag rulesets only).
		Pattern string `yaml:"pattern"`
		// Exclude are fnmatch ref patterns the ruleset does NOT cover,
		// though Pattern matches them: `refs/tags/v*` with exclude
		// `refs/tags/v*-*` gates stable tags and leaves pre-release and
		// test tags to another ruleset (or to anyone with push access).
		// Each must start with refs/tags/. Empty (the default) renders
		// GitHub's empty exclude list, exactly as before the field.
		Exclude []string `yaml:"exclude,omitempty"`
		// Rules are the acts the ruleset restricts: any non-empty subset
		// of creation, update and deletion. Unset restricts all three,
		// exactly as before the field existed. `[creation]` restricts who
		// may CREATE a matching tag and leaves moving and deleting it to
		// anyone with push access; `[update, deletion]` (with no_bypass)
		// makes a tag nobody can move or delete.
		Rules []string `yaml:"rules,omitempty"`
		// BypassTeams are the org team slugs allowed to act on matching
		// tags (the acts Rules names). At least one is required unless
		// NoBypass says otherwise: a ruleset nobody can bypass, written
		// by accident, makes the tag namespace permanently unwritable,
		// which is a bricked release path, not protection.
		BypassTeams []string `yaml:"bypass_teams"`
		// BypassApps are the slugs of Apps allowed the same tag acts as
		// Integration actors — how a scheduled auto-release cuts its tag
		// without a human in the release team. Additive to BypassTeams,
		// which stays required: an App key can rotate away, a team
		// cannot.
		//
		// Same vocabulary as the branch ruleset's field: an App slug,
		// resolved against the org's live installations.
		BypassApps []string `yaml:"bypass_apps,omitempty"`
		// BypassOrgAdmins additionally lets org admins act on matching
		// tags — the audit-visible break-glass, same semantics as the
		// branch-ruleset field (OrganizationAdmin actor, id 0: GitHub
		// ignores the documented 1 on write and returns 0 on read, so
		// 0 is the only drift-free spelling).
		BypassOrgAdmins bool `yaml:"bypass_org_admins,omitempty"`
		// NoBypass declares, deliberately, that nobody bypasses this
		// ruleset: not a team, not an App, not an organization admin.
		// Without it a row naming no bypass team is refused, because a
		// ruleset nobody can step over is usually a forgotten field. It
		// is the shape for tags that must never move or be deleted
		// (`rules: [update, deletion]`). Mutually exclusive with every
		// bypass_* field. The same word and meaning as on a branch
		// ruleset (BranchRuleset.NoBypass).
		NoBypass bool `yaml:"no_bypass,omitempty"`
		// BypassAppsOnly declares, deliberately, that only the Apps of
		// BypassApps bypass this ruleset: no team and no org admin. It is
		// the shape of a repository whose releases only its release bot
		// tags (owner, 2026-11-29: release tags by the release bot only,
		// once the repository has a bot release path). Without it a row
		// naming no bypass team is refused, because an App key can rotate
		// away and a ruleset only an App bypasses has no human way to cut
		// a tag. Needs BypassApps; mutually exclusive with BypassTeams,
		// BypassOrgAdmins and NoBypass.
		BypassAppsOnly bool `yaml:"bypass_apps_only,omitempty"`
		// Ref is the name a row wrote INSTEAD of a body — `tag_rulesets:
		// [release-tags]` — pointing at the org's named ruleset of that
		// name. Set by UnmarshalYAML when the list item is a bare
		// string; replaced by a copy of the definition at load, so it
		// is never set on a Config that Load returned.
		Ref string `yaml:"-"`
	}

	// RepoSettings is both a profile (all fields set) and an override
	// (any subset). Pointers distinguish "not specified" from "false" —
	// the whole reason overrides can be partial.
	RepoSettings struct {
		Visibility          *string `yaml:"visibility,omitempty"`
		HasIssues           *bool   `yaml:"has_issues,omitempty"`
		HasWiki             *bool   `yaml:"has_wiki,omitempty"`
		HasProjects         *bool   `yaml:"has_projects,omitempty"`
		AllowAutoMerge      *bool   `yaml:"allow_auto_merge,omitempty"`
		AllowSquashMerge    *bool   `yaml:"allow_squash_merge,omitempty"`
		AllowMergeCommit    *bool   `yaml:"allow_merge_commit,omitempty"`
		AllowRebaseMerge    *bool   `yaml:"allow_rebase_merge,omitempty"`
		DeleteBranchOnMerge *bool   `yaml:"delete_branch_on_merge,omitempty"`
		AllowUpdateBranch   *bool   `yaml:"allow_update_branch,omitempty"`
		AllowForking        *bool   `yaml:"allow_forking,omitempty"`
		HasDownloads        *bool   `yaml:"has_downloads,omitempty"`
		DefaultBranch       *string `yaml:"default_branch,omitempty"`

		Actions    *ActionsSettings    `yaml:"actions,omitempty"`
		Protection *ProtectionSettings `yaml:"protection,omitempty"`

		// Review is the preset's review gate (see Repo.Review), and the
		// only optional field a preset may leave out: a class of
		// repositories whose gate is still hand-spelled in `protection`
		// has nothing truthful to say here, and a preset forced to
		// guess would state a gate the engine then renders. Repos
		// deviate on the ROW (`review:`), never in `overrides:`.
		Review *string `yaml:"review,omitempty"`
		// ReviewDismissStale is the preset's value for
		// Repo.ReviewDismissStale; the row wins. Only meaningful with
		// `review: required`, and refused on a preset that says
		// otherwise.
		ReviewDismissStale *bool `yaml:"review_dismiss_stale,omitempty"`
		// ReviewBypassTeams is the preset's value for
		// Repo.ReviewBypassTeams; the row wins. Only meaningful with
		// `review: required`, and refused on a preset that says otherwise.
		ReviewBypassTeams *[]string `yaml:"review_bypass_teams,omitempty"`
		// ReviewBypassApps is the preset's value for
		// Repo.ReviewBypassApps; the row wins. Only meaningful with
		// `review: required`, and refused on a preset that says otherwise.
		ReviewBypassApps *[]string `yaml:"review_bypass_apps,omitempty"`
	}

	// ActionsSettings is the repo's GitHub Actions policy.
	ActionsSettings struct {
		AllowedActions             *string `yaml:"allowed_actions,omitempty"`
		DefaultWorkflowPermissions *string `yaml:"default_workflow_permissions,omitempty"`
		CanApprovePullRequests     *bool   `yaml:"can_approve_pull_request_reviews,omitempty"`
	}

	// ProtectionSettings is the default branch's protection rule.
	// Enabled:false means "no protection rule at all" (GitHub 404s), not
	// "an empty rule" — the two are different states.
	ProtectionSettings struct {
		Enabled *bool `yaml:"enabled,omitempty"`
		// RequiredChecks are status-check contexts. A context declared
		// here that no workflow produces blocks every PR forever — see
		// the snapshot's D1.
		RequiredChecks *[]string `yaml:"required_checks,omitempty"`
		// Strict is GitHub's "branch must be up to date before merging".
		// False fleet-wide: the public-repo CI lesson.
		Strict *bool `yaml:"strict,omitempty"`
		// EnforceAdmins applies the rule to admins too.
		EnforceAdmins *bool `yaml:"enforce_admins,omitempty"`
		// RequiredApprovals of 0 means NO review requirement block at all.
		RequiredApprovals *int `yaml:"required_approvals,omitempty"`
		// PullRequestBypassers are actors whose PRs skip the REVIEW
		// requirement (checks stay required). Format: usernames,
		// org/team slugs, or /<app-slug> (the provider's leading-slash
		// convention for Apps — app/<slug> fails to resolve). This is how automation
		// (renovate) automerges its green non-major PRs on a repo
		// whose humans still need review — policy-as-code instead of
		// a bot rubber-stamping approvals. Requires
		// required_approvals > 0 (bypassing a review nobody requires
		// is a config smell the validator rejects).
		PullRequestBypassers    *[]string `yaml:"pull_request_bypassers,omitempty"`
		DismissStaleReviews     *bool     `yaml:"dismiss_stale_reviews,omitempty"`
		RequireCodeOwnerReviews *bool     `yaml:"require_code_owner_reviews,omitempty"`
		RequireConvResolution   *bool     `yaml:"require_conversation_resolution,omitempty"`
		RequireLinearHistory    *bool     `yaml:"require_linear_history,omitempty"`
		RequireSignatures       *bool     `yaml:"require_signatures,omitempty"`
		AllowForcePushes        *bool     `yaml:"allow_force_pushes,omitempty"`
		AllowDeletions          *bool     `yaml:"allow_deletions,omitempty"`
	}

	// EngineCredentials is one org's engine-App credential source:
	// EXACTLY ONE of the fields below. Only the LOCATION is declared —
	// what the three credential values are called inside it is the
	// estate's convention (for SSM, the field names under FieldAppID and
	// friends), because the thing that writes them is the estate's too.
	EngineCredentials struct {
		// SSMPrefix is a prefix in an AWS-SSM-shaped store holding one
		// parameter per credential field.
		SSMPrefix string `yaml:"ssm_prefix,omitempty"`
		// OpenBAO is one KV v2 secret holding all three credential
		// values as properties.
		OpenBAO *OpenBAOSecret `yaml:"openbao,omitempty"`
	}

	// OpenBAOSecret locates one secret in an OpenBAO (or Vault) KV v2
	// mount. Nothing here is a credential: it is a path.
	OpenBAOSecret struct {
		// Namespace is the OpenBAO namespace the mount lives in. Empty
		// means root.
		Namespace string `yaml:"namespace,omitempty"`
		// Mount is the KV v2 mount path.
		Mount string `yaml:"mount"`
		// Path is the secret's path inside the mount, with no `data/`
		// segment: that is the KV v2 API's, not the secret's.
		Path string `yaml:"path"`
	}

	// RunnerGroup is an Actions runner group — the GitHub-side half of
	// the ARC scale-set model (which repos may target which runners).
	RunnerGroup struct {
		Visibility               string   `yaml:"visibility"`
		Repos                    []string `yaml:"repos,omitempty"`
		AllowsPublicRepositories bool     `yaml:"allows_public_repositories,omitempty"`
		RestrictedToWorkflows    bool     `yaml:"restricted_to_workflows,omitempty"`
		SelectedWorkflows        []string `yaml:"selected_workflows,omitempty"`
	}
)

// sameBody reports whether two rulesets would render the same rule —
// everything but the name, which the caller has already matched.
func (r *TagRuleset) sameBody(o *TagRuleset) bool {
	return r.Pattern == o.Pattern &&
		r.BypassOrgAdmins == o.BypassOrgAdmins &&
		r.NoBypass == o.NoBypass &&
		r.BypassAppsOnly == o.BypassAppsOnly &&
		sameStrings(r.EffectiveRules(), o.EffectiveRules()) &&
		sameStrings(r.BypassTeams, o.BypassTeams) &&
		sameStrings(r.BypassApps, o.BypassApps)
}

// TagRuleRules are the three acts a tag ruleset can restrict, in the
// order the engine renders them.
var TagRuleRules = []string{"creation", "update", "deletion"}

// EffectiveRules is the set of acts the ruleset restricts, in
// TagRuleRules order: the row's Rules, or all three when it names none.
func (r *TagRuleset) EffectiveRules() []string {
	if len(r.Rules) == 0 {
		return TagRuleRules
	}

	out := make([]string, 0, len(r.Rules))

	for _, rule := range TagRuleRules {
		if slices.Contains(r.Rules, rule) {
			out = append(out, rule)
		}
	}

	return out
}

func sameStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}

	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}

	return true
}

// tagRulesetKeys are the keys a tag ruleset body may carry. Listed by
// hand because a custom UnmarshalYAML decodes through yaml.Node, which
// does not inherit the loader's KnownFields — and a typo in a ruleset
// that loaded silently would be the one field this file never rejects.
var tagRulesetKeys = map[string]bool{
	"name": true, "pattern": true, "exclude": true, "rules": true, "bypass_teams": true,
	"bypass_apps": true, "bypass_org_admins": true, "no_bypass": true, "bypass_apps_only": true,
}

// UnmarshalYAML lets a row's `tag_rulesets:` item be either a body or
// the NAME of one the org defines (Org.TagRulesets). A bare string is a
// reference; a mapping is a body, decoded strictly.
func (r *TagRuleset) UnmarshalYAML(n *yaml.Node) error {
	if n.Kind == yaml.ScalarNode {
		if n.Value == "" {
			return fmt.Errorf("tag_rulesets: an empty name references nothing")
		}

		*r = TagRuleset{Ref: n.Value}

		return nil
	}

	if n.Kind != yaml.MappingNode {
		return fmt.Errorf("tag_rulesets: each item is a ruleset body or the name of an org-level one")
	}

	for i := 0; i+1 < len(n.Content); i += 2 {
		if key := n.Content[i].Value; !tagRulesetKeys[key] {
			return fmt.Errorf("tag_rulesets: field %s not found in type registry.TagRuleset", key)
		}
	}

	// A named type with no methods, so Decode does not recurse into
	// this function.
	type body TagRuleset

	var b body
	if err := n.Decode(&b); err != nil {
		return err
	}

	*r = TagRuleset(b)

	return nil
}

// InstalledApps is one organization's App installations, as slug → App
// database id: the answer GET /orgs/{org}/installations gives.
//
// It is the registry's only App vocabulary. The library used to carry an
// `apps:` inventory whose load-bearing job was turning a ruleset's App
// NAME into the database id the REST API wants — an id hand-copied into
// a file, stale the moment an App was recreated, and stale silently.
// Live GitHub knows the same fact and cannot be out of date about it, so
// the caller reads it there (pkg/app does, both as the engine App and
// through the operator's CLI) and hands it to BypassAppIDs.
type InstalledApps map[string]int

// The field-name convention an SSM-shaped engine credential follows:
// one parameter per name under EngineCredentials.SSMPrefix. Nothing here
// creates or writes those parameters — whoever holds the App key does
// that — but the engine has to know what to read.
const (
	FieldAppID          = "github-app-id"
	FieldInstallationID = "github-installation-id"
	FieldPrivateKey     = "github-private-key"
)

// Load reads github.yaml from the given filesystem and validates it.
func Load(fsys fs.FS) (*Config, error) {
	c, err := parseConfig(fsys)
	if err != nil {
		return nil, err
	}

	if err := c.finish(); err != nil {
		return nil, err
	}

	return c, nil
}

// parseConfig decodes github.yaml strictly and nothing more.
func parseConfig(fsys fs.FS) (*Config, error) {
	var c Config
	if err := load(fsys, "github.yaml", &c); err != nil {
		// The loader is strict, so a retired key fails here as an
		// anonymous "field not found in type". A reader who wrote
		// `apps:` needs the forwarding address, not the decoder's
		// vocabulary — so say where Apps went before handing the raw
		// error back.
		if orgs := orgsDeclaringApps(fsys); len(orgs) > 0 {
			return nil, fmt.Errorf("github.yaml: org %s: the App vocabulary (`apps:`, `app_prefix:`)"+
				" is no longer part of the registry. An App's existence, its key and its"+
				" installation belong to the credential custodian's catalogue; a ruleset's"+
				" bypass_apps names the App, and the id is resolved from the organization's"+
				" LIVE installations at deploy. Delete the block: %w",
				strings.Join(orgs, ", "), err)
		}

		return nil, err
	}

	if err := c.applyBuiltinPresets(); err != nil {
		return nil, fmt.Errorf("github.yaml: %w", err)
	}

	return &c, nil
}

// finish applies the defaults the file leaves implicit and validates the
// whole. Load runs it on the provider's file; Compose runs it on the file
// with the fragments' rows laid in, so a row is held to the same rules
// whoever wrote it.
func (c *Config) finish() error {
	c.applyDefaultAccess()
	c.applyTeamDefaults()

	if err := c.applyWaivers(); err != nil {
		return fmt.Errorf("github.yaml: %w", err)
	}

	if err := c.resolveTagRulesetRefs(); err != nil {
		return fmt.Errorf("github.yaml: %w", err)
	}

	if err := c.resolveBranchRulesetRefs(); err != nil {
		return fmt.Errorf("github.yaml: %w", err)
	}

	if err := c.Validate(); err != nil {
		return fmt.Errorf("github.yaml: %w", err)
	}

	return nil
}

// applyTeamDefaults fills each team's empty privacy and notification
// fields from the org's defaults. Before validation, so an inherited
// value is checked exactly like a written one. A team that wrote the
// field keeps what it wrote.
func (c *Config) applyTeamDefaults() {
	for _, login := range c.SortedOrgs() {
		org := c.Orgs[login]
		if org.TeamDefaults == nil {
			continue
		}

		for _, slug := range org.SortedTeams() {
			team := org.Teams[slug]
			if team == nil {
				continue
			}

			if team.Privacy == "" {
				team.Privacy = org.TeamDefaults.Privacy
			}

			if team.Notifications == "" {
				team.Notifications = org.TeamDefaults.Notifications
			}
		}
	}
}

// applyWaivers lands each org-level waiver on the row it names, so the
// row is what everything downstream reads. It refuses what would make
// the file say two things: a repo named on its row AND here, a repo
// named under two reasons, a repo that does not exist, and a reason
// with nobody under it.
func (c *Config) applyWaivers() error {
	for _, login := range c.SortedOrgs() {
		org := c.Orgs[login]

		for _, reason := range sortedKeys(org.Waivers) {
			names := org.Waivers[reason]

			if strings.TrimSpace(reason) == "" {
				return fmt.Errorf("org %q: checks_waived: a waiver needs a reason — the exit condition is the whole point", login)
			}

			if len(names) == 0 {
				return fmt.Errorf("org %q: checks_waived %q: names no repository — delete it", login, reason)
			}

			for _, name := range names {
				repo, ok := org.Repos[name]
				if !ok {
					return fmt.Errorf("org %q: checks_waived %q: repo %q is not declared", login, reason, name)
				}

				if repo.ChecksWaived != "" {
					return fmt.Errorf("org %q: checks_waived %q: repo %q is already waived (%q) —"+
						" a repository is waived once, on its row or in the org list, never both",
						login, reason, name, repo.ChecksWaived)
				}

				repo.ChecksWaived = reason
			}
		}
	}

	return nil
}

// resolveTagRulesetRefs turns every by-name reference in a row's
// tag_rulesets into a copy of the org's definition, and gives each
// definition its name from its key. After this, no TagRuleset carries a
// Ref, and the engine sees rows exactly as it did when every body was
// written inline.
func (c *Config) resolveTagRulesetRefs() error {
	for _, login := range c.SortedOrgs() {
		org := c.Orgs[login]

		for _, name := range sortedKeys(org.TagRulesets) {
			def := org.TagRulesets[name]
			if def == nil {
				return fmt.Errorf("org %q: tag_rulesets %q: empty definition", login, name)
			}

			switch {
			case def.Ref != "":
				return fmt.Errorf("org %q: tag_rulesets %q: an org-level ruleset is a body, not a reference", login, name)
			case def.Name != "" && def.Name != name:
				return fmt.Errorf("org %q: tag_rulesets %q: name %q disagrees with the key — the key IS the name; drop the field",
					login, name, def.Name)
			}

			def.Name = name
		}

		for _, repoName := range org.SortedRepos() {
			repo := org.Repos[repoName]

			for i, rs := range repo.TagRulesets {
				if rs == nil {
					continue
				}

				if rs.Ref == "" {
					// A body under an org-defined name is refused only when
					// it is a COPY: that is the duplication this feature
					// exists to end. A body that differs is a one-off that
					// happens to share a display name — rulesets are
					// per-repository objects, and the name is the key of a
					// LIVE resource, so demanding a rename here would force
					// a replacement (and its unprotected window) on a
					// repository whose deviation is the whole point.
					if def, defined := org.TagRulesets[rs.Name]; defined && def.sameBody(rs) {
						return fmt.Errorf("org %q repo %q: tag ruleset %q is a copy of the org-level one —"+
							" reference it by name instead of writing the body again", login, repoName, rs.Name)
					}

					continue
				}

				def, ok := org.TagRulesets[rs.Ref]
				if !ok {
					return fmt.Errorf("org %q repo %q: tag_rulesets references %q, which the org does not define", login, repoName, rs.Ref)
				}

				resolved := *def
				repo.TagRulesets[i] = &resolved
			}
		}
	}

	return nil
}

// applyDefaultAccess gives every repository its org's default bundles
// unless its row decided for itself. Before validation, so an inherited
// bundle name is checked exactly like a written one.
//
// Absent (nil) inherits; an explicit empty list opts out. That asymmetry
// is the whole feature: a row that says nothing takes the estate's
// decision, and a row that means "none" has to say so — which is a
// sentence somebody wrote, not a key somebody forgot.
func (c *Config) applyDefaultAccess() {
	for _, login := range c.SortedOrgs() {
		org := c.Orgs[login]
		if len(org.DefaultAccess) == 0 {
			continue
		}

		for _, name := range org.SortedRepos() {
			if repo := org.Repos[name]; repo.Access == nil {
				repo.Access = org.DefaultAccess
			}
		}
	}
}

// orgsDeclaringApps re-reads the file leniently to name the orgs that
// still carry the retired App vocabulary. Only ever called once a strict
// decode has already failed, so the second parse costs nothing in the
// normal case — and an unreadable or unparseable file simply yields no
// names, leaving the original error to speak.
func orgsDeclaringApps(fsys fs.FS) []string {
	data, err := fs.ReadFile(fsys, "github.yaml")
	if err != nil {
		return nil
	}

	var probe struct {
		Orgs map[string]struct {
			Apps      map[string]any `yaml:"apps"`
			AppPrefix string         `yaml:"app_prefix"`
		} `yaml:"orgs"`
	}

	if err := yaml.Unmarshal(data, &probe); err != nil {
		return nil
	}

	var orgs []string

	for _, login := range sortedKeys(probe.Orgs) {
		if org := probe.Orgs[login]; org.Apps != nil || org.AppPrefix != "" {
			orgs = append(orgs, login)
		}
	}

	return orgs
}

// Validate enforces every registry invariant.
func (c *Config) Validate() error {
	if len(c.Presets) == 0 {
		return fmt.Errorf("at least one settings profile is required")
	}

	for _, bundle := range sortedKeys(c.Access) {
		for team, perm := range c.Access[bundle] {
			if !validPermissions[perm] {
				return fmt.Errorf("access bundle %q: team %q permission %q invalid", bundle, team, perm)
			}
		}
	}

	for _, name := range sortedKeys(c.Presets) {
		if err := validatePreset(name, c.Presets[name]); err != nil {
			return err
		}
	}

	if len(c.Orgs) == 0 {
		return fmt.Errorf("at least one org is required")
	}

	for _, login := range c.SortedOrgs() {
		if err := c.validateOrg(login, c.Orgs[login]); err != nil {
			return err
		}
	}

	return nil
}

// validatePreset checks a preset's VALUES. It no longer demands that a
// preset set every field: a preset is a diff against gitHubDefaults, and
// completeness is a property of the resolved state, which base.go
// guarantees and TestGitHubDefaultsAreComplete pins.
//
// What is still refused is a value that cannot mean what it says, and
// the combinations the engine would obey silently.
func validatePreset(name string, p *RepoSettings) error {
	if !slugPattern.MatchString(name) {
		return fmt.Errorf("preset %q: invalid name", name)
	}

	if p == nil {
		return fmt.Errorf("preset %q: empty", name)
	}

	// Effective values, so a check below reads what the preset MEANS
	// whether it stated a field or inherited it. `p` stays the preset
	// itself: overlay carries settings and not `review`, which is this
	// registry's own vocabulary rather than a GitHub setting, so reading
	// review off the merged copy would skip its validation entirely.
	eff := *gitHubDefaults()
	eff.overlay(p)

	if !validVisibility[*eff.Visibility] {
		return fmt.Errorf("preset %q: visibility %q must be public or private", name, *eff.Visibility)
	}

	if !validAllowedActions[*eff.Actions.AllowedActions] {
		return fmt.Errorf("preset %q: actions.allowed_actions %q invalid", name, *eff.Actions.AllowedActions)
	}

	if !validWorkflowPermissions[*eff.Actions.DefaultWorkflowPermissions] {
		return fmt.Errorf("preset %q: actions.default_workflow_permissions %q must be read or write", name, *eff.Actions.DefaultWorkflowPermissions)
	}

	if n := *eff.Protection.RequiredApprovals; n < 0 || n > 6 {
		return fmt.Errorf("preset %q: protection.required_approvals %d out of range 0..6", name, n)
	}

	if p.Review != nil {
		if !validReview[*p.Review] {
			return fmt.Errorf("preset %q: review %q must be %s or %s", name, *p.Review, ReviewNone, ReviewRequired)
		}

		// One spelling per gate. `review` owns the approval half of the
		// default-branch rule; leaving a preset's classic approval
		// block set too would make the file say two things and the
		// engine obey one of them silently.
		if *eff.Protection.RequiredApprovals != 0 {
			return fmt.Errorf("preset %q: review %q with protection.required_approvals %d —"+
				" review owns the approval gate; set required_approvals to 0",
				name, *p.Review, *eff.Protection.RequiredApprovals)
		}
	}

	if p.ReviewBypassTeams != nil && len(*p.ReviewBypassTeams) > 0 && (p.Review == nil || *p.Review != ReviewRequired) {
		return fmt.Errorf("preset %q: review_bypass_teams needs `review: %s` — they bypass that gate,"+
			" and without one there is nothing to bypass", name, ReviewRequired)
	}

	if p.ReviewBypassTeams != nil {
		if err := validateReviewBypassTeamSlugs(*p.ReviewBypassTeams); err != nil {
			return fmt.Errorf("preset %q: %w", name, err)
		}
	}

	if p.ReviewBypassApps != nil && len(*p.ReviewBypassApps) > 0 && (p.Review == nil || *p.Review != ReviewRequired) {
		return fmt.Errorf("preset %q: review_bypass_apps needs `review: %s` — they bypass that gate,"+
			" and without one there is nothing to bypass", name, ReviewRequired)
	}

	if p.ReviewBypassApps != nil {
		if err := validateReviewBypassApps(*p.ReviewBypassApps); err != nil {
			return fmt.Errorf("preset %q: %w", name, err)
		}
	}

	if p.ReviewDismissStale != nil && *p.ReviewDismissStale && (p.Review == nil || *p.Review != ReviewRequired) {
		return fmt.Errorf("preset %q: review_dismiss_stale needs `review: %s` — it configures that gate,"+
			" and without one there is nothing to dismiss reviews on", name, ReviewRequired)
	}

	return nil
}

// validateEntitlementScope keeps a scope honest: it may only ride
// selected visibility, its rule must name a declared profile, and its
// explicit additions must be repos this org declares (an entitlement
// for a repo that does not exist is a typo hiding a dead grant).
func (c *Config) validateEntitlementScope(login string, org *Org, subject, visibility string, s *EntitlementScope) error {
	if s == nil {
		return nil
	}

	if visibility != "selected" {
		return fmt.Errorf("org %q: %s: scope requires visibility selected (got %q)", login, subject, visibility)
	}

	if s.DerivePreset != "" {
		if _, ok := c.Presets[s.DerivePreset]; !ok {
			return fmt.Errorf("org %q: %s: scope derive_preset %q names no declared preset", login, subject, s.DerivePreset)
		}
	}

	for _, r := range s.Repos {
		if _, ok := org.Repos[r]; !ok {
			return fmt.Errorf("org %q: %s: scope repo %q is not declared", login, subject, r)
		}
	}

	if s.DerivePreset == "" && len(s.Repos) == 0 {
		return fmt.Errorf("org %q: %s: scope declares neither a rule nor repos", login, subject)
	}

	return nil
}

// validateOwners checks the owner whitelist is well-formed.
//
// Case matters more here than it looks: GitHub logins are
// case-insensitive but the drift check compares against what the API
// returns, so two spellings of one owner would read as one declared and
// one undeclared forever. Duplicates are rejected for the same reason —
// a login listed twice would declare two resources for one membership.
func validateOwners(login string, owners []string) error {
	seen := make(map[string]bool, len(owners))

	for _, owner := range owners {
		switch {
		case owner == "":
			return fmt.Errorf("org %q: owners contains an empty login", login)
		case !slugPattern.MatchString(owner):
			return fmt.Errorf("org %q: owner %q is not a valid GitHub login", login, owner)
		case seen[strings.ToLower(owner)]:
			return fmt.Errorf("org %q: owner %q listed twice", login, owner)
		}

		seen[strings.ToLower(owner)] = true
	}

	return nil
}

// validateEngineCredentials refuses an org whose engine App credentials
// are nowhere, or in two places at once. Which of the two an org uses is
// a fact about that org and nothing else reads it, so a caller can
// switch one org's source without touching the other's.
func validateEngineCredentials(login string, creds *EngineCredentials) error {
	switch {
	case creds == nil:
		return fmt.Errorf("org %q: engine_credentials is required: the engine acts as an App, and the caller has to know where its credentials are", login)
	case creds.SSMPrefix == "" && creds.OpenBAO == nil:
		return fmt.Errorf("org %q: engine_credentials names no source: set ssm_prefix or openbao", login)
	case creds.SSMPrefix != "" && creds.OpenBAO != nil:
		return fmt.Errorf("org %q: engine_credentials names both ssm_prefix and openbao: exactly one, so a read cannot pick the stale one", login)
	case creds.OpenBAO != nil && creds.OpenBAO.Mount == "":
		return fmt.Errorf("org %q: engine_credentials.openbao.mount is required", login)
	case creds.OpenBAO != nil && creds.OpenBAO.Path == "":
		return fmt.Errorf("org %q: engine_credentials.openbao.path is required", login)
	case creds.OpenBAO != nil && strings.Contains(creds.OpenBAO.Path, "/data/"):
		return fmt.Errorf("org %q: engine_credentials.openbao.path %q carries the KV v2 API's `data/` segment: name the secret, not the endpoint",
			login, creds.OpenBAO.Path)
	}

	return nil
}

// Describe names an engine credential source for an error message or a
// log line: the kind and the location, never a value.
func (e *EngineCredentials) Describe() string {
	switch {
	case e == nil:
		return "no declared source"
	case e.OpenBAO != nil:
		return "openbao " + e.OpenBAO.String()
	default:
		return "ssm " + e.SSMPrefix
	}
}

// String is the secret's location, written the way an operator would
// look it up: namespace, mount, path.
func (s *OpenBAOSecret) String() string {
	namespace := s.Namespace
	if namespace == "" {
		namespace = "root"
	}

	return namespace + "/" + s.Mount + "/" + s.Path
}

func (c *Config) validateOrg(login string, org *Org) error {
	if !slugPattern.MatchString(login) {
		return fmt.Errorf("org %q: invalid login", login)
	}

	if org == nil {
		return fmt.Errorf("org %q: empty row", login)
	}

	if org.Settings == nil {
		return fmt.Errorf("org %q: settings are required", login)
	}

	if err := c.validateCeiling(login, org); err != nil {
		return err
	}

	// Checked here and not only where it is inherited: a default every
	// row happens to override today is still a typo, and one nobody
	// notices until the row that would have used it is added.
	for _, bundle := range org.DefaultAccess {
		if _, ok := c.Access[bundle]; !ok {
			return fmt.Errorf("org %q: default_access %q names no declared access bundle", login, bundle)
		}
	}

	if d := org.TeamDefaults; d != nil {
		if d.Privacy != "" && !validPrivacy[d.Privacy] {
			return fmt.Errorf("org %q: team_defaults.privacy %q must be closed or secret", login, d.Privacy)
		}

		if d.Notifications != "" && !validNotifications[d.Notifications] {
			return fmt.Errorf("org %q: team_defaults.notifications %q must be enabled or disabled", login, d.Notifications)
		}
	}

	// An org-level ruleset is held to the same rules as a row's, whether
	// or not any row references it yet: a definition that would fail on
	// first use is a trap somebody else springs.
	for _, name := range sortedKeys(org.TagRulesets) {
		if err := validateTagRuleset(login, "tag_rulesets", org, org.TagRulesets[name], name); err != nil {
			return err
		}
	}

	if err := org.Gates.validate(login, org); err != nil {
		return err
	}

	for _, name := range sortedKeys(org.BranchRulesets) {
		rs := org.BranchRulesets[name]
		if rs == nil {
			return fmt.Errorf("org %q branch_rulesets %q: empty definition", login, name)
		}

		if rs.Ref != "" {
			return fmt.Errorf("org %q branch_rulesets %q: an org-level ruleset is a body, not a reference", login, name)
		}

		if err := validateBranchRuleset(login, "branch_rulesets", org, rs); err != nil {
			return err
		}
	}

	for _, reason := range sortedKeys(org.Waivers) {
		for _, name := range org.Waivers[reason] {
			if _, ok := org.Repos[name]; !ok {
				return fmt.Errorf("org %q: checks_waived %q: repo %q is not declared", login, reason, name)
			}
		}
	}

	if p := org.Settings.DefaultRepositoryPermission; p != "none" && p != "read" && p != "write" && p != "admin" {
		return fmt.Errorf("org %q: default_repository_permission %q must be none, read, write or admin", login, p)
	}

	if org.Settings.Actions != nil {
		for _, name := range sortedKeys(org.Settings.Actions.Variables) {
			if err := c.validateEntitlementScope(login, org, "variable "+name,
				org.Settings.Actions.Variables[name].Visibility,
				org.Settings.Actions.Variables[name].Scope); err != nil {
				return err
			}
		}

		for _, name := range sortedKeys(org.Settings.Actions.Secrets) {
			s := org.Settings.Actions.Secrets[name]
			if v := s.Visibility; v != "" && v != "private" && v != "selected" && v != "all" {
				return fmt.Errorf("org %q: secret %s: visibility %q must be private, selected or all", login, name, v)
			}

			if s.Adopt != "" && s.Adopt != AdoptOverwrite {
				return fmt.Errorf("org %q: secret %s: adopt %q must be %q, the only value it takes (or leave it out)", login, name, s.Adopt, AdoptOverwrite)
			}

			if err := c.validateEntitlementScope(login, org, "secret "+name, s.Visibility, s.Scope); err != nil {
				return err
			}
		}
	}

	// The location's SHAPE (e.g. a "/secrets/" mirror convention, or
	// which namespace an estate keeps App keys in) is the consuming
	// estate's rule, asserted in its own registry tests; the library
	// requires only that exactly one engine credential source exists,
	// so a read can never silently pick the wrong one.
	if err := validateEngineCredentials(login, org.EngineCredentials); err != nil {
		return err
	}

	if err := validateOwners(login, org.Owners); err != nil {
		return err
	}

	if a := org.Settings.Actions; a != nil {
		if !validAllowedActions[a.AllowedActions] {
			return fmt.Errorf("org %q: settings.actions.allowed_actions %q invalid", login, a.AllowedActions)
		}

		if e := a.EnabledRepositories; e != "all" && e != "none" && e != "selected" {
			return fmt.Errorf("org %q: settings.actions.enabled_repositories %q must be all, none or selected", login, e)
		}

		if !validWorkflowPermissions[a.DefaultWorkflowPermissions] {
			return fmt.Errorf("org %q: settings.actions.default_workflow_permissions %q must be read or write", login, a.DefaultWorkflowPermissions)
		}
	}

	if err := org.validateTeams(login); err != nil {
		return err
	}

	if err := c.validateRepos(login, org); err != nil {
		return err
	}

	return org.validateRunnerGroups(login)
}

// validateTeams checks the team graph: known parents, no cycles, and the
// GitHub rule that a nested team cannot be secret.
func (o *Org) validateTeams(login string) error {
	for _, slug := range o.SortedTeams() {
		team := o.Teams[slug]

		if !slugPattern.MatchString(slug) {
			return fmt.Errorf("org %q team %q: invalid slug", login, slug)
		}

		if team == nil {
			return fmt.Errorf("org %q team %q: empty row", login, slug)
		}

		if team.Privacy != "" && !validPrivacy[team.Privacy] {
			return fmt.Errorf("org %q team %q: privacy %q must be closed or secret", login, slug, team.Privacy)
		}

		if team.Notifications != "" && !validNotifications[team.Notifications] {
			return fmt.Errorf("org %q team %q: notifications %q must be enabled or disabled", login, slug, team.Notifications)
		}

		if team.Parent == "" {
			continue
		}

		if _, ok := o.Teams[team.Parent]; !ok {
			return fmt.Errorf("org %q team %q: unknown parent %q", login, slug, team.Parent)
		}

		if team.Privacy == PrivacySecret {
			return fmt.Errorf("org %q team %q: a nested team cannot be secret (GitHub rule)", login, slug)
		}
	}

	return o.detectTeamCycles(login)
}

func (o *Org) detectTeamCycles(login string) error {
	for _, slug := range o.SortedTeams() {
		seen := map[string]bool{slug: true}

		for cur := o.Teams[slug].Parent; cur != ""; cur = o.Teams[cur].Parent {
			if seen[cur] {
				return fmt.Errorf("org %q team %q: parent cycle through %q", login, slug, cur)
			}

			seen[cur] = true
		}
	}

	return nil
}

// validateSecretScanning refuses the one contradiction a row can state:
// push protection scans a push with secret scanning, so it cannot be on
// with scanning declared off. Unset scanning is not "off": it is GitHub's
// value, which the registry does not know.
func validateSecretScanning(repo *Repo) error {
	if repo.SecretScanningPushProtection != nil && *repo.SecretScanningPushProtection &&
		repo.SecretScanning != nil && !*repo.SecretScanning {
		return errors.New("secret_scanning_push_protection: true needs secret scanning, but secret_scanning is false —" +
			" set secret_scanning: true, or secret_scanning_push_protection: false")
	}

	return nil
}

// validateHomepage accepts empty (nothing declared) or an absolute
// https URL with a host and no surrounding whitespace.
func validateHomepage(v string) error {
	if v == "" {
		return nil
	}

	u, err := url.Parse(v)
	if err != nil || u.Scheme != "https" || u.Host == "" || strings.TrimSpace(v) != v {
		return fmt.Errorf("homepage %q must be an absolute https:// URL or empty", v)
	}

	return nil
}

func (c *Config) validateRepos(login string, org *Org) error {
	if err := validateSecurityConfigurationName(org, org.DefaultSecurityConfiguration); err != nil {
		return fmt.Errorf("org %q default_security_configuration: %w", login, err)
	}

	for _, name := range org.SortedRepos() {
		repo := org.Repos[name]

		if !repoNamePattern.MatchString(name) {
			return fmt.Errorf("org %q repo %q: invalid name", login, name)
		}

		if repo == nil {
			return fmt.Errorf("org %q repo %q: empty row", login, name)
		}

		if _, ok := c.Presets[repo.Preset]; !ok {
			return fmt.Errorf("org %q repo %q: unknown preset %q", login, name, repo.Preset)
		}

		if repo.Overrides != nil && repo.Reason == "" {
			return fmt.Errorf("org %q repo %q: overrides require a reason (which keep-or-fix decision made this deviation deliberate)", login, name)
		}

		if err := validateHomepage(repo.Homepage); err != nil {
			return fmt.Errorf("org %q repo %q: %w", login, name, err)
		}

		if err := validateSecurityConfigurationName(org, repo.SecurityConfiguration); err != nil {
			return fmt.Errorf("org %q repo %q security_configuration: %w", login, name, err)
		}

		if err := validateSecretScanning(repo); err != nil {
			return fmt.Errorf("org %q repo %q: %w", login, name, err)
		}

		if repo.Review != "" && !validReview[repo.Review] {
			return fmt.Errorf("org %q repo %q: review %q must be %s or %s", login, name, repo.Review, ReviewNone, ReviewRequired)
		}

		// `review` is a row field, never an override: an override
		// carries a reason and merges into the settings, and a second
		// place to say the same thing is how the two drift apart.
		if repo.Overrides != nil && repo.Overrides.Review != nil {
			return fmt.Errorf("org %q repo %q: review belongs on the repository row, not in overrides —"+
				" write `review: %s` next to `preset:`", login, name, *repo.Overrides.Review)
		}

		if repo.Overrides != nil && repo.Overrides.ReviewBypassTeams != nil {
			return fmt.Errorf("org %q repo %q: review_bypass_teams belongs on the repository row, not in overrides —"+
				" write it next to `review:`", login, name)
		}

		if repo.Overrides != nil && repo.Overrides.ReviewBypassApps != nil {
			return fmt.Errorf("org %q repo %q: review_bypass_apps belongs on the repository row, not in overrides —"+
				" write it next to `review:`", login, name)
		}

		// Same reasoning as `review`: a row field, never an override.
		if repo.Overrides != nil && repo.Overrides.ReviewDismissStale != nil {
			return fmt.Errorf("org %q repo %q: review_dismiss_stale belongs on the repository row, not in overrides —"+
				" write it next to `review:`", login, name)
		}

		for team, perm := range repo.Teams {
			if _, ok := org.Teams[team]; !ok {
				return fmt.Errorf("org %q repo %q: grant to unknown team %q", login, name, team)
			}

			if !validPermissions[perm] {
				return fmt.Errorf("org %q repo %q: team %q permission %q invalid", login, name, team, perm)
			}
		}

		// Access bundles must exist, and must grant only to teams the org
		// actually has.
		for _, bundle := range repo.Access {
			grants, ok := c.Access[bundle]
			if !ok {
				return fmt.Errorf("org %q repo %q: unknown access bundle %q", login, name, bundle)
			}

			for team, perm := range grants {
				if _, ok := org.Teams[team]; !ok {
					return fmt.Errorf("org %q repo %q: access bundle %q grants to team %q, which this org does not have",
						login, name, bundle, team)
				}

				if !validPermissions[perm] {
					return fmt.Errorf("org %q repo %q: access bundle %q gives team %q invalid permission %q",
						login, name, bundle, team, perm)
				}
			}
		}

		if repo.ChecksWaived != "" {
			profileChecks := c.Presets[repo.Preset].Protection
			if profileChecks == nil || profileChecks.RequiredChecks == nil || len(*profileChecks.RequiredChecks) == 0 {
				return fmt.Errorf("org %q repo %q: checks_waived, but preset %q requires no checks — the waiver has outlived its cause and should be deleted",
					login, name, repo.Preset)
			}
		}

		if err := validateTagRulesets(login, name, org, repo); err != nil {
			return err
		}

		if err := validateWorkflowOnlyTags(login, name, repo); err != nil {
			return err
		}

		if err := validateBranchRulesets(login, name, org, repo); err != nil {
			return err
		}

		if err := validateEnvironments(login, name, org, repo); err != nil {
			return err
		}

		if err := validateVariables(login, name, repo); err != nil {
			return err
		}

		// An archived repo declares nothing but the repository itself,
		// so anything that only shapes the resources it no longer has is
		// inert. Silently-inert config is how a row comes to mean
		// something it does not, so say so instead of ignoring it.
		if repo.Archived {
			if repo.Overrides != nil {
				return fmt.Errorf("org %q repo %q: archived, so overrides do nothing — GitHub rejects settings"+
					" writes on an archived repository and the engine ignores every settings input."+
					" Delete the overrides, or unarchive", login, name)
			}

			if repo.ChecksWaived != "" {
				return fmt.Errorf("org %q repo %q: archived, so checks_waived does nothing — no branch"+
					" protection is declared for an archived repository. Delete the waiver, or unarchive", login, name)
			}

			if repo.Review != "" {
				return fmt.Errorf("org %q repo %q: archived, so review does nothing — an archived repository"+
					" is read-only and takes no pull requests. Delete the field, or unarchive", login, name)
			}

			if repo.ReviewDismissStale != nil {
				return fmt.Errorf("org %q repo %q: archived, so review_dismiss_stale does nothing — an archived"+
					" repository is read-only and takes no pull requests. Delete the field, or unarchive", login, name)
			}

			if repo.ReviewBypassTeams != nil {
				return fmt.Errorf("org %q repo %q: archived, so review_bypass_teams does nothing — an archived"+
					" repository is read-only and takes no pull requests. Delete the field, or unarchive", login, name)
			}

			if repo.ReviewBypassApps != nil {
				return fmt.Errorf("org %q repo %q: archived, so review_bypass_apps does nothing — an archived"+
					" repository is read-only and takes no pull requests. Delete the field, or unarchive", login, name)
			}

			if repo.ImmutableReleases != nil {
				return fmt.Errorf("org %q repo %q: archived, so immutable_releases does nothing — GitHub does not"+
					" write the setting of an archived repository. Delete the field, or unarchive", login, name)
			}

			if repo.SecretScanning != nil || repo.SecretScanningPushProtection != nil {
				return fmt.Errorf("org %q repo %q: archived, so secret_scanning and secret_scanning_push_protection"+
					" do nothing — GitHub rejects settings writes on an archived repository."+
					" Delete the fields, or unarchive", login, name)
			}

			if len(repo.TagRulesets) > 0 {
				return fmt.Errorf("org %q repo %q: archived, so tag_rulesets do nothing — an archived"+
					" repository is read-only and takes no tag pushes to restrict. Delete them, or unarchive", login, name)
			}

			if len(repo.WorkflowOnlyTags) > 0 {
				return fmt.Errorf("org %q repo %q: archived, so workflow_only_tags do nothing — an archived"+
					" repository is read-only and runs no release workflow. Delete them, or unarchive", login, name)
			}

			if len(repo.Environments) > 0 {
				return fmt.Errorf("org %q repo %q: archived, so environments do nothing — an archived"+
					" repository is read-only and runs no deployment. Delete them, or unarchive", login, name)
			}

			if len(repo.Variables) > 0 {
				return fmt.Errorf("org %q repo %q: archived, so variables do nothing — an archived"+
					" repository is read-only and runs no workflow. Delete them, or unarchive", login, name)
			}

			// Protection below is resolved from the profile and never
			// declared for this repo, so the enforces-anything check
			// would judge a rule that does not exist.
			continue
		}

		// Protection that enforces nothing at all is indistinguishable
		// from no protection, but much harder to notice. Blocking force
		// pushes or deletions counts as enforcement — a rule can be
		// meaningful without gating merges, which is exactly the shape a
		// repo lands in while its checks are waived.
		resolved := c.Resolve(repo)

		if err := c.validateReview(login, name, org, repo, resolved); err != nil {
			return err
		}

		prot := resolved.Protection
		if len(prot.PullRequestBypassers) > 0 && prot.RequiredApprovals == 0 {
			return fmt.Errorf("org %q repo %q: pull_request_bypassers with required_approvals 0 —"+
				" there is no review requirement to bypass; delete the bypassers or require approvals", login, name)
		}

		if prot.Enabled && !protectionEnforcesAnything(prot) {
			return fmt.Errorf("org %q repo %q: protection is enabled but enforces nothing — add a requirement, or set protection.enabled: false", login, name)
		}
	}

	return nil
}

// validateReview keeps the review gate to ONE spelling per repository.
//
// The field exists so a reader can answer "how does a pull request
// become a merge here?" from one line. That only holds while the older
// spellings — a classic approval block, a hand-written approval ruleset
// — cannot sit next to it saying something else.
func (c *Config) validateReview(login, name string, org *Org, repo *Repo, resolved Resolved) error {
	// A dismissal flag with no gate to carry it is a setting that does
	// nothing; refuse it rather than let it read as protection. A row
	// that says `review: none` over a preset's `true` must also say
	// `review_dismiss_stale: false`.
	if resolved.Review != ReviewRequired && resolved.ReviewDismissStale {
		return fmt.Errorf("org %q repo %q: review_dismiss_stale is true but review is %q —"+
			" it configures the `review: %s` gate; set review, or set review_dismiss_stale: false",
			login, name, resolved.Review, ReviewRequired)
	}

	if resolved.Review != ReviewRequired && len(resolved.ReviewBypassTeams) > 0 {
		return fmt.Errorf("org %q repo %q: review_bypass_teams %v but review is %q —"+
			" they bypass the `review: %s` gate; set review, or set review_bypass_teams: []",
			login, name, resolved.ReviewBypassTeams, resolved.Review, ReviewRequired)
	}

	if err := validateReviewBypassTeamSlugs(resolved.ReviewBypassTeams); err != nil {
		return fmt.Errorf("org %q repo %q: %w", login, name, err)
	}

	for _, team := range resolved.ReviewBypassTeams {
		if _, ok := org.Teams[team]; !ok {
			return fmt.Errorf("org %q repo %q: review_bypass_teams: team %q is not in this org's teams", login, name, team)
		}
	}

	if resolved.Review != ReviewRequired && len(resolved.ReviewBypassApps) > 0 {
		return fmt.Errorf("org %q repo %q: review_bypass_apps %v but review is %q —"+
			" they bypass the `review: %s` gate; set review, or set review_bypass_apps: []",
			login, name, resolved.ReviewBypassApps, resolved.Review, ReviewRequired)
	}

	// Whether an App is INSTALLED on the org is a live fact, resolved at
	// deploy (InstalledApps.BypassAppIDs), as for every bypass_apps list.
	if err := validateReviewBypassApps(resolved.ReviewBypassApps); err != nil {
		return fmt.Errorf("org %q repo %q: %w", login, name, err)
	}

	if resolved.Review == "" {
		return nil
	}

	// Resolve has already zeroed the classic approval block for a
	// reviewed repo, so the DECLARED value is what has to be judged:
	// otherwise a row that says `review: none` on a preset requiring an
	// approval would quietly drop that approval and read as intended.
	if approvals, bypassers := c.declaredApprovals(repo); resolved.Protection.Enabled {
		if approvals != 0 {
			return fmt.Errorf("org %q repo %q: review %q with protection.required_approvals %d —"+
				" review owns the approval gate; set required_approvals to 0", login, name,
				resolved.Review, approvals)
		}

		if len(bypassers) > 0 {
			return fmt.Errorf("org %q repo %q: review %q with protection.pull_request_bypassers %v —"+
				" review owns the approval gate, and it has no bypass list; delete them", login, name,
				resolved.Review, bypassers)
		}
	}

	for _, rs := range repo.BranchRulesets {
		if rs == nil {
			continue
		}

		if rs.RequiredApprovals > 0 && resolved.Review == ReviewRequired {
			return fmt.Errorf("org %q repo %q: review %q and branch ruleset %q both require approvals —"+
				" delete the ruleset row; `review: %s` renders it", login, name,
				resolved.Review, rs.Name, ReviewRequired)
		}

		// Under `review: none` a hand-written approval gate is allowed for
		// what `review: required` cannot say: an App that writes the
		// default branch by direct push (gitops' Kargo promotion App)
		// and so has no pull request to approve; a team that merges
		// its own pull requests past the gate, in place of the
		// organization admins `required` exempts; or a code owner's
		// review. A gate that says none of these is `review: required`.
		if rs.RequiredApprovals > 0 && !rs.saysWhatReviewCannot() {
			return fmt.Errorf("org %q repo %q: branch ruleset %q requires approvals with no bypass_apps,"+
				" bypass_teams or require_code_owner_review under review %q —"+
				" use `review: %s`; a hand-written approval gate exists for what it cannot say:"+
				" an App that direct-pushes, a bypass team, a code owner's review",
				login, name, rs.Name, resolved.Review, ReviewRequired)
		}

		if rs.Name == ReviewRulesetName {
			return fmt.Errorf("org %q repo %q: branch ruleset %q collides with the one `review` renders —"+
				" rename it, or drop it and let review own the gate", login, name, rs.Name)
		}
	}

	return nil
}

// validateReviewBypassTeamSlugs refuses a bypass team list that is not a
// list of distinct, well-formed slugs. Whether the org has the team is the
// row's question (validateReview), the preset's has no org.
func validateReviewBypassTeamSlugs(teams []string) error {
	seen := make(map[string]bool, len(teams))

	for _, team := range teams {
		switch {
		case !slugPattern.MatchString(team):
			return fmt.Errorf("review_bypass_teams: %q is not a team slug", team)
		case seen[team]:
			return fmt.Errorf("review_bypass_teams: %q is listed twice", team)
		}

		seen[team] = true
	}

	return nil
}

// validateReviewBypassApps refuses a bypass App list that is not a list of
// distinct, well-formed App slugs, with the id spelling `bypass_apps`
// refuses. Whether the App is installed on the org is answered at deploy,
// where the answer is authoritative (see refuseAppIDSpellings).
func validateReviewBypassApps(apps []string) error {
	seen := make(map[string]bool, len(apps))

	for _, app := range apps {
		if err := refuseAppIDSpelling(app); err != nil {
			return fmt.Errorf("review_bypass_apps: %w", err)
		}

		switch {
		case !slugPattern.MatchString(app):
			return fmt.Errorf("review_bypass_apps: %q is not an App slug", app)
		case seen[app]:
			return fmt.Errorf("review_bypass_apps: %q is listed twice", app)
		}

		seen[app] = true
	}

	return nil
}

// declaredApprovals is the classic approval block a repo row DECLARES —
// its preset's, with its own override on top — before Resolve answers
// for it on behalf of `review`.
func (c *Config) declaredApprovals(repo *Repo) (int, []string) {
	var (
		approvals int
		bypassers []string
	)

	if preset := c.Presets[repo.Preset]; preset != nil && preset.Protection != nil {
		approvals = derefInt(preset.Protection.RequiredApprovals)
		bypassers = derefStrings(preset.Protection.PullRequestBypassers)
	}

	if repo.Overrides != nil && repo.Overrides.Protection != nil {
		if p := repo.Overrides.Protection.RequiredApprovals; p != nil {
			approvals = *p
		}

		if p := repo.Overrides.Protection.PullRequestBypassers; p != nil {
			bypassers = *p
		}
	}

	return approvals, bypassers
}

// validateTagRulesets checks one repo's tag_rulesets rows: named,
// tag-scoped, and bypassable by at least one existing team — a ruleset
// nobody can bypass does not protect the namespace, it bricks it —
// unless the row says `no_bypass: true`, the deliberate form.
func validateTagRulesets(login, name string, org *Org, repo *Repo) error {
	seen := make(map[string]bool, len(repo.TagRulesets))

	for i, rs := range repo.TagRulesets {
		if rs != nil && rs.Ref != "" {
			// Load resolves references before validating; a Config built
			// by hand and validated directly still has to be told.
			return fmt.Errorf("org %q repo %q: tag_rulesets[%d] references %q, which was never resolved —"+
				" load the registry with Load, or write the body", login, name, i, rs.Ref)
		}

		if rs == nil || rs.Name == "" {
			return fmt.Errorf("org %q repo %q: tag_rulesets[%d]: name is required", login, name, i)
		}

		if seen[rs.Name] {
			return fmt.Errorf("org %q repo %q: tag ruleset %q declared twice", login, name, rs.Name)
		}

		seen[rs.Name] = true

		if err := validateTagRuleset(login, "repo "+name, org, rs, rs.Name); err != nil {
			return err
		}
	}

	return nil
}

// validateTagRuleset holds one ruleset body, wherever it was written, to
// the rules a tag ruleset must satisfy. `where` names the place for the
// error: a repository row, or the org's own list.
func validateTagRuleset(login, where string, org *Org, rs *TagRuleset, name string) error {
	if rs == nil {
		return fmt.Errorf("org %q %s: tag ruleset %q: empty", login, where, name)
	}

	if !strings.HasPrefix(rs.Pattern, "refs/tags/") {
		return fmt.Errorf("org %q %s: tag ruleset %q: pattern %q must start with refs/tags/",
			login, where, name, rs.Pattern)
	}

	seen := map[string]bool{}

	for _, ex := range rs.Exclude {
		switch {
		case !strings.HasPrefix(ex, "refs/tags/"):
			return fmt.Errorf("org %q %s: tag ruleset %q: exclude %q must start with refs/tags/",
				login, where, name, ex)
		case ex == rs.Pattern:
			return fmt.Errorf("org %q %s: tag ruleset %q: exclude %q equals the pattern, so the ruleset covers nothing",
				login, where, name, ex)
		case seen[ex]:
			return fmt.Errorf("org %q %s: tag ruleset %q: exclude %q is listed twice",
				login, where, name, ex)
		}

		seen[ex] = true
	}

	if err := validateTagRules(login, where, name, rs); err != nil {
		return err
	}

	switch {
	case rs.NoBypass && (len(rs.BypassTeams) > 0 || len(rs.BypassApps) > 0 || rs.BypassOrgAdmins || rs.BypassAppsOnly):
		return fmt.Errorf("org %q %s: tag ruleset %q: no_bypass contradicts the bypass_teams, bypass_apps,"+
			" bypass_org_admins or bypass_apps_only it also names — keep one", login, where, name)
	case rs.BypassAppsOnly && len(rs.BypassApps) == 0:
		return fmt.Errorf("org %q %s: tag ruleset %q: bypass_apps_only names no App in bypass_apps,"+
			" so nobody could act on a matching tag", login, where, name)
	case rs.BypassAppsOnly && (len(rs.BypassTeams) > 0 || rs.BypassOrgAdmins):
		return fmt.Errorf("org %q %s: tag ruleset %q: bypass_apps_only contradicts the bypass_teams"+
			" or bypass_org_admins it also names — keep one", login, where, name)
	case !rs.NoBypass && !rs.BypassAppsOnly && len(rs.BypassTeams) == 0:
		return fmt.Errorf("org %q %s: tag ruleset %q: at least one bypass team is required —"+
			" with none, nobody can ever act on a matching tag. A ruleset nobody may bypass,"+
			" deliberately, says `no_bypass: true`; one only its release Apps bypass says"+
			" `bypass_apps_only: true`", login, where, name)
	}

	for _, team := range rs.BypassTeams {
		if _, ok := org.Teams[team]; !ok {
			return fmt.Errorf("org %q %s: tag ruleset %q: bypass team %q is not in this org's teams",
				login, where, name, team)
		}
	}

	// Only the SPELLING is checkable here. Whether the App is
	// installed is a question for live GitHub, and the load path has
	// no credentials — so the existence half runs at deploy, where
	// the answer is authoritative rather than a copy of it.
	if err := refuseAppIDSpellings(rs.BypassApps); err != nil {
		return fmt.Errorf("org %q %s: tag ruleset %q: %w", login, where, name, err)
	}

	return nil
}

// validateTagRules holds a ruleset's `rules:` to a non-empty, repeat-free
// subset of creation, update and deletion. An omitted key is the default
// (all three); an explicit empty list is refused, because it would
// restrict nothing.
func validateTagRules(login, where, name string, rs *TagRuleset) error {
	if rs.Rules == nil {
		return nil
	}

	if len(rs.Rules) == 0 {
		return fmt.Errorf("org %q %s: tag ruleset %q: rules is empty, so the ruleset restricts nothing —"+
			" list creation, update and/or deletion, or drop the key for all three", login, where, name)
	}

	seen := map[string]bool{}

	for _, rule := range rs.Rules {
		switch {
		case !slices.Contains(TagRuleRules, rule):
			return fmt.Errorf("org %q %s: tag ruleset %q: rules entry %q is not one of creation, update, deletion",
				login, where, name, rule)
		case seen[rule]:
			return fmt.Errorf("org %q %s: tag ruleset %q: rules entry %q is listed twice", login, where, name, rule)
		}

		seen[rule] = true
	}

	return nil
}

// validateBranchRulesets checks one repo's branch_rulesets rows: named,
// enforcing something, and bypassable — without a bypass the gate
// belongs in classic protection (see the BranchRuleset field comment).
func validateBranchRulesets(login, name string, org *Org, repo *Repo) error {
	where := fmt.Sprintf("repo %q", name)
	seen := make(map[string]bool, len(repo.BranchRulesets))

	for i, rs := range repo.BranchRulesets {
		switch {
		case rs != nil && rs.Ref != "":
			// Load resolves references before validating; a Config built
			// by hand and validated directly still has to be told.
			return fmt.Errorf("org %q repo %q: branch_rulesets[%d] references %q, which was never resolved —"+
				" load the registry with Load, or write the body", login, name, i, rs.Ref)
		case rs == nil || rs.Name == "":
			return fmt.Errorf("org %q repo %q: branch_rulesets[%d]: name is required", login, name, i)
		case seen[rs.Name]:
			// Two rulesets of one name are one live resource: the engine
			// keys it on repository + name.
			return fmt.Errorf("org %q repo %q: branch ruleset %q declared twice", login, name, rs.Name)
		}

		seen[rs.Name] = true

		if err := validateBranchRuleset(login, where, org, rs); err != nil {
			return err
		}
	}

	return nil
}

// validateBranchRuleset holds one ruleset body, wherever it was written, to
// the rules a branch ruleset must satisfy. `where` names the place for the
// error: a repository row, or the org's own list.
func validateBranchRuleset(login, where string, org *Org, rs *BranchRuleset) error {
	switch {
	case rs.Pattern == "":
		return fmt.Errorf("org %q %s: branch ruleset %q: pattern is required", login, where, rs.Name)
	case !rs.enforcesSomething():
		return fmt.Errorf("org %q %s: branch ruleset %q: required_approvals must be positive,"+
			" required_checks non-empty, or a rule (require_pull_request, block_deletion,"+
			" block_force_push, restrict_updates, merge_queue) set — a ruleset enforcing nothing is noise", login, where, rs.Name)
	case rs.NoBypass && rs.hasBypass():
		return fmt.Errorf("org %q %s: branch ruleset %q: no_bypass contradicts the bypass_apps,"+
			" bypass_org_admins or bypass_teams it also names — keep one", login, where, rs.Name)
	case !rs.NoBypass && !rs.hasBypass():
		return fmt.Errorf("org %q %s: branch ruleset %q: a bypass is required (bypass_apps,"+
			" bypass_org_admins or bypass_teams) — without one this belongs in classic protection."+
			" A ruleset nobody may bypass, on a branch classic protection cannot reach, says"+
			" `no_bypass: true`", login, where, rs.Name)
	case len(rs.AllowedMergeMethods) > 0 && !rs.requiresPullRequest():
		return fmt.Errorf("org %q %s: branch ruleset %q: allowed_merge_methods is a setting of the"+
			" pull_request rule — add require_pull_request: true or required_approvals", login, where, rs.Name)
	case rs.RequireCodeOwnerReview && !rs.requiresPullRequest():
		return fmt.Errorf("org %q %s: branch ruleset %q: require_code_owner_review is a setting of the"+
			" pull_request rule — add required_approvals or require_pull_request: true", login, where, rs.Name)
	case rs.RestrictUpdates && rs.NoBypass:
		return fmt.Errorf("org %q %s: branch ruleset %q: restrict_updates with no_bypass freezes the"+
			" branch for everybody — name who may merge (bypass_teams, bypass_apps or bypass_org_admins)",
			login, where, rs.Name)
	case rs.UpdateAllowsFetchAndMerge && !rs.RestrictUpdates:
		return fmt.Errorf("org %q %s: branch ruleset %q: update_allows_fetch_and_merge is a setting of"+
			" the update rule — add restrict_updates: true", login, where, rs.Name)
	case rs.StrictChecks && len(rs.RequiredChecks) == 0:
		return fmt.Errorf("org %q %s: branch ruleset %q: strict_checks needs required_checks —"+
			" there is no check to be strict about", login, where, rs.Name)
	}

	for _, method := range rs.AllowedMergeMethods {
		if !validMergeMethods[method] {
			return fmt.Errorf("org %q %s: branch ruleset %q: allowed_merge_methods %q is not one of"+
				" merge, squash, rebase", login, where, rs.Name, method)
		}
	}

	for _, team := range rs.BypassTeams {
		if _, ok := org.Teams[team]; !ok {
			return fmt.Errorf("org %q %s: branch ruleset %q: bypass team %q is not in this org's teams",
				login, where, rs.Name, team)
		}
	}

	// See validateTagRulesets: spelling at load, existence at deploy.
	if err := refuseAppIDSpellings(rs.BypassApps); err != nil {
		return fmt.Errorf("org %q %s: branch ruleset %q: %w", login, where, rs.Name, err)
	}

	if err := rs.MergeQueue.validate(); err != nil {
		return fmt.Errorf("org %q %s: branch ruleset %q: merge_queue: %w", login, where, rs.Name, err)
	}

	return nil
}

// validMergeMethods are the spellings a pull_request rule's
// allowed_merge_methods takes, lower-case as GitHub writes them.
var validMergeMethods = map[string]bool{"merge": true, "squash": true, "rebase": true}

// requiresPullRequest reports whether the ruleset carries the pull_request
// rule: approvals ask for it, or the row says so with no approvals.
func (rs *BranchRuleset) requiresPullRequest() bool {
	return rs.RequiredApprovals > 0 || rs.RequirePullRequest
}

// saysWhatReviewCannot reports whether an approval ruleset carries
// something the `review: required` gate has no spelling for: a bypass
// App, a bypass team (the gate's only bypass is the organization admins)
// or a code owner's review.
func (rs *BranchRuleset) saysWhatReviewCannot() bool {
	return len(rs.BypassApps) > 0 || len(rs.BypassTeams) > 0 || rs.RequireCodeOwnerReview
}

// hasBypass reports whether the ruleset names any bypass actor.
func (rs *BranchRuleset) hasBypass() bool {
	return len(rs.BypassApps) > 0 || rs.BypassOrgAdmins || len(rs.BypassTeams) > 0
}

// enforcesSomething reports whether the ruleset renders at least one rule.
func (rs *BranchRuleset) enforcesSomething() bool {
	return rs.requiresPullRequest() || len(rs.RequiredChecks) > 0 ||
		rs.BlockDeletion || rs.BlockForcePush || rs.RestrictUpdates || rs.MergeQueue != nil
}

// BypassAppIDs resolves ruleset bypass App names to the GitHub App
// DATABASE ids the REST API takes as Integration bypass actors.
//
// The receiver IS the scope: one organization's live installations.
// A ruleset on a repository in that organization can only name an App
// installed on it, which is the same question GitHub asks when the
// actor is written — so a name that resolves here is an actor that
// works, and a name that does not is a deploy that stops.
//
// An unknown name is an ERROR and never an empty slice. Silently
// dropping an unresolvable bypass actor is precisely the failure this
// vocabulary exists to prevent: the ruleset stays, the actor does not,
// and nothing says so until a release act is refused.
func (installed InstalledApps) BypassAppIDs(names []string) ([]int, error) {
	if len(names) == 0 {
		return nil, nil
	}

	ids := make([]int, 0, len(names))

	for _, appName := range names {
		if err := refuseAppIDSpelling(appName); err != nil {
			return nil, err
		}

		id, ok := installed[appName]
		if !ok {
			return nil, fmt.Errorf("bypass app %q is not installed on this organization —"+
				" a bypass actor that does not resolve would be dropped, not defaulted."+
				" Install the App on the org (this field takes the App's slug), or drop the name", appName)
		}

		ids = append(ids, id)
	}

	return ids, nil
}

// refuseAppIDSpelling rejects the database-id spelling this field used
// to take. YAML happily reads a bare 4597170 as the string "4597170",
// so without this the old spelling arrives as a name that merely fails
// to resolve — and the reader is told the App is not installed when
// what actually changed is the field's vocabulary.
//
// This is the half of the check that needs no network, so it runs at
// LOAD as well as at deploy: a file that still spells ids is wrong
// before anyone authenticates to anything.
func refuseAppIDSpelling(appName string) error {
	if isAllDigits(appName) {
		return fmt.Errorf("bypass app %q looks like a GitHub App database id:"+
			" this field takes App NAMES (the App's slug on GitHub), and the id is"+
			" resolved from the organization's live installations", appName)
	}

	return nil
}

// refuseAppIDSpellings applies refuseAppIDSpelling to a whole list.
func refuseAppIDSpellings(names []string) error {
	for _, appName := range names {
		if err := refuseAppIDSpelling(appName); err != nil {
			return err
		}
	}

	return nil
}

// isAllDigits reports whether s is a non-empty run of ASCII digits —
// the shape of the database id this field used to take.
func isAllDigits(s string) bool {
	if s == "" {
		return false
	}

	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}

	return true
}

// protectionEnforcesAnything reports whether a rule actually restricts
// anything at all. Blocking force pushes or deletions counts: a rule can
// be meaningful without gating merges, which is exactly the shape a repo
// lands in while its required checks are waived.
func protectionEnforcesAnything(p ResolvedProtection) bool {
	return len(p.RequiredChecks) > 0 ||
		p.RequiredApprovals > 0 ||
		p.EnforceAdmins ||
		!p.AllowForcePushes ||
		!p.AllowDeletions ||
		p.RequireConvResolution ||
		p.RequireLinearHistory ||
		p.RequireSignatures
}

func (o *Org) validateRunnerGroups(login string) error {
	for _, name := range sortedKeys(o.RunnerGroups) {
		group := o.RunnerGroups[name]

		if group == nil {
			return fmt.Errorf("org %q runner group %q: empty row", login, name)
		}

		if err := validateRunnerGroupName(login, name, group); err != nil {
			return err
		}

		if !validRunnerVisibility[group.Visibility] {
			return fmt.Errorf("org %q runner group %q: visibility %q must be all, selected or private", login, name, group.Visibility)
		}

		if group.Visibility != RunnerVisibilitySelected && len(group.Repos) > 0 {
			return fmt.Errorf("org %q runner group %q: only visibility: selected may list repos", login, name)
		}

		for _, repo := range group.Repos {
			if _, ok := o.Repos[repo]; !ok {
				return fmt.Errorf("org %q runner group %q: targets repo %q, which is not an in-scope row", login, name, repo)
			}
		}

		if group.RestrictedToWorkflows && len(group.SelectedWorkflows) == 0 {
			return fmt.Errorf("org %q runner group %q: restricted_to_workflows needs selected_workflows", login, name)
		}

		if !group.RestrictedToWorkflows && len(group.SelectedWorkflows) > 0 {
			return fmt.Errorf("org %q runner group %q: selected_workflows needs restricted_to_workflows: true"+
				" (without it GitHub ignores the list)", login, name)
		}
	}

	return nil
}

// validateRunnerGroupName refuses a name the engine cannot own and a repo
// listed twice.
func validateRunnerGroupName(login, name string, group *RunnerGroup) error {
	// GitHub makes the Default group with the organization and refuses to
	// delete or rename it; a row for it would be a resource that can be
	// imported but never created, and whose name a typo would change.
	if strings.EqualFold(name, runnerGroupDefault) {
		return fmt.Errorf("org %q runner group %q: the Default group is GitHub's own and is not declared", login, name)
	}

	seen := map[string]bool{}

	for _, repo := range group.Repos {
		if seen[repo] {
			return fmt.Errorf("org %q runner group %q: repo %q is listed twice", login, name, repo)
		}

		seen[repo] = true
	}

	return nil
}

// validate checks a merge queue's settings against GitHub's accepted
// ranges, so a bad value fails at load and not as an API error mid-deploy.
// A nil queue is valid: the rule is simply absent.
func (m *MergeQueue) validate() error {
	if m == nil {
		return nil
	}

	switch m.MergeMethod {
	case "", "MERGE", "SQUASH", "REBASE":
	default:
		return fmt.Errorf("merge_method %q is not MERGE, SQUASH or REBASE", m.MergeMethod)
	}

	switch m.GroupingStrategy {
	case "", "ALLGREEN", "HEADGREEN":
	default:
		return fmt.Errorf("grouping_strategy %q is not ALLGREEN or HEADGREEN", m.GroupingStrategy)
	}

	for field, v := range map[string]int{
		"max_entries_to_build":              m.MaxEntriesToBuild,
		"max_entries_to_merge":              m.MaxEntriesToMerge,
		"min_entries_to_merge":              m.MinEntriesToMerge,
		"min_entries_to_merge_wait_minutes": m.MinEntriesToMergeWaitMinutes,
		"check_response_timeout_minutes":    m.CheckResponseTimeoutMinutes,
	} {
		if v < 0 {
			return fmt.Errorf("%s %d is negative", field, v)
		}
	}

	if m.MinEntriesToMerge > 0 && m.MaxEntriesToMerge > 0 && m.MinEntriesToMerge > m.MaxEntriesToMerge {
		return fmt.Errorf("min_entries_to_merge %d exceeds max_entries_to_merge %d", m.MinEntriesToMerge, m.MaxEntriesToMerge)
	}

	return nil
}
