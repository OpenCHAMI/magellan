package cmd

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/openchami/magellan/internal/format"
	"github.com/openchami/magellan/pkg/secrets"
	"github.com/stretchr/testify/require"
)

func TestBMCCommandsRejectCredentialStoreOpenFailure(t *testing.T) {
	t.Setenv("MASTER_KEY", "")
	oldBackend, oldFile := secretsBackend, secretsFile
	oldUser, oldPassword := username, password
	oldFormat, oldCache, oldData, oldConcurrency := collectInputFormat, cachePath, collectDataArgs, concurrency
	t.Cleanup(func() {
		secretsBackend, secretsFile = oldBackend, oldFile
		username, password = oldUser, oldPassword
		collectInputFormat, cachePath, collectDataArgs = oldFormat, oldCache, oldData
		concurrency = oldConcurrency
	})
	secretsBackend, secretsFile = secrets.BackendLocal, filepath.Join(t.TempDir(), "missing.json")
	username, password = "", ""
	collectInputFormat, cachePath, collectDataArgs = format.FORMAT_JSON, "", nil
	stdin, err := os.Open(os.DevNull)
	require.NoError(t, err)
	oldStdin := os.Stdin
	os.Stdin = stdin
	t.Cleanup(func() {
		os.Stdin = oldStdin
		require.NoError(t, stdin.Close())
	})

	t.Run("power", func(t *testing.T) {
		err := PowerCmd.RunE(PowerCmd, []string{"127.0.0.1"})
		require.ErrorContains(t, err, "failed to open credential store: MASTER_KEY environment variable not set")
	})
	t.Run("collect", func(t *testing.T) {
		err := CollectCmd.RunE(CollectCmd, []string{`{"host":"127.0.0.1","port":443,"state":true}`})
		require.ErrorContains(t, err, "failed to open credential store: MASTER_KEY environment variable not set")
	})
	t.Run("both overrides bypass the store", func(t *testing.T) {
		username, password = "review-user", "review-password"
		store, err := setupCredentialStore()
		require.NoError(t, err)
		require.IsType(t, &secrets.StaticStore{}, store)
	})
}
