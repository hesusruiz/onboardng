package db

import (
	"database/sql"
	"encoding/json"
	"errors"
	"log/slog"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/hesusruiz/onboardng/internal/configuration"
	"github.com/hesusruiz/utils/errl"
	_ "modernc.org/sqlite"
)

type RegistrationStatus int

const (
	RegistrationStatusPending RegistrationStatus = iota
	RegistrationStatusApproved
	RegistrationStatusRejected
)

// RegistrationRecord represents a user registration record in the database
type RegistrationRecord struct {

	// The first step of registration, called a "solo" registration, without real verification
	//

	// Unique identifier of the registration
	RegistrationID string `json:"registration_id"`

	// Email of the person/user performing the registration. The email will be verified by sending a verification code
	// to the email supplied.
	Email string `json:"email"`

	// Name and surname of the user
	FirstName string `json:"first_name"`
	LastName  string `json:"last_name"`

	// Identification of the company that the user is registering
	// Official name of the company as it appears in the registry of incorporation
	CompanyName string `json:"company_name"`

	// Country code (two-letter code) of incorporation of the company
	Country string `json:"country"`

	// VAT ID of the company. Together with the country code, it is the unique identifier of the company
	VatID string `json:"vat_id"`

	// Street address of the company
	StreetAddress string `json:"street_address"`

	// City of the company
	City string `json:"city"`

	// Postal code of the company
	PostalCode string `json:"postal_code"`

	// Role of the company in DOME (Seller or Buyer)
	Role string `json:"role"`

	// Timestamps of the registration record
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`

	// Flags for the sub-steps of the first step of registration
	// true if an email has been sent to the user to notify him about the registration
	Notified bool `json:"notified"`
	// true if the Verifiable credential has been issued to the user
	Issued bool `json:"issued"`
	// true if the user has been registered in the TMF
	TMFRegistered bool `json:"tmf_registered"`

	//
	// The second step of the registration, when the company formalizes the registration
	//

	// Identification data about the Legal Representative of the company
	LRFirstName string `json:"lr_first_name"`
	LRLastName  string `json:"lr_last_name"`
	LREmail     string `json:"lr_email"`
	LRCountry   string `json:"lr_country"`
	LRIdCard    string `json:"lr_id_card"`

	// Identification data about the Legal Entity Authorized Representative (LEAR) of the company
	// This is the person who will represent the company in DOME and act as the main contact for the company
	LEARFirstName    string `json:"lear_first_name"`
	LEARLastName     string `json:"lear_last_name"`
	LEAREmail        string `json:"lear_email"`
	LEARCountry      string `json:"lear_country"`
	LEARAddress      string `json:"lear_address"`
	LEARIdCard       string `json:"lear_id_card"`
	LEARMobileNumber string `json:"lear_mobile_number"`

	// State of the second step of registration
	// Data about the LR has been successfully registered
	// TODO: this field is not being used now (and is not useful), perform a migration to detele it
	LRCompleted bool `json:"lr_completed"`
	// Data about the LEAR has been successfully registered
	LEARCompleted bool `json:"lear_completed"`
	// Files about the company's official registration and the LEAR have been provided, but may be pending its verification
	FilesUploaded bool `json:"files_uploaded"`
	// Status of the second step: 0 = pending, 1 = approved, 2 = rejected
	Approved RegistrationStatus `json:"approved"`
	// Status of the credential lifecycle (empty string is the initial status)
	CredentialStatus string `json:"credential_status"`
}

func (r *RegistrationRecord) String() string {
	// Format as JSON for logging purposes
	b, _ := json.Marshal(r)
	return string(b)
}

// Service provides database operations for registrations
type Service struct {
	dbPath  string
	conn    *sql.DB
	runtime configuration.RuntimeEnv
}

// OpenSQLite opens a SQLite database with safe concurrency and durability defaults.
func OpenSQLite(path string) (*sql.DB, error) {
	if path != ":memory:" && !strings.HasPrefix(path, "file:") {
		dir := filepath.Dir(path)
		if err := os.MkdirAll(dir, 0755); err != nil {
			return nil, errl.Errorf("failed to create data directory: %w", err)
		}
	}

	params := url.Values{}
	params.Set("_busy_timeout", "5000")
	params.Set("_journal_mode", "WAL")
	params.Set("_synchronous", "NORMAL")
	params.Set("_foreign_keys", "on")
	params.Set("_txlock", "immediate")

	dsn := path
	if !strings.HasPrefix(dsn, "file:") {
		dsn = "file:" + dsn
	}
	sep := "?"
	if strings.Contains(dsn, "?") {
		sep = "&"
	}
	dsn += sep + params.Encode()

	dbConn, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, errl.Errorf("failed to open database: %w", err)
	}

	// Serialize in-process writes cleanly via Go's connection pool while WAL and
	// busy_timeout protect against external processes accessing the database.
	dbConn.SetMaxOpenConns(1)

	if err := dbConn.Ping(); err != nil {
		dbConn.Close()
		return nil, errl.Errorf("failed to ping database: %w", err)
	}

	return dbConn, nil
}

func NewDBService(runtime configuration.RuntimeEnv, path string) (*Service, error) {

	// Open the database
	dbConn, err := OpenSQLite(path)
	if err != nil {
		return nil, err
	}

	// Run schema initialization / migrations
	if err := runMigrations(dbConn, path); err != nil {
		dbConn.Close()
		return nil, errl.Errorf("failed to migrate database: %w", err)
	}

	return &Service{dbPath: path, conn: dbConn, runtime: runtime}, nil
}

func (s *Service) Close() error {
	return s.conn.Close()
}

var ErrorAlreadyExists = errors.New("already exists")

type sqlExecer interface {
	Exec(query string, args ...any) (sql.Result, error)
}

func (s *Service) CreateRegistration(reg *RegistrationRecord) error {
	insertQuery := `
	INSERT INTO registrations (
		registration_id, email, first_name, last_name, company_name, country, vat_id,
		street_address, city, postal_code, role,
		created_at, updated_at, notified, issued, tmf_registered,
		lr_first_name, lr_last_name, lr_email, lr_country, lr_id_card,
		lear_first_name, lear_last_name, lear_email, lear_country, lear_address, lear_id_card, lear_mobile_number,
		lear_completed, files_uploaded, approved, credential_status
	) VALUES (
		:registration_id, :email, :first_name, :last_name, :company_name, :country, :vat_id,
		:street_address, :city, :postal_code, :role,
		:created_at, :updated_at, :notified, :issued, :tmf_registered,
		:lr_first_name, :lr_last_name, :lr_email, :lr_country, :lr_id_card,
		:lear_first_name, :lear_last_name, :lear_email, :lear_country, :lear_address, :lear_id_card, :lear_mobile_number,
		:lear_completed, :files_uploaded, :approved, :credential_status
	)`

	now := time.Now()
	reg.CreatedAt = now
	reg.UpdatedAt = now
	reg.Notified = false
	reg.Issued = false
	reg.TMFRegistered = false

	tx, err := s.conn.Begin()
	if err != nil {
		return errl.Errorf("failed to begin transaction: %w", err)
	}
	defer tx.Rollback()

	// Check if a registration with the same VAT ID already exists
	var vatRegID string
	err = tx.QueryRow("SELECT registration_id FROM registrations WHERE vat_id = :vat_id", sql.Named("vat_id", reg.VatID)).Scan(&vatRegID)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return errl.Errorf("failed to search for VAT ID: %w", err)
	}
	vatExists := err == nil

	// Check if a registration with the same email already exists
	var emailRegID string
	err = tx.QueryRow("SELECT registration_id FROM registrations WHERE email = :email", sql.Named("email", reg.Email)).Scan(&emailRegID)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return errl.Errorf("failed to search for email: %w", err)
	}
	emailExists := err == nil

	if vatExists && emailExists && vatRegID == emailRegID {
		slog.Info("Registration exists with same email and VAT ID, amending", "environment", s.runtime, "vat_id", reg.VatID, "email", reg.Email)
		// Reuse the existing registration ID
		reg.RegistrationID = vatRegID
		if err := amendRegistration(tx, reg); err != nil {
			return err
		}
		if err := tx.Commit(); err != nil {
			return errl.Errorf("failed to commit amended registration: %w", err)
		}
		return nil
	}

	// Otherwise, if either exists, it's a conflict since they don't belong to the same record
	if vatExists {
		return errl.Errorf("%w: company with VAT ID %s already registered with a different email", ErrorAlreadyExists, reg.VatID)
	}
	if emailExists {
		return errl.Errorf("%w: user with email %s already registered with a different VAT ID", ErrorAlreadyExists, reg.Email)
	}

	// No conflicts, insert as new
	_, err = tx.Exec(insertQuery,
		sql.Named("registration_id", reg.RegistrationID),
		sql.Named("email", reg.Email),
		sql.Named("first_name", reg.FirstName),
		sql.Named("last_name", reg.LastName),
		sql.Named("company_name", reg.CompanyName),
		sql.Named("country", reg.Country),
		sql.Named("vat_id", reg.VatID),
		sql.Named("street_address", reg.StreetAddress),
		sql.Named("city", reg.City),
		sql.Named("postal_code", reg.PostalCode),
		sql.Named("role", reg.Role),
		sql.Named("created_at", reg.CreatedAt),
		sql.Named("updated_at", reg.UpdatedAt),
		sql.Named("notified", reg.Notified),
		sql.Named("issued", reg.Issued),
		sql.Named("tmf_registered", reg.TMFRegistered),
		sql.Named("lr_first_name", reg.LRFirstName),
		sql.Named("lr_last_name", reg.LRLastName),
		sql.Named("lr_email", reg.LREmail),
		sql.Named("lr_country", reg.LRCountry),
		sql.Named("lr_id_card", reg.LRIdCard),
		sql.Named("lear_first_name", reg.LEARFirstName),
		sql.Named("lear_last_name", reg.LEARLastName),
		sql.Named("lear_email", reg.LEAREmail),
		sql.Named("lear_country", reg.LEARCountry),
		sql.Named("lear_address", reg.LEARAddress),
		sql.Named("lear_id_card", reg.LEARIdCard),
		sql.Named("lear_mobile_number", reg.LEARMobileNumber),
		sql.Named("lear_completed", reg.LEARCompleted),
		sql.Named("files_uploaded", reg.FilesUploaded),
		sql.Named("approved", reg.Approved),
		sql.Named("credential_status", reg.CredentialStatus),
	)
	if err != nil {
		return errl.Errorf("failed to insert registration: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return errl.Errorf("failed to commit registration: %w", err)
	}
	return nil

}

// UpdateRegistrationStatus updates the status flags of a registration.
// Other fields are not updated, except the timestamp of the update.
func (s *Service) UpdateRegistrationStatus(reg *RegistrationRecord) error {
	reg.UpdatedAt = time.Now()
	query := `
	UPDATE registrations SET
		updated_at = :updated_at,
		notified = :notified,
		issued = :issued,
		tmf_registered = :tmf_registered
	WHERE registration_id = :registration_id AND email = :email`
	_, err := s.conn.Exec(query,
		sql.Named("updated_at", reg.UpdatedAt),
		sql.Named("notified", reg.Notified),
		sql.Named("issued", reg.Issued),
		sql.Named("tmf_registered", reg.TMFRegistered),
		sql.Named("registration_id", reg.RegistrationID),
		sql.Named("email", reg.Email),
	)
	if err != nil {
		return errl.Errorf("failed to update registration: %w", err)
	}
	return nil
}

func (s *Service) UpdateApproval(vatID string, approved RegistrationStatus) error {
	now := time.Now()
	query := `
	UPDATE registrations SET
		approved = :approved,
		updated_at = :updated_at
	WHERE vat_id = :vat_id`
	_, err := s.conn.Exec(query,
		sql.Named("approved", approved),
		sql.Named("updated_at", now),
		sql.Named("vat_id", vatID),
	)
	if err != nil {
		return errl.Errorf("failed to update approval: %w", err)
	}
	return nil
}

// AmendRegistration updates all fields of an existing registration, except the vat_id, email and registration_id.
func (s *Service) AmendRegistration(reg *RegistrationRecord) error {
	return amendRegistration(s.conn, reg)
}

func amendRegistration(execer sqlExecer, reg *RegistrationRecord) error {
	reg.UpdatedAt = time.Now()
	query := `
	UPDATE registrations SET
		first_name = :first_name,
		last_name = :last_name,
		company_name = :company_name,
		country = :country,
		street_address = :street_address,
		city = :city,
		postal_code = :postal_code,
		role = :role,
		updated_at = :updated_at,
		notified = :notified,
		issued = :issued,
		tmf_registered = :tmf_registered
	WHERE vat_id = :vat_id`
	_, err := execer.Exec(query,
		sql.Named("first_name", reg.FirstName),
		sql.Named("last_name", reg.LastName),
		sql.Named("company_name", reg.CompanyName),
		sql.Named("country", reg.Country),
		sql.Named("street_address", reg.StreetAddress),
		sql.Named("city", reg.City),
		sql.Named("postal_code", reg.PostalCode),
		sql.Named("role", reg.Role),
		sql.Named("updated_at", reg.UpdatedAt),
		sql.Named("notified", reg.Notified),
		sql.Named("issued", reg.Issued),
		sql.Named("tmf_registered", reg.TMFRegistered),
		sql.Named("vat_id", reg.VatID),
	)
	if err != nil {
		return errl.Errorf("failed to amend registration: %w", err)
	}
	return nil
}

const registrationSelectColumns = `
	registration_id, email, first_name, last_name, company_name, country, vat_id,
	street_address, city, postal_code, role,
	created_at, updated_at, notified, issued, tmf_registered,
	lr_first_name, lr_last_name, lr_email, lr_country, lr_id_card,
	lear_first_name, lear_last_name, lear_email, lear_country, lear_address, lear_id_card, lear_mobile_number,
	lear_completed, files_uploaded, approved, credential_status`

type rowScanner interface {
	Scan(dest ...any) error
}

func scanRegistration(s rowScanner) (*RegistrationRecord, error) {
	var reg RegistrationRecord
	err := s.Scan(
		&reg.RegistrationID, &reg.Email, &reg.FirstName, &reg.LastName, &reg.CompanyName, &reg.Country, &reg.VatID,
		&reg.StreetAddress, &reg.City, &reg.PostalCode, &reg.Role,
		&reg.CreatedAt, &reg.UpdatedAt, &reg.Notified, &reg.Issued, &reg.TMFRegistered,
		&reg.LRFirstName, &reg.LRLastName, &reg.LREmail, &reg.LRCountry, &reg.LRIdCard,
		&reg.LEARFirstName, &reg.LEARLastName, &reg.LEAREmail, &reg.LEARCountry, &reg.LEARAddress, &reg.LEARIdCard, &reg.LEARMobileNumber,
		&reg.LEARCompleted, &reg.FilesUploaded, &reg.Approved, &reg.CredentialStatus,
	)
	if err != nil {
		return nil, err
	}
	return &reg, nil
}

// GetRegistrations retrieves all registrations from the database.
// It supports pagination through the limit and offset parameters.
// It returns the selected list of registrations, the total number of records in the database, and an error if any.
// If limit is negative, then there is no upper bound on the number of rows returned.
// If offset is negative, then the result is the same as if the value zero is provided.
func (s *Service) GetRegistrations(limit, offset int) ([]*RegistrationRecord, int, error) {

	// Get the total number of records in the DB
	var total int
	err := s.conn.QueryRow("SELECT COUNT(*) FROM registrations").Scan(&total)
	if err != nil {
		return nil, 0, errl.Errorf("failed to count registrations: %w", err)
	}

	query := `SELECT ` + registrationSelectColumns + `
	FROM registrations
	ORDER BY created_at DESC
	LIMIT :limit OFFSET :offset`

	rows, err := s.conn.Query(query,
		sql.Named("limit", limit),
		sql.Named("offset", offset),
	)
	if err != nil {
		return nil, 0, errl.Errorf("failed to get registrations: %w", err)
	}
	defer rows.Close()

	var regs []*RegistrationRecord
	for rows.Next() {
		reg, err := scanRegistration(rows)
		if err != nil {
			return nil, 0, errl.Errorf("failed to scan registration row: %w", err)
		}
		regs = append(regs, reg)
	}

	if err = rows.Err(); err != nil {
		return nil, 0, errl.Errorf("failed to iterate over registration rows: %w", err)
	}

	return regs, total, nil
}

// GetRegistration retrieves a registration by VAT ID and email.
// It returns the registration if found, and an error if not found or if any other error occurs.
func (s *Service) GetRegistration(vatID string, email string) (*RegistrationRecord, error) {
	query := `SELECT ` + registrationSelectColumns + `
	FROM registrations
	WHERE vat_id = :vat_id AND email = :email`

	reg, err := scanRegistration(s.conn.QueryRow(query,
		sql.Named("vat_id", vatID),
		sql.Named("email", email),
	))
	if err != nil {
		return nil, errl.Errorf("failed to get registration by VAT ID and email: %w", err)
	}
	return reg, nil
}

// GetRegistrationByEmailOrVatID returns a registration by email or VAT ID
// It returns an error if the registration is not found under any of the provided identifiers
func (s *Service) GetRegistrationByEmailOrVatID(email string, vatID string) (*RegistrationRecord, error) {
	query := `SELECT ` + registrationSelectColumns + `
	FROM registrations
	WHERE email = :email OR vat_id = :vat_id`

	reg, err := scanRegistration(s.conn.QueryRow(query,
		sql.Named("email", email),
		sql.Named("vat_id", vatID),
	))
	if err != nil {
		return nil, errl.Errorf("failed to get registration by email or VAT ID: %w", err)
	}
	return reg, nil
}

// GetRegistrationByVatID retrieves a registration by VAT ID.
// It returns the registration if found, and an error if not found or if any other error occurs.
func (s *Service) GetRegistrationByVatID(vatID string) (*RegistrationRecord, error) {
	query := `SELECT ` + registrationSelectColumns + `
	FROM registrations
	WHERE vat_id = :vat_id`

	reg, err := scanRegistration(s.conn.QueryRow(query, sql.Named("vat_id", vatID)))
	if err != nil {
		return nil, errl.Errorf("failed to get registration by VAT ID: %w", err)
	}
	return reg, nil
}

// GetRegistrationByEmail retrieves a registration by email.
// It returns the registration if found, and an error if not found or if any other error occurs.
func (s *Service) GetRegistrationByEmail(email string) (*RegistrationRecord, error) {
	query := `SELECT ` + registrationSelectColumns + `
	FROM registrations
	WHERE email = :email`

	reg, err := scanRegistration(s.conn.QueryRow(query, sql.Named("email", email)))
	if err != nil {
		return nil, errl.Errorf("failed to get registration by email: %w", err)
	}
	return reg, nil
}

// GetRegistrationByID returns a registration by its registration ID
func (s *Service) GetRegistrationByID(registrationID string) (*RegistrationRecord, error) {
	query := `SELECT ` + registrationSelectColumns + `
	FROM registrations
	WHERE registration_id = :registration_id`

	reg, err := scanRegistration(s.conn.QueryRow(query, sql.Named("registration_id", registrationID)))
	if err != nil {
		return nil, errl.Errorf("failed to get registration by ID: %w", err)
	}
	return reg, nil
}

// UpdateRepresentativesByVatID updates the LR and LEAR fields of a registration by VAT ID.
// The update is ignored by the database if the registration is already approved (approved = 0).
func (s *Service) UpdateRepresentativesByVatID(vatID string, rep *RegistrationRecord) error {
	query := `
	UPDATE registrations SET
		role = :role,
		lr_first_name = :lr_first_name,
		lr_last_name = :lr_last_name,
		lr_email = :lr_email,
		lr_country = :lr_country,
		lr_id_card = :lr_id_card,
		lear_first_name = :lear_first_name,
		lear_last_name = :lear_last_name,
		lear_email = :lear_email,
		lear_country = :lear_country,
		lear_address = :lear_address,
		lear_id_card = :lear_id_card,
		lear_mobile_number = :lear_mobile_number,
		lear_completed = :lear_completed,
		updated_at = :updated_at
	WHERE vat_id = :vat_id AND approved = 0`

	rep.UpdatedAt = time.Now()
	_, err := s.conn.Exec(query,
		sql.Named("role", rep.Role),
		sql.Named("lr_first_name", rep.LRFirstName),
		sql.Named("lr_last_name", rep.LRLastName),
		sql.Named("lr_email", rep.LREmail),
		sql.Named("lr_country", rep.LRCountry),
		sql.Named("lr_id_card", rep.LRIdCard),
		sql.Named("lear_first_name", rep.LEARFirstName),
		sql.Named("lear_last_name", rep.LEARLastName),
		sql.Named("lear_email", rep.LEAREmail),
		sql.Named("lear_country", rep.LEARCountry),
		sql.Named("lear_address", rep.LEARAddress),
		sql.Named("lear_id_card", rep.LEARIdCard),
		sql.Named("lear_mobile_number", rep.LEARMobileNumber),
		sql.Named("lear_completed", rep.LEARCompleted),
		sql.Named("updated_at", rep.UpdatedAt),
		sql.Named("vat_id", vatID),
	)
	if err != nil {
		return errl.Errorf("failed to update representatives: %w", err)
	}
	return nil
}
