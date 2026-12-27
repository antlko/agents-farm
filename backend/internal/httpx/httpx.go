// Package httpx has the JSON helpers shared by the dashboard and node APIs.
package httpx

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"

	"agent-farm/internal/api/dto"
	"agent-farm/internal/flow"
	"agent-farm/internal/protocol"
	"agent-farm/internal/store"
)

// Status maps an error code to its HTTP status (spec section 6).
func Status(code string) int {
	switch code {
	case dto.ErrInvalid, dto.ErrBadSetupCode:
		return http.StatusBadRequest
	case dto.ErrUnauthorized, dto.ErrInvalidCredential, protocol.ErrTokenExpired, protocol.ErrTokenUsed:
		return http.StatusUnauthorized
	case dto.ErrBadOrigin:
		return http.StatusForbidden
	case dto.ErrNotFound:
		return http.StatusNotFound
	case dto.ErrTooLarge:
		return http.StatusRequestEntityTooLarge
	case dto.ErrCannotEdit:
		return http.StatusUnprocessableEntity
	case dto.ErrUpgradeRequired:
		return http.StatusUpgradeRequired
	case dto.ErrRateLimited:
		return http.StatusTooManyRequests
	case dto.ErrWrongState, dto.ErrDiffChanged, dto.ErrHasActiveTasks, dto.ErrVersionConflict, dto.ErrStaleAttempt,
		dto.ErrInUse, dto.ErrAlreadyDecided, dto.ErrAlreadyRunning, dto.ErrFarmChanged,
		dto.ErrSetupDone, dto.ErrDefaultPipeline, protocol.ErrOffsetMismatch:
		return http.StatusConflict
	}
	return http.StatusInternalServerError
}

// JSON writes v with the status.
func JSON(w http.ResponseWriter, status int, v any) {
	b, err := json.Marshal(v)
	if err != nil {
		slog.Error("encode response", "err", err)
		http.Error(w, `{"error":"internal","message":"The server could not encode the response."}`, http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write(append(b, '\n'))
}

// Err writes the error shape {"error","message","fields"}.
func Err(w http.ResponseWriter, code, message string, fields map[string]string) {
	JSON(w, Status(code), dto.ErrorBody{Error: code, Message: message, Fields: fields})
}

// FromError maps flow/store errors to responses; anything else is a 500 whose
// details stay in the log.
func FromError(w http.ResponseWriter, err error) {
	var fe *flow.Error
	switch {
	case errors.As(err, &fe):
		Err(w, fe.Code, fe.Msg, fe.Fields)
	case errors.Is(err, store.ErrNotFound):
		Err(w, dto.ErrNotFound, "That does not exist (any more).", nil)
	case errors.Is(err, store.ErrDuplicate):
		Err(w, dto.ErrInvalid, "That already exists.", nil)
	default:
		slog.Error("request failed", "err", err)
		Err(w, "internal", "Something went wrong on the server. Check the server log.", nil)
	}
}

// Read decodes a JSON body of at most max bytes; on failure it writes the
// 400/413 itself and returns false.
func Read(w http.ResponseWriter, r *http.Request, v any, max int64) bool {
	r.Body = http.MaxBytesReader(w, r.Body, max)
	if err := json.NewDecoder(r.Body).Decode(v); err != nil {
		var mbe *http.MaxBytesError
		if errors.As(err, &mbe) {
			Err(w, dto.ErrTooLarge, "The request is too large.", nil)
			return false
		}
		Err(w, dto.ErrInvalid, "The request body is not valid JSON for this call.", nil)
		return false
	}
	return true
}
