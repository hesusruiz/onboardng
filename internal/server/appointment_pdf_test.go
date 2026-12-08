package server

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/hesusruiz/onboardng/internal/db"
)

// Set to true while manually inspecting the generated PDF visually.
// Revert to false before running the full test suite so no file is left behind.
const writeAppointmentPDFToFile = false
const appointmentPDFOutputFile = "account_admin_appointment_letter_test.pdf"

func TestGenerateAppointmentLetterPDF(t *testing.T) {
	srv := &Server{}

	reg := &db.RegistrationRecord{
		CompanyName:   "Example Tech Solutions S.L.",
		StreetAddress: "Paseo de la Castellana 123",
		PostalCode:    "28046",
		City:          "Madrid",
		Country:       "ES",
		VatID:         "ESB12345678",

		LRFirstName: "Maria",
		LRLastName:  "Garcia",
		LRIdCard:    "12345678Z",
		LREmail:     "maria.garcia@example.com",

		LEARFirstName: "Carlos",
		LEARLastName:  "Lopez",
		LEARIdCard:    "87654321X",
		LEARAddress:   "Calle Mayor 45, 28013 Madrid, ES",
		LEAREmail:     "carlos.lopez@example.com",
	}

	pdfBytes, err := srv.generateAppointmentLetterPDF(reg)
	if err != nil {
		t.Fatalf("generateAppointmentLetterPDF failed: %v", err)
	}
	if len(pdfBytes) == 0 {
		t.Fatal("expected non-empty PDF bytes")
	}
	if !bytes.HasPrefix(pdfBytes, []byte("%PDF-")) {
		t.Fatalf("expected PDF header %%PDF-, got %q", pdfBytes[:min(16, len(pdfBytes))])
	}

	if writeAppointmentPDFToFile {
		if err := os.WriteFile(appointmentPDFOutputFile, pdfBytes, 0644); err != nil {
			t.Fatalf("failed to write PDF file %s: %v", appointmentPDFOutputFile, err)
		}
		absPath, err := filepath.Abs(appointmentPDFOutputFile)
		if err != nil {
			absPath = appointmentPDFOutputFile
		}
		t.Logf("Wrote appointment letter PDF (%d bytes) to %s", len(pdfBytes), absPath)
	}
}
