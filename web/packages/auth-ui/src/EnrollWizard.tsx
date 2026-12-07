import { FormEvent, ReactNode, useId, useState } from "react";
import { Button, Form, Input, Label } from "@openbastion/ui";
import { addBackupKey, AuthPost, Challenge, enrollKey, enrollTotp, KeyKind, submitCode, TotpEnrollment } from "./ceremonies";
import { CodeForm, CodeFormText } from "./CodeForm";
import { ghostHoverClass, Heading, hintClass, Icon, join, labelClass, StepMark, submitClass } from "./parts";
import { EnrollText } from "./text";
import { Credentials } from "./webauthn";

export type EnrollWizardProps = {
  // "enroll": the account has no factor yet (enrollment_required, ADR-0062, ADR-0065).
  // "backup": the account has a key and adds one more (ADR-0066).
  mode: "enroll" | "backup";
  post: AuthPost;
  challenge: Challenge;
  text: EnrollText;
  codeText: CodeFormText;
  identifier?: ReactNode;
  renderError: (error: unknown) => ReactNode;
  onToken: (accessToken: string) => void;
  onCancel: () => void;
  cancelLabel: string;
  credentials?: Credentials;
  // ADR-0176: the server offers the passkey login. With text.kindLegend and its two kinds, the key
  // step asks which kind to create; without, a security key, as before.
  passkey?: boolean;
};

// The enrollment, in two steps with their progress: (1) the code an administrator gave, and the
// factor to enroll when the challenge offers both — a security key first, the factor that resists
// phishing; (2) the ceremony: the browser creates the key, or the server gives the authenticator
// application's secret once and a first code activates it. The administrator's code is held only
// until it is sent; the secret leaves the page with the login.
export function EnrollWizard({ mode, post, challenge, text, codeText, identifier, renderError, onToken, onCancel, cancelLabel, credentials, passkey }: EnrollWizardProps) {
  const ids = useId();
  const offersKey = challenge.factors.includes("webauthn");
  const offersApp = mode === "enroll" && challenge.factors.includes("totp");
  const [step, setStep] = useState<1 | 2>(1);
  const [factor, setFactor] = useState<"webauthn" | "totp">(offersKey ? "webauthn" : "totp");
  const [enrollmentCode, setEnrollmentCode] = useState("");
  const [keyName, setKeyName] = useState("");
  // A security key unless the holder chooses a passkey: the passkey asks more of the
  // authenticator (a resident credential, a PIN or biometrics), and not every key can.
  const [kind, setKind] = useState<KeyKind>("security-key");
  const asksKind = !!passkey && !!text.kindLegend && !!text.kindSecurityKey && !!text.kindPasskey;
  const [secret, setSecret] = useState<TotpEnrollment | null>(null);
  const [error, setError] = useState<unknown>();
  const [busy, setBusy] = useState(false);

  async function run(work: () => Promise<void>) {
    setBusy(true);
    setError(undefined);
    try {
      await work();
    } catch (err) {
      setError(err);
    } finally {
      setBusy(false);
    }
  }

  // The administrator's code is sent once: it leaves the form with the request, whatever the answer.
  function takeCode() {
    const sent = enrollmentCode;
    setEnrollmentCode("");
    return sent;
  }

  function next(e: FormEvent) {
    e.preventDefault();
    if (enrollmentCode.trim() === "") return;
    setError(undefined);
    setStep(2);
  }

  const ceremony = () =>
    run(async () => {
      const code = takeCode();
      const chosen = asksKind ? kind : undefined;
      if (mode === "backup") return onToken((await addBackupKey(post, challenge, code, credentials, keyName, chosen)).accessToken);
      if (factor === "webauthn") return onToken((await enrollKey(post, challenge, code, credentials, keyName, chosen)).accessToken);
      setSecret(await enrollTotp(post, challenge, code));
    });

  const title = mode === "backup" ? text.addKeyTitle : text.enrollTitle;
  const description = mode === "backup" ? text.addKeyHint : offersKey && !offersApp ? text.enrollKeyOnly : text.enrollFactor;
  const total = 2;
  const stepNames = [text.stepCode, text.stepFactor];

  return (
    <section className="grid w-full" aria-label={mode === "backup" ? text.addKeyAria : text.enrollAria} aria-busy={busy}>
      <Button variant="ghost" onClick={step === 2 && !secret ? () => setStep(1) : onCancel} disabled={busy} className={join("justify-self-start -ml-1 mb-6 min-h-mfa-back-height px-1 py-1 text-sm font-medium text-login-accent [&:hover:not(:disabled)]:text-login-accent", ghostHoverClass)}>
        <Icon glyph="back" className="mr-1" />
        {step === 2 && !secret ? text.previous : cancelLabel}
      </Button>
      <StepMark />
      <Heading title={title} description={description} />
      {identifier}
      <div className="mb-6 grid gap-2">
        <p className="m-0 font-mono text-xs font-medium text-login-muted">{text.progress(step, total)}</p>
        <ol className="m-0 grid grid-cols-2 gap-2 p-0" aria-label={text.progress(step, total)}>
          {stepNames.map((name, i) => (
            <li key={name} className="grid list-none gap-1" aria-current={i + 1 === step ? "step" : undefined}>
              <span aria-hidden="true" className={join("h-1 rounded-pill", i + 1 <= step ? "bg-login-accent" : "bg-login-border")} />
              <span className={join("text-xs", i + 1 === step ? "font-semibold text-login-text" : "text-login-muted")}>{name}</span>
            </li>
          ))}
        </ol>
      </div>

      {step === 1 && (
        <Form className="grid gap-4" onSubmit={next} aria-label={text.stepCode}>
          <Label className={labelClass}>
            {text.enrollmentCode}
            <Input name="enrollmentCode" autoComplete="off" spellCheck={false} value={enrollmentCode} onChange={(e) => setEnrollmentCode(e.target.value)} aria-describedby={`${ids}-code-hint`} required />
          </Label>
          <p id={`${ids}-code-hint`} className="m-0 -mt-2 text-sm text-login-muted">{text.enrollmentCodeHint}</p>
          {offersKey && offersApp && (
            <fieldset className="m-0 grid gap-2 border-0 p-0">
              <legend className="mb-2 p-0 text-sm font-semibold text-login-text">{text.factorLegend}</legend>
              {(
                [
                  ["webauthn", text.factorKey, text.factorKeyHint, "key"],
                  ["totp", text.factorApp, text.factorAppHint, "phone"],
                ] as const
              ).map(([value, label, hint, glyph]) => (
                <label
                  key={value}
                  className={join(
                    "flex cursor-pointer items-start gap-3 rounded-login-control border bg-login-surface p-3 text-login-text",
                    factor === value ? "border-2 border-login-accent" : "border-login-border",
                  )}
                >
                  <input type="radio" name={`${ids}-factor`} value={value} checked={factor === value} onChange={() => setFactor(value)} className="mt-1" />
                  <Icon glyph={glyph} className="mt-1 text-login-accent" />
                  <span className="grid gap-1">
                    <span className="text-md font-semibold">{label}</span>
                    <span className="text-sm text-login-muted">{hint}</span>
                  </span>
                </label>
              ))}
            </fieldset>
          )}
          <Button type="submit" variant="primary" className={submitClass} disabled={busy || enrollmentCode.trim() === ""}>
            {text.next}
          </Button>
        </Form>
      )}

      {step === 2 && !secret && (
        <div className="grid gap-4">
          {mode === "backup" || factor === "webauthn" ? (
            <>
              {asksKind ? (
                <fieldset className="m-0 grid gap-2 border-0 p-0">
                  <legend className="mb-2 p-0 text-sm font-semibold text-login-text">{text.kindLegend}</legend>
                  {(
                    [
                      ["security-key", text.kindSecurityKey, text.kindSecurityKeyHint, "key"],
                      ["passkey", text.kindPasskey, text.kindPasskeyHint, "fingerprint"],
                    ] as const
                  ).map(([value, label, hint, glyph]) => (
                    <label
                      key={value}
                      className={join(
                        "flex cursor-pointer items-start gap-3 rounded-login-control border bg-login-surface p-3 text-login-text",
                        kind === value ? "border-2 border-login-accent" : "border-login-border",
                      )}
                    >
                      <input type="radio" name={`${ids}-kind`} value={value} checked={kind === value} onChange={() => setKind(value)} disabled={busy} className="mt-1" />
                      <Icon glyph={glyph} className="mt-1 text-login-accent" />
                      <span className="grid gap-1">
                        <span className="text-md font-semibold">{label}</span>
                        {hint ? <span className="text-sm text-login-muted">{hint}</span> : null}
                      </span>
                    </label>
                  ))}
                </fieldset>
              ) : null}
              {text.keyName && text.keyNameHint ? (
                <>
                  <Label className={labelClass}>
                    {text.keyName}
                    <Input name="keyName" autoComplete="off" maxLength={64} value={keyName} onChange={(e) => setKeyName(e.target.value)} aria-describedby={`${ids}-name-hint`} />
                  </Label>
                  <p id={`${ids}-name-hint`} className="m-0 -mt-2 text-sm text-login-muted">{text.keyNameHint}</p>
                </>
              ) : null}
              <p className={hintClass}>{text.keyCeremonyHint}</p>
              <Button variant="primary" className={submitClass} onClick={ceremony} disabled={busy}>
                {mode === "backup" ? text.signThenAdd : text.enrollKey}
              </Button>
            </>
          ) : (
            <Button variant="primary" className={submitClass} onClick={ceremony} disabled={busy}>
              {text.receiveSecret}
            </Button>
          )}
        </div>
      )}

      {step === 2 && secret && (
        <>
          <p className="m-0 mb-4 text-md leading-normal text-login-muted">{text.secretHint}</p>
          <dl className="m-0 mb-6 grid grid-cols-[auto_1fr] gap-x-4 gap-y-2 rounded-login-control border border-login-border bg-login-surface p-4 text-sm text-login-text">
            <dt className="font-semibold">{text.secret}</dt>
            <dd className="m-0"><code className="font-mono wrap-anywhere select-all">{secret.secret}</code></dd>
            <dt className="font-semibold">{text.uri}</dt>
            <dd className="m-0"><code className="font-mono wrap-anywhere select-all">{secret.otpauthUri}</code></dd>
          </dl>
          <CodeForm
            text={codeText}
            busy={busy}
            onCode={(code) =>
              run(async () => {
                const r = await submitCode(post, challenge, code);
                setSecret(null); // the secret leaves the page with the login
                onToken(r.accessToken);
              })
            }
          />
        </>
      )}
      {error ? <div className="mt-4">{renderError(error)}</div> : null}
    </section>
  );
}
