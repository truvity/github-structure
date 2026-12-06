package registry_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	registry "github.com/truvity/github-structure/pkg/registry"
)

// withOrgSecrets adds an org secrets block under the minimal registry's
// settings.actions.
func withOrgSecrets(t *testing.T, block string) (*registry.Config, error) {
	t.Helper()

	return load(t, strings.Replace(minimal,
		"        can_approve_pull_request_reviews: true\n",
		"        can_approve_pull_request_reviews: true\n        secrets:\n"+block, 1))
}

// `adopt: overwrite` loads, and a secret that says nothing keeps the empty
// value, which is "held" for the controller (sluis ADR 0082 D3).
func TestOrgSecretAdopt(t *testing.T) {
	cases := map[string]struct {
		block string
		want  string
	}{
		"adopt: overwrite": {"          NPM_AUTH:\n            adopt: overwrite\n", registry.AdoptOverwrite},
		"adopt with a scope": {
			"          NPM_AUTH:\n            visibility: selected\n            adopt: overwrite\n" +
				"            scope:\n              repos: [widget]\n",
			registry.AdoptOverwrite,
		},
		"no adopt":                  {"          NPM_AUTH:\n            visibility: private\n", ""},
		"an empty row says nothing": {"          NPM_AUTH: {}\n", ""},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			cfg, err := withOrgSecrets(t, tc.block)
			require.NoError(t, err)

			assert.Equal(t, tc.want, cfg.Orgs["acme"].Settings.Actions.Secrets["NPM_AUTH"].Adopt)
		})
	}
}

// Any other value is refused at load, with the one value named.
func TestOrgSecretAdoptRefusals(t *testing.T) {
	cases := map[string]struct {
		block string
		want  string
	}{
		"match":            {"          NPM_AUTH:\n            adopt: match\n", `adopt "match" must be "overwrite"`},
		"true":             {"          NPM_AUTH:\n            adopt: true\n", `adopt "true" must be "overwrite"`},
		"wrong case":       {"          NPM_AUTH:\n            adopt: Overwrite\n", `adopt "Overwrite" must be "overwrite"`},
		"a list":           {"          NPM_AUTH:\n            adopt: [NPM_AUTH]\n", "cannot unmarshal !!seq into string"},
		"names the secret": {"          NPM_AUTH:\n            adopt: always\n", "secret NPM_AUTH"},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := withOrgSecrets(t, tc.block)
			require.ErrorContains(t, err, tc.want)
		})
	}
}

// A variable is adopted on an exact match, with no field: `adopt` on one is
// an unknown field, which the strict loader refuses.
func TestOrgVariableTakesNoAdopt(t *testing.T) {
	_, err := load(t, strings.Replace(minimal,
		"        can_approve_pull_request_reviews: true\n",
		"        can_approve_pull_request_reviews: true\n        variables:\n          RUNNER:\n            value: x\n            adopt: overwrite\n", 1))
	require.ErrorContains(t, err, "adopt")
}
