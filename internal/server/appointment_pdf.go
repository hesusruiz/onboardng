package server

import (
	_ "embed"
	"encoding/json"
	"time"

	"github.com/hesusruiz/onboardng/internal/db"
	"github.com/hesusruiz/pdf"
)

//go:embed appointment_letter.html
var appointmentLetterTemplate string

type appointmentData struct {
	Date         string           `json:"date"`
	LegalRep     legalRepData     `json:"legal_rep"`
	CompanyData  companyData      `json:"company"`
	AccountAdmin accountAdminData `json:"account_admin"`
}

type legalRepData struct {
	Name     string `json:"name"`
	Surname  string `json:"surname"`
	IDNumber string `json:"id_number"`
	Email    string `json:"email"`
}

type companyData struct {
	LegalName         string `json:"legal_name"`
	RegisteredAddress string `json:"registered_address"`
	CountryCode       string `json:"country_code"`
	TaxID             string `json:"tax_id"`
}

type accountAdminData struct {
	Name          string `json:"name"`
	Surname       string `json:"surname"`
	IDNumber      string `json:"id_number"`
	PostalAddress string `json:"postal_address"`
	Email         string `json:"email"`
}

func (s *Server) generateAppointmentLetterPDF(current *db.RegistrationRecord) ([]byte, error) {

	now := time.Now()

	appointment := appointmentData{
		Date: now.Format("2006-01-02"),
		LegalRep: legalRepData{
			Name:     current.LRFirstName,
			Surname:  current.LRLastName,
			IDNumber: current.LRIdCard,
			Email:    current.LREmail,
		},
		CompanyData: companyData{
			LegalName:         current.CompanyName,
			RegisteredAddress: current.StreetAddress + ", " + current.PostalCode + " - " + current.City + ", " + current.Country,
			CountryCode:       current.Country,
			TaxID:             current.VatID,
		},
		AccountAdmin: accountAdminData{
			Name:          current.LEARFirstName,
			Surname:       current.LEARLastName,
			IDNumber:      current.LEARIdCard,
			PostalAddress: current.LEARAddress,
			Email:         current.LEAREmail,
		},
	}

	inputJSON, err := json.Marshal(appointment)
	if err != nil {
		return nil, err
	}

	// 1. Render HTML from template + JSON
	htmlOpts := pdf.RenderOptions{
		AllowMissing: true,
	}
	renderedHTML, err := pdf.RenderHTMLWithOptions(appointmentLetterTemplate, inputJSON, htmlOpts)
	if err != nil {
		return nil, err
	}

	// 2. Generate PDF/A-3B with embedded pdf-data.json + optional HMAC in XMP
	pdfOpts := &pdf.PDFOptions{
		UseEmbeddedFonts: true,
	}
	pdfBytes, err := pdf.GeneratePDF(renderedHTML, inputJSON, pdfOpts)
	if err != nil {
		return nil, err
	}

	return pdfBytes, nil
}
