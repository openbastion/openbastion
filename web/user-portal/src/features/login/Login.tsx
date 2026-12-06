import { AuthFlow, AuthShell, CeremonyError, Credentials, readChallenge, WebAuthnError } from "@openbastion/auth-ui";
import { Api, ApiError } from "../../shared/api";
import { text } from "../../shared/text";
import { noticeClass } from "@openbastion/ui";
import { useState } from "react";
import { useDirectories } from "./directories";

// Login to the portal (UP-01): the sign-in of @openbastion/auth-ui (ADR-0165) — a local account
// (POST /auth/login), then whatever second factor its roles require: a code, a security key, the
// enrollment of either with an administrator's code, a backup key — as the Admin UI asks it, on
// the same page (AuthShell, ADR-0168), in the portal's blue. A directory of the organisation when
// the Gateway lists one (POST /auth/ldap/login, ADR-0061), chosen by the user, never picked for
// them (ADR-0076). A federated provider is not here: the Gateway has one return URL, the Admin UI's.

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
  const directories = useDirectories(api);
  const [choice, setChoice] = useState<string | null>(null);
  // Derived, not set by an effect: the choice shown is the one a submit uses, at every render.
  const source = choice ?? (directories.length > 0 ? "ldap:" + directories[0].id : "local");
  const s = text.auth.source;

  async function signIn(username: string, password: string): Promise<string> {
    // "" is the directory of the LDAP_* variables: sent without a name, as the Admin UI does.
    const directory = source.startsWith("ldap:") ? source.slice("ldap:".length) : null;
    const [path, body] = directory === null ? ["/auth/login", { username, password }] : ["/auth/ldap/login", directory ? { directory, username, password } : { username, password }];
    return (await api.request<{ accessToken: string }>("POST", path, body)).accessToken;
  }

  return (
    <AuthShell portal="user-portal" panel={text.auth.panel} help={text.auth.help}>
      <AuthFlow
        portal="user-portal"
        text={text.auth}
        signIn={signIn}
        sources={
          directories.length > 0
            ? {
                legend: s.legend,
                options: [...directories.map((d) => ({ value: "ldap:" + d.id, label: d.label || s.directory })), { value: "local", label: s.local }],
                value: source,
                onChange: setChoice,
              }
            : undefined
        }
        challengeOf={(err) => (err instanceof ApiError ? readChallenge(err.status, err.body) : null)}
        post={(path, body) => api.request("POST", path, body)}
        renderError={(err, step) => <Alert>{refusal(err, step === "sign-in" ? r.password : r.secondFactor)}</Alert>}
        onToken={onToken}
        credentials={credentials}
      />
    </AuthShell>
  );
}
