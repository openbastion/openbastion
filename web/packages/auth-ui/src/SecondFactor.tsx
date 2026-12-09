import { FormEvent, KeyboardEvent, ReactNode, useId, useRef, useState } from "react";
import { Button, Checkbox, Form, Input, Label } from "@openbastion/ui";
import { AuthPost, Challenge, pollPushApproval, signWithKey, startPushApproval, submitCode, submitRecoveryCode } from "./ceremonies";
import { CodeForm } from "./CodeForm";
import { EnrollWizard } from "./EnrollWizard";
import { fieldClass, ghostHoverClass, Heading, hintClass, Icon, join, linkClass, StepMark, submitClass } from "./parts";
import { EnrollText, SecondFactorText } from "./text";
import { Credentials } from "./webauthn";

export type SecondFactorProps = {
  post: AuthPost;
  challenge: Challenge;
  text: SecondFactorText;
  enrollText: EnrollText;
  // How the application says a refusal (role alert): the API's, the browser's or the package's.
  renderError: (error: unknown) => ReactNode;
  onToken: (accessToken: string) => void;
  onCancel: () => void;
  identifier?: string;
  credentials?: Credentials;
  className?: string;
  // ADR-0176: the server offers the passkey login, so the enrollment may ask for a passkey.
  passkey?: boolean;
};

type Method = "webauthn" | "totp" | "push";

// SecondFactor: the second step of a login whose password was right (ADR-0062, ADR-0065,
// ADR-0066). The factors are the challenge's, never the page's choice: a strict role sees its key
// only. With both, two tabs, the key first — the factor that resists phishing. An account not yet
// enrolled, or one adding a backup key, goes through the enrollment wizard.
export function SecondFactor({ post, challenge, text, enrollText, renderError, onToken, onCancel, identifier, credentials, className, passkey }: SecondFactorProps) {
  const ids = useId();
  const key = challenge.factors.includes("webauthn");
  const totp = challenge.factors.includes("totp");
  const push = challenge.factors.includes("push");
  const [method, setMethod] = useState<Method>(key ? "webauthn" : push ? "push" : "totp");
  const [adding, setAdding] = useState(false);
  const [recovering, setRecovering] = useState(false);
  const [recoveryCode, setRecoveryCode] = useState("");
  const [trustDevice, setTrustDevice] = useState(false);
  const [trustedDeviceName, setTrustedDeviceName] = useState(text.trustedDeviceNameDefault);
  const [pushNumber, setPushNumber] = useState<string>();
  const canTrustDevice = challenge.kind === "required" && typeof challenge.trustDeviceDays === "number";
  const recovery = challenge.kind === "required" && challenge.factors.includes("recovery");
  const [error, setError] = useState<unknown>();
  const [busy, setBusy] = useState(false);
  const tabs = useRef<(HTMLButtonElement | null)[]>([]);

  const account = identifier ? (
    <p className="m-0 mb-6 md:mb-mfa-account-code-gap flex min-h-mfa-account-height items-center rounded-login-control border border-login-border bg-login-surface px-4 py-3 text-md text-login-text">
      <span className="sr-only">{text.account} : </span>
      <strong className="font-medium wrap-anywhere">{identifier}</strong>
    </p>
  ) : null;

  if (challenge.kind === "enrollment_required" || adding) {
    return (
      <div className={join("grid w-full", className)}>
        <EnrollWizard
          mode={adding ? "backup" : "enroll"}
          post={post}
          challenge={challenge}
          text={enrollText}
          codeText={text}
          identifier={account}
          renderError={renderError}
          onToken={onToken}
          onCancel={adding ? () => setAdding(false) : onCancel}
          cancelLabel={text.back}
          credentials={credentials}
          passkey={passkey}
        />
      </div>
    );
  }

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

  const withKey = () => run(async () => onToken((await signWithKey(post, challenge, credentials, trustDevice, trustedDeviceName)).accessToken));
  const withCode = (code: string) => run(async () => onToken((await submitCode(post, challenge, code, trustDevice, trustedDeviceName)).accessToken));
  const withPush = () => run(async () => {
    const started = await startPushApproval(post, challenge);
    setPushNumber(started.number);
    const deadline = Date.now() + started.expiresIn * 1000;
    while (Date.now() < deadline) {
      await new Promise((resolve) => setTimeout(resolve, 1100));
      const approved = await pollPushApproval(post, challenge);
      if (approved) {
        onToken(approved.accessToken);
        return;
      }
    }
    setPushNumber(undefined);
    throw new Error(text.pushExpired);
  });

  // The recovery code leaves the form as soon as it is sent, right or wrong: the server consumes it
  // only when it is right, and a code typed twice is not worth keeping on the screen.
  function withRecovery(e: FormEvent) {
    e.preventDefault();
    const sent = recoveryCode;
    setRecoveryCode("");
    run(async () => onToken((await submitRecoveryCode(post, challenge, sent)).accessToken));
  }

  const methods: Method[] = [...(key ? (["webauthn"] as const) : []), ...(push ? (["push"] as const) : []), ...(totp ? (["totp"] as const) : [])];
  // Arrow keys move between tabs (WAI-ARIA tabs pattern).
  function onTabKey(e: KeyboardEvent, index: number) {
    if (e.key !== "ArrowRight" && e.key !== "ArrowLeft") return;
    e.preventDefault();
    const next = (index + (e.key === "ArrowRight" ? 1 : methods.length - 1)) % methods.length;
    setMethod(methods[next]);
    tabs.current[next]?.focus();
  }

  const keyPanel = (
    <div className="grid gap-4 rounded-login-control border border-login-border bg-login-surface p-5 text-center">
      <Icon glyph="key" className="mx-auto size-6 text-login-accent" />
      <p className={hintClass}>{text.keyHint}</p>
      <Button variant="primary" className={submitClass} onClick={withKey} disabled={busy}>
        {text.useKey}
      </Button>
    </div>
  );
  const codePanel = <CodeForm text={text} busy={busy} onCode={withCode} />;
  const pushPanel = (
    <div className="grid gap-4 rounded-login-control border border-login-border bg-login-surface p-5 text-center">
      <Icon glyph="phone" className="mx-auto size-6 text-login-accent" />
      <p className={hintClass}>{text.pushHint}</p>
      {pushNumber ? <p className="m-0 font-mono text-4xl font-semibold tracking-[0.3em] text-login-text" aria-label={text.pushWaiting}>{pushNumber}</p> : null}
      <Button variant="primary" className={submitClass} onClick={withPush} disabled={busy}>
        {pushNumber ? text.pushWaiting : text.pushStart}
      </Button>
    </div>
  );

  return (
    <section className={join("grid w-full", className)} aria-label={text.aria} aria-busy={busy}>
      <Button variant="ghost" onClick={onCancel} disabled={busy} className={join("justify-self-start -ml-1 mb-6 md:mb-mfa-back-gap min-h-mfa-back-height px-1 py-1 text-sm font-medium text-login-accent [&:hover:not(:disabled)]:text-login-accent", ghostHoverClass)}>
        <Icon glyph="back" className="mr-1" />
        {text.back}
      </Button>
      <StepMark />
      <Heading title={text.title} description={key && !totp ? text.keyOnly : text.description} />
      {account}
      {canTrustDevice && !recovering ? (
        <div className="mb-4 grid gap-2 rounded-login-control border border-login-border bg-login-surface p-3">
          <Label className="flex cursor-pointer items-center gap-2 text-sm font-medium text-login-text">
            <Checkbox checked={trustDevice} onChange={(e) => setTrustDevice(e.currentTarget.checked)} disabled={busy} />
            {text.trustDevice(challenge.trustDeviceDays!)}
          </Label>
          {trustDevice ? (
            <div className="grid gap-1">
              <Label htmlFor={`${ids}-trusted-device-name`} className="text-xs font-medium text-login-text">{text.trustedDeviceName}</Label>
              <Input id={`${ids}-trusted-device-name`} value={trustedDeviceName} onChange={(e) => setTrustedDeviceName(e.currentTarget.value)} maxLength={64} autoComplete="off" placeholder={text.trustedDeviceNameHint} disabled={busy} />
            </div>
          ) : null}
        </div>
      ) : null}
      {recovering ? (
        <Form className="grid gap-2" onSubmit={withRecovery} aria-label={text.recoveryFormAria}>
          <Label htmlFor={`${ids}-recovery`} className="text-sm font-semibold text-login-text">{text.recoveryLabel}</Label>
          <Input
            id={`${ids}-recovery`}
            name="recoveryCode"
            autoComplete="off"
            autoCapitalize="characters"
            spellCheck={false}
            autoFocus
            maxLength={24}
            className={join(fieldClass, "font-mono tracking-wide")}
            value={recoveryCode}
            onChange={(e) => setRecoveryCode(e.target.value)}
            aria-describedby={`${ids}-recovery-hint`}
            required
          />
          <p id={`${ids}-recovery-hint`} className={hintClass}>{text.recoveryHint}</p>
          <Button type="submit" variant="primary" className={submitClass} disabled={busy || recoveryCode.trim() === ""}>
            {text.validate}
          </Button>
          <Button className={join(linkClass, "[&:hover:not(:disabled)]:text-login-accent", ghostHoverClass)} variant="ghost" onClick={() => setRecovering(false)} disabled={busy}>
            {text.recoveryBack}
          </Button>
        </Form>
      ) : methods.length > 1 ? (
        <>
          <div role="tablist" aria-label={text.tabsAria} className={join("mb-4 grid gap-1 rounded-login-control border border-login-border bg-login-surface p-1", methods.length === 3 ? "grid-cols-3" : "grid-cols-2")}>
            {methods.map((m, i) => (
              <button
                key={m}
                ref={(el) => {
                  tabs.current[i] = el;
                }}
                type="button"
                role="tab"
                id={`${ids}-tab-${m}`}
                aria-selected={method === m}
                aria-controls={`${ids}-panel-${m}`}
                tabIndex={method === m ? 0 : -1}
                onClick={() => setMethod(m)}
                onKeyDown={(e) => onTabKey(e, i)}
                className={join(
                  "flex min-h-9 cursor-pointer items-center justify-center gap-2 rounded-sm border-0 text-sm font-medium",
                  method === m ? "bg-login-assurance text-login-text" : "bg-login-surface text-login-muted",
                )}
              >
                <Icon glyph={m === "webauthn" ? "key" : "phone"} />
                {m === "webauthn" ? text.tabKey : m === "push" ? text.tabPush : text.tabCode}
              </button>
            ))}
          </div>
          <div role="tabpanel" id={`${ids}-panel-${method}`} aria-labelledby={`${ids}-tab-${method}`}>
            {method === "webauthn" ? keyPanel : method === "push" ? pushPanel : codePanel}
          </div>
        </>
      ) : key ? (
        keyPanel
      ) : push ? (
        pushPanel
      ) : (
        codePanel
      )}
      {recovery && !recovering && (
        <Button className={join(linkClass, "mt-4 [&:hover:not(:disabled)]:text-login-accent", ghostHoverClass)} variant="ghost" onClick={() => setRecovering(true)} disabled={busy}>
          {text.useRecovery}
        </Button>
      )}
      {key && !recovering && (
        <Button className={join(linkClass, "mt-4 [&:hover:not(:disabled)]:text-login-accent", ghostHoverClass)} variant="ghost" onClick={() => setAdding(true)} disabled={busy}>
          {text.addKey}
        </Button>
      )}
      {text.helpTitle && (
        <aside className="mt-8 md:mt-mfa-help-margin-top grid gap-2 rounded-mfa-help bg-login-assurance p-mfa-help-padding text-sm leading-normal text-login-assurance-text">
          <p className="m-0">{text.helpTitle}</p>
          {text.helpBody ? <p className="m-0">{text.helpBody}</p> : null}
        </aside>
      )}
      {error ? <div className="mt-4">{renderError(error)}</div> : null}
    </section>
  );
}
