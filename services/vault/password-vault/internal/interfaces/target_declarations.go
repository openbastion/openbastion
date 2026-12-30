package interfaces

import (
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"strconv"
	"time"

	"github.com/openbastion/openbastion/pkg/kubetarget"
	"github.com/openbastion/openbastion/services/vault/password-vault/internal/application"
	"github.com/openbastion/openbastion/services/vault/password-vault/internal/domain"
)

// Targets declared in Kubernetes (ADR-0242).

// maxSnapshotBytes holds MaxDeclarations declarations of 16 KiB: beyond, target-discovery says so itself.
const maxSnapshotBytes = application.MaxDeclarations * 16 << 10

// -- PUT /vault/v1/declared-targets, from target-discovery ------------------

// declaredTargetsRequest is the whole state of one namespace, or why it could not be read.
type declaredTargetsRequest struct {
	Namespace    string           `json:"namespace"`
	Problem      string           `json:"problem"`
	Declarations []declaredTarget `json:"declarations"`
}

type declaredTarget struct {
	Name string          `json:"name"`
	Spec json.RawMessage `json:"spec"`
}

func (s *HTTPServer) handleDeclaredTargets(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPut {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	in := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxSnapshotBytes))
	in.DisallowUnknownFields()
	var req declaredTargetsRequest
	// An absent list is not an empty one: only the second says that nothing is declared.
	if err := in.Decode(&req); err != nil || (req.Problem == "") == (req.Declarations == nil) {
		http.Error(w, "the body is a namespace, and either its declarations or the problem met", http.StatusBadRequest)
		return
	}
	var err error
	if req.Problem != "" {
		err = s.svc.ReportUnread(r.Context(), req.Namespace, req.Problem)
	} else {
		declared := make([]application.DeclaredSpec, len(req.Declarations))
		for i, d := range req.Declarations {
			declared[i] = application.DeclaredSpec{Name: d.Name, Spec: d.Spec}
		}
		err = s.svc.ReportDeclarations(r.Context(), req.Namespace, declared)
	}
	if err != nil {
		if errors.Is(err, application.ErrSnapshotRefused) {
			log.Printf("password-vault: the declarations of namespace %q: %v", req.Namespace, err)
		}
		writeAdminError(w, "taking the declarations of a namespace", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// -- GET /vault/v1/target-declarations (mirrors GET /vault/target-declarations) ----

type targetDeclarationsResponse struct {
	// Namespaces that may declare targets; none: nothing is watched.
	Namespaces []watchedNamespace  `json:"namespaces"`
	Items      []targetDeclaration `json:"items"`
	Page       int                 `json:"page"`
	PageSize   int                 `json:"pageSize"`
	TotalItems int                 `json:"totalItems"`
}

type watchedNamespace struct {
	Namespace string `json:"namespace"`
	// ReadAt is when it was last read whole; absent: never.
	ReadAt *time.Time `json:"readAt,omitempty"`
	// Problem: why what is shown of it is what it was at ReadAt.
	Problem string `json:"problem,omitempty"`
}

type targetDeclaration struct {
	Namespace string                   `json:"namespace"`
	Name      string                   `json:"name"`
	Status    domain.DeclarationStatus `json:"status"`
	// Digest names what is shown here: adopting or setting aside gives it back.
	Digest    string    `json:"digest"`
	ChangedAt time.Time `json:"changedAt"`
	// Problem: why it is refused, and nothing else of it is shown.
	Problem string `json:"problem,omitempty"`
	// AccountID is the account it was adopted as. With status proposed: before it changed.
	AccountID    string             `json:"accountId,omitempty"`
	Protocol     string             `json:"protocol,omitempty"`
	TargetHost   string             `json:"targetHost,omitempty"`
	Username     string             `json:"username,omitempty"`
	DatabaseName string             `json:"databaseName,omitempty"`
	Description  string             `json:"description,omitempty"`
	Kubernetes   *kubetarget.Target `json:"kubernetes,omitempty"`
}

func (s *HTTPServer) handleListDeclarations(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	page, _ := strconv.Atoi(q.Get("page"))
	pageSize, _ := strconv.Atoi(q.Get("pageSize"))
	page, pageSize = application.ClampPage(page, pageSize)
	var statuses []domain.DeclarationStatus
	for _, status := range splitCommaList(q.Get("status")) {
		statuses = append(statuses, domain.DeclarationStatus(status))
	}
	found, err := s.svc.ListDeclarations(r.Context(), splitCommaList(q.Get("actorRoles")), statuses, page, pageSize)
	if err != nil {
		writeAdminError(w, "listing the declared targets", err)
		return
	}
	out := targetDeclarationsResponse{Namespaces: []watchedNamespace{}, Items: []targetDeclaration{}, Page: page, PageSize: pageSize, TotalItems: found.TotalItems}
	for _, n := range found.Namespaces {
		out.Namespaces = append(out.Namespaces, watchedNamespace{Namespace: n.Namespace, ReadAt: n.ReadAt, Problem: n.Problem})
	}
	for _, d := range found.Items {
		out.Items = append(out.Items, targetDeclaration{Namespace: d.Namespace, Name: d.Name, Status: d.Status(), Digest: d.Digest, ChangedAt: d.ChangedAt,
			Problem: d.Problem, AccountID: d.AccountID, Protocol: d.Target.Protocol, TargetHost: d.Target.Address, Username: d.Target.Username,
			DatabaseName: d.Target.DatabaseName, Description: d.Target.Description, Kubernetes: d.Pods})
	}
	writeJSON(w, out)
}

// accountDeclaration is what the list of accounts says of the declaration of one.
type accountDeclaration struct {
	Namespace string `json:"namespace"`
	Name      string `json:"name"`
	// State: "current", "changed" since the adoption, or "withdrawn".
	State string `json:"state"`
}

func toAccountDeclaration(d *domain.TargetDeclaration) *accountDeclaration {
	if d == nil {
		return nil
	}
	state := "changed"
	switch d.Status() {
	case domain.DeclarationAdopted:
		state = "current"
	case domain.DeclarationWithdrawn:
		state = "withdrawn"
	}
	return &accountDeclaration{Namespace: d.Namespace, Name: d.Name, State: state}
}

// -- POST /vault/v1/target-declarations/{namespace}/{name}/adoption|dismissal, from the Gateway ----

// adoptDeclarationRequest is an onboarding without what the declaration says: a field that would say
// it again is refused, not ignored.
type adoptDeclarationRequest struct {
	Digest                  string   `json:"digest"`
	ID                      string   `json:"id"`
	Name                    string   `json:"name"`
	RotationPolicy          string   `json:"rotationPolicy"`
	InitialSecret           []byte   `json:"initialSecret"`
	ReconciliationAccountID string   `json:"reconciliationAccountId"`
	HostKey                 string   `json:"hostKey"`
	RotationIntervalDays    int      `json:"rotationIntervalDays"`
	ApprovalRequired        bool     `json:"approvalRequired"`
	SSHAuthentication       string   `json:"sshAuthentication"`
	Owner                   string   `json:"owner"`
	ActorRoles              []string `json:"actorRoles"`
	ActorID                 string   `json:"actorId"`
}

func (s *HTTPServer) handleAdoptDeclaration(w http.ResponseWriter, r *http.Request) {
	var req adoptDeclarationRequest
	if !readDeclarationRequest(w, r, &req) {
		return
	}
	err := s.svc.AdoptDeclaration(r.Context(), req.ActorRoles, declarationRef(r, req.Digest), application.OnboardInput{ActorID: req.ActorID, ID: req.ID, Name: req.Name,
		Policy: domain.RotationPolicy(req.RotationPolicy), InitialSecret: req.InitialSecret, ReconciliationAccountID: req.ReconciliationAccountID, HostKey: req.HostKey,
		RotationIntervalDays: req.RotationIntervalDays, ApprovalRequired: req.ApprovalRequired, SSHAuthentication: req.SSHAuthentication, Owner: req.Owner})
	if err != nil {
		writeAdminError(w, "adopting a declaration as account "+strconv.Quote(req.ID), err)
		return
	}
	w.WriteHeader(http.StatusCreated)
}

type dismissDeclarationRequest struct {
	Digest     string   `json:"digest"`
	ActorRoles []string `json:"actorRoles"`
	ActorID    string   `json:"actorId"`
}

func (s *HTTPServer) handleDismissDeclaration(w http.ResponseWriter, r *http.Request) {
	var req dismissDeclarationRequest
	if !readDeclarationRequest(w, r, &req) {
		return
	}
	if err := s.svc.DismissDeclaration(r.Context(), req.ActorID, req.ActorRoles, declarationRef(r, req.Digest)); err != nil {
		writeAdminError(w, "setting a declaration aside", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func readDeclarationRequest(w http.ResponseWriter, r *http.Request, into any) bool {
	in := json.NewDecoder(http.MaxBytesReader(w, r.Body, 128<<10))
	in.DisallowUnknownFields()
	if in.Decode(into) != nil {
		http.Error(w, "the body does not say what is asked of a declaration, or says again what is declared", http.StatusBadRequest)
		return false
	}
	return true
}

func declarationRef(r *http.Request, digest string) application.DeclarationRef {
	return application.DeclarationRef{Namespace: r.PathValue("namespace"), Name: r.PathValue("name"), Digest: digest}
}
