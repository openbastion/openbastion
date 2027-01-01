import { useEffect, useRef, useState } from "react";
import { Api } from "../../shared/api";
import { Notice } from "../../shared/Notice";
import { useAppTranslation } from "../../shared/i18n";
import { AuthShell, takeFederatedLogin } from "@openbastion/auth-ui";

// The return page of a federated login (ADR-0036 rule 6): code and state are read, wiped from
// the address bar before anything else — they are not left in the history — then sent to the
// Gateway, once. A SAML login (ADR-0243) comes back with a code of our own and no state: the
// request it answers was in the signed answer, which the server has already verified.
export function FederatedCallback({ api, onToken, location, protocol = "oidc" }: { api: Api; onToken: (t: string) => void; location: Location; protocol?: "oidc" | "saml" }) {
  const { t } = useAppTranslation();
  const [error, setError] = useState<unknown>();
  const sent = useRef(false);
  useEffect(() => {
    if (sent.current) return;
    sent.current = true;
    const q = new URLSearchParams(location.search);
    const code = q.get("code") ?? "";
    const state = q.get("state") ?? "";
    const providerError = q.get("error");
    const browserSecret = takeFederatedLogin();
    window.history.replaceState(null, "", "/ui/");
    const saml = protocol === "saml";
    if (providerError || !code || (!saml && !state)) {
      // With SAML the word is the server's, of a fixed list; with OIDC the provider's, not shown.
      const reason = saml && providerError === "no_role" ? "noRole" : saml && providerError === "unavailable" ? "unavailable" : providerError ? "refused" : "incomplete";
      setError(new Error(t(`login.oidc.${reason}`)));
      return;
    }
    if (!browserSecret) {
      setError(new Error(t("login.oidc.otherTab")));
      return;
    }
    const [path, body] = saml ? ["/auth/saml/finish", { code, browserSecret }] : ["/auth/oidc/callback", { code, state, browserSecret }];
    api
      .request<{ accessToken: string }>("POST", path as string, body)
      .then((r) => onToken(r.accessToken))
      .catch(setError);
  }, [api, onToken, location, protocol, t]);
  return (
    <AuthShell portal="admin-ui">
      <div className="grid gap-4 rounded-xl border border-login-card-border bg-login-surface p-6 shadow-overlay">
        <h1 className="m-0 text-xl font-semibold text-login-text">OpenBastion</h1>
        {error ? <Notice error={error} /> : <p className="m-0 text-sm text-login-muted">{t("login.oidc.pending")}</p>}
        {error ? <a href="/ui/" className="text-sm font-medium text-login-accent">{t("secondFactor.restart")}</a> : null}
      </div>
    </AuthShell>
  );
}
