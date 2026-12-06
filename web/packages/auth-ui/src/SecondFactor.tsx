import { KeyboardEvent, ReactNode, useId, useRef, useState } from "react";
import { Button } from "@openbastion/ui";
import { AuthPost, Challenge, signWithKey, submitCode } from "./ceremonies";
import { CodeForm } from "./CodeForm";
import { EnrollWizard } from "./EnrollWizard";
import { ghostHoverClass, Heading, hintClass, Icon, join, linkClass, StepMark, submitClass } from "./parts";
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
};

type Method = "webauthn" | "totp";

// SecondFactor: the second step of a login whose password was right (ADR-0062, ADR-0065,
// ADR-0066). The factors are the challenge's, never the page's choice: a strict role sees its key
// only. With both, two tabs, the key first — the factor that resists phishing. An account not yet
// enrolled, or one adding a backup key, goes through the enrollment wizard.
export function SecondFactor({ post, challenge, text, enrollText, renderError, onToken, onCancel, identifier, credentials, className }: SecondFactorProps) {
  const ids = useId();
  const key = challenge.factors.includes("webauthn");
  const totp = challenge.factors.includes("totp");
  const [method, setMethod] = useState<Method>(key ? "webauthn" : "totp");
  const [adding, setAdding] = useState(false);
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

  const withKey = () => run(async () => onToken((await signWithKey(post, challenge, credentials)).accessToken));
  const withCode = (code: string) => run(async () => onToken((await submitCode(post, challenge, code)).accessToken));

  const methods: Method[] = [...(key ? (["webauthn"] as const) : []), ...(totp ? (["totp"] as const) : [])];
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

  return (
    <section className={join("grid w-full", className)} aria-label={text.aria} aria-busy={busy}>
      <Button variant="ghost" onClick={onCancel} disabled={busy} className={join("justify-self-start -ml-1 mb-6 md:mb-mfa-back-gap min-h-mfa-back-height px-1 py-1 text-sm font-medium text-login-accent [&:hover:not(:disabled)]:text-login-accent", ghostHoverClass)}>
        <Icon glyph="back" className="mr-1" />
        {text.back}
      </Button>
      <StepMark />
      <Heading title={text.title} description={key && !totp ? text.keyOnly : text.description} />
      {account}
      {methods.length > 1 ? (
        <>
          <div role="tablist" aria-label={text.tabsAria} className="mb-4 grid grid-cols-2 gap-1 rounded-login-control border border-login-border bg-login-surface p-1">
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
                {m === "webauthn" ? text.tabKey : text.tabCode}
              </button>
            ))}
          </div>
          <div role="tabpanel" id={`${ids}-panel-${method}`} aria-labelledby={`${ids}-tab-${method}`}>
            {method === "webauthn" ? keyPanel : codePanel}
          </div>
        </>
      ) : key ? (
        keyPanel
      ) : (
        codePanel
      )}
      {key && (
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
