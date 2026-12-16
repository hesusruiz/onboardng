package server

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/hesusruiz/onboardng/credissuance"
	"github.com/hesusruiz/onboardng/internal/configuration"
	"github.com/hesusruiz/onboardng/internal/db"
	"github.com/stretchr/testify/assert"
)

func TestHandleValidateEmail(t *testing.T) {

	mockMail := &MockMail{}
	s := &Server{
		Mail:              mockMail,
		EmailRateLimiter:  make(map[string]*RateLimitEntry),
		VerificationCodes: make(map[string]*VerificationCodeEntry),
	}

	t.Run("Method Not Allowed", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/api/validate-email", nil)
		w := httptest.NewRecorder()
		s.HandleSendEmailValidationCode(w, req)
		assert.Equal(t, http.StatusMethodNotAllowed, w.Code)
	})

	t.Run("Missing CSRF Header", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPost, "/api/validate-email", nil)
		w := httptest.NewRecorder()
		s.EnableCORS(http.HandlerFunc(s.HandleSendEmailValidationCode)).ServeHTTP(w, req)
		assert.Equal(t, http.StatusForbidden, w.Code)
	})

	t.Run("Invalid Email", func(t *testing.T) {
		body, _ := json.Marshal(map[string]string{"email": "invalid-email"})
		req := httptest.NewRequest(http.MethodPost, "/api/validate-email", bytes.NewBuffer(body))
		req.Header.Set("X-Requested-With", "XMLHttpRequest")
		w := httptest.NewRecorder()
		s.HandleSendEmailValidationCode(w, req)
		assert.Equal(t, http.StatusBadRequest, w.Code)

		var resp APIResponse
		json.NewDecoder(w.Body).Decode(&resp)
		assert.False(t, resp.Success)
		assert.Equal(t, "A valid email is required", resp.Message)
	})

	t.Run("Success", func(t *testing.T) {
		email := "test@example.com"
		body, _ := json.Marshal(map[string]string{"email": email})
		req := httptest.NewRequest(http.MethodPost, "/api/validate-email", bytes.NewBuffer(body))
		req.Header.Set("X-Requested-With", "XMLHttpRequest")
		w := httptest.NewRecorder()

		mockMail.SendVerificationCodeFunc = func(e string, code string) error {
			assert.Equal(t, email, e)
			assert.Len(t, code, 6)
			return nil
		}

		s.HandleSendEmailValidationCode(w, req)
		assert.Equal(t, http.StatusOK, w.Code)

		var resp APIResponse
		json.NewDecoder(w.Body).Decode(&resp)
		assert.True(t, resp.Success)
		assert.Equal(t, "Validation code sent to your email", resp.Message)

		// Map should contain the code
		dataMap := resp.Data.(map[string]any)
		code := dataMap["code"].(string)
		assert.Equal(t, false, dataMap["alreadyVerified"])

		// Verify code is stored in server
		s.CodesMu.RLock()
		storedCode, exists := s.VerificationCodes[email]
		s.CodesMu.RUnlock()
		assert.True(t, exists)
		assert.Equal(t, code, storedCode.Code)
		assert.False(t, storedCode.Verified)
	})

	t.Run("Reuse Verified Code Without Sending Email Or Rate Limiting", func(t *testing.T) {
		email := "verified@example.com"
		emailsSent := 0
		var lastSentCode string

		mockMail.SendVerificationCodeFunc = func(e string, code string) error {
			emailsSent++
			lastSentCode = code
			return nil
		}

		// Exhaust all 3 allowed email attempts in the 3-minute window
		for i := 0; i < 3; i++ {
			body, _ := json.Marshal(map[string]any{"email": email})
			req := httptest.NewRequest(http.MethodPost, "/api/validate-email", bytes.NewBuffer(body))
			req.Header.Set("X-Requested-With", "XMLHttpRequest")
			w := httptest.NewRecorder()
			s.HandleSendEmailValidationCode(w, req)
			assert.Equal(t, http.StatusOK, w.Code)
		}
		assert.Equal(t, 3, emailsSent)

		// 4th attempt before verification should hit 429 rate limit
		body4, _ := json.Marshal(map[string]any{"email": email})
		req4 := httptest.NewRequest(http.MethodPost, "/api/validate-email", bytes.NewBuffer(body4))
		req4.Header.Set("X-Requested-With", "XMLHttpRequest")
		w4 := httptest.NewRecorder()
		s.HandleSendEmailValidationCode(w4, req4)
		assert.Equal(t, http.StatusTooManyRequests, w4.Code)

		// Now verify the code
		assert.True(t, s.VerifyCode(email, lastSentCode))

		// Returning user submits email again: should succeed, reuse the code, not send email, and not be blocked by rate limiter
		bodyReturn, _ := json.Marshal(map[string]any{"email": email})
		reqReturn := httptest.NewRequest(http.MethodPost, "/api/validate-email", bytes.NewBuffer(bodyReturn))
		reqReturn.Header.Set("X-Requested-With", "XMLHttpRequest")
		wReturn := httptest.NewRecorder()
		s.HandleSendEmailValidationCode(wReturn, reqReturn)
		assert.Equal(t, http.StatusOK, wReturn.Code)
		assert.Equal(t, 3, emailsSent) // No additional email sent

		var resp APIResponse
		json.NewDecoder(wReturn.Body).Decode(&resp)
		assert.True(t, resp.Success)
		dataMap := resp.Data.(map[string]any)
		assert.Equal(t, lastSentCode, dataMap["code"])
		assert.Equal(t, true, dataMap["alreadyVerified"])
	})

	t.Run("Explicit Resend Sends New Code And Respects Rate Limiter", func(t *testing.T) {
		email := "resend@example.com"
		emailsSent := 0
		var firstCode string

		mockMail.SendVerificationCodeFunc = func(e string, code string) error {
			emailsSent++
			if emailsSent == 1 {
				firstCode = code
			}
			return nil
		}

		// 1st request
		body1, _ := json.Marshal(map[string]any{"email": email})
		req1 := httptest.NewRequest(http.MethodPost, "/api/validate-email", bytes.NewBuffer(body1))
		req1.Header.Set("X-Requested-With", "XMLHttpRequest")
		w1 := httptest.NewRecorder()
		s.HandleSendEmailValidationCode(w1, req1)
		assert.Equal(t, http.StatusOK, w1.Code)
		assert.Equal(t, 1, emailsSent)

		// Verify the first code
		assert.True(t, s.VerifyCode(email, firstCode))

		// Explicit resend (resend: true) should still send a new email and mark Verified = false
		bodyResend, _ := json.Marshal(map[string]any{"email": email, "resend": true})
		reqResend := httptest.NewRequest(http.MethodPost, "/api/validate-email", bytes.NewBuffer(bodyResend))
		reqResend.Header.Set("X-Requested-With", "XMLHttpRequest")
		wResend := httptest.NewRecorder()
		s.HandleSendEmailValidationCode(wResend, reqResend)
		assert.Equal(t, http.StatusOK, wResend.Code)
		assert.Equal(t, 2, emailsSent)

		var resp APIResponse
		json.NewDecoder(wResend.Body).Decode(&resp)
		dataMap := resp.Data.(map[string]any)
		assert.Equal(t, false, dataMap["alreadyVerified"])
	})
}

func TestHandleVerifyCode(t *testing.T) {
	s := &Server{
		VerificationCodes: make(map[string]*VerificationCodeEntry),
		DB: &MockDB{
			GetRegistrationByEmailFunc: func(email string) (*db.RegistrationRecord, error) {
				return nil, fmt.Errorf("not found")
			},
		},
	}

	t.Run("Invalid Code", func(t *testing.T) {
		body, _ := json.Marshal(map[string]string{"email": "test@example.com", "code": "123456"})
		req := httptest.NewRequest(http.MethodPost, "/api/verify-code", bytes.NewBuffer(body))
		req.Header.Set("X-Requested-With", "XMLHttpRequest")
		w := httptest.NewRecorder()

		s.HandleValidateEmailCode(w, req)
		assert.Equal(t, http.StatusBadRequest, w.Code)
	})

	t.Run("Success", func(t *testing.T) {
		email := "test@example.com"
		code := "654321"
		s.StoreVerificationCode(email, code)

		body, _ := json.Marshal(map[string]string{"email": email, "code": code})
		req := httptest.NewRequest(http.MethodPost, "/api/verify-code", bytes.NewBuffer(body))
		req.Header.Set("X-Requested-With", "XMLHttpRequest")
		w := httptest.NewRecorder()

		s.HandleValidateEmailCode(w, req)
		assert.Equal(t, http.StatusOK, w.Code)
	})

	t.Run("Brute Force Protection", func(t *testing.T) {
		email := "brute@example.com"
		code := "111111"
		s.StoreVerificationCode(email, code)

		wrongBody, _ := json.Marshal(map[string]string{"email": email, "code": "wrong"})

		// 1st attempt
		req1 := httptest.NewRequest(http.MethodPost, "/api/verify-code", bytes.NewBuffer(wrongBody))
		req1.Header.Set("X-Requested-With", "XMLHttpRequest")
		w1 := httptest.NewRecorder()
		s.HandleValidateEmailCode(w1, req1)
		assert.Equal(t, http.StatusBadRequest, w1.Code)

		// 2nd attempt
		req2 := httptest.NewRequest(http.MethodPost, "/api/verify-code", bytes.NewBuffer(wrongBody))
		req2.Header.Set("X-Requested-With", "XMLHttpRequest")
		w2 := httptest.NewRecorder()
		s.HandleValidateEmailCode(w2, req2)
		assert.Equal(t, http.StatusBadRequest, w2.Code)

		// 3rd attempt - should fail and delete the code
		req3 := httptest.NewRequest(http.MethodPost, "/api/verify-code", bytes.NewBuffer(wrongBody))
		req3.Header.Set("X-Requested-With", "XMLHttpRequest")
		w3 := httptest.NewRecorder()
		s.HandleValidateEmailCode(w3, req3)
		assert.Equal(t, http.StatusBadRequest, w3.Code)

		// 4th attempt with CORRECT code - should fail because code was deleted
		correctBody, _ := json.Marshal(map[string]string{"email": email, "code": code})
		reqCorrect := httptest.NewRequest(http.MethodPost, "/api/verify-code", bytes.NewBuffer(correctBody))
		reqCorrect.Header.Set("X-Requested-With", "XMLHttpRequest")
		w4 := httptest.NewRecorder()
		s.HandleValidateEmailCode(w4, reqCorrect)
		assert.Equal(t, http.StatusBadRequest, w4.Code)
	})
}

func TestHandleRegister(t *testing.T) {
	mockDB := &MockDB{
		GetRegistrationByEmailOrVatIDFunc: func(email, vatID string) (*db.RegistrationRecord, error) {
			return nil, fmt.Errorf("not found")
		},
	}
	mockMail := &MockMail{}
	mockIssuance := &MockIssuance{}
	s := &Server{
		Runtime:           configuration.Development,
		DB:                mockDB,
		Mail:              mockMail,
		Issuer:            mockIssuance,
		VerificationCodes: make(map[string]*VerificationCodeEntry),
	}

	validReq := RegistrationRequest{
		FirstName:     "John",
		LastName:      "Doe",
		CompanyName:   "ACME Corp",
		Country:       "ES",
		VatId:         "ESB12345678",
		StreetAddress: "Main St 1",
		City:          "Madrid",
		PostalCode:    "28001",
		Email:         "john@example.com",
		Code:          "123456",
	}

	t.Run("Invalid Body", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPost, "/api/register", strings.NewReader("invalid"))
		req.Header.Set("X-Requested-With", "XMLHttpRequest")
		w := httptest.NewRecorder()
		s.HandleRegister(w, req)
		assert.Equal(t, http.StatusBadRequest, w.Code)
	})

	t.Run("Honeypot Bot", func(t *testing.T) {
		reqData := validReq
		reqData.Website = "http://bot.com"
		body, _ := json.Marshal(reqData)
		req := httptest.NewRequest(http.MethodPost, "/api/register", bytes.NewBuffer(body))
		req.Header.Set("X-Requested-With", "XMLHttpRequest")
		w := httptest.NewRecorder()
		s.HandleRegister(w, req)
		assert.Equal(t, http.StatusOK, w.Code)
	})

	t.Run("Invalid Verification Code", func(t *testing.T) {
		body, _ := json.Marshal(validReq)
		req := httptest.NewRequest(http.MethodPost, "/api/register", bytes.NewBuffer(body))
		req.Header.Set("X-Requested-With", "XMLHttpRequest")
		w := httptest.NewRecorder()
		s.HandleRegister(w, req)
		assert.Equal(t, http.StatusBadRequest, w.Code)

		var resp APIResponse
		json.NewDecoder(w.Body).Decode(&resp)
		assert.Equal(t, "Invalid or expired verification code", resp.Message)
	})

	t.Run("Full Success Flow (Dev Mode)", func(t *testing.T) {
		email := validReq.Email
		code := validReq.Code
		s.StoreVerificationCode(email, code)

		body, _ := json.Marshal(validReq)
		req := httptest.NewRequest(http.MethodPost, "/api/register", bytes.NewBuffer(body))
		req.Header.Set("X-Requested-With", "XMLHttpRequest")
		w := httptest.NewRecorder()

		// Setup mocks
		mockIssuance.GetAccessTokenFunc = func(context.Context) (string, error) { return "token", nil }
		mockIssuance.TMFGetOrganizationByELSIFunc = func(context context.Context, token, elsi string) ([]credissuance.Organization, error) {
			return []credissuance.Organization{{ID: "org1"}}, nil
		}
		mockIssuance.TMFDeleteOrganizationFunc = func(context context.Context, token, id string) error { return nil }
		mockDB.SaveRegistrationFunc = func(reg *db.RegistrationRecord) error { return nil }
		mockMail.SendFirstPhaseEmailFunc = func(reg *db.RegistrationRecord) error { return nil }
		mockIssuance.LEARIssuanceRequestOldFunc = func(context context.Context, token string, data *credissuance.LEARIssuanceRequestBody) ([]byte, error) {
			return []byte("ok"), nil
		}
		mockDB.UpdateRegistrationStatusFunc = func(reg *db.RegistrationRecord) error { return nil }
		mockIssuance.TMFCreateOrganizationFunc = func(context context.Context, token string, org *credissuance.Organization_Create) (*credissuance.Organization, error) {
			return &credissuance.Organization{ID: "neworg"}, nil
		}
		mockIssuance.TMFUpdateOrganizationFunc = func(context context.Context, token string, id string, org *credissuance.Organization_Update) (*credissuance.Organization, error) {
			return &credissuance.Organization{ID: id}, nil
		}

		s.HandleRegister(w, req)
		assert.Equal(t, http.StatusOK, w.Code)

		var resp APIResponse
		json.NewDecoder(w.Body).Decode(&resp)
		assert.True(t, resp.Success)

		// Code should still exist because user removed deletion in HandleRegister
		s.CodesMu.RLock()
		_, exists := s.VerificationCodes[email]
		s.CodesMu.RUnlock()
		assert.True(t, exists)
	})

	t.Run("Production Conflict", func(t *testing.T) {
		s.Runtime = configuration.Production
		email := validReq.Email
		code := validReq.Code
		s.StoreVerificationCode(email, code)

		body, _ := json.Marshal(validReq)
		req := httptest.NewRequest(http.MethodPost, "/api/register", bytes.NewBuffer(body))
		req.Header.Set("X-Requested-With", "XMLHttpRequest")
		w := httptest.NewRecorder()

		mockIssuance.GetAccessTokenFunc = func(context.Context) (string, error) { return "token", nil }
		mockDB.GetRegistrationByEmailOrVatIDFunc = func(email, vatID string) (*db.RegistrationRecord, error) {
			return &db.RegistrationRecord{
				Email: email,
				VatID: "DIFFERENT",
			}, nil
		}

		s.HandleRegister(w, req)
		assert.Equal(t, http.StatusConflict, w.Code)
	})

	t.Run("Access Token Failure", func(t *testing.T) {
		mockDB.GetRegistrationByEmailOrVatIDFunc = func(email, vatID string) (*db.RegistrationRecord, error) {
			return nil, fmt.Errorf("not found")
		}
		s.Runtime = configuration.Development
		s.StoreVerificationCode(validReq.Email, validReq.Code)
		body, _ := json.Marshal(validReq)
		req := httptest.NewRequest(http.MethodPost, "/api/register", bytes.NewBuffer(body))
		req.Header.Set("X-Requested-With", "XMLHttpRequest")
		w := httptest.NewRecorder()

		mockIssuance.GetAccessTokenFunc = func(context.Context) (string, error) { return "", fmt.Errorf("token error") }

		s.HandleRegister(w, req)
		assert.Equal(t, http.StatusInternalServerError, w.Code)
	})

	t.Run("DB Save Failure", func(t *testing.T) {
		s.StoreVerificationCode(validReq.Email, validReq.Code)
		body, _ := json.Marshal(validReq)
		req := httptest.NewRequest(http.MethodPost, "/api/register", bytes.NewBuffer(body))
		req.Header.Set("X-Requested-With", "XMLHttpRequest")
		w := httptest.NewRecorder()

		mockIssuance.GetAccessTokenFunc = func(context.Context) (string, error) { return "token", nil }
		mockIssuance.TMFGetOrganizationByELSIFunc = func(context context.Context, token, elsi string) ([]credissuance.Organization, error) {
			return nil, nil
		}
		mockDB.SaveRegistrationFunc = func(reg *db.RegistrationRecord) error { return fmt.Errorf("db error") }

		s.HandleRegister(w, req)
		assert.Equal(t, http.StatusInternalServerError, w.Code)
	})
}

func TestHandleHealth(t *testing.T) {
	s := &Server{}
	req := httptest.NewRequest(http.MethodGet, "/health", nil)
	w := httptest.NewRecorder()
	s.HandleHealth(w, req)
	assert.Equal(t, http.StatusOK, w.Code)
}

func TestEnableCORS(t *testing.T) {
	t.Run("Development allows CORS and handles preflight OPTIONS without CSRF header", func(t *testing.T) {
		s := &Server{Runtime: configuration.Development}
		nextCalled := false
		handler := s.EnableCORS(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			nextCalled = true
			w.WriteHeader(http.StatusOK)
		}))

		reqOpt := httptest.NewRequest(http.MethodOptions, "/api/validate-email", nil)
		wOpt := httptest.NewRecorder()
		handler.ServeHTTP(wOpt, reqOpt)
		assert.Equal(t, http.StatusNoContent, wOpt.Code)
		assert.False(t, nextCalled)
		assert.Equal(t, "*", wOpt.Header().Get("Access-Control-Allow-Origin"))
		assert.Equal(t, "POST, GET, OPTIONS, PUT, DELETE", wOpt.Header().Get("Access-Control-Allow-Methods"))
		assert.Equal(t, "Content-Type, X-Requested-With, Authorization", wOpt.Header().Get("Access-Control-Allow-Headers"))

		reqPost := httptest.NewRequest(http.MethodPost, "/api/validate-email", nil)
		reqPost.Header.Set("X-Requested-With", "XMLHttpRequest")
		wPost := httptest.NewRecorder()
		handler.ServeHTTP(wPost, reqPost)
		assert.Equal(t, http.StatusOK, wPost.Code)
		assert.True(t, nextCalled)
		assert.Equal(t, "*", wPost.Header().Get("Access-Control-Allow-Origin"))
		assert.Equal(t, "POST, GET, OPTIONS, PUT, DELETE", wPost.Header().Get("Access-Control-Allow-Methods"))
		assert.Equal(t, "Content-Type, X-Requested-With, Authorization", wPost.Header().Get("Access-Control-Allow-Headers"))
	})

	for _, env := range []configuration.RuntimeEnv{configuration.Preproduction, configuration.Production} {
		t.Run(string(env)+" omits CORS headers and forwards requests with CSRF header", func(t *testing.T) {
			s := &Server{Runtime: env}
			nextCalled := false
			handler := s.EnableCORS(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				nextCalled = true
				w.WriteHeader(http.StatusOK)
			}))

			req := httptest.NewRequest(http.MethodPost, "/api/validate-email", nil)
			req.Header.Set("X-Requested-With", "XMLHttpRequest")
			w := httptest.NewRecorder()
			handler.ServeHTTP(w, req)
			assert.Equal(t, http.StatusOK, w.Code)
			assert.True(t, nextCalled)
			assert.Empty(t, w.Header().Get("Access-Control-Allow-Origin"))
			assert.Empty(t, w.Header().Get("Access-Control-Allow-Methods"))
			assert.Empty(t, w.Header().Get("Access-Control-Allow-Headers"))
		})
	}

	for _, env := range []configuration.RuntimeEnv{configuration.Development, configuration.Production} {
		for _, method := range []string{http.MethodPost, http.MethodGet} {
			t.Run(string(env)+" "+method+" missing CSRF header returns 403", func(t *testing.T) {
				s := &Server{Runtime: env}
				nextCalled := false
				handler := s.EnableCORS(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					nextCalled = true
					w.WriteHeader(http.StatusOK)
				}))

				req := httptest.NewRequest(method, "/api/orgstatus", nil)
				w := httptest.NewRecorder()
				handler.ServeHTTP(w, req)
				assert.Equal(t, http.StatusForbidden, w.Code)
				assert.False(t, nextCalled)
			})
		}
	}
}
