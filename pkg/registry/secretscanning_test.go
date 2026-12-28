package registry_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Each setting is a tri-state: unset is not managed, and false is a
// decision. It reaches the resolved state, and an unset one is absent from
// a resolved-state dump.
func TestSecretScanningResolves(t *testing.T) {
	for name, tc := range map[string]struct {
		field          string
		scanning, push *bool
	}{
		"unset":    {"", nil, nil},
		"both on":  {"        secret_scanning: true\n        secret_scanning_push_protection: true\n", ptrBool(true), ptrBool(true)},
		"both off": {"        secret_scanning: false\n        secret_scanning_push_protection: false\n", ptrBool(false), ptrBool(false)},
		"scanning": {"        secret_scanning: true\n", ptrBool(true), nil},
		"push":     {"        secret_scanning_push_protection: true\n", nil, ptrBool(true)},
		"push off": {"        secret_scanning: false\n        secret_scanning_push_protection: false\n", ptrBool(false), ptrBool(false)},
	} {
		t.Run(name, func(t *testing.T) {
			cfg, err := load(t, immutableRow(tc.field))
			require.NoError(t, err)

			got := cfg.Resolve(cfg.Orgs["acme"].Repos["widget"])
			assert.Equal(t, tc.scanning, got.SecretScanning)
			assert.Equal(t, tc.push, got.SecretScanningPushProtection)

			if tc.field == "" {
				dump, err := json.Marshal(got)
				require.NoError(t, err)
				assert.NotContains(t, string(dump), "SecretScanning")
			}
		})
	}
}

func TestPushProtectionRefusedWithScanningOff(t *testing.T) {
	_, err := load(t, immutableRow("        secret_scanning: false\n        secret_scanning_push_protection: true\n"))
	require.Error(t, err)
	assert.Contains(t, err.Error(), `repo "widget": secret_scanning_push_protection: true needs secret scanning`)
	assert.Contains(t, err.Error(), "set secret_scanning: true")
}

func TestSecretScanningRefusedOnArchived(t *testing.T) {
	for _, field := range []string{"secret_scanning: false", "secret_scanning_push_protection: false"} {
		body := strings.Replace(immutableRow("        "+field+"\n"),
			"        preset: public\n", "        preset: public\n        archived: true\n", 1)

		_, err := load(t, body)
		require.Error(t, err, field)
		assert.Contains(t, err.Error(), "archived, so secret_scanning and secret_scanning_push_protection do nothing")
	}
}
