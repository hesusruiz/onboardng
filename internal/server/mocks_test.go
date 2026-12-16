package server

import (
	"context"

	"github.com/hesusruiz/onboardng/credissuance"
	"github.com/hesusruiz/onboardng/internal/db"
)

type MockDB struct {
	SaveRegistrationFunc              func(reg *db.RegistrationRecord) error
	GetRegistrationByVatIDFunc        func(vatID string) (*db.RegistrationRecord, error)
	GetRegistrationByIDFunc           func(registrationID string) (*db.RegistrationRecord, error)
	GetRegistrationByEmailFunc        func(email string) (*db.RegistrationRecord, error)
	GetRegistrationByEmailOrVatIDFunc func(email, vatID string) (*db.RegistrationRecord, error)
	GetRegistrationsFunc              func(limit, offset int) ([]*db.RegistrationRecord, int, error)
	UpdateRegistrationStatusFunc      func(reg *db.RegistrationRecord) error
	UpdateApprovalFunc                func(vatID string, approved db.RegistrationStatus) error
	UpdateRepresentativesByVatIDFunc  func(vatID string, rep *db.RegistrationRecord) error
	LogRegErrorFunc                   func(vatID string, message string, regID string, email string) error
	LogRegInfoFunc                    func(vatID string, message string, regID string, email string) error
	LogRegWarnFunc                    func(vatID string, message string, regID string, email string) error
	LogRegDebugFunc                   func(vatID string, message string, regID string, email string) error
	GetRegistrationLogsFunc           func(vatID string, limit, offset int) ([]*db.RegistrationLogEntry, error)
	GetRegistrationFilesFunc          func(vatID string, limit, offset int) ([]*db.RegistrationFile, error)
	GetRegistrationFileFunc           func(fileID string) (*db.RegistrationFile, error)
}

func (m *MockDB) CreateRegistration(reg *db.RegistrationRecord) error {
	return m.SaveRegistrationFunc(reg)
}
func (m *MockDB) UpdateRegistrationStatus(reg *db.RegistrationRecord) error {
	return m.UpdateRegistrationStatusFunc(reg)
}
func (m *MockDB) UpdateApproval(vatID string, approved db.RegistrationStatus) error {
	return m.UpdateApprovalFunc(vatID, approved)
}

func (m *MockDB) LogRegWarn(vatID string, message string, regID string, email string) error {
	return m.LogRegWarnFunc(vatID, message, regID, email)
}
func (m *MockDB) LogRegInfo(vatID string, message string, regID string, email string) error {
	return m.LogRegInfoFunc(vatID, message, regID, email)
}
func (m *MockDB) LogRegError(vatID string, message string, regID string, email string) error {
	return m.LogRegErrorFunc(vatID, message, regID, email)
}
func (m *MockDB) LogRegDebug(vatID string, message string, regID string, email string) error {
	return m.LogRegDebugFunc(vatID, message, regID, email)
}
func (m *MockDB) GetRegistrationByVatID(vatID string) (*db.RegistrationRecord, error) {
	return m.GetRegistrationByVatIDFunc(vatID)
}
func (m *MockDB) GetRegistrationByEmail(email string) (*db.RegistrationRecord, error) {
	return m.GetRegistrationByEmailFunc(email)
}
func (m *MockDB) GetRegistrationByEmailOrVatID(email, vatID string) (*db.RegistrationRecord, error) {
	return m.GetRegistrationByEmailOrVatIDFunc(email, vatID)
}
func (m *MockDB) GetRegistrations(limit, offset int) ([]*db.RegistrationRecord, int, error) {
	return m.GetRegistrationsFunc(limit, offset)
}
func (m *MockDB) GetRegistrationLogs(vatID string, limit, offset int) ([]*db.RegistrationLogEntry, error) {
	return m.GetRegistrationLogsFunc(vatID, limit, offset)
}
func (m *MockDB) GetRegistrationFiles(vatID string, limit, offset int) ([]*db.RegistrationFile, error) {
	return m.GetRegistrationFilesFunc(vatID, limit, offset)
}
func (m *MockDB) GetRegistrationFile(fileID string) (*db.RegistrationFile, error) {
	return m.GetRegistrationFileFunc(fileID)
}
func (m *MockDB) GetRegistrationByID(registrationID string) (*db.RegistrationRecord, error) {
	return m.GetRegistrationByIDFunc(registrationID)
}
func (m *MockDB) UpdateRepresentativesByVatID(vatID string, rep *db.RegistrationRecord) error {
	return m.UpdateRepresentativesByVatIDFunc(vatID, rep)
}

type MockMail struct {
	SendVerificationCodeFunc func(email string, code string) error
	SendTestEmailFunc        func() error
	SendFirstPhaseEmailFunc  func(reg *db.RegistrationRecord) error
	SendSecondPhaseEmailFunc func(reg *db.RegistrationRecord, pdf []byte) error
	SendIssuerErrorFunc      func(reg *db.RegistrationRecord, payload string, errorMsg string) error
	SendCheckIssuerErrorFunc func(payload string, errorMsg string) error
	SendEmailFunc            func(to, cc, bcc []string, subject string, templateName string, data any) error
	SendReminderEmailFunc    func(reg *db.RegistrationRecord) error
}

func (m *MockMail) SendVerificationCodeEmail(email string, code string) error {
	return m.SendVerificationCodeFunc(email, code)
}
func (m *MockMail) SendTestEmail() error {
	return m.SendTestEmailFunc()
}
func (m *MockMail) SendFirstPhaseEmail(reg *db.RegistrationRecord) error {
	return m.SendFirstPhaseEmailFunc(reg)
}
func (m *MockMail) SendSecondPhaseEmail(reg *db.RegistrationRecord, pdf []byte) error {
	return m.SendSecondPhaseEmailFunc(reg, pdf)
}
func (m *MockMail) SendIssuerErrorEmail(reg *db.RegistrationRecord, payload string, errorMsg string) error {
	return m.SendIssuerErrorFunc(reg, payload, errorMsg)
}
func (m *MockMail) SendCheckIssuerErrorEmail(payload string, errorMsg string) error {
	return m.SendCheckIssuerErrorFunc(payload, errorMsg)
}
func (m *MockMail) SendEmail(to, cc, bcc []string, subject string, templateName string, data any) error {
	if m.SendEmailFunc != nil {
		return m.SendEmailFunc(to, cc, bcc, subject, templateName, data)
	}
	return nil
}
func (m *MockMail) SendReminderEmail(reg *db.RegistrationRecord) error {
	if m.SendReminderEmailFunc != nil {
		return m.SendReminderEmailFunc(reg)
	}
	return nil
}

type MockIssuance struct {
	GetAccessTokenFunc           func(context.Context) (string, error)
	TMFGetOrganizationByELSIFunc func(context context.Context, accessToken string, elsi string) ([]credissuance.Organization, error)
	TMFDeleteOrganizationFunc    func(context context.Context, accessToken string, id string) error
	LEARIssuanceRequestOldFunc   func(context context.Context, accessToken string, learCredData *credissuance.LEARIssuanceRequestBody) ([]byte, error)
	LEARIssuanceRequestNewFunc   func(context context.Context, accessToken string, newCredData *credissuance.LEARIssuanceRequestBodyNew) (*credissuance.LEARIssuanceResponseNew, error)
	TMFCreateOrganizationFunc    func(context context.Context, accessToken string, org *credissuance.Organization_Create) (*credissuance.Organization, error)
	TMFUpdateOrganizationFunc    func(context context.Context, accessToken string, id string, org *credissuance.Organization_Update) (*credissuance.Organization, error)
}

func (m *MockIssuance) GetAccessToken(ctx context.Context) (string, error) {
	return m.GetAccessTokenFunc(ctx)
}
func (m *MockIssuance) TMFGetOrganizationByELSI(context context.Context, accessToken string, elsi string) ([]credissuance.Organization, error) {
	return m.TMFGetOrganizationByELSIFunc(context, accessToken, elsi)
}
func (m *MockIssuance) TMFDeleteOrganization(context context.Context, accessToken string, id string) error {
	return m.TMFDeleteOrganizationFunc(context, accessToken, id)
}
func (m *MockIssuance) LEARIssuanceRequestOld(context context.Context, accessToken string, learCredData *credissuance.LEARIssuanceRequestBody) ([]byte, error) {
	return m.LEARIssuanceRequestOldFunc(context, accessToken, learCredData)
}
func (m *MockIssuance) LEARIssuanceRequestNew(context context.Context, accessToken string, newCredData *credissuance.LEARIssuanceRequestBodyNew) (*credissuance.LEARIssuanceResponseNew, error) {
	return m.LEARIssuanceRequestNewFunc(context, accessToken, newCredData)
}
func (m *MockIssuance) TMFCreateOrganization(context context.Context, accessToken string, org *credissuance.Organization_Create) (*credissuance.Organization, error) {
	return m.TMFCreateOrganizationFunc(context, accessToken, org)
}
func (m *MockIssuance) TMFUpdateOrganization(context context.Context, accessToken string, id string, org *credissuance.Organization_Update) (*credissuance.Organization, error) {
	return m.TMFUpdateOrganizationFunc(context, accessToken, id, org)
}
