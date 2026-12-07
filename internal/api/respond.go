package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"

	"digitalwallet/internal/apikeys"
	"digitalwallet/internal/fraud"
	"digitalwallet/internal/ledger"
	"digitalwallet/internal/money"
	"digitalwallet/internal/users"
)

const maxBodyBytes = 64 << 10

var (
	errCrossSite = errors.New("requests that change something need the X-Requested-With header")
	errNotAdmin  = errors.New("this needs admin rights")

	errSessionNeeded = errors.New("this needs a signed-in browser session, not an API key")
	errBadBody       = errors.New("the request body is not valid JSON for this request")
	errBadLimit      = errors.New("limit must be a whole number from 1 to 200")
)

var failures = []struct {
	err    error
	status int
	code   string
}{
	{errBadBody, http.StatusBadRequest, "invalid_body"},
	{errBadLimit, http.StatusBadRequest, "invalid_limit"},
	{money.ErrInvalidAmount, http.StatusBadRequest, "invalid_amount"},
	{money.ErrTooManyDecimals, http.StatusBadRequest, "invalid_amount"},
	{money.ErrTooLarge, http.StatusBadRequest, "invalid_amount"},
	{money.ErrTooSmall, http.StatusBadRequest, "invalid_amount"},
	{users.ErrInvalidEmail, http.StatusBadRequest, "invalid_input"},
	{users.ErrInvalidTag, http.StatusBadRequest, "invalid_input"},
	{users.ErrInvalidName, http.StatusBadRequest, "invalid_input"},
	{users.ErrInvalidPassword, http.StatusBadRequest, "invalid_input"},
	{users.ErrInvalidTimeZone, http.StatusBadRequest, "invalid_input"},
	{users.ErrWrongPassword, http.StatusBadRequest, "wrong_password"},
	{ledger.ErrMissingKey, http.StatusBadRequest, "idempotency_key_missing"},
	{ledger.ErrNoReceiver, http.StatusBadRequest, "invalid_receiver"},
	{ledger.ErrSendToSelf, http.StatusBadRequest, "invalid_receiver"},
	{ledger.ErrUnknownCurrency, http.StatusBadRequest, "unknown_currency"},
	{ledger.ErrInvalidRate, http.StatusBadRequest, "invalid_rate"},
	{ledger.ErrBaseRate, http.StatusBadRequest, "invalid_rate"},
	{fraud.ErrInvalidRule, http.StatusBadRequest, "invalid_rule"},
	{fraud.ErrNotReplayable, http.StatusBadRequest, "not_replayable"},
	{apikeys.ErrInvalidName, http.StatusBadRequest, "invalid_input"},
	{apikeys.ErrInvalidScope, http.StatusBadRequest, "invalid_input"},
	{users.ErrNotSignedIn, http.StatusUnauthorized, "not_signed_in"},
	{apikeys.ErrInvalidKey, http.StatusUnauthorized, "invalid_api_key"},
	{users.ErrWrongCredentials, http.StatusUnauthorized, "wrong_credentials"},
	{errCrossSite, http.StatusForbidden, "cross_site_request"},
	{errNotAdmin, http.StatusForbidden, "not_admin"},
	{errSessionNeeded, http.StatusForbidden, "session_required"},
	{apikeys.ErrScopeNotAllowed, http.StatusForbidden, "scope_not_allowed"},
	{ledger.ErrWalletNotFound, http.StatusNotFound, "wallet_not_found"},
	{ledger.ErrReceiverNotFound, http.StatusNotFound, "receiver_not_found"},
	{ledger.ErrHoldNotFound, http.StatusNotFound, "hold_not_found"},
	{users.ErrSessionNotFound, http.StatusNotFound, "session_not_found"},
	{apikeys.ErrKeyNotFound, http.StatusNotFound, "api_key_not_found"},
	{users.ErrUserNotFound, http.StatusNotFound, "user_not_found"},
	{fraud.ErrRuleNotFound, http.StatusNotFound, "rule_not_found"},
	{fraud.ErrDecisionNotFound, http.StatusNotFound, "decision_not_found"},
	{users.ErrEmailTaken, http.StatusConflict, "email_taken"},
	{users.ErrTagTaken, http.StatusConflict, "tag_taken"},
	{ledger.ErrWalletNotEmpty, http.StatusConflict, "wallet_not_empty"},
	{apikeys.ErrTooManyKeys, http.StatusConflict, "too_many_api_keys"},
	{ledger.ErrKeyReused, http.StatusUnprocessableEntity, "idempotency_key_reused"},
}

func (s *Server) fail(w http.ResponseWriter, r *http.Request, err error) {
	for _, failure := range failures {
		if errors.Is(err, failure.err) {
			writeError(w, failure.status, failure.code, err.Error())
			return
		}
	}
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		writeError(w, http.StatusRequestEntityTooLarge, "body_too_large", "the request body is larger than 64 KB")
		return
	}

	s.logger.Error("request failed", "method", r.Method, "path", r.URL.Path, "error", err)
	writeError(w, http.StatusInternalServerError, "internal_error", "something went wrong on our side")
}

func writeError(w http.ResponseWriter, status int, code, message string) {
	writeJSON(w, status, map[string]any{"error": map[string]string{"code": code, "message": message}})
}

func writeJSON(w http.ResponseWriter, status int, body any) error {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	return json.NewEncoder(w).Encode(body)
}

func readJSON(w http.ResponseWriter, r *http.Request, into any) error {
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBodyBytes))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(into); err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			return err
		}
		return fmt.Errorf("%w: %v", errBadBody, err)
	}
	return nil
}

func limit(r *http.Request) (int, error) {
	text := r.URL.Query().Get("limit")
	if text == "" {
		return 50, nil
	}
	value, err := strconv.Atoi(text)
	if err != nil || value < 1 || value > 200 {
		return 0, errBadLimit
	}
	return value, nil
}
