import { useState } from "react";
import { AuthFlow, AuthShell, bindFederatedLogin, Credentials } from "@openbastion/auth-ui";
import { ArrowRight } from "@openbastion/icons";
import { Button } from "@openbastion/ui";
import { Api, ApiError } from "../../shared/api";
import { useFactorError, useFactorText } from "./SecondFactor";
import { mfaChallenge, useLoginSources } from "./sources";
import { Notice } from "../../shared/Notice";
import { LanguageSwitcher } from "../../shared/ui/LanguageSwitcher";
import { useAppTranslation } from "../../shared/i18n";
import { LegalLinks } from "../../shared/LegalNotice";

// "local", or "ldap:<id>" ("ldap:" for the directory of the LDAP_* variables, whose id is empty).
type Source = string;

const rememberedUsernameKey = "openbastion.login.remembered-username";

function readRememberedUsername(): string {
  try {
    return window.localStorage.getItem(rememberedUsernameKey) ?? "";
  } catch {
    return "";
  }
}

function rememberUsername(username: string | null): void {
  try {
    if (username === null) window.localStorage.removeItem(rememberedUsernameKey);
    else window.localStorage.setItem(rememberedUsernameKey, username);
  } catch {
    // Remembering an identifier is optional; storage denial must never block authentication.
  }
}

// Login: the sign-in page shared with the User Portal (ADR-0168) — AuthShell and AuthFlow of
// @openbastion/auth-ui — with what only the Admin UI offers in its first step: a local account
// (POST /auth/login), one of the organisation's directories when the Gateway lists them
// (POST /auth/ldap/login, ADR-0061), or one of its providers (OIDC, ADR-0035; SAML, ADR-0243). With several, each is
// named by its id (ADR-0076): the page never picks one for the user.
export function Login({ api, onToken, navigate, credentials }: { api: Api; onToken: (t: string) => void; navigate: (url: string) => void; credentials?: Credentials }) {
  const { t } = useAppTranslation();
  const { directories, oidc, saml, passkey } = useLoginSources(api);
  const factorText = useFactorText();
  const factorError = useFactorError();
  const [choice, setChoice] = useState<Source | null>(null);
  // Derived, not set by an effect: the choice shown is the one a submit uses, at every render.
  const source: Source = choice ?? (directories.length > 0 ? "ldap:" + directories[0].id : "local");
  const [remember, setRemember] = useState(() => readRememberedUsername() !== "");
  const [busy, setBusy] = useState(false);
  const [federatedError, setFederatedError] = useState<unknown>();

  // The server says neither of a code what is wrong with it, nor of an account whether it exists.
  function activationError(err: unknown): unknown {
    if (!(err instanceof ApiError)) return err;
    return err.status === 401 ? new Error(t("activation.refused")) : err.status === 400 ? new Error(t("activation.badPassword")) : err;
  }

  async function signIn(username: string, password: string): Promise<string> {
    // A directory is always the one chosen, by its id; "" is the directory of the LDAP_* variables.
    const directory = source.startsWith("ldap:") ? source.slice("ldap:".length) : null;
    const body = directory ? { directory, username, password } : { username, password };
    const r = await api.request<{ accessToken: string }>("POST", directory === null ? "/auth/login" : "/auth/ldap/login", body);
    rememberUsername(remember ? username : null);
    return r.accessToken;
  }

  async function federated(protocol: "oidc" | "saml", provider: string) {
    setBusy(true);
    setFederatedError(undefined);
    try {
      const r = await api.request<{ authorizationUrl: string }>("POST", `/auth/${protocol}/start`, { ...(provider ? { provider } : {}), ...(await bindFederatedLogin()) });
      navigate(r.authorizationUrl);
    } catch (err) {
      setFederatedError(err);
      setBusy(false);
    }
  }

  // ADR-0180: the server says whether the identifier's domain is a provider's. On "oidc", that
  // provider is started with the identifier as its login_hint; anything else, the password.
  async function discover(identifier: string): Promise<boolean> {
    const d = await api.request<{ method: string; provider?: string }>("POST", "/auth/discover", { identifier });
    if (d.method !== "oidc" || typeof d.provider !== "string") return false;
    const body = d.provider ? { provider: d.provider, loginHint: identifier } : { loginHint: identifier };
    const r = await api.request<{ authorizationUrl: string }>("POST", "/auth/oidc/start", { ...body, ...(await bindFederatedLogin()) });
    navigate(r.authorizationUrl);
    return true;
  }

  const offered = [
    ...(oidc ?? [{ id: "", label: "" }]).map((p) => ({ ...p, protocol: "oidc" as const })),
    ...saml.map((p) => ({ ...p, protocol: "saml" as const })),
  ];
  const providers =
    offered.length > 0 ? (
      <div className="grid gap-2">
        {offered.map((p) => (
          <Button
            key={p.id}
            onClick={() => federated(p.protocol, p.id)}
            disabled={busy}
            className="relative flex min-h-[var(--ob-login-control-height)] w-full justify-center rounded-login-control border-login-border bg-login-surface px-12 py-[0.7rem] text-[0.88rem] font-semibold text-login-text shadow-none [&:hover:not(:disabled)]:border-login-card-border [&:hover:not(:disabled)]:bg-login-header [&:hover:not(:disabled)]:text-login-text [&:hover:disabled]:border-login-border [&:hover:disabled]:bg-login-surface"
          >
            <span aria-hidden="true" className="absolute left-5 flex-none"><ArrowRight size={16} /></span>
            {p.label ? t("login.withProvider", { provider: p.label }) : t("login.withIdentityProvider")}
          </Button>
        ))}
        {federatedError ? <Notice error={federatedError} /> : null}
      </div>
    ) : null;

  return (
    <AuthShell
      portal="admin-ui"
      panel={{
        aria: t("login.brand.aria"),
        brand: "OpenBastion",
        product: t("login.brand.product"),
        eyebrow: t("login.brand.eyebrow"),
        title: [t("login.brand.titleFirstLine"), t("login.brand.titleSecondLine")],
        description: t("login.brand.description"),
        securityTitle: t("login.brand.securityTitle"),
        guarantees: [t("login.brand.security.mfa"), t("login.brand.security.recording"), t("login.brand.security.secrets")],
        footer: [t("login.brand.footerContext"), t("login.brand.footerDeployment"), t("login.brand.footer")],
      }}
      language={
        // label select: one element more than the switcher's own `[&_select]` (its hover and focus keep their class more).
        <div className="[&_[data-language-switcher-label]]:hidden [&_label]:flex [&_label]:items-center [&_label]:gap-1 [&_label_select]:min-h-0 [&_label_select]:w-auto [&_label_select]:border-0 [&_label_select]:bg-transparent [&_label_select]:px-[0.3rem] [&_label_select]:py-[0.2rem] [&_label_select]:text-[0.76rem] [&_label_select]:text-login-muted">
          <LanguageSwitcher />
        </div>
      }
      help={t("login.help")}
      legal={
        <>
          <span>{t("login.legal")}</span>
          <LegalLinks className="inline-flex flex-wrap items-center gap-x-3 gap-y-1 [&_a]:font-semibold [&_a]:text-login-accent [&_a]:no-underline [&_a:hover]:underline" />
        </>
      }
    >
      <AuthFlow
        portal="admin-ui"
        text={{
          shell: { brand: "OpenBastion", badge: t("login.shell.badge"), subtitle: t("login.shell.subtitle") },
          login: {
            eyebrow: t("login.secureAccess"),
            title: t("login.title"),
            subtitle: t("login.subtitle"),
            orWithAccount: t("login.orWithAccount"),
            identifier: t("login.username"),
            identifierPlaceholder: t("login.userPlaceholder"),
            continue: t("login.continue"),
            password: t("login.password"),
            showPassword: t("login.showPassword"),
            hidePassword: t("login.hidePassword"),
            capsLock: t("login.capsLock"),
            changeIdentifier: t("login.changeIdentifier"),
            submit: t("login.submit"),
            working: t("login.working"),
            assurance: t("login.additionalVerification"),
            retryIn: t("login.retryIn"),
            passkey: t("login.passkey"),
            passkeyHint: t("login.passkeyHint"),
          },
          ...factorText,
          activation: {
            link: t("activation.link"),
            title: t("activation.title"),
            subtitle: t("activation.subtitle"),
            username: t("activation.username"),
            code: t("activation.code"),
            password: t("activation.password"),
            passwordHint: t("activation.passwordHint"),
            confirm: t("activation.confirm"),
            mismatch: t("activation.mismatch"),
            submit: t("activation.submit"),
            back: t("activation.back"),
            done: t("activation.done"),
          },
        }}
        onActivated={() => setChoice("local")}
        signIn={signIn}
        challengeOf={mfaChallenge}
        retryAfterOf={(err) => (err instanceof ApiError && err.status === 429 ? err.retryAfter : undefined)}
        post={(path, body) => api.request("POST", path, body)}
        renderError={(err, step) => (step === "activation" ? <Notice error={activationError(err)} /> : step !== "sign-in" ? factorError(err) : <Notice error={err} />)}
        onToken={onToken}
        credentials={credentials}
        before={providers}
        discover={oidc && oidc.length > 0 ? discover : undefined}
        passkey={passkey}
        sources={
          directories.length > 0
            ? {
                legend: t("login.source.legend"),
                options: [...directories.map((d) => ({ value: "ldap:" + d.id, label: d.label || t("login.source.directory") })), { value: "local", label: t("login.source.local") }],
                value: source,
                onChange: setChoice,
              }
            : undefined
        }
        remember={{
          label: t("login.rememberEmail"),
          initialIdentifier: readRememberedUsername(),
          checked: remember,
          onChange: (checked) => {
            setRemember(checked);
            if (!checked) rememberUsername(null);
          },
        }}
      />
    </AuthShell>
  );
}
