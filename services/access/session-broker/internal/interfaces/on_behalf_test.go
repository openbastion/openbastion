package interfaces_test

// POST /sessions/on-behalf (ADR-0207): the answers a client can act on, and nothing of their cause.

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/openbastion/openbastion/pkg/accesscontext"
	"github.com/openbastion/openbastion/services/access/session-broker/internal/application"
	"github.com/openbastion/openbastion/services/access/session-broker/internal/domain"
	"github.com/openbastion/openbastion/services/access/session-broker/internal/infrastructure"
)

const onBehalfBody = `{"targetAccountId":"acc1","protocol":"ssh","onBehalfOf":"u_dylan","justification":"vendor visit on site","ticket":"CHG0001234","durationMinutes":30,"requestedBy":"u_admin","actorRoles":["ops"]}`

type denyAction string

func (d denyAction) CheckAccess(_ context.Context, _ []string, _, action string) (bool, string, error) {
	return action != string(d), "", nil
}

type accountSays struct {
	oneAccount
	approval bool
	err      error
}

func (a accountSays) CheckAccount(context.Context, string) (bool, string, error) {
	return a.approval, "ssh", a.err
}

type directorySays struct {
	user domain.UserAuthorization
	err  error
}

func (d directorySays) GetUserAuthorization(context.Context, string) (domain.UserAuthorization, error) {
	return d.user, d.err
}

type managerIs struct {
	*testWorkflow
	id string
}

func (m managerIs) ResolveApprover(context.Context, string) (string, error) {
	if m.id == "" {
		return "", domain.ErrNotFound
	}
	return m.id, nil
}

func TestOnBehalfOverHTTP(t *testing.T) {
	active := directorySays{user: domain.UserAuthorization{Exists: true, Active: true, Roles: []string{"dba"}}}
	for name, tc := range map[string]struct {
		authz    application.AuthorizationClient
		account  accountSays
		users    directorySays
		manager  string
		body     string
		code     int
		says     string
		neverIts string // what the answer must not say
	}{
		"opened":                 {code: 201, says: `"requestedBy":"u_admin","onBehalfOf":"u_dylan"`, neverIts: "icketFor"},
		"waits":                  {account: accountSays{approval: true}, manager: "u_boss", code: 201, says: `"status":"pending_approval"`},
		"no right":               {authz: denyAction("session:create-on-behalf"), code: 403, says: `"code":"on_behalf_forbidden"`},
		"unknown":                {users: directorySays{user: domain.UserAuthorization{}, err: errAbsent}, code: 403, says: `"code":"beneficiary_not_eligible"`, neverIts: "unknown"},
		"without their right":    {authz: denyAction("session:create"), code: 403, says: `"code":"beneficiary_not_eligible"`, neverIts: "right"},
		"directory down":         {users: directorySays{err: errors.New("dial tcp 10.0.0.4")}, code: 503, says: `"code":"unavailable"`, neverIts: "10.0.0.4"},
		"no such account":        {account: accountSays{err: domain.ErrAccountNotFound}, code: 404, says: `"code":"account_not_found"`},
		"a creator":              {account: accountSays{err: domain.ErrAccountCreator}, code: 409, says: `"code":"account_conflict"`},
		"not pinned":             {account: accountSays{err: domain.ErrAccountNotPinned}, code: 409, says: `"code":"account_conflict"`},
		"the caller approves":    {account: accountSays{approval: true}, manager: "u_admin", code: 409, says: `"code":"approver_is_initiator"`},
		"nobody approves":        {account: accountSays{approval: true}, code: 409, says: `"code":"no_approver"`},
		"nobody asks":            {body: strings.Replace(onBehalfBody, `"u_admin"`, `""`, 1), code: 403, says: `"code":"on_behalf_forbidden"`},
		"for oneself":            {body: strings.Replace(onBehalfBody, `"u_dylan"`, `"u_admin"`, 1), code: 400, says: "POST /sessions"},
		"another protocol":       {body: strings.Replace(onBehalfBody, `"ssh"`, `"vnc"`, 1), code: 409, says: `"code":"account_conflict"`},
		"a break-glass":          {body: `{"breakGlass":true,` + onBehalfBody[1:], code: 400, says: `"code":"invalid_request"`},
		"two bodies":             {body: onBehalfBody + onBehalfBody, code: 400, says: `"code":"invalid_request"`},
		"too long":               {body: strings.Replace(onBehalfBody, ":30", ":481", 1), code: 400, says: "between 1 and 480"},
		"the contract's default": {body: strings.Replace(onBehalfBody, `"durationMinutes":30,`, "", 1), code: 201, says: `"status":"active"`},
		"an explicit zero":       {body: strings.Replace(onBehalfBody, ":30", ":0", 1), code: 400, says: "between 1 and 480"},
	} {
		t.Run(name, func(t *testing.T) {
			if tc.authz == nil {
				tc.authz = allowAuthz{}
			}
			switch {
			case errors.Is(tc.users.err, errAbsent):
				tc.users = directorySays{}
			case tc.users.err == nil:
				tc.users = active
			}
			if tc.body == "" {
				tc.body = onBehalfBody
			}
			svc := application.NewSessionBrokerService(infrastructure.NewInMemoryStore(), tc.authz, okVault{}, quietAudit{}, tc.account, failingProxy{}, tc.users).
				WithWorkflowApprovalClient(managerIs{newTestWorkflow(), tc.manager})
			rec := send(svc, http.MethodPost, "/sessions/on-behalf", tc.body)
			if rec.Code != tc.code || !strings.Contains(rec.Body.String(), tc.says) || !json.Valid(rec.Body.Bytes()) ||
				tc.neverIts != "" && strings.Contains(rec.Body.String(), `"code"`) && strings.Contains(strings.ReplaceAll(rec.Body.String(), "\n", ""), tc.neverIts) {
				t.Fatalf("%d %s, want %d with %s and without %q", rec.Code, rec.Body, tc.code, tc.says, tc.neverIts)
			}
		})
	}
	if rec := send(terminateService(allowAuthz{}), http.MethodGet, "/sessions/on-behalf", ""); rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("GET: %d", rec.Code)
	}
}

var errAbsent = errors.New("absent")

func TestSessionsOverHTTP_ABeneficiaryIsRefused(t *testing.T) {
	svc := terminateService(allowAuthz{})
	for _, field := range []string{`"onBehalfOf":"u_dylan"`, `"onBehalfOf":null`, `"ONBEHALFOF":""`} {
		body := `{` + field + `,"requestedBy":"alice","actorRoles":["dba"],"targetAccountId":"acc1","protocol":"ssh","justification":"routine","durationMinutes":20}`
		if rec := send(svc, http.MethodPost, "/sessions", body); rec.Code != http.StatusBadRequest {
			t.Errorf("%s: %d %s", field, rec.Code, rec.Body)
		}
	}
}

func (a denyAction) CheckAccessUnder(ctx context.Context, _ accesscontext.Facts, roles []string, resource, action string) (application.AccessDecision, error) {
	allowed, reason, err := a.CheckAccess(ctx, roles, resource, action)
	return application.AccessDecision{Allowed: allowed, Reason: reason}, err
}
