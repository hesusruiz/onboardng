package server

import (
	"context"

	"github.com/hesusruiz/onboardng/credissuance"
	"github.com/hesusruiz/onboardng/internal/db"
)

// DBServiceProvider enables easy testing or replacing of the database implementation
type DBServiceProvider interface {
	CreateRegistration(reg *db.RegistrationRecord) error
	GetRegistrationByVatID(vatID string) (*db.RegistrationRecord, error)
	GetRegistrationByID(registrationID string) (*db.RegistrationRecord, error)
	GetRegistrationByEmail(email string) (*db.RegistrationRecord, error)
	GetRegistrationByEmailOrVatID(email string, vatID string) (*db.RegistrationRecord, error)
	GetRegistrations(limit, offset int) ([]*db.RegistrationRecord, int, error)
	UpdateRegistrationStatus(reg *db.RegistrationRecord) error
	UpdateApproval(vatID string, approved db.RegistrationStatus) error
	UpdateRepresentativesByVatID(vatID string, rep *db.RegistrationRecord) error
	LogRegError(vatId string, message string, regId string, email string) error
	LogRegInfo(vatId string, message string, regId string, email string) error
	LogRegWarn(vatId string, message string, regId string, email string) error
	LogRegDebug(vatId string, message string, regId string, email string) error
	GetRegistrationLogs(vatID string, limit, offset int) ([]*db.RegistrationLogEntry, error)
	GetRegistrationFiles(vatID string, limit, offset int) ([]*db.RegistrationFile, error)
	GetRegistrationFile(fileID string) (*db.RegistrationFile, error)
}

// MailServiceProvider enables easy testing or replacing of the mail implementation
type MailServiceProvider interface {
	SendVerificationCodeEmail(email string, code string) error
	SendTestEmail() error
	SendFirstPhaseEmail(reg *db.RegistrationRecord) error
	SendSecondPhaseEmail(reg *db.RegistrationRecord, pdf []byte) error
	SendIssuerErrorEmail(reg *db.RegistrationRecord, payload string, errorMsg string) error
	SendCheckIssuerErrorEmail(payload string, errorMsg string) error
	SendReminderEmail(reg *db.RegistrationRecord) error
}

// IssuanceServiceProvider enables easy testing or replacing of the issuance implementation
type IssuanceServiceProvider interface {
	GetAccessToken(ctx context.Context) (string, error)
	TMFGetOrganizationByELSI(ctx context.Context, accessToken string, elsi string) ([]credissuance.Organization, error)
	TMFDeleteOrganization(ctx context.Context, accessToken string, id string) error

	// LEARIssuanceRequest initiates the second step of the process: requesting the issuance
	// of a new Verifiable Credential using the previously obtained access token.
	LEARIssuanceRequestOld(ctx context.Context, accessToken string, learCredData *credissuance.LEARIssuanceRequestBody) ([]byte, error)
	LEARIssuanceRequestNew(ctx context.Context, accessToken string, newCredData *credissuance.LEARIssuanceRequestBodyNew) (*credissuance.LEARIssuanceResponseNew, error)

	TMFCreateOrganization(ctx context.Context, accessToken string, org *credissuance.Organization_Create) (*credissuance.Organization, error)
	TMFUpdateOrganization(ctx context.Context, accessToken string, id string, org *credissuance.Organization_Update) (*credissuance.Organization, error)
}
