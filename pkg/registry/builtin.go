package registry

// builtin.go — the two presets the library ships.
//
// WHY THE LIBRARY SHIPS ANY. Three estates that run this engine each wrote
// the same two presets, line for line, and every later change to one was
// three pull requests that had to stay in step. A preset is a statement
// about how an estate behaves, and that these two are the same statement
// everywhere is the signal that they are the library's, not the estate's.
//
// WHAT THEY ARE. `private` is a repository of closed code: no issue
// tracker, wiki, project boards or downloads, squash and rebase only,
// auto-merge on, the `check` context required, no approval (`review:
// none`) and no `enforce_admins`. `public` is the same minus what is only
// true of closed code, with rebase as the one merge button and forking on.
//
// WHAT AN ESTATE DOES WITH THEM. Nothing: a registry that omits
// `presets:`, or omits one of these names, gets the built-in. A registry
// that declares a preset of the same name keeps ITS OWN, whole — there is
// no merge between the two, because a preset that is half the library's
// and half the estate's is the thing the one-level rule of doctrine (a
// preset never extends another) exists to prevent. The one declaration
// that is refused is an exact COPY of the built-in: it says nothing the
// library does not, and leaving it in is how three estates came to carry
// the same twelve lines. The fix is to delete it.

import (
	"fmt"
	"reflect"
)

// The names of the built-in presets.
const (
	PresetPrivate = "private"
	PresetPublic  = "public"
)

// BuiltinPresetNames are the presets the library ships, in a fixed order.
func BuiltinPresetNames() []string { return []string{PresetPrivate, PresetPublic} }

// builtinPreset returns a fresh copy of the named built-in preset, or nil
// for a name the library does not ship. A fresh copy each call: resolving a
// repository must never be able to modify what every other one resolves
// against.
func builtinPreset(name string) *RepoSettings {
	actions := func() *ActionsSettings {
		return &ActionsSettings{
			DefaultWorkflowPermissions: ptr(WorkflowPermissionWrit),
			CanApprovePullRequests:     ptr(true),
		}
	}

	protection := func() *ProtectionSettings {
		return &ProtectionSettings{
			Enabled:        ptr(true),
			RequiredChecks: ptr([]string{"check"}),
			// Admins keep the merge-button bypass: a stuck required check
			// must never leave a fix unmergeable.
			EnforceAdmins: ptr(false),
		}
	}

	switch name {
	case PresetPrivate:
		return &RepoSettings{
			Review:              ptr(ReviewNone),
			DefaultBranch:       ptr("master"),
			AllowMergeCommit:    ptr(false),
			AllowAutoMerge:      ptr(true),
			DeleteBranchOnMerge: ptr(true),
			HasIssues:           ptr(false),
			HasWiki:             ptr(false),
			HasProjects:         ptr(false),
			HasDownloads:        ptr(false),
			Actions:             actions(),
			Protection:          protection(),
		}
	case PresetPublic:
		return &RepoSettings{
			Review:              ptr(ReviewNone),
			Visibility:          ptr(VisibilityPublic),
			DefaultBranch:       ptr("master"),
			AllowMergeCommit:    ptr(false),
			AllowSquashMerge:    ptr(false),
			AllowAutoMerge:      ptr(true),
			DeleteBranchOnMerge: ptr(true),
			HasProjects:         ptr(false),
			HasDownloads:        ptr(false),
			AllowForking:        ptr(true),
			Actions:             actions(),
			Protection:          protection(),
		}
	default:
		return nil
	}
}

// applyBuiltinPresets gives the registry the built-in presets it does not
// declare, and refuses a declaration that is only a copy of one.
//
// Run by parseConfig, so Load and Compose both see the same preset table
// before anything reads it (a fragment's ceiling names presets, an
// entitlement scope derives from one).
func (c *Config) applyBuiltinPresets() error {
	if c.Presets == nil {
		c.Presets = map[string]*RepoSettings{}
	}

	for _, name := range BuiltinPresetNames() {
		builtin := builtinPreset(name)

		declared, ok := c.Presets[name]
		if !ok {
			c.Presets[name] = builtin

			continue
		}

		// A null preset (`private:` with nothing under it) is no copy; the
		// validator names it as empty.
		if declared != nil && sameEffectiveSettings(declared, builtin) {
			return fmt.Errorf("preset %q is a copy of the built-in one — delete it: a registry that omits"+
				" it gets exactly this, and one that must differ declares only the difference under"+
				" its own name (it replaces the built-in, it is not merged into it)", name)
		}
	}

	return nil
}

// sameEffectiveSettings reports whether two presets MEAN the same thing:
// resolve to the same settings over GitHub's defaults, and say the same
// about review. Compared on the meaning rather than the spelling, so a copy
// that states a field GitHub already defaults to (`allow_forking: false`)
// is still a copy.
func sameEffectiveSettings(a, b *RepoSettings) bool {
	ea, eb := *gitHubDefaults(), *gitHubDefaults()
	ea.overlay(a)
	eb.overlay(b)

	return reflect.DeepEqual(ea, eb) &&
		derefString(a.Review) == derefString(b.Review) &&
		derefBool(a.ReviewDismissStale) == derefBool(b.ReviewDismissStale)
}
