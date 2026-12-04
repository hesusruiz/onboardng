package server

import (
	"context"
	"encoding/json"
	"log/slog"
	"strings"

	"github.com/hesusruiz/onboardng/credissuance"
	"github.com/hesusruiz/utils/errl"
)

// The functions below define a series or run-time checks that can be performed to assess if the server is working perfectly,
// including its dependencies.
// They can also be used to debug issues with the configuration files of the server, when deployed in a new environment.
// The checks are intented to be useful even on the production environment, so they have to be non-destructive, or at least
// to be able to revert the environment to the situation before the check was performed.
// For example, we may insert a record in the database, and then update it and delete it, so that the database is back to the
// original state.

func (s *Server) CheckAll(mail, issuer, tmforum, database bool) error {

	slog.Info("Self-Diagnostics: running all checks")

	ctx := context.Background()

	vatID := "B12345678"

	token, err := s.Issuer.GetAccessToken(ctx)
	if err != nil {
		slog.Error(err.Error())
		return err
	}

	if mail {
		err := s.CheckMail()
		if err != nil {
			err = errl.Errorf("Self-Diagnostics: failed to check Mail: %v", err)
			return err
		}
	}

	if issuer {
		err = s.CheckIssuer(ctx, token, vatID)
		if err != nil {
			err = errl.Errorf("Self-Diagnostics: failed to check Issuer: %v", err)
			return err
		}
	}

	if tmforum {
		err := s.CheckTMForum(ctx, token, vatID)
		if err != nil {
			err = errl.Errorf("Self-Diagnostics: failed to check TM Forum: %v", err)
			return err
		}
	}

	if database {
		err := s.CheckDatabase()
		if err != nil {
			err = errl.Errorf("Self-Diagnostics: failed to check Database: %v", err)
			return err
		}
	}

	slog.Info("Self-Diagnostics: all checks passed")
	return nil

}

func (s *Server) CheckIssuer(ctx context.Context, token string, vatID string) error {

	slog.Info("Self-Diagnostics Issuer: checking the Issuer with a test credential")

	if ctx == nil {
		ctx = context.Background()
	}

	// Get an access token to authenticate in the Issuer and TM Forum APIs
	if token == "" {
		var err error
		token, err = s.Issuer.GetAccessToken(ctx)
		if err != nil {
			err = errl.Errorf("Self-Diagnostics Issuer: failed to get access token for credential issuance: %v", err)
			return err
		}
	}

	// Create a test credential, to be used even in production to check if the issuance process works
	requestData := RegistrationRequest{
		FirstName:     "John",
		LastName:      "Doe",
		CompanyName:   "TESTING Corp",
		Country:       "ES",
		VatId:         vatID,
		StreetAddress: "Main St 1",
		City:          "Madrid",
		PostalCode:    "28001",
		Email:         "hesus.ruiz@gmail.com",
		Code:          "123456",
		Role:          "Seller",
	}

	organizationIdentifierPrefix := "VAT" + requestData.Country
	organizationIdentifier := requestData.VatId
	if !strings.HasPrefix(requestData.VatId, organizationIdentifierPrefix) {
		organizationIdentifier = organizationIdentifierPrefix + "-" + requestData.VatId
	}

	payload := credissuance.Payload{
		Mandator: credissuance.Mandator{
			OrganizationIdentifier: organizationIdentifier,
			Organization:           requestData.CompanyName,
			Country:                requestData.Country,
			CommonName:             requestData.FirstName + " " + requestData.LastName,
			Email:                  requestData.Email,
		},
		Mandatee: credissuance.Mandatee{
			FirstName: requestData.FirstName,
			LastName:  requestData.LastName,
			// Nationality: requestData.Country,
			Email: requestData.Email,
		},
		Power: []credissuance.Power{
			{
				Type:     "domain",
				Domain:   "DOME",
				Function: "Onboarding",
				Action:   credissuance.Strings{"Execute"},
			},
			{
				Type:     "domain",
				Domain:   "DOME",
				Function: "ProductOffering",
				Action:   credissuance.Strings{"Create", "Update", "Delete"},
			},
		},
	}

	if s.Features.DirectIssuance {

		newCredential := &credissuance.LEARIssuanceRequestBodyNew{
			CredentialConfigurationID: "learcredential.employee.w3c.4",
			Delivery:                  "ui",
			Email:                     requestData.Email,
			Payload:                   payload,
		}

		if _, err := s.Issuer.LEARIssuanceRequestDirect(ctx, token, newCredential); err != nil {
			slog.Error("Error calling issuance service", "error", err)

			// Format the information we sent to the Issuer
			buf, errformat := json.MarshalIndent(newCredential, "", "  ")
			if errformat != nil {
				slog.Error("Error marshalling credential data", "error", errformat)
				buf = []byte("Error marshalling credential data")
			}

			// Send an email to the internal team informing of the error, including the information that we wanted to issue
			// They can perform the rest of the registration steps manually, transparently to the user.

			if err := s.Mail.SendCheckIssuerErrorEmail(string(buf), err.Error()); err != nil {
				slog.Error("Error sending issuer error email", "error", err)
			}

			return errl.Error(err)
		}

	} else {

		// Create the struct needed by the Issuer API for a credential for the self-registration
		oldCredential := &credissuance.LEARIssuanceRequestBody{
			Schema:        "LEARCredentialEmployee",
			OperationMode: "S",
			Format:        "jwt_vc_json",
			Payload: credissuance.Payload{
				Mandator: credissuance.Mandator{
					OrganizationIdentifier: organizationIdentifier,
					Organization:           requestData.CompanyName,
					Country:                requestData.Country,
					CommonName:             requestData.FirstName + " " + requestData.LastName,
					Email:                  requestData.Email,
				},
				Mandatee: credissuance.Mandatee{
					FirstName: requestData.FirstName,
					LastName:  requestData.LastName,
					// Nationality: requestData.Country,
					Email: requestData.Email,
				},
				Power: []credissuance.Power{
					{
						Type:     "domain",
						Domain:   "DOME",
						Function: "Onboarding",
						Action:   credissuance.Strings{"Execute"},
					},
					{
						Type:     "domain",
						Domain:   "DOME",
						Function: "ProductOffering",
						Action:   credissuance.Strings{"Create", "Update", "Delete"},
					},
				},
			},
		}

		if _, err := s.Issuer.LEARIssuanceRequest(ctx, token, oldCredential); err != nil {
			slog.Error("Error calling issuance service", "error", err)

			// Format the information we sent to the Issuer
			buf, errformat := json.MarshalIndent(oldCredential, "", "  ")
			if errformat != nil {
				slog.Error("Error marshalling credential data", "error", errformat)
				buf = []byte("Error marshalling credential data")
			}

			// Send an email to the internal team informing of the error, including the information that we wanted to issue
			// They can perform the rest of the registration steps manually, transparently to the user.

			if err := s.Mail.SendCheckIssuerErrorEmail(string(buf), err.Error()); err != nil {
				slog.Error("Error sending issuer error email", "error", err)
			}

			return errl.Error(err)
		}

	}

	slog.Info("Self-Diagnostics Issuer: successfully issued a test credential")

	return nil
}

func (s *Server) CheckTMForum(ctx context.Context, token string, vatID string) error {

	slog.Info("Self-Diagnostics TM Forum: checking the TM Forum API")

	if !s.Features.TMFServerEnabled {
		slog.Info("Self-Diagnostics TM Forum: TM Forum server is not enabled")
		return nil
	}

	if ctx == nil {
		ctx = context.Background()
	}

	if token == "" {
		// Get an access token to authenticate in the Issuer and TM Forum APIs
		var err error
		token, err = s.Issuer.GetAccessToken(ctx)
		if err != nil {
			err = errl.Errorf("Self-Diagnostics TM Forum: failed to get access token for TM Forum API: %v", err)
			slog.Error(err.Error())
			return err
		}
	}

	if vatID == "" {
		vatID = "B12345678"
	}

	// Check in the TMF server if the organization already exists.

	existingOrgs, err := s.Issuer.TMFGetOrganizationByELSI(ctx, token, vatID)
	if err != nil {
		err = errl.Errorf("Self-Diagnostics TM Forum: failed to get organization by ELSI: %v", err)
		slog.Error(err.Error())
		return err
	}

	if len(existingOrgs) > 0 {
		slog.Info("Self-Diagnostics TM Forum: success and Organization already exists in TMF server", "vatId", vatID)
	} else {
		slog.Info("Self-Diagnostics TM Forum: success but Organization does not exist in TMF server", "vatId", vatID)
	}

	return nil
}

func (s *Server) CheckMail() error {

	slog.Info("Self-Diagnostics Mail: checking the Mail service")

	// Send a test email
	if err := s.Mail.SendTestEmail(); err != nil {
		err = errl.Errorf("Self-Diagnostics Mail: failed to send test email: %v", err)
		slog.Error(err.Error())
		return err
	} else {
		slog.Info("Self-Diagnostics Mail: successfully sent test email")
	}

	return nil
}

func (s *Server) CheckDatabase() error {
	return nil
}
