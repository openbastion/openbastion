import { FormEvent, useId, useState } from "react";
import { Button, Form, InputOTP, Label } from "@openbastion/ui";
import { join, submitClass } from "./parts";

export type CodeFormText = { codeFormAria: string; codeLabel: string; codeHint: string; validate: string };

// The six digits of the authenticator application. One input, so that a password manager and the
// browser's one-time-code autofill fill it whole; six cells drawn under it show what is typed. The
// code leaves the form as soon as it is sent, right or wrong: a code is used once.
export function CodeForm({ text, busy, onCode }: { text: CodeFormText; busy: boolean; onCode: (code: string) => void }) {
  const ids = useId();
  const [code, setCode] = useState("");
  const codeId = `${ids}-code`;
  const hintId = `${ids}-hint`;

  function submit(e: FormEvent) {
    e.preventDefault();
    const sent = code;
    setCode("");
    onCode(sent);
  }

  return (
    <Form className="grid" onSubmit={submit} aria-label={text.codeFormAria}>
      <Label htmlFor={codeId} className="mb-mfa-code-label-gap text-sm font-semibold text-login-text">{text.codeLabel}</Label>
      <div className="group relative grid w-full grid-cols-6 gap-2 md:gap-3 lg:gap-mfa-otp-gap min-h-12 md:min-h-mfa-otp-cell-height">
        {Array.from({ length: 6 }, (_, index) => (
          <span
            key={index}
            aria-hidden="true"
            data-otp-cell=""
            className={join(
              "grid min-w-0 min-h-12 md:min-h-mfa-otp-cell-height place-items-center rounded-login-control bg-login-surface font-mono text-xl md:text-2xl font-semibold leading-none tabular-nums text-login-text",
              index === code.length && code.length < 6 ? "border-2 border-login-accent group-focus-within:ring-2 group-focus-within:ring-focus" : "border border-login-border",
            )}
          >
            {code[index] ?? ""}
          </span>
        ))}
        <InputOTP
          id={codeId}
          className="absolute inset-0 z-10 size-full cursor-text opacity-[0.015]"
          autoFocus
          name="code"
          length={6}
          pattern="[0-9]{6}"
          value={code}
          aria-describedby={hintId}
          onChange={(e) => setCode(e.target.value.replace(/\D/g, "").slice(0, 6))}
          required
        />
      </div>
      <p id={hintId} className="mt-mfa-code-hint-top mb-mfa-code-hint-bottom text-sm text-login-muted">{text.codeHint}</p>
      <Button type="submit" variant="primary" className={submitClass} disabled={busy || code.length !== 6}>
        {text.validate}
      </Button>
    </Form>
  );
}
