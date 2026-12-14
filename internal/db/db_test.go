package db

import (
	"fmt"
	"path/filepath"
	"sync"
	"testing"

	"github.com/hesusruiz/onboardng/internal/configuration"
)

func TestRegistrationConstraints(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "onboarding_test.db")

	// --- PRODUCTION ENVIRONMENT TESTS ---
	t.Log("Testing Production strict constraints")
	svcPro, err := NewDBService(configuration.Production, dbPath)
	if err != nil {
		t.Fatalf("failed to create pro service: %v", err)
	}

	reg1 := &RegistrationRecord{
		RegistrationID: "reg-001",
		Email:          "user@example.com",
		VatID:          "VAT123",
		CompanyName:    "Company A",
	}

	// 1. First registration should succeed
	if err := svcPro.CreateRegistration(reg1); err != nil {
		t.Fatalf("first registration failed: %v", err)
	}

	// 2. Registering same company (VAT) with different email should FAIL in production
	reg2 := &RegistrationRecord{
		RegistrationID: "reg-002",
		Email:          "other@example.com",
		VatID:          "VAT123",
		CompanyName:    "Company A Again",
	}
	if err := svcPro.CreateRegistration(reg2); err == nil {
		t.Errorf("expected error for duplicate VAT ID in production, got nil")
	}

	// 3. Registering DIFFERENT company (VAT) with SAME email should FAIL in production
	reg3 := &RegistrationRecord{
		RegistrationID: "reg-003",
		Email:          "user@example.com",
		VatID:          "VAT456",
		CompanyName:    "Company B",
	}
	if err := svcPro.CreateRegistration(reg3); err == nil {
		t.Errorf("expected error for duplicate email in production, got nil")
	}
	svcPro.Close()

	// --- DEVELOPMENT ENVIRONMENT TESTS ---
	t.Log("Testing Development overwrite and conflict logic")
	svcDev, err := NewDBService(configuration.Development, dbPath)
	if err != nil {
		t.Fatalf("failed to create dev service: %v", err)
	}
	defer svcDev.Close()

	// 4. Update Company A (VAT123) with SAME email in Dev mode -> Should OVERWRITE
	reg4 := &RegistrationRecord{
		RegistrationID: "reg-004",
		Email:          "user@example.com",
		VatID:          "VAT123",
		CompanyName:    "Company A Updated",
	}
	if err := svcDev.CreateRegistration(reg4); err != nil {
		t.Fatalf("failed to update company in dev mode: %v", err)
	}

	// Verify the update (same RegID should be preserved or reused)
	updatedReg, err := svcDev.GetRegistrationByVatID("VAT123")
	if err != nil {
		t.Fatalf("failed to get updated registration: %v", err)
	}
	if updatedReg.CompanyName != "Company A Updated" {
		t.Errorf("expected CompanyName to be updated to 'Company A Updated', got %s", updatedReg.CompanyName)
	}
	if updatedReg.RegistrationID != "reg-001" {
		t.Errorf("expected RegistrationID to be reused (reg-001), got %s", updatedReg.RegistrationID)
	}

	// 5. Conflicting registration (SAME email, DIFFERENT vat_id) in Dev mode -> Should FAIL
	reg5 := &RegistrationRecord{
		RegistrationID: "reg-005",
		Email:          "user@example.com",
		VatID:          "VAT999",
		CompanyName:    "Email Conflict Company",
	}
	if err := svcDev.CreateRegistration(reg5); err == nil {
		t.Errorf("expected error for conflicting email in dev mode, got nil")
	}

	// 6. Conflicting registration (DIFFERENT email, SAME vat_id) in Dev mode -> Should FAIL
	reg6 := &RegistrationRecord{
		RegistrationID: "reg-006",
		Email:          "new-user@example.com",
		VatID:          "VAT123",
		CompanyName:    "VAT Conflict Company",
	}
	if err := svcDev.CreateRegistration(reg6); err == nil {
		t.Errorf("expected error for conflicting VAT ID in dev mode, got nil")
	}
}

func TestRegistrationLogs(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "onboarding_logs_test.db")

	svc, err := NewDBService(configuration.Development, dbPath)
	if err != nil {
		t.Fatalf("failed to create service: %v", err)
	}
	defer svc.Close()

	if err := svc.LogRegInfo("VAT_LOG_1", "Something informative", "reg-log-001", "log@example.com"); err != nil {
		t.Fatalf("failed to save registration log: %v", err)
	}

	// Verify that the log was saved by manually querying the (private) connection
	var count int
	err = svc.conn.QueryRow("SELECT COUNT(*) FROM registration_log WHERE registration_id = ?", "reg-log-001").Scan(&count)
	if err != nil {
		t.Fatalf("failed to query registration logs: %v", err)
	}

	if count != 1 {
		t.Errorf("expected 1 registration log, got %d", count)
	}
}

func TestRegistrationStatusFields(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "onboarding_status_test.db")

	svc, err := NewDBService(configuration.Development, dbPath)
	if err != nil {
		t.Fatalf("failed to create service: %v", err)
	}
	defer svc.Close()

	reg := &RegistrationRecord{
		RegistrationID: "reg-status-001",
		Email:          "status@example.com",
		VatID:          "VAT_STATUS_1",
		CompanyName:    "Status Co",
	}

	// 1. Initial save should have all status as false
	if err := svc.CreateRegistration(reg); err != nil {
		t.Fatalf("failed to save registration: %v", err)
	}

	savedReg, err := svc.GetRegistrationByVatID(reg.VatID)
	if err != nil {
		t.Fatalf("failed to get registration: %v", err)
	}

	if savedReg.Notified || savedReg.Issued || savedReg.TMFRegistered {
		t.Errorf("expected all status fields to be false, got Notified=%v, Issued=%v, TMFRegistered=%v",
			savedReg.Notified, savedReg.Issued, savedReg.TMFRegistered)
	}

	// 2. Update status
	savedReg.Notified = true
	savedReg.Issued = true
	if err := svc.UpdateRegistrationStatus(savedReg); err != nil {
		t.Fatalf("failed to update status: %v", err)
	}

	updatedReg, err := svc.GetRegistrationByVatID(reg.VatID)
	if err != nil {
		t.Fatalf("failed to get registration: %v", err)
	}

	if !updatedReg.Notified || !updatedReg.Issued || updatedReg.TMFRegistered {
		t.Errorf("expected updated status fields, got Notified=%v, Issued=%v, TMFRegistered=%v",
			updatedReg.Notified, updatedReg.Issued, updatedReg.TMFRegistered)
	}
}

func TestRegistrationFiles(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "onboarding_files_test.db")

	svc, err := NewDBService(configuration.Development, dbPath)
	if err != nil {
		t.Fatalf("failed to create service: %v", err)
	}
	defer svc.Close()

	file1 := &RegistrationFile{
		FileID:         "file-001",
		RegistrationID: "reg-file-001",
		VatID:          "VAT_FILE_1",
		Name:           "document1.pdf",
		MimeType:       "application/pdf",
		Size:           1024 * 1024,
	}

	file2 := &RegistrationFile{
		FileID:         "file-002",
		RegistrationID: "reg-file-001",
		VatID:          "VAT_FILE_1",
		Name:           "document2.pdf",
		MimeType:       "application/pdf",
		Size:           2048 * 1024,
	}

	// 1. Save files
	if err := svc.SaveRegistrationFile(file1); err != nil {
		t.Fatalf("failed to save registration file 1: %v", err)
	}
	if err := svc.SaveRegistrationFile(file2); err != nil {
		t.Fatalf("failed to save registration file 2: %v", err)
	}

	// 2. Get files by VatID
	files, err := svc.GetRegistrationFilesByVatID("VAT_FILE_1")
	if err != nil {
		t.Fatalf("failed to get registration files: %v", err)
	}
	if len(files) != 2 {
		t.Errorf("expected 2 files, got %d", len(files))
	}
	if files[0].Status != "uploaded" {
		t.Errorf("expected default status 'uploaded', got %s", files[0].Status)
	}

	// 3. Update file status
	if err := svc.UpdateRegistrationFileStatus("file-001", "verified"); err != nil {
		t.Fatalf("failed to update registration file status: %v", err)
	}

	filesUpdated, err := svc.GetRegistrationFilesByVatID("VAT_FILE_1")
	if err != nil {
		t.Fatalf("failed to get updated registration files: %v", err)
	}

	for _, f := range filesUpdated {
		if f.FileID == "file-001" && f.Status != "verified" {
			t.Errorf("expected file-001 to be 'verified', got %s", f.Status)
		}
	}

	// 4. Delete file
	if err := svc.DeleteRegistrationFile("file-002"); err != nil {
		t.Fatalf("failed to delete registration file: %v", err)
	}

	filesDeleted, err := svc.GetRegistrationFilesByVatID("VAT_FILE_1")
	if err != nil {
		t.Fatalf("failed to get registration files after deletion: %v", err)
	}
	if len(filesDeleted) != 1 {
		t.Errorf("expected 1 file remaining after deletion, got %d", len(filesDeleted))
	}
}

func TestOpenSQLitePragmas(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "pragmas_test.db")

	conn, err := OpenSQLite(dbPath)
	if err != nil {
		t.Fatalf("OpenSQLite failed: %v", err)
	}
	defer conn.Close()

	if got := conn.Stats().MaxOpenConnections; got != 1 {
		t.Errorf("expected MaxOpenConnections=1, got %d", got)
	}

	var journalMode string
	if err := conn.QueryRow("PRAGMA journal_mode").Scan(&journalMode); err != nil {
		t.Fatalf("failed to query journal_mode: %v", err)
	}
	if journalMode != "wal" {
		t.Errorf("expected journal_mode=wal, got %q", journalMode)
	}

	var busyTimeout int
	if err := conn.QueryRow("PRAGMA busy_timeout").Scan(&busyTimeout); err != nil {
		t.Fatalf("failed to query busy_timeout: %v", err)
	}
	if busyTimeout != 5000 {
		t.Errorf("expected busy_timeout=5000, got %d", busyTimeout)
	}

	var synchronous int
	if err := conn.QueryRow("PRAGMA synchronous").Scan(&synchronous); err != nil {
		t.Fatalf("failed to query synchronous: %v", err)
	}
	if synchronous != 1 {
		t.Errorf("expected synchronous=1 (NORMAL), got %d", synchronous)
	}

	var foreignKeys int
	if err := conn.QueryRow("PRAGMA foreign_keys").Scan(&foreignKeys); err != nil {
		t.Fatalf("failed to query foreign_keys: %v", err)
	}
	if foreignKeys != 1 {
		t.Errorf("expected foreign_keys=1, got %d", foreignKeys)
	}
}

func TestConcurrentCreateRegistration(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "concurrent_test.db")

	svc, err := NewDBService(configuration.Development, dbPath)
	if err != nil {
		t.Fatalf("failed to create service: %v", err)
	}
	defer svc.Close()

	const distinctCount = 10
	const duplicateWorkers = 10

	var wg sync.WaitGroup
	errs := make(chan error, distinctCount+duplicateWorkers)

	// Concurrent distinct registrations
	for i := 0; i < distinctCount; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			reg := &RegistrationRecord{
				RegistrationID: fmt.Sprintf("reg-distinct-%d", idx),
				Email:          fmt.Sprintf("user-%d@example.com", idx),
				VatID:          fmt.Sprintf("VAT-DISTINCT-%d", idx),
				CompanyName:    fmt.Sprintf("Company %d", idx),
			}
			if err := svc.CreateRegistration(reg); err != nil {
				errs <- fmt.Errorf("distinct %d: %w", idx, err)
			}
		}(i)
	}

	// Concurrent duplicate/amend registrations for the same VAT ID and email
	for i := 0; i < duplicateWorkers; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			reg := &RegistrationRecord{
				RegistrationID: fmt.Sprintf("reg-shared-%d", idx),
				Email:          "shared@example.com",
				VatID:          "VAT-SHARED",
				CompanyName:    "Shared Company",
			}
			if err := svc.CreateRegistration(reg); err != nil {
				errs <- fmt.Errorf("shared %d: %w", idx, err)
			}
		}(i)
	}

	wg.Wait()
	close(errs)

	for err := range errs {
		t.Errorf("unexpected concurrent SaveRegistration error: %v", err)
	}

	_, total, err := svc.GetRegistrations(100, 0)
	if err != nil {
		t.Fatalf("GetRegistrations failed: %v", err)
	}
	expectedTotal := distinctCount + 1
	if total != expectedTotal {
		t.Errorf("expected %d total registrations, got %d", expectedTotal, total)
	}
}

func TestGetRegistrationByIDReturnsAllFields(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "get_by_id_test.db")

	svc, err := NewDBService(configuration.Development, dbPath)
	if err != nil {
		t.Fatalf("failed to create service: %v", err)
	}
	defer svc.Close()

	reg := &RegistrationRecord{
		RegistrationID: "reg-id-001",
		Email:          "seller@example.com",
		FirstName:      "Alice",
		LastName:       "Smith",
		CompanyName:    "Seller Corp",
		Country:        "ES",
		VatID:          "ESB12345678",
		StreetAddress:  "Main St 1",
		City:           "Madrid",
		PostalCode:     "28001",
		Role:           "Seller",
	}
	if err := svc.CreateRegistration(reg); err != nil {
		t.Fatalf("SaveRegistration failed: %v", err)
	}

	gotByID, err := svc.GetRegistrationByID("reg-id-001")
	if err != nil {
		t.Fatalf("GetRegistrationByID failed: %v", err)
	}
	if gotByID.Role != "Seller" {
		t.Errorf("expected Role='Seller', got %q", gotByID.Role)
	}
	if gotByID.CredentialStatus != "" {
		t.Errorf("expected CredentialStatus='', got %q", gotByID.CredentialStatus)
	}

	gotByVAT, err := svc.GetRegistrationByVatID("ESB12345678")
	if err != nil {
		t.Fatalf("GetRegistrationByVatID failed: %v", err)
	}
	if gotByVAT.Role != "Seller" || gotByVAT.CredentialStatus != "" {
		t.Errorf("unexpected fields from GetRegistrationByVatID: Role=%q CredentialStatus=%q", gotByVAT.Role, gotByVAT.CredentialStatus)
	}
}
