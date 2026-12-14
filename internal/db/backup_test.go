package db

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/hesusruiz/onboardng/internal/configuration"
)

func TestBackupAndRunMaintenance(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "onboarding.db")

	svc, err := NewDBService(configuration.Development, dbPath)
	if err != nil {
		t.Fatalf("NewDBService failed: %v", err)
	}
	defer svc.Close()

	reg1 := &RegistrationRecord{
		RegistrationID: "reg-backup-1",
		Email:          "backup1@example.com",
		VatID:          "VAT-BACKUP-1",
		CompanyName:    "Backup Company 1",
	}
	if err := svc.CreateRegistration(reg1); err != nil {
		t.Fatalf("CreateRegistration(1) failed: %v", err)
	}

	if err := svc.RunMaintenance(context.Background()); err != nil {
		t.Fatalf("RunMaintenance failed: %v", err)
	}

	dayNum := int(time.Now().Weekday())
	if dayNum == 0 {
		dayNum = 7
	}
	backupDir := filepath.Join(dir, "backups")
	expectedBackup := filepath.Join(backupDir, fmt.Sprintf("onboarding_%d.db", dayNum))

	if _, err := os.Stat(expectedBackup); err != nil {
		t.Fatalf("expected backup file %s to exist: %v", expectedBackup, err)
	}
	if _, err := os.Stat(expectedBackup + ".tmp"); !os.IsNotExist(err) {
		t.Errorf("expected no leftover .tmp file, got err=%v", err)
	}

	// Verify backup contents and user_version
	bConn, err := OpenSQLite(expectedBackup)
	if err != nil {
		t.Fatalf("OpenSQLite on backup failed: %v", err)
	}
	bVersion, err := getUserVersion(bConn)
	if err != nil {
		bConn.Close()
		t.Fatalf("getUserVersion on backup failed: %v", err)
	}
	if bVersion != LatestSchemaVersion {
		bConn.Close()
		t.Errorf("expected backup user_version=%d, got %d", LatestSchemaVersion, bVersion)
	}
	var count int
	if err := bConn.QueryRow(`SELECT COUNT(*) FROM registrations`).Scan(&count); err != nil {
		bConn.Close()
		t.Fatalf("query backup registrations failed: %v", err)
	}
	bConn.Close()
	if count != 1 {
		t.Errorf("expected 1 registration in backup, got %d", count)
	}

	// Insert a second registration and run Backup again to verify atomic overwrite
	reg2 := &RegistrationRecord{
		RegistrationID: "reg-backup-2",
		Email:          "backup2@example.com",
		VatID:          "VAT-BACKUP-2",
		CompanyName:    "Backup Company 2",
	}
	if err := svc.CreateRegistration(reg2); err != nil {
		t.Fatalf("CreateRegistration(2) failed: %v", err)
	}

	if err := svc.Backup(context.Background()); err != nil {
		t.Fatalf("second Backup failed: %v", err)
	}

	bConn2, err := OpenSQLite(expectedBackup)
	if err != nil {
		t.Fatalf("OpenSQLite on overwritten backup failed: %v", err)
	}
	defer bConn2.Close()

	if err := bConn2.QueryRow(`SELECT COUNT(*) FROM registrations`).Scan(&count); err != nil {
		t.Fatalf("query overwritten backup registrations failed: %v", err)
	}
	if count != 2 {
		t.Errorf("expected 2 registrations in overwritten backup, got %d", count)
	}
}
