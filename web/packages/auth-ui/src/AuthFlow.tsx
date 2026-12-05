import { FormEvent, KeyboardEvent, ReactNode, useId, useState } from "react";
import { Button, Form, Input, Label } from "@openbastion/ui";
import { Shield } from "@openbastion/icons";
import { AuthPost, Challenge } from "./ceremonies";
import { Icon, join, labelClass, submitClass } from "./parts";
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
  // Anything the application offers before the account's form (a federated provider, ADR-0035).
  before?: ReactNode;
};

type Stage = { at: "identify" } | { at: "password" } | { at: "second-factor"; challenge: Challenge };

// AuthFlow: the whole sign-in of a portal, in one card — the identifier, then the password, then
// the second factor the server asks for (ADR-0165). The page adds no step the server does not
// know: the identifier is not checked alone, nothing is remembered, and the password leaves the
// page with the request, whatever its answer.
export function AuthFlow({ portal, text, signIn, challengeOf, post, renderError, onToken, credentials, before }: AuthFlowProps) {
  const ids = useId();
  const [stage, setStage] = useState<Stage>({ at: "identify" });
  const [identifier, setIdentifier] = useState("");
  const [password, setPassword] = useState("");
  const [visible, setVisible] = useState(false);
  const [capsLock, setCapsLock] = useState(false);
  const [error, setError] = useState<unknown>();
  const [busy, setBusy] = useState(false);
  const admin = portal === "admin-ui";
  const t = text.login;

  function identify(e: FormEvent) {
    e.preventDefault();
    if (identifier.trim() === "") return;
    setError(undefined);
    setStage({ at: "password" });
  }

  async function submit(e: FormEvent) {
    e.preventDefault();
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
      else setError(err);
    } finally {
      setBusy(false);
    }
  }

  const onKey = (e: KeyboardEvent<HTMLInputElement>) => setCapsLock(e.getModifierState?.("CapsLock") ?? false);

  return (
    <div className="mx-auto w-full max-w-mfa-content-width">
      <div className={join("rounded-xl border bg-login-surface shadow-overlay", admin ? "border-warning" : "border-login-border")}>
        <header className={join("flex items-center gap-3 rounded-t-xl border-b px-6 py-4", admin ? "border-warning bg-warning-subtle" : "border-login-border bg-login-canvas")}>
          <span aria-hidden="true" className={join("grid size-8 place-items-center rounded-lg border", admin ? "border-warning text-warning" : "border-login-accent text-login-accent")}>
            <Shield size={16} />
          </span>
          <div className="grid gap-1">
            <p className="m-0 flex items-center gap-2">
              <strong className="text-md font-semibold text-login-text">{text.shell.brand}</strong>
              <span className={join("rounded-sm border px-1 font-mono text-xs uppercase", admin ? "border-warning text-warning" : "border-login-accent text-login-accent")}>{text.shell.badge}</span>
            </p>
            <p className="m-0 text-xs text-login-muted">{text.shell.subtitle}</p>
          </div>
        </header>

        <div className="p-6">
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
              <h1 id={`${ids}-title`} className="m-0 text-xl font-semibold text-login-text">{t.title}</h1>
              {error ? renderError(error, "sign-in") : null}
              {stage.at === "identify" ? (
                <>
                  {before}
                  <Form className="grid gap-4" onSubmit={identify} aria-labelledby={`${ids}-title`}>
                    <Label className={labelClass}>
                      {t.identifier}
                      <Input name="username" autoComplete="username" autoFocus spellCheck={false} placeholder={t.identifierPlaceholder} value={identifier} onChange={(e) => setIdentifier(e.target.value)} required />
                    </Label>
                    <Button type="submit" variant="primary" className={submitClass} disabled={identifier.trim() === ""}>
                      {t.continue}
                    </Button>
                  </Form>
                </>
              ) : (
                <Form className="grid gap-4" onSubmit={submit} aria-labelledby={`${ids}-title`}>
                  <Button variant="ghost" onClick={() => setStage({ at: "identify" })} disabled={busy} aria-label={`${t.changeIdentifier} : ${identifier}`} className="justify-self-start -ml-1 px-1 py-1 text-sm text-login-muted">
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
                        className="w-full pr-10"
                        required
                      />
                      <Button variant="ghost" onClick={() => setVisible((v) => !v)} aria-label={visible ? t.hidePassword : t.showPassword} aria-pressed={visible} className="absolute right-1 top-1 px-2 text-login-muted">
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
                  <Button type="submit" variant="primary" className={submitClass} disabled={busy || password === ""}>
                    {busy ? t.working : t.submit}
                  </Button>
                </Form>
              )}
            </section>
          )}
        </div>
      </div>
    </div>
  );
}
