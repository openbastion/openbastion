// Package application reads what each listed namespace of the cluster declares and hands it whole to the
// Vault (ADR-0242). It decides nothing: the Vault reads every field again, and an administrator adopts.
package application

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"sync"
	"time"

	"github.com/openbastion/openbastion/pkg/kubetarget"
)

// Declaration is one OpenBastionTarget: its name, and its spec as it is written.
type Declaration struct {
	Name string          `json:"name"`
	Spec json.RawMessage `json:"spec"`
}

// ErrTooMany: the namespace declares more than may be read whole.
var ErrTooMany = errors.New("more declarations than one namespace may have")

// Cluster reads all the declarations of a namespace, or fails: never a part of them.
type Cluster interface {
	Declarations(ctx context.Context, namespace string) ([]Declaration, error)
}

// Vault takes the whole state of a namespace, or why it is not known.
type Vault interface {
	Report(ctx context.Context, namespace string, declared []Declaration) error
	ReportUnread(ctx context.Context, namespace, problem string) error
}

const (
	// atOnce bounds the namespaces read together, and namespaceTimeout each one, its report included.
	atOnce           = 8
	namespaceTimeout = 20 * time.Second
)

// Reporter reports the listed namespaces, over and over.
type Reporter struct {
	Cluster    Cluster
	Vault      Vault
	Namespaces []string

	mu   sync.Mutex
	last map[string]string // namespace → what was last logged of it
}

// Run reports now, then every interval, until ctx ends.
func (r *Reporter) Run(ctx context.Context, every time.Duration) {
	ticker := time.NewTicker(every)
	defer ticker.Stop()
	for {
		r.Round(ctx)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// Round reports each namespace once. One that fails keeps none of the others back.
func (r *Reporter) Round(ctx context.Context) {
	var all sync.WaitGroup
	slots := make(chan struct{}, atOnce)
	for _, namespace := range r.Namespaces {
		slots <- struct{}{}
		all.Go(func() {
			defer func() { <-slots }()
			ctx, cancel := context.WithTimeout(ctx, namespaceTimeout)
			defer cancel()
			r.say(ctx, namespace, r.report(ctx, namespace))
		})
	}
	all.Wait()
}

func (r *Reporter) report(ctx context.Context, namespace string) string {
	declared, err := r.Cluster.Declarations(ctx, namespace)
	if err == nil {
		if err := r.Vault.Report(ctx, namespace, declared); err != nil {
			return fmt.Sprintf("the Vault did not take its declarations: %v", err)
		}
		return fmt.Sprintf("%d declaration(s) handed to the Vault", len(declared))
	}
	// Never an empty state: the Vault would take every target for one that disappeared.
	problem := kubetarget.NamespaceUnreadable
	if errors.Is(err, ErrTooMany) {
		problem = kubetarget.NamespaceTooMany
	}
	said := fmt.Sprintf("not read, and nothing of it changes in the Vault: %v", err)
	if err := r.Vault.ReportUnread(ctx, namespace, problem); err != nil {
		said += fmt.Sprintf("; the Vault was not told: %v", err)
	}
	return said
}

// say logs what became of a namespace, when it is not what it was.
func (r *Reporter) say(ctx context.Context, namespace, what string) {
	if ctx.Err() == context.Canceled { // the service is leaving
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.last[namespace] == what {
		return
	}
	if r.last == nil {
		r.last = map[string]string{}
	}
	r.last[namespace] = what
	log.Printf("target-discovery: namespace %s: %s", namespace, what)
}
