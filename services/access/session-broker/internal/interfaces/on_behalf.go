package interfaces

import (
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"

	"github.com/openbastion/openbastion/services/access/session-broker/internal/application"
	"github.com/openbastion/openbastion/services/access/session-broker/internal/domain"
)

// onBehalfRequest is what the Gateway sends: the six fields of the client, and who is asking with
// which roles, from the verified token (ADR-0207 §4). There is no break-glass here (§8).
type onBehalfRequest struct {
	TargetAccountID string   `json:"targetAccountId"`
	Protocol        string   `json:"protocol"`
	OnBehalfOf      string   `json:"onBehalfOf"`
	Justification   string   `json:"justification"`
	Ticket          string   `json:"ticket"`
	DurationMinutes *int     `json:"durationMinutes"` // absent: the contract's default
	RequestedBy     string   `json:"requestedBy"`
	ActorRoles      []string `json:"actorRoles"`
}

// The codes a client may act on. Each has one message, whatever the cause was.
const (
	codeInvalidRequest         = "invalid_request"
	codeOnBehalfForbidden      = "on_behalf_forbidden"
	codeBeneficiaryNotEligible = "beneficiary_not_eligible"
	codeApproverIsInitiator    = "approver_is_initiator"
	codeNoApprover             = "no_approver"
	codeAccountNotFound        = "account_not_found"
	codeAccountConflict        = "account_conflict"
	codeTooManyPending         = "too_many_pending"
	codeUnavailable            = "unavailable"
)

type codedError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

func writeCodedError(w http.ResponseWriter, status int, code, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(codedError{Code: code, Message: message})
}

// handleOnBehalf is POST /sessions/on-behalf (ADR-0207). The answer has no ticket: the session is not
// the caller's to use.
func (s *HTTPServer) handleOnBehalf(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req onBehalfRequest
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil || dec.Decode(new(any)) != io.EOF {
		writeCodedError(w, http.StatusBadRequest, codeInvalidRequest, "the body is not a request for a session on somebody's behalf")
		return
	}
	minutes := domain.DefaultSessionMinutes
	if req.DurationMinutes != nil {
		minutes = *req.DurationMinutes
	}
	sess, err := s.svc.CreateOnBehalf(r.Context(), application.OnBehalfInput{
		RequestedBy: req.RequestedBy, ActorRoles: req.ActorRoles, OnBehalfOf: req.OnBehalfOf, AccountID: req.TargetAccountID,
		Protocol: req.Protocol, Justification: req.Justification, Ticket: req.Ticket, DurationMinutes: minutes,
	})
	if err != nil {
		status, code, message := onBehalfError(err)
		if status == http.StatusServiceUnavailable {
			log.Printf("session-broker: a session on behalf was not opened: %v", err)
		}
		writeCodedError(w, status, code, message)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(toSessionResponse(sess))
}

// onBehalfError is what a client is told: a dependency's own error stays in the log.
func onBehalfError(err error) (status int, code, message string) {
	for _, known := range []struct {
		err    error
		status int
		code   string
	}{
		{application.ErrOnBehalfForbidden, http.StatusForbidden, codeOnBehalfForbidden},
		{application.ErrBeneficiaryNotEligible, http.StatusForbidden, codeBeneficiaryNotEligible},
		{application.ErrApproverIsInitiator, http.StatusConflict, codeApproverIsInitiator},
		{application.ErrNoApprover, http.StatusConflict, codeNoApprover},
		{domain.ErrAccountNotFound, http.StatusNotFound, codeAccountNotFound},
		{domain.ErrUnsupportedProtocol, http.StatusConflict, codeAccountConflict},
		{domain.ErrProtocolMismatch, http.StatusConflict, codeAccountConflict},
		{domain.ErrAccountNotPinned, http.StatusConflict, codeAccountConflict},
		{domain.ErrAccountTLSNotPinned, http.StatusConflict, codeAccountConflict},
		{domain.ErrAccountCreator, http.StatusConflict, codeAccountConflict},
	} {
		if errors.Is(err, known.err) {
			return known.status, known.code, known.err.Error()
		}
	}
	switch {
	case errors.Is(err, application.ErrInvalidOnBehalf):
		return http.StatusBadRequest, codeInvalidRequest, err.Error() // which bound, never the value
	case errors.Is(err, domain.ErrTooManyPending):
		return http.StatusTooManyRequests, codeTooManyPending, err.Error()
	case errors.Is(err, domain.ErrForbidden):
		return http.StatusForbidden, codeOnBehalfForbidden, application.ErrOnBehalfForbidden.Error()
	}
	return http.StatusServiceUnavailable, codeUnavailable, "the request could not be accepted: a dependency is unavailable, try again shortly"
}
