import { FormEvent, KeyboardEvent, ReactNode, useId, useState } from "react";
import { Button, Checkbox, Form, Input, Label, RadioGroup, RadioGroupItem } from "@openbastion/ui";
import { Shield, Clock } from "@openbastion/icons";
import { AuthPost, Challenge } from "./ceremonies";
import { fieldClass, ghostHoverClass, Icon, join, labelClass, submitClass } from "./parts";
import { SecondFactor } from "./SecondFactor";
import { AuthText, PortalKind } from "./text";
import { Credentials } from "./webauthn";

export type AuthFlowProps = {
  portal: PortalKind;
  text: AuthText;
  // The first step, the application's: POST /auth/login (or a directory's) with its own client.
  // It resolves with the access token, or rejects; challengeOf reads a second-factor challenge
  // out of that rejection (readChallenge on the 401's body), null for any other refusal.
  signIn: (identifier: string, password: string) => Promise<string>;
  challengeOf: (error: unknown) => Challenge | null;
  post: AuthPost;
  // How the application says a refusal, and of which step: the account's form, or the second factor.
  renderError: (error: unknown, step: "sign-in" | "second-factor") => ReactNode;
  onToken: (accessToken: string) => void;
  credentials?: Credentials;
  // Anything the application offers before the account's form (a federated provider, ADR-0035);
  // text.login.orWithAccount, when given, separates it from the form.
  before?: ReactNode;
  // Where the account lives (a directory, ADR-0061, ADR-0076), when there is a choice. The
  // application reads the choice in its signIn: the route stays its own.
  sources?: LoginSources;
  // The identifier the application remembered, and its box. The package stores nothing: the
  // application keeps the identifier, never the password (ADR-0168 § 3).
  remember?: RememberIdentifier;
  // When the application enforces SSO for some domains, it can tell the package which ones, so
  // that the package can show a hint to the user (ADR-0168 § 3). The application still checks
  // the domain, and may refuse any identifier, even if its domain is not listed here.
  ssoEnforcedDomains?: string[];
};

export type LoginSources = {
  legend: string;
  options: { value: string; label: string }[];
  value: string;
  onChange: (value: string) => void;
};

export type RememberIdentifier = {
  label: string;
  initialIdentifier: string;
  checked: boolean;
  onChange: (checked: boolean) => void;
};

type Stage = { at: "identify" } | { at: "password" } | { at: "second-factor"; challenge: Challenge };

// AuthFlow: the whole sign-in of an application, in one card — the identifier, then the password,
// then the second factor the server asks for (ADR-0165) — under the card's header, which names the
// application (ADR-0168). The page adds no step the server does not know: the identifier is not
// checked alone, the package remembers nothing, and the password leaves the page with the
// request, whatever its answer.
export function AuthFlow({ portal, text, signIn, challengeOf, post, renderError, onToken, credentials, before, sources, remember, ssoEnforcedDomains = ['corp.openbastion.io'] }: AuthFlowProps) {
  const ids = useId();
  const [stage, setStage] = useState<Stage>({ at: "identify" });
  const [identifier, setIdentifier] = useState(remember?.initialIdentifier ?? "");
  const [password, setPassword] = useState("");
  const [visible, setVisible] = useState(false);
  const [capsLock, setCapsLock] = useState(false);
  const [error, setError] = useState<unknown>();
  const [shake, setShake] = useState(false);
  const [failedAttempts, setFailedAttempts] = useState(0);
  const [lockoutSeconds, setLockoutSeconds] = useState(0);
  const [busy, setBusy] = useState(false);
  const t = text.login;

  const domain = identifier.split('@')[1]?.toLowerCase() || '';
  const isSsoDomain = ssoEnforcedDomains.includes(domain);

  function triggerError (msg: any) {
    setError(msg);
    setShake(true);
    setTimeout(() => setShake(false), 350);

    const nextAttempts = failedAttempts + 1;
    setFailedAttempts(nextAttempts);
    if (nextAttempts >= 4) {
      setLockoutSeconds(30);
      setFailedAttempts(0);
    }
  }

  function identify(e: FormEvent) {
    e.preventDefault();
    setError(undefined);
    if (!identifier.trim() || !identifier.includes('@')) {
      triggerError('Veuillez saisir une adresse e-mail professionnelle valide.');
      return;
    }
    if (isSsoDomain) {
      setBusy(true);
      setTimeout(() => {
        setBusy(false);
        setStage({ at: "mfa-verify" });
      }, 650);
      return;
    }
    // setStage({ at: "factor-primary" });
    setStage({ at: "password" });
  }

  async function submit(e: FormEvent) {
    e.preventDefault();
    if (lockoutSeconds > 0) return;
    const sent = password;
    setPassword("");
    setVisible(false);
    setBusy(true);
    setError(undefined);
    try {
      onToken(await signIn(identifier, sent));
    } catch (err) {
      const challenge = challengeOf(err);
      if (challenge) setStage({ at: "second-factor", challenge });
      else {
        triggerError(err);
      };
    } finally {
      setBusy(false);
    }
  }

  const onKey = (e: KeyboardEvent<HTMLInputElement>) => setCapsLock(e.getModifierState?.("CapsLock") ?? false);

  return (
    <div className="mx-auto w-full max-w-mfa-content-width" data-application={portal}>
      <div className={`rounded-xl border border-login-card-border bg-login-surface shadow-overlay transition-all ${shake ? 'animate-shake' : ''}`}>
        <header className="flex items-center gap-3 rounded-t-xl border-b border-login-card-border bg-login-header px-6 py-4">
          <span aria-hidden="true" className="grid size-8 place-items-center rounded-lg border border-login-accent text-login-accent">
            <Shield size={16} />
          </span>
          <div className="grid gap-1">
            <p className="m-0 flex items-center gap-2">
              <strong className="text-md font-semibold text-login-text">{text.shell.brand}</strong>
              <span className="rounded-sm border border-login-accent px-1 font-mono text-xs uppercase text-login-accent">{text.shell.badge}</span>
            </p>
            <p className="m-0 text-xs text-login-muted">{text.shell.subtitle}</p>
          </div>
        </header>
        <div className="p-6">
          {lockoutSeconds > 0 && (
            <div
              role="alert"
              className="mb-4 p-3 rounded-lg border border-amber-500/30 bg-amber-500/10 flex items-center gap-2.5 text-xs text-amber-200"
            >
              <Clock className="w-4 h-4 text-amber-400 shrink-0" />
              <span>
                Trop de tentatives échouées. Réessayez dans{' '}
                <strong className="font-mono tabular-nums">
                  00:{lockoutSeconds.toString().padStart(2, '0')}
                </strong>
                .
              </span>
            </div>
          )}
          {stage.at === "second-factor" ? (
            <SecondFactor
              post={post}
              challenge={stage.challenge}
              identifier={identifier}
              credentials={credentials}
              text={text.secondFactor}
              enrollText={text.enroll}
              renderError={(err) => renderError(err, "second-factor")}
              onToken={onToken}
              onCancel={() => setStage({ at: "password" })}
            />
          ) : (
            <section className="grid gap-4" aria-labelledby={`${ids}-title`}>
              <div className="grid gap-2">
                {t.eyebrow ? <p className="m-0 text-xs font-bold text-login-accent">{t.eyebrow}</p> : null}
                <h1 id={`${ids}-title`} className="m-0 text-xl font-semibold text-login-text">{t.title}</h1>
                {t.subtitle ? <p className="m-0 text-sm leading-normal text-login-muted">{t.subtitle}</p> : null}
              </div>
              {error && !lockoutSeconds ? renderError(error, "sign-in") : null}
              {stage.at === "identify" ? (
                <>
                  {before}
                  {before && t.orWithAccount ? (
                    <p className="m-0 flex items-center gap-4 whitespace-nowrap text-xs text-login-muted before:h-px before:flex-auto before:bg-login-border before:content-[''] after:h-px after:flex-auto after:bg-login-border after:content-['']">
                      {t.orWithAccount}
                    </p>
                  ) : null}
                  <Form className="grid gap-4" onSubmit={identify} aria-labelledby={`${ids}-title`}>
                    {sources && sources.options.length > 1 ? (
                      <RadioGroup name="source" label={sources.legend} value={sources.value} onValueChange={sources.onChange} orientation="horizontal" className="[&>legend]:text-login-muted">
                        {sources.options.map((o) => (
                          <RadioGroupItem key={o.value} value={o.value} label={o.label} className="text-login-text [&_input]:[accent-color:var(--ob-color-login-accent)]" />
                        ))}
                      </RadioGroup>
                    ) : null}
                    <Label className={labelClass}>
                      {t.identifier}
                      <Input name="username" autoComplete="username" autoFocus spellCheck={false} placeholder={t.identifierPlaceholder} value={identifier} onChange={(e) => setIdentifier(e.target.value)} className={fieldClass} required />
                    </Label>
                    {remember ? (
                      <Label className="flex items-center gap-3 text-sm font-normal text-login-muted">
                        <Checkbox checked={remember.checked} onChange={(e) => remember.onChange(e.target.checked)} className="[accent-color:var(--ob-color-login-accent)]" />
                        {remember.label}
                      </Label>
                    ) : null}
                    <Button type="submit" variant="primary" className={submitClass} disabled={identifier.trim() === "" || lockoutSeconds > 0}>
                      {t.continue}
                    </Button>
                  </Form>
                </>
              ) : (
                <Form className="grid gap-4" onSubmit={submit} aria-labelledby={`${ids}-title`}>
                  <Button variant="ghost" onClick={() => setStage({ at: "identify" })} disabled={busy} aria-label={`${t.changeIdentifier} : ${identifier}`} className={join("justify-self-start -ml-1 px-1 py-1 text-sm text-login-muted [&:hover:not(:disabled)]:text-login-text", ghostHoverClass)}>
                    <Icon glyph="back" className="mr-1" />
                    <span className="font-mono wrap-anywhere">{identifier}</span>
                  </Button>
                  {/* The identifier, for the password manager: it pairs the two fields. */}
                  <input type="text" name="username" autoComplete="username" value={identifier} readOnly hidden />
                  <div className="grid gap-2">
                    <Label htmlFor={`${ids}-password`} className="text-sm font-semibold text-login-text">{t.password}</Label>
                    <div className="relative">
                      <Input
                        id={`${ids}-password`}
                        name="password"
                        type={visible ? "text" : "password"}
                        autoComplete="current-password"
                        autoFocus
                        value={password}
                        onChange={(e) => setPassword(e.target.value)}
                        onKeyUp={onKey}
                        onKeyDown={onKey}
                        aria-describedby={capsLock ? `${ids}-caps` : undefined}
                        className={join(fieldClass, "pr-10")}
                        required
                      />
                      <Button variant="ghost" onClick={() => setVisible((v) => !v)} aria-label={visible ? t.hidePassword : t.showPassword} aria-pressed={visible} className={join("absolute right-1 top-1 px-2 text-login-muted [&:hover:not(:disabled)]:text-login-text", ghostHoverClass)}>
                        <Icon glyph={visible ? "eye-off" : "eye"} />
                      </Button>
                    </div>
                    {capsLock ? (
                      <p id={`${ids}-caps`} className="m-0 flex items-center gap-2 text-sm text-warning">
                        <Icon glyph="alert" />
                        {t.capsLock}
                      </p>
                    ) : null}
                  </div>
                  <Button type="submit" variant="primary" className={submitClass} disabled={busy || lockoutSeconds > 0 || password === ""}>
                    {busy ? t.working : t.submit}
                  </Button>
                </Form>
              )}
              {t.assurance ? (
                <p className="m-0 mt-2 flex items-center gap-3 rounded-login-control bg-login-assurance px-4 py-3 text-xs leading-normal text-login-assurance-text">
                  <span aria-hidden="true" className="flex-none text-login-text"><Shield size={20} /></span>
                  {t.assurance}
                </p>
              ) : null}
            </section>
          )}
        </div>
      </div>
    </div>
  );
}
