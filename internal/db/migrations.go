package db

import (
	"database/sql"
	"fmt"
	"log/slog"

	"github.com/hesusruiz/utils/errl"
)

const (
	// LatestSchemaVersion is the current schema version created for brand-new databases
	// by createLatestSchema and reached by running all entries in migrations.
	LatestSchemaVersion = 3

	// minSupportedVersion is the oldest database user_version that this binary can
	// upgrade from. To prune old migrations once every environment (DEV, SBX, PRE, PRO)
	// has been upgraded past a version N:
	//   1. Remove migration entries and functions up through version N.
	//   2. Set minSupportedVersion = N (keeping LatestSchemaVersion and createLatestSchema unchanged).
	minSupportedVersion = 1

	// baselineUnversionedVersion is assigned when adopting an existing legacy database
	// that already contains tables with user_version == 0.
	baselineUnversionedVersion = 1
)

// migration represents a single incremental schema/data migration step.
//
// How to add a new migration (e.g. version 3):
//  1. Increment LatestSchemaVersion (2 -> 3).
//  2. Update the relevant create*Table function below so createLatestSchema always
//     reflects the complete latest schema in code.
//  3. Append {version: 3, description: "...", up: migrateToV3} to the migrations slice.
//
// IMPORTANT rule for ALTER TABLE ... ADD COLUMN:
// Because Go structs here use plain non-nullable types (string, bool, int), every new
// column added to an existing table MUST specify NOT NULL DEFAULT ” (or DEFAULT 0)
// so existing rows never fail Scan() with NULL values.
type migration struct {
	version     int
	description string
	up          func(tx *sql.Tx) error
}

// migrations lists incremental upgrades for versions strictly above minSupportedVersion
// up to LatestSchemaVersion, in ascending version order.
var migrations = []migration{
	{
		version:     3,
		description: "add credential_status column to registrations",
		up:          migrateToV2,
	},
}

func migrateToV2(tx *sql.Tx) error {
	slog.Info("Testing migrations OK")
	exists, err := hasColumn(tx, "registrations", "credential_status")
	if err != nil {
		return err
	}
	if exists {
		return nil
	}
	if _, err := tx.Exec(`ALTER TABLE registrations ADD COLUMN credential_status TEXT NOT NULL DEFAULT ''`); err != nil {
		return errl.Errorf("failed to add credential_status column: %w", err)
	}
	return nil
}

func createRegistrationsTable(tx *sql.Tx) error {
	query := `
	CREATE TABLE IF NOT EXISTS registrations (
		registration_id TEXT UNIQUE,
		email TEXT UNIQUE,
		first_name TEXT,
		last_name TEXT,
		company_name TEXT,
		country TEXT,
		vat_id TEXT UNIQUE,
		street_address TEXT,
		city TEXT,
		postal_code TEXT,
		role TEXT,
		notified BOOLEAN,
		issued BOOLEAN,
		tmf_registered BOOLEAN,
		created_at DATETIME,
		updated_at DATETIME,
		lr_first_name TEXT,
		lr_last_name TEXT,
		lr_email TEXT,
		lr_country TEXT,
		lr_id_card TEXT,
		lear_first_name TEXT,
		lear_last_name TEXT,
		lear_email TEXT,
		lear_country TEXT,
		lear_address TEXT,
		lear_id_card TEXT,
		lear_mobile_number TEXT,
		lear_completed BOOLEAN,
		files_uploaded BOOLEAN,
		approved INTEGER,
		credential_status TEXT NOT NULL DEFAULT ''
	);`
	if _, err := tx.Exec(query); err != nil {
		return errl.Errorf("failed to create registrations table: %w", err)
	}
	return nil
}

func createRegistrationLogTable(tx *sql.Tx) error {
	query := `
	CREATE TABLE IF NOT EXISTS registration_log (
		registration_id TEXT,
		email TEXT,
		vat_id TEXT,
		type TEXT,
		message TEXT,
		created_at DATETIME
	);
	CREATE INDEX IF NOT EXISTS idx_registration_log_vat_id ON registration_log (vat_id, created_at DESC);`
	if _, err := tx.Exec(query); err != nil {
		return errl.Errorf("failed to create registration_log table: %w", err)
	}
	return nil
}

func createRegistrationFilesTable(tx *sql.Tx) error {
	query := `
	CREATE TABLE IF NOT EXISTS registration_files (
		file_id TEXT UNIQUE,
		registration_id TEXT,
		vat_id TEXT,
		name TEXT,
		mime_type TEXT,
		size INTEGER,
		status TEXT,
		content BLOB,
		created_at DATETIME,
		updated_at DATETIME
	);
	CREATE INDEX IF NOT EXISTS idx_registration_files_vat_id ON registration_files (vat_id);`
	if _, err := tx.Exec(query); err != nil {
		return errl.Errorf("failed to create registration_files table: %w", err)
	}
	return nil
}

// createLatestSchema creates all tables and indexes for LatestSchemaVersion.
// Keep this in sync with migrations so fresh databases always match upgraded ones.
func createLatestSchema(tx *sql.Tx) error {
	if err := createRegistrationsTable(tx); err != nil {
		return err
	}
	if err := createRegistrationLogTable(tx); err != nil {
		return err
	}
	if err := createRegistrationFilesTable(tx); err != nil {
		return err
	}
	return nil
}

// adoptUnversionedSchema ensures an existing user_version == 0 database has all baseline
// tables and indexes before recording baselineUnversionedVersion.
func adoptUnversionedSchema(tx *sql.Tx) error {
	if err := createRegistrationsTable(tx); err != nil {
		return err
	}
	if err := createRegistrationLogTable(tx); err != nil {
		return err
	}
	if err := createRegistrationFilesTable(tx); err != nil {
		return err
	}
	return nil
}

func getUserVersion(conn *sql.DB) (int, error) {
	var version int
	if err := conn.QueryRow("PRAGMA user_version").Scan(&version); err != nil {
		return 0, errl.Errorf("failed to read PRAGMA user_version: %w", err)
	}
	return version, nil
}

func setUserVersion(tx *sql.Tx, version int) error {
	if _, err := tx.Exec(fmt.Sprintf("PRAGMA user_version = %d", version)); err != nil {
		return errl.Errorf("failed to set PRAGMA user_version to %d: %w", version, err)
	}
	return nil
}

func hasUserTables(conn *sql.DB) (bool, error) {
	var count int
	err := conn.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name NOT LIKE 'sqlite_%'`).Scan(&count)
	if err != nil {
		return false, errl.Errorf("failed to inspect existing tables: %w", err)
	}
	return count > 0, nil
}

func hasColumn(tx *sql.Tx, table, column string) (bool, error) {
	var count int
	err := tx.QueryRow(`SELECT COUNT(*) FROM pragma_table_info(?) WHERE name = ?`, table, column).Scan(&count)
	if err != nil {
		return false, errl.Errorf("failed to inspect columns of %s: %w", table, err)
	}
	return count > 0, nil
}

func validateMigrations(latestVersion, minVersion int, list []migration) error {
	if minVersion < 1 {
		return errl.Errorf("minSupportedVersion must be >= 1, got %d", minVersion)
	}
	if latestVersion < minVersion {
		return errl.Errorf("LatestSchemaVersion (%d) must be >= minSupportedVersion (%d)", latestVersion, minVersion)
	}

	expected := minVersion + 1
	for _, m := range list {
		if m.version != expected {
			return errl.Errorf("expected migration version %d, got %d", expected, m.version)
		}
		if m.up == nil {
			return errl.Errorf("migration %d (%s) has nil up function", m.version, m.description)
		}
		expected++
	}

	if expected-1 != latestVersion {
		return errl.Errorf("migrations reach version %d, but LatestSchemaVersion is %d", expected-1, latestVersion)
	}
	return nil
}

func initializeNewSchema(dbConn *sql.DB, latestVersion int) error {
	tx, err := dbConn.Begin()
	if err != nil {
		return errl.Errorf("failed to begin schema initialization transaction: %w", err)
	}
	defer tx.Rollback()

	if err := createLatestSchema(tx); err != nil {
		return err
	}
	if err := setUserVersion(tx, latestVersion); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return errl.Errorf("failed to commit initial schema: %w", err)
	}

	slog.Info("Initialized new database schema", "version", latestVersion)
	return nil
}

func adoptLegacySchema(dbConn *sql.DB) error {
	tx, err := dbConn.Begin()
	if err != nil {
		return errl.Errorf("failed to begin legacy schema adoption transaction: %w", err)
	}
	defer tx.Rollback()

	if err := adoptUnversionedSchema(tx); err != nil {
		return err
	}
	if err := setUserVersion(tx, baselineUnversionedVersion); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return errl.Errorf("failed to commit legacy schema adoption: %w", err)
	}

	slog.Info("Adopted unversioned database schema", "version", baselineUnversionedVersion)
	return nil
}

func applyMigration(dbConn *sql.DB, m migration) error {
	tx, err := dbConn.Begin()
	if err != nil {
		return errl.Errorf("failed to begin migration %d: %w", m.version, err)
	}
	defer tx.Rollback()

	if err := m.up(tx); err != nil {
		return errl.Errorf("migration %d (%s) failed: %w", m.version, m.description, err)
	}
	if err := setUserVersion(tx, m.version); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return errl.Errorf("failed to commit migration %d: %w", m.version, err)
	}

	slog.Info("Applied database migration", "version", m.version, "description", m.description)
	return nil
}

func runMigrations(dbConn *sql.DB, dbPath string) error {
	return runMigrationsWithConfig(dbConn, dbPath, LatestSchemaVersion, minSupportedVersion, migrations)
}

func runMigrationsWithConfig(dbConn *sql.DB, dbPath string, latestVersion, minVersion int, list []migration) error {
	if err := validateMigrations(latestVersion, minVersion, list); err != nil {
		return err
	}

	currentVersion, err := getUserVersion(dbConn)
	if err != nil {
		return err
	}

	var migrated bool
	var backedUp bool

	if currentVersion == 0 {
		hasTables, err := hasUserTables(dbConn)
		if err != nil {
			return err
		}
		if !hasTables {
			return initializeNewSchema(dbConn, latestVersion)
		}

		if baselineUnversionedVersion < minVersion {
			return errl.Errorf("database schema is unversioned (baseline %d) and older than minimum supported version %d (older migrations were pruned)", baselineUnversionedVersion, minVersion)
		}

		if _, err := backupBeforeMigration(dbConn, dbPath, 0, latestVersion); err != nil {
			return errl.Errorf("failed to create pre-migration backup: %w", err)
		}
		backedUp = true

		if err := adoptLegacySchema(dbConn); err != nil {
			return err
		}
		currentVersion = baselineUnversionedVersion
		migrated = true
	}

	if currentVersion > latestVersion {
		return errl.Errorf("database schema version %d is newer than supported version %d", currentVersion, latestVersion)
	}
	if currentVersion < minVersion {
		return errl.Errorf("database schema version %d is older than minimum supported version %d (older migrations were pruned)", currentVersion, minVersion)
	}

	if currentVersion < latestVersion {
		if !backedUp {
			if _, err := backupBeforeMigration(dbConn, dbPath, currentVersion, latestVersion); err != nil {
				return errl.Errorf("failed to create pre-migration backup: %w", err)
			}
		}

		for _, m := range list {
			if m.version <= currentVersion {
				continue
			}
			if err := applyMigration(dbConn, m); err != nil {
				return err
			}
			migrated = true
		}
	}

	if migrated {
		if _, err := dbConn.Exec("PRAGMA wal_checkpoint(TRUNCATE)"); err != nil {
			return errl.Errorf("failed to checkpoint WAL after migration: %w", err)
		}
		if _, err := dbConn.Exec("PRAGMA optimize"); err != nil {
			return errl.Errorf("failed to optimize database after migration: %w", err)
		}
	}

	return nil
}
