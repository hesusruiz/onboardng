package db

import (
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/hesusruiz/onboardng/internal/configuration"
)

func assertSQLiteObjectExists(t *testing.T, conn *sql.DB, objType, name string) {
	t.Helper()
	var count int
	err := conn.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type = ? AND name = ?`, objType, name).Scan(&count)
	if err != nil {
		t.Fatalf("failed to query sqlite_master for %s %s: %v", objType, name, err)
	}
	if count != 1 {
		t.Errorf("expected %s %q to exist, count=%d", objType, name, count)
	}
}

func TestMigrationsFreshDB(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "fresh.db")

	svc, err := NewDBService(configuration.Development, dbPath)
	if err != nil {
		t.Fatalf("NewDBService failed: %v", err)
	}
	defer svc.Close()

	version, err := getUserVersion(svc.conn)
	if err != nil {
		t.Fatalf("getUserVersion failed: %v", err)
	}
	if version != LatestSchemaVersion {
		t.Errorf("expected user_version=%d, got %d", LatestSchemaVersion, version)
	}

	assertSQLiteObjectExists(t, svc.conn, "table", "registrations")
	assertSQLiteObjectExists(t, svc.conn, "table", "registration_log")
	assertSQLiteObjectExists(t, svc.conn, "table", "registration_files")
	assertSQLiteObjectExists(t, svc.conn, "index", "idx_registration_log_vat_id")
	assertSQLiteObjectExists(t, svc.conn, "index", "idx_registration_files_vat_id")

	tx, err := svc.conn.Begin()
	if err != nil {
		t.Fatalf("Begin failed: %v", err)
	}
	defer tx.Rollback()
	hasCredStatus, err := hasColumn(tx, "registrations", "credential_status")
	if err != nil {
		t.Fatalf("hasColumn(credential_status) failed: %v", err)
	}
	if !hasCredStatus {
		t.Errorf("expected credential_status column to exist on fresh DB")
	}

	backupDir := filepath.Join(dir, "backups")
	if _, err := os.Stat(backupDir); !os.IsNotExist(err) {
		t.Errorf("expected no backups directory for fresh DB, got err=%v", err)
	}
}

func TestMigrationsExistingUnversionedDB(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "legacy.db")

	// Simulate an existing unversioned DB (tables without indexes, user_version=0)
	legacyConn, err := OpenSQLite(dbPath)
	if err != nil {
		t.Fatalf("OpenSQLite failed: %v", err)
	}
	legacyDDL := `
	CREATE TABLE registrations (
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
		approved INTEGER
	);
	CREATE TABLE registration_log (
		registration_id TEXT,
		email TEXT,
		vat_id TEXT,
		type TEXT,
		message TEXT,
		created_at DATETIME
	);
	CREATE TABLE registration_files (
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
	);`
	if _, err := legacyConn.Exec(legacyDDL); err != nil {
		legacyConn.Close()
		t.Fatalf("failed to create legacy schema: %v", err)
	}
	if _, err := legacyConn.Exec(
		`INSERT INTO registrations (registration_id, email, vat_id, company_name) VALUES (?, ?, ?, ?)`,
		"reg-legacy-1", "legacy@example.com", "VAT-LEGACY-1", "Legacy Co",
	); err != nil {
		legacyConn.Close()
		t.Fatalf("failed to insert legacy row: %v", err)
	}
	legacyConn.Close()

	// Open with NewDBService (triggers adoption + pre-migration backup)
	svc, err := NewDBService(configuration.Production, dbPath)
	if err != nil {
		t.Fatalf("NewDBService failed on legacy DB: %v", err)
	}
	defer svc.Close()

	version, err := getUserVersion(svc.conn)
	if err != nil {
		t.Fatalf("getUserVersion failed: %v", err)
	}
	if version != LatestSchemaVersion {
		t.Errorf("expected user_version=%d, got %d", LatestSchemaVersion, version)
	}

	assertSQLiteObjectExists(t, svc.conn, "index", "idx_registration_log_vat_id")
	assertSQLiteObjectExists(t, svc.conn, "index", "idx_registration_files_vat_id")

	var companyName string
	var credentialStatus string
	if err := svc.conn.QueryRow(`SELECT company_name, credential_status FROM registrations WHERE vat_id = ?`, "VAT-LEGACY-1").Scan(&companyName, &credentialStatus); err != nil {
		t.Fatalf("failed to query preserved row: %v", err)
	}
	if companyName != "Legacy Co" {
		t.Errorf("expected preserved company_name='Legacy Co', got %q", companyName)
	}
	if credentialStatus != "" {
		t.Errorf("expected default credential_status='', got %q", credentialStatus)
	}

	backupDir := filepath.Join(dir, "backups")
	entries, err := os.ReadDir(backupDir)
	if err != nil {
		t.Fatalf("expected backups directory to exist: %v", err)
	}
	if len(entries) != 1 {
		t.Fatalf("expected 1 pre-migration backup file, got %d", len(entries))
	}

	// Verify backup file contains the original row and predates Migration 2
	backupConn, err := OpenSQLite(filepath.Join(backupDir, entries[0].Name()))
	if err != nil {
		t.Fatalf("failed to open backup DB: %v", err)
	}
	defer backupConn.Close()

	var backupCompany string
	if err := backupConn.QueryRow(`SELECT company_name FROM registrations WHERE vat_id = ?`, "VAT-LEGACY-1").Scan(&backupCompany); err != nil {
		t.Fatalf("failed to query backup DB: %v", err)
	}
	if backupCompany != "Legacy Co" {
		t.Errorf("expected backup company_name='Legacy Co', got %q", backupCompany)
	}

	btx, err := backupConn.Begin()
	if err != nil {
		t.Fatalf("failed to begin tx on backup: %v", err)
	}
	defer btx.Rollback()
	backupHasCredStatus, err := hasColumn(btx, "registrations", "credential_status")
	if err != nil {
		t.Fatalf("hasColumn on backup failed: %v", err)
	}
	if backupHasCredStatus {
		t.Errorf("expected pre-migration backup not to have 'credential_status' column")
	}
}

func TestMigrationsIncrementalAndDataTransform(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "incremental.db")

	svc, err := NewDBService(configuration.Development, dbPath)
	if err != nil {
		t.Fatalf("NewDBService failed: %v", err)
	}
	defer svc.Close()

	if _, err := svc.conn.Exec(
		`INSERT INTO registrations (registration_id, email, vat_id, company_name) VALUES (?, ?, ?, ?)`,
		"reg-inc-1", "inc@example.com", "VAT-INC-1", "Acme Corp",
	); err != nil {
		t.Fatalf("failed to insert test row: %v", err)
	}

	base := LatestSchemaVersion
	testMigrations := []migration{
		{
			version:     base + 1,
			description: "add notes column and backfill from company_name",
			up: func(tx *sql.Tx) error {
				if _, err := tx.Exec(`ALTER TABLE registrations ADD COLUMN notes TEXT NOT NULL DEFAULT ''`); err != nil {
					return err
				}
				rows, err := tx.Query(`SELECT registration_id, company_name FROM registrations`)
				if err != nil {
					return err
				}
				type rowData struct {
					id   string
					name string
				}
				var items []rowData
				for rows.Next() {
					var r rowData
					if err := rows.Scan(&r.id, &r.name); err != nil {
						rows.Close()
						return err
					}
					items = append(items, r)
				}
				if err := rows.Err(); err != nil {
					rows.Close()
					return err
				}
				rows.Close()

				for _, item := range items {
					if _, err := tx.Exec(`UPDATE registrations SET notes = ? WHERE registration_id = ?`, "migrated:"+item.name, item.id); err != nil {
						return err
					}
				}
				return nil
			},
		},
		{
			version:     base + 2,
			description: "add priority column",
			up: func(tx *sql.Tx) error {
				_, err := tx.Exec(`ALTER TABLE registrations ADD COLUMN priority INTEGER NOT NULL DEFAULT 0`)
				return err
			},
		},
	}

	if err := runMigrationsWithConfig(svc.conn, dbPath, base+2, base, testMigrations); err != nil {
		t.Fatalf("runMigrationsWithConfig failed: %v", err)
	}

	version, err := getUserVersion(svc.conn)
	if err != nil {
		t.Fatalf("getUserVersion failed: %v", err)
	}
	if version != base+2 {
		t.Errorf("expected user_version=%d, got %d", base+2, version)
	}

	var notes string
	var priority int
	if err := svc.conn.QueryRow(`SELECT notes, priority FROM registrations WHERE registration_id = ?`, "reg-inc-1").Scan(&notes, &priority); err != nil {
		t.Fatalf("failed to query migrated columns: %v", err)
	}
	if notes != "migrated:Acme Corp" {
		t.Errorf("expected notes='migrated:Acme Corp', got %q", notes)
	}
	if priority != 0 {
		t.Errorf("expected priority=0, got %d", priority)
	}

	backupDir := filepath.Join(dir, "backups")
	entries, err := os.ReadDir(backupDir)
	if err != nil {
		t.Fatalf("expected backups directory to exist: %v", err)
	}
	if len(entries) != 1 {
		t.Fatalf("expected 1 pre-migration backup file, got %d", len(entries))
	}

	// Verify backup has base schema (no 'notes' column)
	backupConn, err := OpenSQLite(filepath.Join(backupDir, entries[0].Name()))
	if err != nil {
		t.Fatalf("failed to open backup DB: %v", err)
	}
	defer backupConn.Close()

	backupVersion, err := getUserVersion(backupConn)
	if err != nil {
		t.Fatalf("failed to read backup user_version: %v", err)
	}
	if backupVersion != base {
		t.Errorf("expected backup user_version=%d, got %d", base, backupVersion)
	}

	tx, err := backupConn.Begin()
	if err != nil {
		t.Fatalf("failed to begin tx on backup: %v", err)
	}
	defer tx.Rollback()
	hasNotes, err := hasColumn(tx, "registrations", "notes")
	if err != nil {
		t.Fatalf("hasColumn on backup failed: %v", err)
	}
	if hasNotes {
		t.Errorf("expected V1 backup not to have 'notes' column")
	}
}

func TestMigrationsRollbackOnError(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "rollback.db")

	svc, err := NewDBService(configuration.Development, dbPath)
	if err != nil {
		t.Fatalf("NewDBService failed: %v", err)
	}
	defer svc.Close()

	base := LatestSchemaVersion
	failingMigrations := []migration{
		{
			version:     base + 1,
			description: "add temp_col then fail",
			up: func(tx *sql.Tx) error {
				if _, err := tx.Exec(`ALTER TABLE registrations ADD COLUMN temp_col TEXT NOT NULL DEFAULT ''`); err != nil {
					return err
				}
				return errors.New("simulated migration failure")
			},
		},
	}

	err = runMigrationsWithConfig(svc.conn, dbPath, base+1, base, failingMigrations)
	if err == nil {
		t.Fatalf("expected error from failing migration, got nil")
	}

	version, err := getUserVersion(svc.conn)
	if err != nil {
		t.Fatalf("getUserVersion failed: %v", err)
	}
	if version != base {
		t.Errorf("expected user_version to stay %d after rollback, got %d", base, version)
	}

	tx, err := svc.conn.Begin()
	if err != nil {
		t.Fatalf("failed to begin tx: %v", err)
	}
	defer tx.Rollback()

	exists, err := hasColumn(tx, "registrations", "temp_col")
	if err != nil {
		t.Fatalf("hasColumn failed: %v", err)
	}
	if exists {
		t.Errorf("expected temp_col to be rolled back, but it exists")
	}
}

func TestMigrationsDowngradeRejected(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "downgrade.db")

	svc, err := NewDBService(configuration.Development, dbPath)
	if err != nil {
		t.Fatalf("NewDBService failed: %v", err)
	}
	defer svc.Close()

	tx, err := svc.conn.Begin()
	if err != nil {
		t.Fatalf("Begin failed: %v", err)
	}
	if err := setUserVersion(tx, LatestSchemaVersion+1); err != nil {
		tx.Rollback()
		t.Fatalf("setUserVersion failed: %v", err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatalf("Commit failed: %v", err)
	}

	if err := runMigrations(svc.conn, dbPath); err == nil {
		t.Errorf("expected downgrade error when user_version > LatestSchemaVersion, got nil")
	}
}

func TestMigrationsPrunedVersionRejected(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "pruned.db")

	svc, err := NewDBService(configuration.Development, dbPath)
	if err != nil {
		t.Fatalf("NewDBService failed: %v", err)
	}
	defer svc.Close()

	tx, err := svc.conn.Begin()
	if err != nil {
		t.Fatalf("Begin failed: %v", err)
	}
	if err := setUserVersion(tx, 2); err != nil {
		tx.Rollback()
		t.Fatalf("setUserVersion failed: %v", err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatalf("Commit failed: %v", err)
	}

	prunedMigrations := []migration{
		{
			version:     6,
			description: "v6 migration",
			up:          func(tx *sql.Tx) error { return nil },
		},
	}

	if err := runMigrationsWithConfig(svc.conn, dbPath, 6, 5, prunedMigrations); err == nil {
		t.Errorf("expected error when DB user_version=2 is below minSupportedVersion=5, got nil")
	}
}

func TestMigrationsIdempotent(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "idempotent.db")

	svc1, err := NewDBService(configuration.Development, dbPath)
	if err != nil {
		t.Fatalf("first NewDBService failed: %v", err)
	}
	svc1.Close()

	svc2, err := NewDBService(configuration.Development, dbPath)
	if err != nil {
		t.Fatalf("second NewDBService failed: %v", err)
	}
	defer svc2.Close()

	version, err := getUserVersion(svc2.conn)
	if err != nil {
		t.Fatalf("getUserVersion failed: %v", err)
	}
	if version != LatestSchemaVersion {
		t.Errorf("expected user_version=%d, got %d", LatestSchemaVersion, version)
	}

	backupDir := filepath.Join(dir, "backups")
	if _, err := os.Stat(backupDir); !os.IsNotExist(err) {
		t.Errorf("expected no backups directory when no migration was needed, got err=%v", err)
	}
}

func TestHasColumn(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "hascolumn.db")

	svc, err := NewDBService(configuration.Development, dbPath)
	if err != nil {
		t.Fatalf("NewDBService failed: %v", err)
	}
	defer svc.Close()

	tx, err := svc.conn.Begin()
	if err != nil {
		t.Fatalf("Begin failed: %v", err)
	}
	defer tx.Rollback()

	exists, err := hasColumn(tx, "registrations", "vat_id")
	if err != nil {
		t.Fatalf("hasColumn(vat_id) failed: %v", err)
	}
	if !exists {
		t.Errorf("expected vat_id column to exist")
	}

	missing, err := hasColumn(tx, "registrations", "nonexistent_col")
	if err != nil {
		t.Fatalf("hasColumn(nonexistent_col) failed: %v", err)
	}
	if missing {
		t.Errorf("expected nonexistent_col not to exist")
	}
}

func getTableColumns(t *testing.T, conn *sql.DB, table string) []string {
	t.Helper()
	rows, err := conn.Query(`SELECT name FROM pragma_table_info(?) ORDER BY cid`, table)
	if err != nil {
		t.Fatalf("pragma_table_info(%s) failed: %v", table, err)
	}
	defer rows.Close()

	var cols []string
	for rows.Next() {
		var col string
		if err := rows.Scan(&col); err != nil {
			t.Fatalf("failed to scan column name for %s: %v", table, err)
		}
		cols = append(cols, col)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("rows error for %s: %v", table, err)
	}
	return cols
}

func TestMigrationsFreshAndUpgradedSchemasMatch(t *testing.T) {
	dir := t.TempDir()
	freshPath := filepath.Join(dir, "fresh.db")
	legacyPath := filepath.Join(dir, "legacy.db")

	// Create unversioned V1 legacy DB
	legacyConn, err := OpenSQLite(legacyPath)
	if err != nil {
		t.Fatalf("OpenSQLite failed: %v", err)
	}
	legacyDDL := `
	CREATE TABLE registrations (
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
		approved INTEGER
	);
	CREATE TABLE registration_log (
		registration_id TEXT,
		email TEXT,
		vat_id TEXT,
		type TEXT,
		message TEXT,
		created_at DATETIME
	);
	CREATE TABLE registration_files (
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
	);`
	if _, err := legacyConn.Exec(legacyDDL); err != nil {
		legacyConn.Close()
		t.Fatalf("failed to create legacy schema: %v", err)
	}
	legacyConn.Close()

	freshSvc, err := NewDBService(configuration.Development, freshPath)
	if err != nil {
		t.Fatalf("NewDBService(fresh) failed: %v", err)
	}
	defer freshSvc.Close()

	upgradedSvc, err := NewDBService(configuration.Development, legacyPath)
	if err != nil {
		t.Fatalf("NewDBService(upgraded) failed: %v", err)
	}
	defer upgradedSvc.Close()

	for _, table := range []string{"registrations", "registration_log", "registration_files"} {
		freshCols := getTableColumns(t, freshSvc.conn, table)
		upgradedCols := getTableColumns(t, upgradedSvc.conn, table)
		if len(freshCols) != len(upgradedCols) {
			t.Fatalf("column count mismatch for %s: fresh=%v upgraded=%v", table, freshCols, upgradedCols)
		}
		for i := range freshCols {
			if freshCols[i] != upgradedCols[i] {
				t.Errorf("column %d mismatch for %s: fresh=%q upgraded=%q", i, table, freshCols[i], upgradedCols[i])
			}
		}
	}
}
