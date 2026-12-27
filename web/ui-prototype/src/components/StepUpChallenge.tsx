import { FormEvent, useEffect, useState } from "react";
import { Button, Callout, Input, Label, Progress, cx } from "../design/ui";
import { MFA_CHALLENGE_SECONDS, MFA_DEMO_SUCCESS_CODE, MFA_MAX_ATTEMPTS } from "../fixtures/security";

type StepUpStatus = "pending" | "verified" | "refused" | "expired";

function clock(seconds: number): string {
  const minutes = Math.floor(seconds / 60);
  const rest = seconds % 60;
  return `${String(minutes).padStart(2, "0")}:${String(rest).padStart(2, "0")}`;
}

// Second facteur de step-up : défi borné (compte à rebours, essais) partagé par la demande
// d'observation et l'écran Sécurité. Simulation uniquement : aucun identifiant n'est vérifié.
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
    <div className="challenge">
      <p className="mfa-context">{context}</p>

      {status === "pending" ? (
        <>
          <div className="challenge__meter">
            <div className="challenge__stats">
              <span>
                Temps restant :{" "}
                <strong className="challenge__clock" role="timer">
                  {clock(remaining)}
                </strong>
              </span>
              <span className="attempts" aria-label={`Essais restants : ${attemptsLeft}`}>
                <span className="small muted">Essais</span>
                {Array.from({ length: MFA_MAX_ATTEMPTS }, (_, index) => (
                  <span
                    key={index}
                    className={cx("attempts__pip", index < attemptsLeft && "is-on")}
                    aria-hidden="true"
                  />
                ))}
              </span>
            </div>
            <Progress
              value={remaining}
              max={MFA_CHALLENGE_SECONDS}
              label="Temps restant avant expiration du défi"
            />
          </div>
          <form className="form-grid" onSubmit={submit} noValidate>
            <div className="field">
              <Label htmlFor="step-up-code">Code à 6 chiffres</Label>
              <Input
                id="step-up-code"
                inputMode="numeric"
                autoComplete="one-time-code"
                maxLength={6}
                value={code}
                onChange={(event) => setCode(event.target.value.replace(/\D/g, "").slice(0, 6))}
                aria-describedby="step-up-help"
                className="challenge__code"
              />
              <p id="step-up-help" className="hint">
                Maquette : le code {MFA_DEMO_SUCCESS_CODE} est accepté ; tout autre code consomme un essai (
                {MFA_MAX_ATTEMPTS} au total). Aucun appel WebAuthn, challenge cryptographique ou contrôle d'identité réel n'est exécuté.
              </p>
            </div>
            {error ? <Callout tone="danger">{error}</Callout> : null}
            <div className="row">
              {onCancel ? <Button onClick={onCancel}>Annuler</Button> : null}
              <Button onClick={() => setRemaining(0)} variant="ghost">
                Simuler l'expiration
              </Button>
              <Button onClick={verify}>Simuler une clé de sécurité (WebAuthn)</Button>
              <Button type="submit" variant="primary">
                Valider le code
              </Button>
            </div>
          </form>
        </>
      ) : null}

      {status === "verified" ? (
        <Callout tone="success" role="status">
          Second facteur vérifié (simulation) — l'action peut continuer.
        </Callout>
      ) : null}
      {status === "refused" ? (
        <Callout tone="danger" role="status">
          Trop d'essais — défi refusé. Relancez l'action pour obtenir un nouveau défi.
        </Callout>
      ) : null}
      {status === "expired" ? (
        <Callout tone="warning" role="status">
          Défi expiré — relancez l'action pour obtenir un nouveau défi.
        </Callout>
      ) : null}

      {status !== "pending" ? (
        <div className="row">
          <Button onClick={restart}>Relancer un défi</Button>
        </div>
      ) : null}
    </div>
  );
}
