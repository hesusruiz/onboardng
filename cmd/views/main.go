package main

import (
	"encoding/json"
	"log"
	"log/slog"
	"net/http"
	"os"
	"time"

	passkeys "github.com/hesusruiz/authgo"
	"github.com/hesusruiz/onboardng/internal/configuration"
	"github.com/hesusruiz/onboardng/internal/db"
	"github.com/hesusruiz/onboardng/internal/mail"
	"github.com/hesusruiz/onboardng/internal/server"

	"github.com/hesusruiz/utils/errl"
)

const domeTestUrl = "https://dome-marketplace-sbx.org/"

var regs = []db.RegistrationRecord{
	{
		RegistrationID:   "12345678",
		Role:             "Seller",
		VatID:            "vat1",
		CompanyName:      "Company 1",
		Country:          "ES",
		Email:            "john.doe@example.com",
		FirstName:        "John",
		LastName:         "Doe",
		Issued:           true,
		CreatedAt:        time.Now(),
		UpdatedAt:        time.Now(),
		LRFirstName:      "John",
		LRLastName:       "Doe",
		LREmail:          "legal@example.com",
		LRCountry:        "ES",
		LRIdCard:         "12345678",
		LRCompleted:      true,
		LEARFirstName:    "Jane",
		LEARLastName:     "Doe",
		LEAREmail:        "lear@example.com",
		LEARCountry:      "ES",
		LEARAddress:      "123 Main St",
		LEARIdCard:       "12345678",
		LEARMobileNumber: "1234567890",
		LEARCompleted:    true,
	},
	{
		Role:        "Buyer",
		VatID:       "vat2",
		CompanyName: "Company 2",
		Email:       "[EMAIL_ADDRESS]",
		FirstName:   "Jane",
		LastName:    "Doe",
	},
	{
		Role:        "Seller",
		VatID:       "vat3",
		CompanyName: "Company 3",
		Email:       "[EMAIL_ADDRESS]",
		FirstName:   "Peter",
		LastName:    "Smith",
	},
}

func main() {

	dbService, err := db.NewDBService(configuration.Preproduction, "data/onboarding.db")
	if err != nil {
		slog.Error("Error initializing database service", "error", errl.Error(err))
		panic(err)
	}

	appViews, err := server.NewAppViews(true)
	if err != nil {
		log.Fatalf("Failed to create views: %v", err)
	}
	adminViews, err := server.NewAdminViews(true, "https://dome-marketplace.eu/party/organization")
	if err != nil {
		log.Fatalf("Failed to create views: %v", err)
	}

	mailViews, err := mail.NewMailViews(true)
	if err != nil {
		log.Fatalf("Failed to create mail views: %v", err)
	}

	// Serve static assets if present so styles and images load in the browser
	if _, err := os.Stat("src/assets"); err == nil {
		fileServer := http.FileServer(http.Dir("src/assets"))
		http.Handle("/myassets/", http.StripPrefix("/myassets/", fileServer))
		http.Handle("/views/myassets/", http.StripPrefix("/views/myassets/", fileServer))
	}

	http.HandleFunc("/views/", func(w http.ResponseWriter, r *http.Request) {
		html := `
		<p><a href="/views/index">index</a></p>
		<p><a href="/admin/organizations">organizations</a></p>
		<p><a href="/admin/registrations">registrations</a></p>
		<p><a href="/views/qrcode">qrcode</a></p>
		<p><a href="/mail/provider_first_phase">mail provider first phase</a></p>
		<p><a href="/mail/provider_second_phase">mail provider second phase</a></p>
		<p><a href="/mail/customer_first_phase">mail customer first phase</a></p>
		<p><a href="/mail/provider_first_phase_reminder">mail provider first phase reminder</a></p>
		<p><a href="/mail/check_issuer_error">mail check issuer error</a></p>
		<p><a href="/mail/verification">mail verification</a></p>
		<p><a href="/mail/test">mail test</a></p>
		<p><a href="/mail/issuer_error">mail issuer_error</a></p>
		`

		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		w.Write([]byte(html))

	})

	http.HandleFunc("/admin/organizations", func(w http.ResponseWriter, r *http.Request) {

		user := &passkeys.User{}

		html, err := adminViews.PageOrganizations("/admin/organizationsjson", user)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}

		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		w.Write([]byte(html))
	})

	http.HandleFunc("/admin/organizationsjson", func(w http.ResponseWriter, r *http.Request) {

		json, err := adminViews.APIOrganizationsJSON()
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}

		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		w.Write(json)
	})

	http.HandleFunc("/admin/registrations", func(w http.ResponseWriter, r *http.Request) {

		user := &passkeys.User{}

		html, err := adminViews.PageRegistrations("/admin/registrationsjson", user)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}

		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		w.Write([]byte(html))
	})

	http.HandleFunc("/admin/registrationsjson", func(w http.ResponseWriter, r *http.Request) {

		regs, _, err := dbService.GetRegistrations(1000, 0)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}

		json, err := json.Marshal(regs)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}

		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		w.Write(json)
	})

	http.HandleFunc("/admin/oneregistration", func(w http.ResponseWriter, r *http.Request) {

		user := &passkeys.User{}

		// Get the vat_id from the query string
		vatID := r.URL.Query().Get("vat_id")
		if vatID == "" {
			http.Error(w, "No VAT ID in request", http.StatusInternalServerError)
			return
		}

		registration, err := dbService.GetRegistrationByVatID(vatID)
		if err != nil {
			http.Error(w, "Registration not found", http.StatusNotFound)
			return
		}

		html, err := adminViews.PageOneRegistration(registration, user)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}

		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		w.Write([]byte(html))
	})

	http.HandleFunc("/views/qrcode", func(w http.ResponseWriter, r *http.Request) {
		offerURI := r.URL.Query().Get("credential_offer_uri")
		if offerURI == "" {
			offerURI = "https://google.com"
		}

		html, err := appViews.RenderQRCodeView(offerURI, domeTestUrl)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}

		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		w.Write([]byte(html))
	})

	http.HandleFunc("/views/index", func(w http.ResponseWriter, r *http.Request) {

		html, err := adminViews.PageIndex("admin@alastria.io", regs, 20, 0, 3, 100)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}

		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		w.Write([]byte(html))
	})

	http.HandleFunc("/mail/provider_first_phase", func(w http.ResponseWriter, r *http.Request) {
		html, err := mailViews.RenderProviderFirstPhase(
			configuration.RuntimeEnv("dev"),
			[]string{"onboard@example.com"},
			&regs[0])
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}

		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		w.Write([]byte(html))
	})

	http.HandleFunc("/mail/provider_second_phase", func(w http.ResponseWriter, r *http.Request) {
		html, err := mailViews.RenderProviderSecondPhase(
			configuration.RuntimeEnv("dev"),
			[]string{"onboard@example.com"},
			&regs[0])
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}

		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		w.Write([]byte(html))
	})

	http.HandleFunc("/mail/provider_first_phase_reminder", func(w http.ResponseWriter, r *http.Request) {
		html, err := mailViews.RenderProviderFirstPhaseReminder(
			configuration.RuntimeEnv("dev"),
			[]string{"onboard@example.com"},
			&regs[0])
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}

		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		w.Write([]byte(html))
	})

	http.HandleFunc("/mail/customer_first_phase", func(w http.ResponseWriter, r *http.Request) {
		html, err := mailViews.RenderCustomerFirstPhase(
			configuration.RuntimeEnv("dev"),
			[]string{"onboard@example.com"},
			&regs[0])
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}

		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		w.Write([]byte(html))
	})

	http.HandleFunc("/mail/check_issuer_error", func(w http.ResponseWriter, r *http.Request) {
		html, err := mailViews.RenderCheckIssuerErrorView(
			configuration.RuntimeEnv("dev"),
			"this is the error",
			"{\"foo\": \"bar\"}")
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}

		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		w.Write([]byte(html))
	})

	http.HandleFunc("/mail/issuer_error", func(w http.ResponseWriter, r *http.Request) {
		html, err := mailViews.RenderIssuerErrorView(
			configuration.RuntimeEnv("dev"),
			"this is the error",
			"{\"foo\": \"bar\"}",
			&regs[0])
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}

		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		w.Write([]byte(html))
	})

	http.HandleFunc("/mail/reminder", func(w http.ResponseWriter, r *http.Request) {
		html, err := mailViews.RenderProviderFirstPhaseReminder(
			configuration.RuntimeEnv("dev"),
			[]string{"onboard@example.com"},
			&regs[0])
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}

		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		w.Write([]byte(html))
	})

	http.HandleFunc("/mail/verification", func(w http.ResponseWriter, r *http.Request) {
		html, err := mailViews.RenderVerificationCodeEmailView(
			configuration.RuntimeEnv("dev"),
			[]string{"onboard@example.com"},
			"123456")
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}

		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		w.Write([]byte(html))
	})

	http.HandleFunc("/mail/test", func(w http.ResponseWriter, r *http.Request) {
		html, err := mailViews.RenderTestEmailView(
			configuration.RuntimeEnv("dev"),
			[]string{"onboard@example.com"},
			"123456")
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}

		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		w.Write([]byte(html))
	})

	port := os.Getenv("PORT")
	if port == "" {
		port = "7777"
	}

	addr := ":" + port
	log.Printf("Starting web server on http://localhost:%s/views/", port)
	if err := http.ListenAndServe(addr, nil); err != nil {
		log.Fatalf("Server failed to start: %v", err)
	}
}
