import { useEffect, useRef, useState } from "react";
import { AuthShell, takeFederatedLogin } from "@openbastion/auth-ui";
import { Alert } from "@openbastion/ui";
import { Api, ApiError } from "../../shared/api";
import { text } from "../../shared/text";
import { LanguageSwitcher } from "../../shared/i18n/LanguageSwitcher";

const o = text.auth.oidc;

// The portal's return page of a federated login (ADR-0169 § 4), as the Admin UI's (ADR-0036
// rule 6): code and state are read, wiped from the address bar before anything else — they are
// not left in the history — then sent to the Gateway once, for the portal. The service refuses
// them if the attempt was the Admin UI's.
export function OidcCallback({ api, onToken, location }: { api: Api; onToken: (t: string) => void; location: { search: string } }) {
  const [error, setError] = useState<string>();
  const sent = useRef(false);
  useEffect(() => {
    if (sent.current) return;
    sent.current = true;
    const q = new URLSearchParams(location.search);
    const code = q.get("code") ?? "";
    const state = q.get("state") ?? "";
    const providerError = q.get("error");
    const browserSecret = takeFederatedLogin();
    window.history.replaceState(null, "", "/portal/");
    if (providerError || !code || !state) {
      setError(providerError ? o.refused : o.incomplete);
      return;
    }
    if (!browserSecret) {
      setError(o.otherTab);
      return;
    }
    api
      .request<{ accessToken: string }>("POST", "/auth/oidc/callback", { code, state, application: "user-portal", browserSecret })
      .then((r) => onToken(r.accessToken))
      .catch((err) => setError(err instanceof ApiError && err.status === 429 ? text.authRefusal.tooMany : err instanceof ApiError && err.status === 403 ? o.noRole : o.failed));
  }, [api, onToken, location]);
  return (
    <AuthShell portal="user-portal" panel={text.auth.panel} language={<LanguageSwitcher />} help={text.auth.help}>
      <div className="grid gap-4 rounded-xl border border-login-card-border bg-login-surface p-6 shadow-overlay">
        <h1 className="m-0 text-xl font-semibold text-login-text">{text.brand}</h1>
        {error ? (
          <Alert tone="danger">
            <p>{error}</p>
          </Alert>
        ) : (
          <p className="m-0 text-sm text-login-muted">{o.pending}</p>
        )}
        {error ? (
          <a href="/portal/" className="text-sm font-medium text-login-accent">
            {o.restart}
          </a>
        ) : null}
      </div>
    </AuthShell>
  );
}
