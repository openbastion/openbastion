import { FormEvent, ReactNode, useId, useState } from "react";
import { Button, Form, Input, Label } from "@openbastion/ui";
import { addBackupKey, AuthPost, Challenge, confirmKeyEnrollment, enrollKey, enrollTotp, KeyKind, startKeyEnrollment, submitCode, TotpEnrollment } from "./ceremonies";
import { CodeForm, CodeFormText } from "./CodeForm";
import { ghostHoverClass, Heading, hintClass, Icon, join, labelClass, StepMark, submitClass } from "./parts";
import { EnrollText } from "./text";
import { Credentials, register, WebAuthnError } from "./webauthn";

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
  // ADR-0176: the server offers passkey login; the holder may choose the kind of new key.
  passkey?: boolean;
};

function supportsWebAuthnCreation(credentials?: Credentials): boolean {
  if (credentials) return typeof credentials.create === "function";
  if (typeof window === "undefined" || typeof navigator === "undefined") return false;
  return window.isSecureContext !== false && "PublicKeyCredential" in window && typeof navigator.credentials?.create === "function";
}

// The first-key WebAuthn path has four explicit states (ADR-0200). The server challenge starts
// only when the user begins registration, so reading the preparation screen and naming the key
// consume as little of its five-minute lifetime as possible. The credential remains in memory.
export function EnrollWizard({ mode, post, challenge, text, codeText, identifier, renderError, onToken, onCancel, cancelLabel, credentials, passkey }: EnrollWizardProps) {
  const ids = useId();
  const offersKey = challenge.factors.includes("webauthn");
  const offersApp = mode === "enroll" && challenge.factors.includes("totp");
  const [step, setStep] = useState<1 | 2 | 3 | 4>(1);
  const [factor, setFactor] = useState<"webauthn" | "totp">(offersKey ? "webauthn" : "totp");
  const [enrollmentCode, setEnrollmentCode] = useState("");
  const [keyName, setKeyName] = useState("");
  const [kind, setKind] = useState<KeyKind>("security-key");
  const asksKind = !!passkey && !!text.kindLegend && !!text.kindSecurityKey && !!text.kindPasskey;
  const [secret, setSecret] = useState<TotpEnrollment | null>(null);
  const [webauthnOptions, setWebauthnOptions] = useState<unknown>();
  const [createdCredential, setCreatedCredential] = useState<Record<string, unknown> | null>(null);
  const [completedToken, setCompletedToken] = useState<string>();
  const [error, setError] = useState<unknown>();
  const [busy, setBusy] = useState(false);

  const fourStep = mode === "enroll" && factor === "webauthn";
  const supported = supportsWebAuthnCreation(credentials);
  const total = fourStep ? 4 : 2;
  const stepNames = fourStep
    ? [text.stepPrepare, text.stepRegister, text.stepName, text.stepConfirm]
    : [text.stepCode, text.stepFactor];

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

  function takeCode() {
    const sent = enrollmentCode;
    setEnrollmentCode("");
    return sent;
  }

  function next(e: FormEvent) {
    e.preventDefault();
    if (enrollmentCode.trim() === "") return;
    if (fourStep && !supported) {
      setError(new WebAuthnError("no-options"));
      return;
    }
    setError(undefined);
    setStep(2);
  }

  const registerKey = () => run(async () => {
    if (!supported) throw new WebAuthnError("no-options");
    let options = webauthnOptions;
    if (!options) {
      options = await startKeyEnrollment(post, challenge, takeCode(), asksKind ? kind : undefined);
      setWebauthnOptions(options);
    }
    // If the holder cancels the browser prompt, keep the same server options so retrying does not
    // consume another enrollment code or create a competing challenge.
    const credential = await register(options, credentials);
    setCreatedCredential(credential);
    setStep(3);
  });

  const confirmKey = () => run(async () => {
    if (!createdCredential) throw new WebAuthnError("no-options");
    const result = await confirmKeyEnrollment(post, challenge, createdCredential, keyName);
    setCompletedToken(result.accessToken);
  });

  const restart = () => {
    setWebauthnOptions(undefined);
    setCreatedCredential(null);
    setCompletedToken(undefined);
    setKeyName("");
    setEnrollmentCode("");
    setError(undefined);
    setStep(1);
  };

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
  const back = step === 1
    ? onCancel
    : step === 2 && webauthnOptions
      ? onCancel
      : () => setStep(step === 4 ? 3 : step === 3 ? 2 : 1);

  return (
    <section className="grid w-full" aria-label={mode === "backup" ? text.addKeyAria : text.enrollAria} aria-busy={busy}>
      {!completedToken ? (
        <Button variant="ghost" onClick={back} disabled={busy} className={join("justify-self-start -ml-1 mb-6 min-h-mfa-back-height px-1 py-1 text-sm font-medium text-login-accent [&:hover:not(:disabled)]:text-login-accent", ghostHoverClass)}>
          <Icon glyph="back" className="mr-1" />
          {step === 1 ? cancelLabel : step === 2 && webauthnOptions ? cancelLabel : text.previous}
        </Button>
      ) : null}
      <StepMark />
      <Heading title={title} description={description} />
      {identifier}
      <div className="mb-6 grid gap-2">
        <p className="m-0 font-mono text-xs font-medium text-login-muted">{text.progress(completedToken ? 4 : step, total)}</p>
        <ol className={join("m-0 grid gap-2 p-0", fourStep ? "grid-cols-4" : "grid-cols-2") } aria-label={text.progress(completedToken ? 4 : step, total)}>
          {stepNames.map((name, i) => (
            <li key={name} className="grid list-none gap-1" aria-current={i + 1 === (completedToken ? 4 : step) ? "step" : undefined}>
              <span aria-hidden="true" className={join("h-1 rounded-pill", i + 1 <= (completedToken ? 4 : step) ? "bg-login-accent" : "bg-login-border")} />
              <span className={join("text-xs", i + 1 === (completedToken ? 4 : step) ? "font-semibold text-login-text" : "text-login-muted")}>{name}</span>
            </li>
          ))}
        </ol>
      </div>

      {step === 1 && (
        <Form className="grid gap-4" onSubmit={next} aria-label={fourStep ? text.stepPrepare : text.stepCode}>
          {fourStep ? <p className="m-0 text-sm leading-normal text-login-muted">{text.prepareHint}</p> : null}
          {offersKey && offersApp && (
            <fieldset className="m-0 grid gap-2 border-0 p-0">
              <legend className="mb-2 p-0 text-sm font-semibold text-login-text">{text.factorLegend}</legend>
              {(
                [
                  ["webauthn", text.factorKey, text.factorKeyHint, "key"],
                  ["totp", text.factorApp, text.factorAppHint, "phone"],
                ] as const
              ).map(([value, label, hint, glyph]) => (
                <label key={value} className={join("flex cursor-pointer items-start gap-3 rounded-login-control border bg-login-surface p-3 text-login-text", factor === value ? "border-2 border-login-accent" : "border-login-border")}>
                  <input type="radio" name={`${ids}-factor`} value={value} checked={factor === value} onChange={() => { setFactor(value); setError(undefined); }} className="mt-1" />
                  <Icon glyph={glyph} className="mt-1 text-login-accent" />
                  <span className="grid gap-1"><span className="text-md font-semibold">{label}</span><span className="text-sm text-login-muted">{hint}</span></span>
                </label>
              ))}
            </fieldset>
          )}
          <Label className={labelClass}>
            {text.enrollmentCode}
            <Input name="enrollmentCode" autoComplete="off" spellCheck={false} value={enrollmentCode} onChange={(e) => setEnrollmentCode(e.target.value)} aria-describedby={`${ids}-code-hint`} required />
          </Label>
          <p id={`${ids}-code-hint`} className="m-0 -mt-2 text-sm text-login-muted">{text.enrollmentCodeHint}</p>
          {fourStep && !supported ? <p role="alert" className="m-0 text-sm text-login-danger">{text.browserUnsupported}</p> : null}
          <Button type="submit" variant="primary" className={submitClass} disabled={busy || enrollmentCode.trim() === "" || (fourStep && !supported)}>{text.next}</Button>
        </Form>
      )}

      {fourStep && step === 2 ? (
        <div className="grid gap-4">
          {asksKind && !createdCredential ? (
            <fieldset className="m-0 grid gap-2 border-0 p-0">
              <legend className="mb-2 p-0 text-sm font-semibold text-login-text">{text.kindLegend}</legend>
              {([["security-key", text.kindSecurityKey, text.kindSecurityKeyHint], ["passkey", text.kindPasskey, text.kindPasskeyHint]] as const).map(([value, label, hint]) => (
                <label key={value} className={join("flex cursor-pointer items-start gap-3 rounded-login-control border bg-login-surface p-3 text-login-text", kind === value ? "border-2 border-login-accent" : "border-login-border")}>
                  <input type="radio" name={`${ids}-kind`} value={value} checked={kind === value} onChange={() => setKind(value)} disabled={busy || !!webauthnOptions} className="mt-1" />
                  <Icon glyph="key" className="mt-1 text-login-accent" />
                  <span className="grid gap-1"><span className="text-md font-semibold">{label}</span>{hint ? <span className="text-sm text-login-muted">{hint}</span> : null}</span>
                </label>
              ))}
            </fieldset>
          ) : null}
          {createdCredential ? (
            <p className={hintClass}>{text.keyCreatedHint}</p>
          ) : (
            <>
              <p className={hintClass}>{text.registerHint}</p>
              <p className="m-0 text-sm text-login-muted">{text.keyCeremonyHint}</p>
            </>
          )}
          <Button variant="primary" className={submitClass} onClick={createdCredential ? () => setStep(3) : registerKey} disabled={busy || !supported}>{createdCredential ? text.next : webauthnOptions ? text.retryRegistration : text.registerKey}</Button>
        </div>
      ) : null}

      {fourStep && step === 3 && createdCredential ? (
        <div className="grid gap-4">
          <p className="m-0 text-sm leading-normal text-login-muted">{text.nameHint}</p>
          <Label className={labelClass}>
            {text.keyName}
            <Input name="keyName" autoComplete="off" maxLength={64} value={keyName} onChange={(e) => setKeyName(e.target.value)} aria-describedby={`${ids}-name-hint`} />
          </Label>
          <p id={`${ids}-name-hint`} className="m-0 -mt-2 text-sm text-login-muted">{text.keyNameHint}</p>
          <Button variant="primary" className={submitClass} onClick={() => { setError(undefined); setStep(4); }}>{text.next}</Button>
        </div>
      ) : null}

      {fourStep && step === 4 && !completedToken ? (
        <div className="grid gap-4">
          <p className="m-0 text-sm leading-normal text-login-muted">{text.confirmHint}</p>
          <dl className="m-0 grid grid-cols-[auto_1fr] gap-x-4 gap-y-2 rounded-login-control border border-login-border bg-login-surface p-4 text-sm text-login-text">
            <dt className="font-semibold">{text.keyName}</dt>
            <dd className="m-0">{keyName.trim() || text.defaultKeyName}</dd>
            <dt className="font-semibold">{text.factorLegend}</dt>
            <dd className="m-0">{kind === "passkey" && asksKind ? text.kindPasskey : asksKind ? text.kindSecurityKey : text.factorKey}</dd>
          </dl>
          <Button variant="primary" className={submitClass} onClick={confirmKey} disabled={busy}>{text.confirmEnrollment}</Button>
          {error && createdCredential ? <Button variant="secondary" onClick={restart} disabled={busy}>{text.restartEnrollment}</Button> : null}
        </div>
      ) : null}

      {fourStep && completedToken ? (
        <div className="grid gap-4" role="status">
          <h3 className="m-0 text-lg font-semibold text-login-text">{text.registeredTitle}</h3>
          <p className="m-0 text-sm leading-normal text-login-muted">{text.registeredDescription}</p>
          <p className="m-0 rounded-login-control border border-login-border bg-login-surface p-4 text-sm text-login-text">{keyName.trim() || text.defaultKeyName}</p>
          <p className="m-0 text-sm leading-normal text-login-muted">{text.backupKeyHint}</p>
          <Button variant="primary" className={submitClass} onClick={() => onToken(completedToken)}>{text.continueAfterEnrollment}</Button>
        </div>
      ) : null}

      {step === 2 && !fourStep && !secret && (
        <div className="grid gap-4">
          {mode === "backup" || factor === "webauthn" ? (
            <>
              {asksKind ? (
                <fieldset className="m-0 grid gap-2 border-0 p-0">
                  <legend className="mb-2 p-0 text-sm font-semibold text-login-text">{text.kindLegend}</legend>
                  {([["security-key", text.kindSecurityKey, text.kindSecurityKeyHint], ["passkey", text.kindPasskey, text.kindPasskeyHint]] as const).map(([value, label, hint]) => (
                    <label key={value} className={join("flex cursor-pointer items-start gap-3 rounded-login-control border bg-login-surface p-3 text-login-text", kind === value ? "border-2 border-login-accent" : "border-login-border")}>
                      <input type="radio" name={`${ids}-kind`} value={value} checked={kind === value} onChange={() => setKind(value)} disabled={busy} className="mt-1" />
                      <Icon glyph="key" className="mt-1 text-login-accent" />
                      <span className="grid gap-1"><span className="text-md font-semibold">{label}</span>{hint ? <span className="text-sm text-login-muted">{hint}</span> : null}</span>
                    </label>
                  ))}
                </fieldset>
              ) : null}
              {text.keyName && text.keyNameHint ? (
                <>
                  <Label className={labelClass}>{text.keyName}<Input name="keyName" autoComplete="off" maxLength={64} value={keyName} onChange={(e) => setKeyName(e.target.value)} aria-describedby={`${ids}-name-hint`} /></Label>
                  <p id={`${ids}-name-hint`} className="m-0 -mt-2 text-sm text-login-muted">{text.keyNameHint}</p>
                </>
              ) : null}
              <p className={hintClass}>{text.keyCeremonyHint}</p>
              <Button variant="primary" className={submitClass} onClick={ceremony} disabled={busy}>{mode === "backup" ? text.signThenAdd : text.enrollKey}</Button>
            </>
          ) : <Button variant="primary" className={submitClass} onClick={ceremony} disabled={busy}>{text.receiveSecret}</Button>}
        </div>
      )}

      {step === 2 && secret && (
        <>
          <p className="m-0 mb-4 text-md leading-normal text-login-muted">{text.secretHint}</p>
          <dl className="m-0 mb-6 grid grid-cols-[auto_1fr] gap-x-4 gap-y-2 rounded-login-control border border-login-border bg-login-surface p-4 text-sm text-login-text">
            <dt className="font-semibold">{text.secret}</dt><dd className="m-0"><code className="font-mono wrap-anywhere select-all">{secret.secret}</code></dd>
            <dt className="font-semibold">{text.uri}</dt><dd className="m-0"><code className="font-mono wrap-anywhere select-all">{secret.otpauthUri}</code></dd>
          </dl>
          <CodeForm text={codeText} busy={busy} onCode={(code) => run(async () => { const result = await submitCode(post, challenge, code); setSecret(null); onToken(result.accessToken); })} />
        </>
      )}
      {error ? <div className="mt-4">{renderError(error)}</div> : null}
    </section>
  );
}
