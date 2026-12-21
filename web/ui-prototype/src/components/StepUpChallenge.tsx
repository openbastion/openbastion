import { FormEvent, useEffect, useState } from "react";
import { Alert, Button, Input, Label, formActionsClass, hintClass } from "@openbastion/ui";
import { MFA_CHALLENGE_SECONDS, MFA_DEMO_SUCCESS_CODE, MFA_MAX_ATTEMPTS } from "../fixtures/security";

type StepUpStatus = "pending" | "verified" | "refused" | "expired";

function clock(seconds: number): string {
  const minutes = Math.floor(seconds / 60);
  const rest = seconds % 60;
  return `${String(minutes).padStart(2, "0")}:${String(rest).padStart(2, "0")}`;
}

// The step-up second factor: a bounded challenge (countdown, attempts) shared by the shadowing
// request dialog and the dedicated Security screen. Simulation only: no credential is checked.
export function StepUpChallenge({
  context,
  onVerified,
  onCancel,
}: {
  context: string;
  onVerified?: () => void;
  onCancel?: () => void;
}) {
  const [remaining, setRemaining] = useState(MFA_CHALLENGE_SECONDS);
  const [attemptsLeft, setAttemptsLeft] = useState(MFA_MAX_ATTEMPTS);
  const [code, setCode] = useState("");
  const [error, setError] = useState<string>();
  const [status, setStatus] = useState<StepUpStatus>("pending");

  useEffect(() => {
    if (status !== "pending") return;
    if (remaining <= 0) {
      setStatus("expired");
      return;
    }
    const timer = window.setTimeout(() => setRemaining((value) => value - 1), 1000);
    return () => window.clearTimeout(timer);
  }, [status, remaining]);

  function restart() {
    setRemaining(MFA_CHALLENGE_SECONDS);
    setAttemptsLeft(MFA_MAX_ATTEMPTS);
    setCode("");
    setError(undefined);
    setStatus("pending");
  }

  function verify() {
    setError(undefined);
    setStatus("verified");
    onVerified?.();
  }

  function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (status !== "pending") return;
    if (!/^\d{6}$/.test(code)) {
      setError("Saisissez les 6 chiffres du code.");
      return;
    }
    if (code === MFA_DEMO_SUCCESS_CODE) {
      verify();
      return;
    }
    const left = attemptsLeft - 1;
    setAttemptsLeft(left);
    setCode("");
    if (left <= 0) {
      setError(undefined);
      setStatus("refused");
    } else {
      setError(`Code refusé — ${left} essai${left > 1 ? "s" : ""} restant${left > 1 ? "s" : ""}.`);
    }
  }

  return (
    <div className="grid gap-3">
      <p className="m-0 text-[0.88rem] text-fg-secondary">{context}</p>

      {status === "pending" ? (
        <>
          <p className="m-0 text-[0.86rem] text-fg">
            Temps restant : <strong className="tabular-nums" role="timer">{clock(remaining)}</strong> · essais restants :{" "}
            <strong className="tabular-nums">{attemptsLeft}</strong>
          </p>
          <form className="grid gap-3" onSubmit={submit} noValidate>
            <div className="grid gap-1">
              <Label htmlFor="step-up-code">Code à 6 chiffres</Label>
              <Input
                id="step-up-code"
                inputMode="numeric"
                autoComplete="one-time-code"
                maxLength={6}
                value={code}
                onChange={(event) => setCode(event.target.value.replace(/\D/g, "").slice(0, 6))}
                aria-describedby="step-up-help"
                className="max-w-[12rem] font-mono tracking-[0.3em]"
              />
              <p id="step-up-help" className={hintClass}>
                Maquette : le code {MFA_DEMO_SUCCESS_CODE} est accepté ; tout autre code consomme un essai ({MFA_MAX_ATTEMPTS} au total).
              </p>
            </div>
            {error ? <Alert tone="danger">{error}</Alert> : null}
            <div className={formActionsClass}>
              {onCancel ? <Button onClick={onCancel}>Annuler</Button> : null}
              <Button onClick={() => setRemaining(0)} variant="ghost">Simuler l'expiration</Button>
              <Button onClick={verify}>Utiliser une clé de sécurité (WebAuthn)</Button>
              <Button type="submit" variant="primary">Valider le code</Button>
            </div>
          </form>
        </>
      ) : null}

      {status === "verified" ? (
        <Alert tone="success">Second facteur vérifié (simulation) — l'action peut continuer.</Alert>
      ) : null}
      {status === "refused" ? (
        <Alert tone="danger">Trop d'essais — défi refusé. Relancez l'action pour obtenir un nouveau défi.</Alert>
      ) : null}
      {status === "expired" ? (
        <Alert tone="warning">Défi expiré — relancez l'action pour obtenir un nouveau défi.</Alert>
      ) : null}

      {status !== "pending" ? (
        <div className={formActionsClass}>
          <Button onClick={restart}>Relancer un défi</Button>
        </div>
      ) : null}
    </div>
  );
}
