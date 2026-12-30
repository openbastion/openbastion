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
// them if the attempt was the Admin UI's. A SAML login (ADR-0243) comes back with a code of our own
// and no state: the request it answers was in the signed answer, already verified by the server.
export function FederatedCallback({ api, onToken, location, protocol = "oidc" }: { api: Api; onToken: (t: string) => void; location: { search: string }; protocol?: "oidc" | "saml" }) {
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
    const saml = protocol === "saml";
    if (providerError || !code || (!saml && !state)) {
      // With SAML the word is the server's, of a fixed list; with OIDC the provider's, not shown.
      setError(saml && providerError === "no_role" ? o.noRole : saml && providerError === "unavailable" ? text.authRefusal.unavailable : providerError ? o.refused : o.incomplete);
      return;
    }
    if (!browserSecret) {
      setError(o.otherTab);
      return;
    }
    const [path, body] = saml ? ["/auth/saml/finish", { code, application: "user-portal", browserSecret }] : ["/auth/oidc/callback", { code, state, application: "user-portal", browserSecret }];
    api
      .request<{ accessToken: string }>("POST", path as string, body)
      .then((r) => onToken(r.accessToken))
      .catch((err) => setError(err instanceof ApiError && err.status === 429 ? text.authRefusal.tooMany : err instanceof ApiError && err.status === 403 ? o.noRole : o.failed));
  }, [api, onToken, location, protocol]);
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
