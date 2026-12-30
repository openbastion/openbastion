package domain

import (
	"context"
	"errors"
	"time"
)

var (
	// ErrDeclarationNotFound: nothing is declared under that name, or no longer.
	ErrDeclarationNotFound = errors.New("no such declaration")
	// ErrDeclarationChanged: it is not what the administrator read, or somebody adopted it meanwhile.
	ErrDeclarationChanged = errors.New("the declaration changed, or was adopted, since it was shown: read it again")
)

// DeclaredTarget is what a namespace says of one target (ADR-0242): never a secret nor an identity.
type DeclaredTarget struct {
	Protocol     string `json:"protocol"`
	Address      string `json:"address"`
	Username     string `json:"username"`
	DatabaseName string `json:"databaseName,omitempty"`
	Description  string `json:"description,omitempty"`
	// Of a shell in pods; their namespace is the declaration's.
	PodSelector string   `json:"podSelector,omitempty"`
	Container   string   `json:"container,omitempty"`
	Command     []string `json:"command,omitempty"`
}

// TargetDeclaration is one declaration, and what was decided of it.
type TargetDeclaration struct {
	Namespace, Name string
	Digest          string
	Target          DeclaredTarget
	// Problem says why it cannot be adopted, by a stable code; Target is then empty.
	Problem string
	Gone    bool
	// AccountID is the account it was last adopted as, while that account exists.
	AccountID       string
	AdoptedDigest   string
	DismissedDigest string
	ChangedAt       time.Time
}

// DeclarationStatus is where a declaration stands.
type DeclarationStatus string

const (
	DeclarationProposed  DeclarationStatus = "proposed"
	DeclarationDismissed DeclarationStatus = "dismissed"
	DeclarationAdopted   DeclarationStatus = "adopted"
	DeclarationRefused   DeclarationStatus = "refused"
	// DeclarationWithdrawn: it is gone, and the account it was adopted as remains.
	DeclarationWithdrawn DeclarationStatus = "withdrawn"
	// DeclarationForgotten is shown to nobody: gone, and no account came of it.
	DeclarationForgotten DeclarationStatus = ""
)

// Status is computed, never stored. The store's declarationStatus says the same in SQL.
func (d *TargetDeclaration) Status() DeclarationStatus {
	switch {
	case d.Gone && d.AccountID != "":
		return DeclarationWithdrawn
	case d.Gone:
		return DeclarationForgotten
	case d.Problem != "":
		return DeclarationRefused
	case d.AccountID != "" && d.AdoptedDigest == d.Digest:
		return DeclarationAdopted
	case d.DismissedDigest == d.Digest:
		return DeclarationDismissed
	}
	return DeclarationProposed
}

// TargetNamespace is what is known of one watched namespace.
type TargetNamespace struct {
	Namespace string
	ReadAt    *time.Time
	Problem   string
}

// TargetDeclarationRepository keeps the declarations.
type TargetDeclarationRepository interface {
	// NamespaceDeclarations is every declaration of a namespace, those that are gone included.
	NamespaceDeclarations(ctx context.Context, namespace string) ([]*TargetDeclaration, error)
	// GetDeclaration returns ErrDeclarationNotFound for one that is unknown or gone.
	GetDeclaration(ctx context.Context, namespace, name string) (*TargetDeclaration, error)
	// PutDeclaration writes what is declared now, and keeps what was decided.
	PutDeclaration(ctx context.Context, d *TargetDeclaration) error
	// RemoveDeclaration forgets one that nobody decided of, and marks any other as gone.
	RemoveDeclaration(ctx context.Context, namespace, name string) error
	// DismissDeclaration sets digest aside, or returns ErrDeclarationChanged.
	DismissDeclaration(ctx context.Context, namespace, name, digest string) error
	// CreateFromDeclaration creates the account and binds it to the declaration, or neither: with
	// ErrDeclarationChanged when the declaration is no longer digest, or an account already came of it.
	CreateFromDeclaration(ctx context.Context, a *PrivilegedAccount, namespace, name, digest string) error
	// ListDeclarations is a page of those of namespaces that have one of statuses, the latest first.
	ListDeclarations(ctx context.Context, namespaces []string, statuses []DeclarationStatus, page, pageSize int) ([]*TargetDeclaration, int, error)
	// AccountDeclarations is the declaration each of these accounts was adopted from.
	AccountDeclarations(ctx context.Context, accountIDs []string) (map[string]*TargetDeclaration, error)
	// ReportNamespace writes that a namespace was read whole, or, with a problem, that it was not.
	ReportNamespace(ctx context.Context, namespace, problem string) error
	TargetNamespaces(ctx context.Context) ([]TargetNamespace, error)
}
