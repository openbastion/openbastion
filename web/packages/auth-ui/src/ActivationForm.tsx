import { FormEvent, useId, useState } from "react";
import { Button, Form, Input, Label } from "@openbastion/ui";
import { fieldClass, ghostHoverClass, Icon, join, labelClass, submitClass } from "./parts";
import type { ActivationText } from "./text";

// The holder of a local account chooses their password with the code an administrator gave them
// (ADR-0229): POST /auth/activate. It gives no token: they sign in next. The code and the password
// leave the page with the request, whatever its answer. The rules of a password are the server's.
export function ActivationForm({ text, username: initial, disabled, onSubmit, onCancel }: {
  text: ActivationText;
  username: string;
  disabled: boolean;
  onSubmit: (username: string, code: string, password: string) => void;
  onCancel: () => void;
}) {
  const ids = useId();
  const [username, setUsername] = useState(initial);
  const [code, setCode] = useState("");
  const [password, setPassword] = useState("");
  const [confirmation, setConfirmation] = useState("");
  const differ = confirmation !== "" && confirmation !== password;
  const ready = username.trim() !== "" && code.trim() !== "" && password !== "" && confirmation === password;

  function submit(e: FormEvent) {
    e.preventDefault();
    if (!ready || disabled) return;
    onSubmit(username.trim(), code.trim(), password);
    setCode("");
    setPassword("");
    setConfirmation("");
  }

  return (
    <Form className="grid gap-4" onSubmit={submit} aria-label={text.title}>
      <Button variant="ghost" onClick={onCancel} disabled={disabled} className={join("justify-self-start -ml-1 px-1 py-1 text-sm text-login-muted [&:hover:not(:disabled)]:text-login-text", ghostHoverClass)}>
        <Icon glyph="back" className="mr-1" />
        {text.back}
      </Button>
      <Label className={labelClass}>
        {text.username}
        <Input name="username" autoComplete="username" autoFocus spellCheck={false} value={username} onChange={(e) => setUsername(e.target.value)} className={fieldClass} required />
      </Label>
      <Label className={labelClass}>
        {text.code}
        <Input name="activation-code" autoComplete="off" spellCheck={false} value={code} onChange={(e) => setCode(e.target.value)} className={join(fieldClass, "font-mono")} required />
      </Label>
      <div className="grid gap-2">
        <Label className={labelClass}>
          {text.password}
          <Input name="new-password" type="password" autoComplete="new-password" value={password} onChange={(e) => setPassword(e.target.value)} aria-describedby={`${ids}-hint`} className={fieldClass} required />
        </Label>
        <p id={`${ids}-hint`} className="m-0 text-xs text-login-muted">{text.passwordHint}</p>
      </div>
      <div className="grid gap-2">
        <Label className={labelClass}>
          {text.confirm}
          <Input name="confirm-password" type="password" autoComplete="new-password" value={confirmation} onChange={(e) => setConfirmation(e.target.value)} aria-invalid={differ || undefined} aria-describedby={differ ? `${ids}-differ` : undefined} className={fieldClass} required />
        </Label>
        {differ ? <p id={`${ids}-differ`} role="status" className="m-0 text-sm text-warning">{text.mismatch}</p> : null}
      </div>
      <Button type="submit" variant="primary" className={submitClass} disabled={disabled || !ready}>{text.submit}</Button>
    </Form>
  );
}
