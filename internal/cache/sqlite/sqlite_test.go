package sqlite

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/jmoiron/sqlx"
	magellan "github.com/openchami/magellan/pkg"
	"github.com/stretchr/testify/require"
)

func TestScannedAssetLifecycle(t *testing.T) {
	path := filepath.Join(t.TempDir(), "assets.db")
	_, err := GetScannedAssets(path)
	require.Error(t, err)
	require.Error(t, InsertScannedAssets(path, nil...))

	a := magellan.RemoteAsset{Host: "https://b", Port: 443, Protocol: "tcp", State: true, Timestamp: time.Unix(2, 0), ServiceType: magellan.BMC}
	b := magellan.RemoteAsset{Host: "https://a", Port: 5000, Protocol: "tcp", State: true, Timestamp: time.Unix(1, 0), ServiceType: magellan.PDU}
	require.NoError(t, InsertScannedAssets(path, a, b))
	got, err := GetScannedAssets(path)
	require.NoError(t, err)
	require.Len(t, got, 2)
	require.Equal(t, b.Host, got[0].Host)
	require.Equal(t, magellan.PDU, got[0].ServiceType)
	require.Equal(t, magellan.BMC, got[1].ServiceType)

	a.State = false
	require.NoError(t, InsertScannedAssets(path, a))
	got, err = GetScannedAssets(path)
	require.NoError(t, err)
	require.False(t, got[1].State)

	require.NoError(t, DeleteScannedAssets(path, a))
	got, err = GetScannedAssets(path)
	require.NoError(t, err)
	require.Len(t, got, 1)
	require.Error(t, DeleteScannedAssets(path, nil...))
}

func TestLegacyCacheUpgrade(t *testing.T) {
	path := filepath.Join(t.TempDir(), "legacy.db")
	db, err := sqlx.Open(SQLITE_DRIVER, path)
	require.NoError(t, err)
	_, err = db.Exec(`CREATE TABLE magellan_scanned_assets (host TEXT NOT NULL, port INTEGER NOT NULL, protocol TEXT, state INTEGER, timestamp TIMESTAMP, PRIMARY KEY (host, port))`)
	require.NoError(t, err)
	_, err = db.Exec(`INSERT INTO magellan_scanned_assets VALUES (?, ?, ?, ?, ?)`, "http://legacy", 80, "tcp", true, time.Unix(1, 0))
	require.NoError(t, err)
	require.NoError(t, db.Close())

	got, err := GetScannedAssets(path)
	require.NoError(t, err)
	require.Len(t, got, 1)
	require.Empty(t, got[0].ServiceType)

	require.NoError(t, InsertScannedAssets(path, magellan.RemoteAsset{Host: "http://pdu", Port: 80, State: true, Timestamp: time.Unix(2, 0), ServiceType: magellan.PDU}))
	got, err = GetScannedAssets(path)
	require.NoError(t, err)
	require.Len(t, got, 2)
	require.Empty(t, got[0].ServiceType)
	require.Equal(t, magellan.PDU, got[1].ServiceType)
}
