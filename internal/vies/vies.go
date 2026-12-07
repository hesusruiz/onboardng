package vies

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/hesusruiz/onboardng/internal/db"
	"github.com/hesusruiz/utils/errl"
	"github.com/hesusruiz/utils/htc"
)

const (
	endpoint      = "https://ec.europa.eu/taxation_customs/vies/rest-api/check-vat-number"
	DefaultDBPath = "data/vies_cache.db"
)

type CheckVATRequest struct {
	CountryCode string `json:"countryCode"`
	VATNumber   string `json:"vatNumber"`

	// Optional fields for approximate matching
	RequesterMemberStateCode string `json:"requesterMemberStateCode,omitempty"`
	RequesterNumber          string `json:"requesterNumber,omitempty"`
	TraderName               string `json:"traderName,omitempty"`
	TraderStreet             string `json:"traderStreet,omitempty"`
	TraderPostalCode         string `json:"traderPostalCode,omitempty"`
	TraderCity               string `json:"traderCity,omitempty"`
	TraderCompanyType        string `json:"traderCompanyType,omitempty"`
}

type CheckVATResponse struct {
	CountryCode string    `json:"countryCode"`
	VATNumber   string    `json:"vatNumber"`
	RequestDate time.Time `json:"requestDate"`

	Valid             bool   `json:"valid"`
	RequestIdentifier string `json:"requestIdentifier"`

	Name    string `json:"name"`
	Address string `json:"address"`

	TraderName        string `json:"traderName"`
	TraderStreet      string `json:"traderStreet"`
	TraderPostalCode  string `json:"traderPostalCode"`
	TraderCity        string `json:"traderCity"`
	TraderCompanyType string `json:"traderCompanyType"`

	TraderNameMatch        string `json:"traderNameMatch"`
	TraderStreetMatch      string `json:"traderStreetMatch"`
	TraderPostalCodeMatch  string `json:"traderPostalCodeMatch"`
	TraderCityMatch        string `json:"traderCityMatch"`
	TraderCompanyTypeMatch string `json:"traderCompanyTypeMatch"`
}

// Service provides VIES VAT validation backed by a local SQLite cache.
type Service struct {
	db *sql.DB
	//	client    *http.Client
	htcClient *htc.Client
}

// NewService creates a new VIES validation service using the specified SQLite database path.
// If dbPath is empty, DefaultDBPath ("vies_cache.db" in the current directory) is used.
func NewService(dbPath string) (*Service, error) {
	if dbPath == "" {
		dbPath = DefaultDBPath
	}

	htcConfig := &htc.Config{
		Timeout:       30 * time.Second,
		RateLimitMode: htc.RateLimitSerial,
		RetryPost:     true,
	}

	htcClient, err := htc.New(endpoint, htcConfig)
	if err != nil {
		return nil, fmt.Errorf("creating htc client: %w", err)
	}

	dbConn, err := db.OpenSQLite(dbPath)
	if err != nil {
		return nil, fmt.Errorf("failed to open VIES cache database: %w", err)
	}

	schema := `
	CREATE TABLE IF NOT EXISTS vat_validations (
		country_code TEXT NOT NULL,
		vat_number   TEXT NOT NULL,
		request_date DATETIME NOT NULL,
		valid        BOOLEAN NOT NULL,
		PRIMARY KEY (country_code, vat_number)
	);`
	if _, err := dbConn.Exec(schema); err != nil {
		dbConn.Close()
		return nil, fmt.Errorf("failed to initialize VIES cache table: %w", err)
	}

	return &Service{
		db:        dbConn,
		htcClient: htcClient,
	}, nil
}

// Close closes the underlying SQLite database connection.
func (s *Service) Close() error {
	if s.db != nil {
		return s.db.Close()
	}
	return nil
}

// CheckVAT validates a VAT number for a given country code, returning a cached validation
// if one exists and is less than 1 month old, or querying the VIES API and caching the result.
// The VAT number is ensured to have the "VATCC-" prefix before validation.
func (s *Service) CheckVAT(ctx context.Context, nocache bool, countryCode, vatNumber string) (*CheckVATResponse, error) {
	countryCode = strings.ToUpper(strings.TrimSpace(countryCode))
	vatNumber = strings.ToUpper(strings.TrimSpace(vatNumber))

	// Perform some formal checks on the vatNumber
	// Must be of 5 chars minimum
	if len(vatNumber) < 5 {
		return nil, errl.Errorf("VAT number too short: %s", vatNumber)
	}

	// vatNumber must start with a digit or a letter
	if (vatNumber[0] < '0' || vatNumber[0] > '9') && (vatNumber[0] < 'A' || vatNumber[0] > 'Z') {
		return nil, errl.Errorf("VAT number must start with a digit or letter: %s", vatNumber)
	}

	// 1. Check cache
	if !nocache {
		slog.Info("Check CACHE", "country", countryCode, "VATnumber", vatNumber)
		var cached CheckVATResponse
		err := s.db.QueryRowContext(
			ctx,
			`SELECT country_code, vat_number, request_date, valid FROM vat_validations WHERE country_code = ? AND vat_number = ?`,
			countryCode, vatNumber,
		).Scan(&cached.CountryCode, &cached.VATNumber, &cached.RequestDate, &cached.Valid)

		if err == nil {
			// Entry is valid for 1 month from RequestDate
			if time.Now().Before(cached.RequestDate.AddDate(0, 1, 0)) {
				slog.Info("CACHE found", "valid", cached.Valid)
				return &cached, nil
			}
		} else if !errors.Is(err, sql.ErrNoRows) {
			return nil, errl.Errorf("failed to query VIES cache for %s and %s: %w", countryCode, vatNumber, err)
		}
	}

	slog.Info("CACHE miss", "country", countryCode, "VATnumber", vatNumber)
	// 2. Cache miss or expired: call external VIES API
	result, err := s.fetchVIES(ctx, countryCode, vatNumber)
	if err != nil {
		return nil, errl.Errorf("failed to fetch VIES validation for %s and %s: %w", countryCode, vatNumber, err)
	}

	if result.CountryCode == "" {
		result.CountryCode = countryCode
	}
	if result.VATNumber == "" {
		result.VATNumber = vatNumber
	}
	if result.RequestDate.IsZero() {
		result.RequestDate = time.Now().UTC()
	}

	// 3. Save to cache
	_, err = s.db.ExecContext(
		ctx,
		`INSERT INTO vat_validations (country_code, vat_number, request_date, valid)
		 VALUES (?, ?, ?, ?)
		 ON CONFLICT(country_code, vat_number) DO UPDATE SET
		     request_date = excluded.request_date,
		     valid        = excluded.valid`,
		countryCode, vatNumber, result.RequestDate, result.Valid,
	)
	if err != nil {
		return nil, errl.Errorf("failed to store VIES validation for %s and %s in cache: %w", countryCode, vatNumber, err)
	}

	return result, nil
}

func (s *Service) fetchVIES(ctx context.Context, countryCode, vatNumber string) (*CheckVATResponse, error) {
	countryCode = strings.ToUpper(strings.TrimSpace(countryCode))
	vatNumber = strings.ToUpper(strings.TrimSpace(vatNumber))

	reqBody := CheckVATRequest{
		CountryCode: countryCode,
		VATNumber:   vatNumber,
	}

	res, err := s.htcClient.Post(ctx, endpoint, reqBody)
	if err != nil {
		return nil, errl.Errorf("failed to call VIES API for %s and %s: %w", countryCode, vatNumber, err)
	}

	if !res.IsSuccess() {
		return nil, errl.Errorf("unexpected HTTP status for %s and %s: %s", countryCode, vatNumber, res.StatusError())
	}

	var result CheckVATResponse
	if err := res.JSON(&result); err != nil {
		return nil, errl.Errorf("failed to decode VIES API response for %s and %s: %w", countryCode, vatNumber, err)
	}

	return &result, nil

}

var (
	defaultOnce    sync.Once
	defaultService *Service
	defaultInitErr error
)

// CheckVAT uses the default SQLite-backed VIES service ("vies_cache.db" in the current directory).
func CheckVAT(ctx context.Context, nocache bool, countryCode, vatNumber string) (*CheckVATResponse, error) {
	defaultOnce.Do(func() {
		defaultService, defaultInitErr = NewService(DefaultDBPath)
	})
	if defaultInitErr != nil {
		return nil, errl.Errorf("failed to initialize VIES service: %w", defaultInitErr)
	}
	return defaultService.CheckVAT(ctx, nocache, countryCode, vatNumber)
}
