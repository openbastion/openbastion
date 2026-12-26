import { FormEvent, KeyboardEvent, ReactNode, useEffect, useId, useState } from "react";
import { Alert, Button, Checkbox, Form, Input, Label, RadioGroup, RadioGroupItem } from "@openbastion/ui";
import { Shield } from "@openbastion/icons";
import { ActivationForm } from "./ActivationForm";
import { authPaths, AuthPost, Challenge, signInWithPasskey } from "./ceremonies";
import { fieldClass, ghostHoverClass, Icon, join, labelClass, linkClass, submitClass } from "./parts";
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
  renderError: (error: unknown, step: "sign-in" | "passkey" | "second-factor" | "activation") => ReactNode;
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
  // The seconds a refusal says to wait: the Gateway's login budget answers 429 with Retry-After
  // (ADR-0014, ADR-0016). The page waits as long and says so (text.login.retryIn); it keeps no
  // count of its own: the server's budget is the only lock, and a reload does not lift it.
  retryAfterOf?: (error: unknown) => number | undefined;
  // Detection of the provider by domain (ADR-0180), the application's: it asks POST /auth/discover
  // and, on "oidc", starts that provider with the identifier as loginHint and resolves true — the
  // browser leaves. false, or a rejection, and the password step follows: the orientation is an
  // indication, never a lock (ADR-0180 §5).
  discover?: (identifier: string) => Promise<boolean>;
  // Whether the Gateway says passkey login is enabled (GET /auth/passkey, ADR-0176).
  passkey?: boolean;
  // An account was activated (ADR-0229): the application goes back to its local accounts, the only
  // ones that have a password here.
  onActivated?: () => void;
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

type Stage = { at: "identify" } | { at: "password"; activated?: boolean } | { at: "activate" } | { at: "second-factor"; challenge: Challenge };

// AuthFlow: the whole sign-in of an application, in one card — the identifier, then the password,
// then the second factor the server asks for (ADR-0165) — under the card's header, which names the
// application (ADR-0168). The page adds no step the server does not know: the identifier is not
// checked alone — only its domain, by the server, when the application asks (ADR-0180) — the
// package remembers nothing, and the password leaves the page with the request, whatever its
// answer.
export function AuthFlow({ portal, text, signIn, challengeOf, post, renderError, onToken, credentials, before, sources, remember, retryAfterOf, discover, passkey, onActivated }: AuthFlowProps) {
  const ids = useId();
  const [stage, setStage] = useState<Stage>({ at: "identify" });
  const [identifier, setIdentifier] = useState(remember?.initialIdentifier ?? "");
  const [password, setPassword] = useState("");
  const [visible, setVisible] = useState(false);
  const [capsLock, setCapsLock] = useState(false);
  const [error, setError] = useState<unknown>();
  const [errorStep, setErrorStep] = useState<"sign-in" | "passkey" | "activation">("sign-in");
  // A refusal shakes the card once, for those who accept motion; cleared when it ends.
  const [shaking, setShaking] = useState(false);
  // The seconds left before the server takes another attempt (its 429's Retry-After), and the
  // wait it said, which a screen reader hears once — not each second.
  const [waiting, setWaiting] = useState(0);
  const [waitSaid, setWaitSaid] = useState(0);
  const [busy, setBusy] = useState(false);
  const t = text.login;

  useEffect(() => {
    if (waiting <= 0) return;
    const timer = setTimeout(() => setWaiting((s) => s - 1), 1000);
    return () => clearTimeout(timer);
  }, [waiting]);

  async function identify(e: FormEvent) {
    e.preventDefault();
    // Any identifier the server may know: a local name, a directory's, an address. The page does
    // not check it alone (no step the server does not know).
    if (identifier.trim() === "" || busy) return;
    setError(undefined);
    if (discover) {
      setBusy(true);
      let handedOff = false;
      try {
        handedOff = await discover(identifier.trim());
      } catch {
        // A discovery that fails leaves the password: nothing is imposed (ADR-0180 §5).
      }
      // Handed off, the page stays busy while the browser goes to the provider.
      if (handedOff) return;
      setBusy(false);
    }
    setStage({ at: "password" });
  }

  function refusedWith(err: unknown) {
    setError(err);
    setShaking(true);
    const wait = retryAfterOf?.(err);
    if (wait && wait > 0) {
      setWaiting(Math.ceil(wait));
      setWaitSaid(Math.ceil(wait));
    }
  }

  async function activate(username: string, code: string, chosen: string) {
    if (busy || waiting > 0) return;
    setIdentifier(username);
    setBusy(true);
    setError(undefined);
    setErrorStep("activation");
    try {
      await post(authPaths.activate, { username, code, password: chosen });
      onActivated?.();
      setStage({ at: "password", activated: true });
    } catch (err) {
      refusedWith(err);
    } finally {
      setBusy(false);
    }
  }

  async function submitPasskey() {
    if (!passkey || busy || waiting > 0) return;
    setError(undefined);
    setErrorStep("passkey");
    setBusy(true);
    try {
      const result = await signInWithPasskey(post, credentials);
      onToken(result.accessToken);
    } catch (err) {
      refusedWith(err);
    } finally {
      setBusy(false);
    }
  }

  async function submit(e: FormEvent) {
    e.preventDefault();
    if (waiting > 0) return;
    const sent = password;
    setPassword("");
    setVisible(false);
    setBusy(true);
    setError(undefined);
    setErrorStep("sign-in");
    try {
      onToken(await signIn(identifier, sent));
    } catch (err) {
      const challenge = challengeOf(err);
      if (challenge) setStage({ at: "second-factor", challenge });
      else {
        refusedWith(err);
      }
    } finally {
      setBusy(false);
    }
  }

  const activation = text.activation;
  const activating = stage.at === "activate" && activation;

  const onKey = (e: KeyboardEvent<HTMLInputElement>) => setCapsLock(e.getModifierState?.("CapsLock") ?? false);

  return (
    <div className="mx-auto w-full max-w-mfa-content-width" data-application={portal}>
      <div
        className={join("rounded-xl border border-login-card-border bg-login-surface shadow-overlay", shaking ? "motion-safe:animate-shake" : undefined)}
        onAnimationEnd={() => setShaking(false)}
      >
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
          {waiting > 0 && t.retryIn ? (
            <div role="status" className="mb-4 flex items-center gap-2 rounded-login-control bg-login-assurance p-3 text-xs text-login-assurance-text">
              <Icon glyph="clock" />
              <span className="sr-only">{t.retryIn.replace("{time}", clock(waitSaid))}</span>
              <span aria-hidden="true">
                {t.retryIn.split("{time}").map((part, i) => (i === 0 ? part : [<strong key={i} className="font-mono tabular-nums">{clock(waiting)}</strong>, part]))}
              </span>
            </div>
          ) : null}
          {stage.at === "second-factor" ? (
            <SecondFactor
              post={post}
              challenge={stage.challenge}
              identifier={identifier}
              credentials={credentials}
              text={text.secondFactor}
              enrollText={text.enroll}
              passkey={passkey}
              renderError={(err) => renderError(err, "second-factor")}
              onToken={onToken}
              onCancel={() => setStage({ at: "password" })}
            />
          ) : (
            <section className="grid gap-4" aria-labelledby={`${ids}-title`}>
              <div className="grid gap-2">
                {t.eyebrow ? <p className="m-0 text-xs font-bold text-login-accent">{t.eyebrow}</p> : null}
                <h1 id={`${ids}-title`} className="m-0 text-xl font-semibold text-login-text">{activating ? activating.title : t.title}</h1>
                {activating || t.subtitle ? <p className="m-0 text-sm leading-normal text-login-muted">{activating ? activating.subtitle : t.subtitle}</p> : null}
              </div>
              {error && !(waiting > 0 && t.retryIn) ? renderError(error, errorStep) : null}
              {stage.at === "password" && stage.activated && activation ? <Alert tone="success" role="status">{activation.done}</Alert> : null}
              {activating ? (
                <ActivationForm text={activating} username={identifier} disabled={busy || waiting > 0} onSubmit={(u, c, p) => void activate(u, c, p)} onCancel={() => { setError(undefined); setStage({ at: "identify" }); }} />
              ) : stage.at === "identify" ? (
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
                    <Button type="submit" variant="primary" className={submitClass} disabled={identifier.trim() === "" || waiting > 0 || busy}>
                      {t.continue}
                    </Button>
                  </Form>
                  {passkey && t.passkey ? (
                    <div className="grid gap-3">
                      <p className="m-0 flex items-center gap-4 whitespace-nowrap text-xs text-login-muted before:h-px before:flex-auto before:bg-login-border before:content-[''] after:h-px after:flex-auto after:bg-login-border after:content-['']">
                        {t.passkeyHint ?? t.passkey}
                      </p>
                      <Button type="button" variant="secondary" className={submitClass} disabled={busy || waiting > 0} onClick={submitPasskey}>
                        <Icon glyph="key" className="mr-2" />
                        {t.passkey}
                      </Button>
                    </div>
                  ) : null}
                  {activation ? (
                    <Button variant="ghost" className={join(linkClass, ghostHoverClass)} disabled={busy} onClick={() => { setError(undefined); setStage({ at: "activate" }); }}>
                      {activation.link}
                    </Button>
                  ) : null}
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
                  <Button type="submit" variant="primary" className={submitClass} disabled={busy || waiting > 0 || password === ""}>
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

// m:ss, for a wait of the login budget (a minute or two at most).
function clock(seconds: number): string {
  return `${Math.floor(seconds / 60)}:${String(seconds % 60).padStart(2, "0")}`;
}
