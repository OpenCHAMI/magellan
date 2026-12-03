package sqlite

import (
	"fmt"

	"github.com/openchami/magellan/internal/util"
	magellan "github.com/openchami/magellan/pkg"

	"github.com/jmoiron/sqlx"
	"github.com/rs/zerolog/log"
	_ "modernc.org/sqlite"
)

const (
	SQLITE_DRIVER = "sqlite"
	TABLE_NAME    = "magellan_scanned_assets"
)

func CreateScannedAssetIfNotExists(path string) (*sqlx.DB, error) {
	schema := fmt.Sprintf(`
	CREATE TABLE IF NOT EXISTS %s (
		host 		TEXT NOT NULL,
		port 		INTEGER NOT NULL,
		protocol 	TEXT,
		state 		INTEGER,
		timestamp 	TIMESTAMP,
		service_type TEXT NOT NULL DEFAULT '',
		PRIMARY KEY (host, port)
	);
	`, TABLE_NAME)
	// TODO: it may help with debugging to check for file permissions here first
	db, err := sqlx.Open(SQLITE_DRIVER, path)
	if err != nil {
		return nil, fmt.Errorf("failed to open database: %v", err)
	}
	_, err = db.Exec(schema)
	if err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("failed to create scanned assets cache: %v", err)
	}
	hasServiceType, err := hasServiceTypeColumn(db)
	if err == nil && !hasServiceType {
		_, err = db.Exec(fmt.Sprintf("ALTER TABLE %s ADD COLUMN service_type TEXT NOT NULL DEFAULT ''", TABLE_NAME))
	}
	if err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("failed to upgrade scanned assets cache: %w", err)
	}
	return db, nil
}

func hasServiceTypeColumn(db *sqlx.DB) (bool, error) {
	rows, err := db.Queryx(fmt.Sprintf("PRAGMA table_info(%s)", TABLE_NAME))
	if err != nil {
		return false, err
	}
	defer func() {
		if err := rows.Close(); err != nil {
			log.Warn().Err(err).Msg("could not close scanned assets schema rows")
		}
	}()
	for rows.Next() {
		var cid, notNull, primaryKey int
		var name, columnType string
		var defaultValue any
		if err := rows.Scan(&cid, &name, &columnType, &notNull, &defaultValue, &primaryKey); err != nil {
			return false, err
		}
		if name == "service_type" {
			return true, nil
		}
	}
	return false, rows.Err()
}

func InsertScannedAssets(path string, assets ...magellan.RemoteAsset) error {
	if assets == nil {
		return fmt.Errorf("states == nil")
	}

	// create database if it doesn't already exist
	db, err := CreateScannedAssetIfNotExists(path)
	if err != nil {
		return err
	}
	defer func() {
		if err := db.Close(); err != nil {
			log.Warn().Err(err).Str("path", path).Msg("could not close database")
		}
	}()

	// insert all probe states into db
	tx, err := db.Beginx()
	if err != nil {
		return fmt.Errorf("failed to begin transaction: %v", err)
	}
	for _, state := range assets {
		sql := fmt.Sprintf(`INSERT OR REPLACE INTO %s (host, port, protocol, state, timestamp, service_type)
		VALUES (:host, :port, :protocol, :state, :timestamp, :service_type);`, TABLE_NAME)
		_, err := tx.NamedExec(sql, &state)
		if err != nil {
			_ = tx.Rollback()
			return fmt.Errorf("failed to execute transaction: %v", err)
		}
	}
	err = tx.Commit()
	if err != nil {
		return fmt.Errorf("failed to commit transaction: %v", err)
	}
	return nil
}

func DeleteScannedAssets(path string, results ...magellan.RemoteAsset) error {
	if results == nil {
		return fmt.Errorf("no assets found")
	}
	db, err := sqlx.Open(SQLITE_DRIVER, path)
	if err != nil {
		return fmt.Errorf("failed to open database: %v", err)
	}
	defer func() {
		if err := db.Close(); err != nil {
			log.Warn().Err(err).Str("path", path).Msg("could not close database")
		}
	}()
	tx, err := db.Beginx()
	if err != nil {
		return fmt.Errorf("failed to begin transaction: %v", err)
	}
	for _, state := range results {
		sql := fmt.Sprintf(`DELETE FROM %s WHERE host = :host AND port = :port;`, TABLE_NAME)
		_, err := tx.NamedExec(sql, &state)
		if err != nil {
			_ = tx.Rollback()
			return fmt.Errorf("failed to execute transaction: %v", err)
		}
	}

	err = tx.Commit()
	if err != nil {
		return fmt.Errorf("failed to commit transaction: %v", err)
	}
	return nil
}

func GetScannedAssets(path string) ([]magellan.RemoteAsset, error) {
	// check if path exists first to prevent creating the database
	_, exists := util.PathExists(path)
	if !exists {
		return nil, fmt.Errorf("no file found")
	}

	// now check if the file is the SQLite database
	db, err := sqlx.Open(SQLITE_DRIVER, path)
	if err != nil {
		return nil, fmt.Errorf("failed to open database: %v", err)
	}
	defer func() {
		if err := db.Close(); err != nil {
			log.Warn().Err(err).Str("path", path).Msg("could not close database")
		}
	}()

	results := []magellan.RemoteAsset{}
	hasServiceType, err := hasServiceTypeColumn(db)
	if err != nil {
		return nil, fmt.Errorf("failed to inspect scanned assets cache: %w", err)
	}
	serviceType := "service_type"
	if !hasServiceType {
		serviceType = "'' AS service_type"
	}
	err = db.Select(&results, fmt.Sprintf("SELECT host, port, protocol, state, timestamp, %s FROM %s ORDER BY host ASC, port ASC;", serviceType, TABLE_NAME))
	if err != nil {
		return nil, fmt.Errorf("failed to retrieve assets: %v", err)
	}
	return results, nil
}
