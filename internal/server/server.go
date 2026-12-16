package server

import (
	"log/slog"
	"net"
	"net/http"
	"strings"
	"sync"

	"golang.org/x/time/rate"

	"github.com/hesusruiz/onboardng/internal/configuration"
	"github.com/hesusruiz/utils/errl"
)

// Server defines the runtime configuration of the Onboarding server
type Server struct {
	// The runtime environment where the server runs (dev, pre, pre2, pro), to enable slight behaviour differences
	Runtime configuration.RuntimeEnv

	// The application URL
	AppURL string

	// The database service provider, can be replaced if a different storage mechanism is needed
	DB DBServiceProvider

	Marketplace string

	// The Verifiable Credential Issuer service provider
	Issuer IssuanceServiceProvider

	// The Wallet URL
	WalletURL string

	// The mail service provider
	Mail MailServiceProvider

	// A simple but robust rate limit on the emails and verification codes sent, using the source IPs
	EmailRateLimiter  map[string]*RateLimitEntry
	VerificationCodes map[string]*VerificationCodeEntry
	IPLimiters        map[string]*rate.Limiter
	RateLimiterMu     sync.RWMutex
	CodesMu           sync.RWMutex
	IPLimitersMu      sync.Mutex

	// The HTTP web server handler
	Handler http.Handler

	// SuperAdmin credentials, set at server startup via environment variables
	AdminUser     string
	AdminPassword string

	// Optional feature flags implemented
	Features configuration.Features
}

type ServerConfig struct {
	Runtime        configuration.RuntimeEnv
	AppURL         string
	DB             DBServiceProvider
	Marketplace    string
	Issuer         IssuanceServiceProvider
	WalletURL      string
	Mail           MailServiceProvider
	StaticFilesDir string
	AdminUser      string
	AdminPassword  string
	Features       configuration.Features
}

func NewHTTPServer(cfg *ServerConfig) (*Server, error) {

	s := &Server{
		Runtime:           cfg.Runtime,
		AppURL:            cfg.AppURL,
		DB:                cfg.DB,
		Issuer:            cfg.Issuer,
		WalletURL:         cfg.WalletURL,
		Mail:              cfg.Mail,
		EmailRateLimiter:  make(map[string]*RateLimitEntry),
		VerificationCodes: make(map[string]*VerificationCodeEntry),
		IPLimiters:        make(map[string]*rate.Limiter),
		AdminUser:         cfg.AdminUser,
		AdminPassword:     cfg.AdminPassword,
		Marketplace:       cfg.Marketplace,
		Features:          cfg.Features,
	}

	mux := http.NewServeMux()

	// Serve Angular SPA routes, served from the distribution folder
	serveIndex := func(w http.ResponseWriter, r *http.Request) {

		// Check the referrer to determine if its domain is 'dome-marketplace-dev2.org'.
		// In that case, we redirect to 'dome-marketplace-dev2.org' only if our domain is 'dome-marketplace-sbx.org'
		slog.Info("Referrer: ", slog.String("referrer", r.Referer()))
		slog.Info("AppURL: ", slog.String("appurl", s.AppURL))
		if strings.Contains(r.Referer(), "dome-marketplace-dev2.org") && s.AppURL == "https://onboard.sbx.evidenceledger.eu" {
			slog.Info("Redirecting from dome-marketplace-dev2.org to dev.onboard.dome-marketplace.eu")
			http.Redirect(w, r, "https://dev.onboard.dome-marketplace.eu", http.StatusSeeOther)
			return
		}

		http.ServeFile(w, r, "dist/browser/index.html")
	}
	mux.HandleFunc("/register-customer", serveIndex)
	mux.HandleFunc("/register-provider", serveIndex)
	mux.HandleFunc("/onboard-provider", serveIndex)

	// Static file serving for the Angular frontend, implemented as static files
	mux.Handle("/", http.FileServer(http.Dir("dist/browser")))

	// Static file serving for the admin routes and special server-side pages, implemented as static files
	mux.Handle("/myassets/", http.StripPrefix("/myassets/", http.FileServer(http.Dir("src/assets"))))

	// App routes
	if err := s.registerAppRoutes(mux); err != nil {
		return nil, errl.Errorf("Failed to register app routes: %w", err)
	}

	// Admin routes
	if err := s.registerAdminRoutes(mux); err != nil {
		return nil, errl.Errorf("Failed to register admin routes: %w", err)
	}

	s.Handler = mux

	// Perform the run-time checks to see if everything works as expected
	// Only if we are not in development
	if !s.Runtime.IsDevelopment() {
		if err := s.CheckAll(); err != nil {
			err = errl.Errorf("Self-Diagnostics: failed to check all: %v", err)
			slog.Error(err.Error())

			// Stop when in Production, but continue when in Preproduction or Development
			if s.Runtime.IsProduction() {
				return nil, errl.Error(err)
			} else {
				slog.Warn("Self-Diagnostics: failed to check all, but runtime is not production, so we continue")
			}
		}
	} else {
		if err := s.CheckAll(); err != nil {
			err = errl.Errorf("Self-Diagnostics: failed to check: %v", err)
			slog.Error(err.Error())
		}
	}

	return s, nil
}

func (s *Server) LogRequest(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		slog.Info("Entry", "method", r.Method, "url", r.URL.Path)
		next.ServeHTTP(w, r)
	})
}

func (s *Server) BasicAuth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		user, pass, ok := r.BasicAuth()
		if !ok || user != s.AdminUser || pass != s.AdminPassword {
			w.Header().Set("WWW-Authenticate", `Basic realm="Admin"`)
			http.Error(w, "Unauthorized", http.StatusUnauthorized)
			return
		}
		next(w, r)
	}
}

func (s *Server) getIPLimiter(ip string) *rate.Limiter {
	s.IPLimitersMu.Lock()
	defer s.IPLimitersMu.Unlock()

	limiter, exists := s.IPLimiters[ip]
	if !exists {
		// Allow 1 request per second with a burst of 5
		limiter = rate.NewLimiter(1, 5)
		s.IPLimiters[ip] = limiter
	}

	return limiter
}

func (s *Server) RateLimitIP(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ip, _, err := net.SplitHostPort(r.RemoteAddr)
		if err != nil {
			ip = r.RemoteAddr
		}

		limiter := s.getIPLimiter(ip)
		if !limiter.Allow() {
			s.SendJSON(w, r, http.StatusTooManyRequests, false, "Too many requests", nil)
			return
		}

		next.ServeHTTP(w, r)
	})
}
