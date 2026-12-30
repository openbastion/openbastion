import { AuthFlow, AuthShell, bindFederatedLogin, CeremonyError, Credentials, readChallenge, WebAuthnError } from "@openbastion/auth-ui";
import { Api, ApiError } from "../../shared/api";
import { text } from "../../shared/text";
import { LanguageSwitcher } from "../../shared/i18n/LanguageSwitcher";
import { useEffect, useState } from "react";
import { Alert as UiAlert, Button } from "@openbastion/ui";
import { useDirectories } from "./directories";
import { type Protocol, useProviders } from "./providers";

// Login to the portal (UP-01): the sign-in of @openbastion/auth-ui (ADR-0165) — a local account
// (POST /auth/login), then whatever second factor its roles require: a code, a security key, the
// enrollment of either with an administrator's code, a backup key — as the Admin UI asks it, on
// the same page (AuthShell, ADR-0168), in the portal's blue. A directory of the organisation when
// the Gateway lists one (POST /auth/ldap/login, ADR-0061), chosen by the user, never picked for
// them (ADR-0076). A federated provider when the Gateway offers it to the portal (ADR-0169): the
// attempt is opened for the portal, and returns to /portal/oidc/callback, or /portal/saml/callback
// for a SAML provider (ADR-0243).

const r = text.authRefusal;

// The portal says a refusal in its own words: the API's detail is for the journal, not the page.
// A 401 before the second factor is the password's; after it, the factor's.
function refusal(err: unknown, wrong: string): string {
  if (err instanceof WebAuthnError) return err.reason === "no-options" ? r.keyNoOptions : r.keyNoAnswer;
  if (err instanceof CeremonyError) return err.reason === "bad-code" ? r.badCode : err.reason === "bad-recovery-code" ? r.badRecoveryCode : err.reason === "no-enrollment-code" ? r.noEnrollmentCode : r.factorNotOffered;
  if (err instanceof ApiError) {
    if (err.status === 401 || err.status === 400 || err.status === 403) return wrong;
    if (err.status === 429) return r.tooMany;
  }
  return r.unavailable;
}

function Alert({ children }: { children: string }) {
  return <UiAlert tone="danger"><p>{children}</p></UiAlert>;
}

export function Login({
  api,
  onToken,
  credentials,
  navigate = (u: string) => window.location.assign(u),
}: {
  api: Api;
  onToken: (token: string) => void;
  credentials?: Credentials;
  navigate?: (url: string) => void;
}) {
  const directories = useDirectories(api);
  const providers = useProviders(api, "oidc");
  const saml = useProviders(api, "saml");
  const offered = [...providers.map((p) => ({ ...p, protocol: "oidc" as const })), ...saml.map((p) => ({ ...p, protocol: "saml" as const }))];
  const [passkey, setPasskey] = useState(false);
  useEffect(() => {
    let live = true;
    api.request<{ enabled?: unknown }>("GET", "/auth/passkey")
      .then((r) => { if (live && r?.enabled === true) setPasskey(true); })
      .catch(() => {}); // unavailable or unknown: keep the passkey action hidden
    return () => { live = false; };
  }, [api]);
  const [busy, setBusy] = useState(false);
  const [federatedError, setFederatedError] = useState<string>();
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

  async function federated(protocol: Protocol, provider: string) {
    setBusy(true);
    setFederatedError(undefined);
    try {
      // The return URL is never sent: the service takes the portal's from its configuration.
      const body = provider ? { provider, application: "user-portal" } : { application: "user-portal" };
      const r = await api.request<{ authorizationUrl: string }>("POST", `/auth/${protocol}/start`, { ...body, ...(await bindFederatedLogin()) });
      navigate(r.authorizationUrl);
    } catch (err) {
      setFederatedError(err instanceof ApiError && err.status === 429 ? text.authRefusal.tooMany : text.auth.oidc.startFailed);
      setBusy(false);
    }
  }

  // ADR-0180: the server says whether the identifier's domain is a provider's offered to the
  // portal. On "oidc", that provider is started for the portal with the identifier as its
  // login_hint; anything else, the password.
  async function discover(identifier: string): Promise<boolean> {
    const d = await api.request<{ method: string; provider?: string }>("POST", "/auth/discover", { identifier, application: "user-portal" });
    if (d.method !== "oidc" || typeof d.provider !== "string") return false;
    const body = d.provider ? { provider: d.provider, application: "user-portal", loginHint: identifier } : { application: "user-portal", loginHint: identifier };
    const r = await api.request<{ authorizationUrl: string }>("POST", "/auth/oidc/start", { ...body, ...(await bindFederatedLogin()) });
    navigate(r.authorizationUrl);
    return true;
  }

  const before =
    offered.length > 0 ? (
      <div className="grid gap-2">
        {offered.map((p) => (
          <Button
            key={p.id}
            onClick={() => federated(p.protocol, p.id)}
            disabled={busy}
            className="relative flex min-h-[var(--ob-login-control-height)] w-full justify-center rounded-login-control border-login-border bg-login-surface px-12 py-[0.7rem] text-[0.88rem] font-semibold text-login-text shadow-none [&:hover:not(:disabled)]:border-login-card-border [&:hover:not(:disabled)]:bg-login-header [&:hover:not(:disabled)]:text-login-text [&:hover:disabled]:border-login-border [&:hover:disabled]:bg-login-surface"
          >
            {p.label ? text.auth.oidc.withProvider(p.label) : text.auth.oidc.withIdentityProvider}
          </Button>
        ))}
        {federatedError ? <Alert>{federatedError}</Alert> : null}
      </div>
    ) : undefined;

  return (
    <AuthShell portal="user-portal" panel={text.auth.panel} language={<LanguageSwitcher />} help={text.auth.help}>
      <AuthFlow
        portal="user-portal"
        text={text.auth}
        signIn={signIn}
        before={before}
        discover={providers.length > 0 ? discover : undefined}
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
        retryAfterOf={(err) => (err instanceof ApiError && err.status === 429 ? err.retryAfter : undefined)}
        post={(path, body) => api.request("POST", path, body)}
        renderError={(err, step) => <Alert>{refusal(err, step === "activation" ? (err instanceof ApiError && err.status === 400 ? r.activationPassword : r.activation) : step === "passkey" ? r.passkey : step === "sign-in" ? r.password : r.secondFactor)}</Alert>}
        onToken={onToken}
        onActivated={() => setChoice("local")}
        credentials={credentials}
        passkey={passkey}
      />
    </AuthShell>
  );
}
