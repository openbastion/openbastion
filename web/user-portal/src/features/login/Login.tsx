import { AuthFlow, AuthShell, CeremonyError, Credentials, readChallenge, WebAuthnError } from "@openbastion/auth-ui";
import { Api, ApiError } from "../../shared/api";
import { text } from "../../shared/text";
import { noticeClass } from "@openbastion/ui";

// Login to the portal (UP-01): the sign-in of @openbastion/auth-ui (ADR-0165) — a local account
// (POST /auth/login), then whatever second factor its roles require: a code, a security key, the
// enrollment of either with an administrator's code, a backup key — as the Admin UI asks it, on
// the same page (AuthShell, ADR-0168), in the portal's blue. A directory and a federated provider
// are not here yet.

const r = text.authRefusal;

// The portal says a refusal in its own words: the API's detail is for the journal, not the page.
// A 401 before the second factor is the password's; after it, the factor's.
function refusal(err: unknown, wrong: string): string {
  if (err instanceof WebAuthnError) return err.reason === "no-options" ? r.keyNoOptions : r.keyNoAnswer;
  if (err instanceof CeremonyError) return err.reason === "bad-code" ? r.badCode : err.reason === "no-enrollment-code" ? r.noEnrollmentCode : r.factorNotOffered;
  if (err instanceof ApiError) {
    if (err.status === 401 || err.status === 400 || err.status === 403) return wrong;
    if (err.status === 429) return r.tooMany;
  }
  return r.unavailable;
}

function Alert({ children }: { children: string }) {
  return <div role="alert" className={noticeClass}><p>{children}</p></div>;
}

export function Login({ api, onToken, credentials }: { api: Api; onToken: (token: string) => void; credentials?: Credentials }) {
  return (
    <AuthShell portal="user-portal" panel={text.auth.panel} help={text.auth.help}>
      <AuthFlow
        portal="user-portal"
        text={text.auth}
        signIn={async (username, password) => (await api.request<{ accessToken: string }>("POST", "/auth/login", { username, password })).accessToken}
        challengeOf={(err) => (err instanceof ApiError ? readChallenge(err.status, err.body) : null)}
        post={(path, body) => api.request("POST", path, body)}
        renderError={(err, step) => <Alert>{refusal(err, step === "sign-in" ? r.password : r.secondFactor)}</Alert>}
        onToken={onToken}
        credentials={credentials}
      />
    </AuthShell>
  );
}
