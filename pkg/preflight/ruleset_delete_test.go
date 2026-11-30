package preflight

import (
	"testing"

	"github.com/pulumi/pulumi/sdk/v3/go/common/apitype"
	"github.com/stretchr/testify/assert"

	registry "github.com/truvity/github-structure/pkg/registry"
)

// The ruleset-delete guard exists for the archival wedge, so a plain
// delete on a live, declared, unarchived repository passes (truvity/
// artifacts moving to `release-tags-bot`, 2026-11-30), and everything
// else it guarded stays refused.
func TestWithoutLiveRulesetDeletes(t *testing.T) {
	org := &registry.Org{Repos: map[string]*registry.Repo{
		"live":     {},
		"archived": {Archived: true},
	}}

	del := func(typ, repo string, ops ...string) plannedReplace {
		p := plannedReplace{urn: typ + "::" + repo, typ: typ, ops: map[string]bool{}, repo: repo}
		for _, op := range ops {
			p.ops[op] = true
		}

		return p
	}

	kept := withoutLiveRulesetDeletes([]plannedReplace{
		del(rulesetType, "live", "delete"),                     // dropped: live, declared
		del(rulesetType, "archived", "delete"),                 // the wedge
		del(rulesetType, "gone", "delete"),                     // row removed
		del(rulesetType, "", "delete"),                         // no repository input
		del(rulesetType, "live", "replace", "delete-replaced"), // a replacement
		del(protectionType, "live", "delete"),                  // protection stays guarded
	}, org)

	var urns []string
	for _, p := range kept {
		urns = append(urns, p.urn)
	}

	assert.Equal(t, []string{
		rulesetType + "::archived",
		rulesetType + "::gone",
		rulesetType + "::",
		rulesetType + "::live",
		protectionType + "::live",
	}, urns)
}

func TestStateRepository(t *testing.T) {
	assert.Empty(t, stateRepository(apitype.StepEventMetadata{}))
	assert.Equal(t, "artifacts", stateRepository(apitype.StepEventMetadata{
		Old: &apitype.StepEventStateMetadata{Inputs: map[string]any{"repository": "artifacts"}},
	}))
}
