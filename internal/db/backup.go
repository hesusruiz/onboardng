package db

import (
	"context"
	"database/sql"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/hesusruiz/utils/errl"
)

// RunMaintenance performs periodic database maintenance: it creates a compacted
// online backup via VACUUM INTO, checkpoints the WAL, and runs PRAGMA optimize.
func (s *Service) RunMaintenance(ctx context.Context) error {

	slog.Info("Starting database maintenance")
	start := time.Now()
	defer func() {
		slog.Info("Database maintenance completed", "elapsed", time.Since(start))
	}()

	// Backup the database (VACUUM INTO produces an atomic, already-compacted copy)
	if err := s.Backup(ctx); err != nil {
		return errl.Errorf("failed to backup database: %w", err)
	}

	// Truncate the WAL and refresh query planner statistics without locking for a full VACUUM
	if _, err := s.conn.ExecContext(ctx, "PRAGMA wal_checkpoint(TRUNCATE)"); err != nil {
		return errl.Errorf("failed to checkpoint WAL: %w", err)
	}
	if _, err := s.conn.ExecContext(ctx, "PRAGMA optimize"); err != nil {
		return errl.Errorf("failed to optimize database: %w", err)
	}

	return nil
}

func (s *Service) Compact(ctx context.Context) error {
	// Perform VACUUM
	start := time.Now()
	if _, err := s.conn.ExecContext(ctx, "VACUUM"); err != nil {
		slog.Error("failed to vacuum database", "error", err, "elapsed", time.Since(start))
		return errl.Errorf("failed to vacuum database: %w", err)
	}

	slog.Info("Database vacuumed successfully", "elapsed", time.Since(start))
	return nil
}

// resolveBackupLocation computes the backup directory, base name, and extension for dbPath.
// It returns ok=false when dbPath refers to an in-memory database.
func resolveBackupLocation(dbPath string) (absOrigin, backupDir, name, ext string, ok bool, err error) {
	if dbPath == "" || dbPath == ":memory:" || strings.HasPrefix(dbPath, "file::memory:") {
		return "", "", "", "", false, nil
	}

	cleanPath := strings.TrimPrefix(dbPath, "file:")
	if idx := strings.IndexByte(cleanPath, '?'); idx >= 0 {
		cleanPath = cleanPath[:idx]
	}

	absOrigin, err = filepath.Abs(cleanPath)
	if err != nil {
		return "", "", "", "", false, errl.Errorf("failed to get absolute path of database: %w", err)
	}

	dir := filepath.Dir(absOrigin)
	filename := filepath.Base(absOrigin)
	ext = filepath.Ext(filename)
	name = strings.TrimSuffix(filename, ext)
	backupDir = filepath.Join(dir, "backups")
	return absOrigin, backupDir, name, ext, true, nil
}

// Backup creates a compacted online backup of the database in a "backups" subdirectory.
// The backup filename includes the day of the week (1=Monday, ..., 7=Sunday).
func (s *Service) Backup(ctx context.Context) error {
	absOrigin, backupDir, name, ext, ok, err := resolveBackupLocation(s.dbPath)
	if err != nil {
		return err
	}
	if !ok {
		return nil
	}

	// Determine day of week (1=Monday, ..., 7=Sunday)
	weekday := time.Now().Weekday()
	dayNum := int(weekday)
	if dayNum == 0 {
		dayNum = 7
	}

	// Construct destination filename
	backupFilename := fmt.Sprintf("%s_%d%s", name, dayNum, ext)
	destination := filepath.Join(backupDir, backupFilename)

	// Perform atomic online backup via VACUUM INTO
	slog.Info("Performing backup", slog.String("origin", absOrigin), slog.String("destination", destination))
	if err := backupToFile(ctx, s.conn, destination); err != nil {
		return errl.Errorf("failed to perform backup: %w", err)
	}

	return nil
}

// backupToFile writes a self-contained, compacted backup of conn to destination using VACUUM INTO.
// It writes to a temporary file first and renames it atomically on success.
func backupToFile(ctx context.Context, conn *sql.DB, destination string) error {
	if err := os.MkdirAll(filepath.Dir(destination), 0755); err != nil {
		return errl.Errorf("failed to create backup directory: %w", err)
	}

	tmpPath := destination + ".tmp"
	_ = os.Remove(tmpPath)

	if _, err := conn.ExecContext(ctx, "VACUUM INTO ?", tmpPath); err != nil {
		_ = os.Remove(tmpPath)
		return errl.Errorf("VACUUM INTO failed: %w", err)
	}

	if err := os.Rename(tmpPath, destination); err != nil {
		_ = os.Remove(tmpPath)
		return errl.Errorf("failed to rename backup file: %w", err)
	}

	return nil
}

// backupBeforeMigration creates a timestamped backup in the "backups" subdirectory next to dbPath
// before running schema migrations. In-memory databases are skipped.
func backupBeforeMigration(conn *sql.DB, dbPath string, fromVersion, toVersion int) (string, error) {
	_, backupDir, name, ext, ok, err := resolveBackupLocation(dbPath)
	if err != nil {
		return "", err
	}
	if !ok {
		return "", nil
	}

	backupFilename := fmt.Sprintf("%s_pre_v%d_to_v%d_%s%s", name, fromVersion, toVersion, time.Now().Format("20060102_150405"), ext)
	destination := filepath.Join(backupDir, backupFilename)

	if err := backupToFile(context.Background(), conn, destination); err != nil {
		return "", err
	}

	slog.Info("Created pre-migration backup", "from_version", fromVersion, "to_version", toVersion, "path", destination)
	return destination, nil
}
