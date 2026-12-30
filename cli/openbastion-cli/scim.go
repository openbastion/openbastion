package main

// The secrets with which an identity provider announces its persons, and its departures when they are so
// many that they wait (ADR-0244).

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/openbastion/openbastion/pkg/mtls"
)

type scimToken struct {
	ID        string     `json:"id"`
	Provider  string     `json:"provider"`
	CreatedAt time.Time  `json:"created_at"`
	ExpiresAt time.Time  `json:"expires_at"`
	RevokedAt *time.Time `json:"revoked_at"`
	Secret    string     `json:"secret"`
}

// scimCreateToken draws a secret. It is shown once, here.
func scimCreateToken(authn, provider string, days int, stdout io.Writer) error {
	if authn == "" || provider == "" {
		return errors.New("scim create-token needs -authn and -provider")
	}
	var t scimToken
	if err := scimCall(authn, http.MethodPost, "scim-tokens", map[string]any{"provider": provider, "days": days}, http.StatusOK, &t); err != nil {
		return fmt.Errorf("scim create-token: %w", err)
	}
	if t.Secret == "" {
		return errors.New("scim create-token: the answer cannot be read")
	}
	fmt.Fprintf(stdout, "SCIM secret %s of %s, until %s, shown once:\n%s\n", t.ID, t.Provider, t.ExpiresAt.UTC().Format(time.RFC3339), t.Secret)
	return nil
}

func scimTokens(authn string, stdout io.Writer) error {
	if authn == "" {
		return errors.New("scim tokens needs -authn")
	}
	var out struct {
		Tokens []scimToken `json:"tokens"`
	}
	if err := scimCall(authn, http.MethodGet, "scim-tokens", nil, http.StatusOK, &out); err != nil {
		return fmt.Errorf("scim tokens: %w", err)
	}
	w := tabwriter.NewWriter(stdout, 0, 8, 2, ' ', 0)
	fmt.Fprintln(w, "ID\tPROVIDER\tCREATED\tEXPIRES\tSTATE")
	for _, t := range out.Tokens {
		state := "in force"
		switch {
		case t.RevokedAt != nil:
			state = "revoked"
		case !time.Now().Before(t.ExpiresAt):
			state = "expired"
		}
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\n", t.ID, t.Provider, t.CreatedAt.UTC().Format(time.RFC3339), t.ExpiresAt.UTC().Format(time.RFC3339), state)
	}
	return w.Flush()
}

func scimRevokeToken(authn, id string, stdout io.Writer) error {
	if authn == "" || id == "" {
		return errors.New("scim revoke-token needs -authn and -id")
	}
	if err := scimCall(authn, http.MethodPost, "scim-tokens/revoke", map[string]any{"id": id}, http.StatusNoContent, nil); err != nil {
		return fmt.Errorf("scim revoke-token: %w", err)
	}
	fmt.Fprintf(stdout, "%s is revoked: its provider can no longer announce anybody with it\n", id)
	return nil
}

// scimConfirmDepartures lets the departures of provider through for that many hours, however many.
func scimConfirmDepartures(authn, provider string, hours int, stdout io.Writer) error {
	if authn == "" || provider == "" {
		return errors.New("scim confirm-departures needs -authn and -provider")
	}
	var out struct {
		Until time.Time `json:"until"`
	}
	if err := scimCall(authn, http.MethodPost, "scim-departures/confirm", map[string]any{"provider": provider, "hours": hours}, http.StatusOK, &out); err != nil {
		return fmt.Errorf("scim confirm-departures: %w", err)
	}
	if hours == 0 {
		fmt.Fprintf(stdout, "the guard on the departures of %s stays, and counts again from none\n", provider)
		return nil
	}
	fmt.Fprintf(stdout, "every departure %s announces goes through until %s; it sends again those that wait\n", provider, out.Until.UTC().Format(time.RFC3339))
	return nil
}

func scimCall(authn, method, route string, body any, want int, out any) error {
	c, authn, err := client(authn, mtls.Authentication)
	if err != nil {
		return err
	}
	encoded, _ := json.Marshal(body)
	req, err := http.NewRequest(method, strings.TrimRight(authn, "/")+"/auth/v1/"+route, bytes.NewReader(encoded))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode != want {
		return fmt.Errorf("status %d: %s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	if out != nil && json.Unmarshal(raw, out) != nil {
		return errors.New("the answer cannot be read")
	}
	return nil
}
