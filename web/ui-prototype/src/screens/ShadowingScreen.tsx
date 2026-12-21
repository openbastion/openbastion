import { FormEvent, useState } from "react";
import {
  Alert,
  AppPage,
  Badge,
  Button,
  Dialog,
  DialogContent,
  DialogDescription,
  DialogTitle,
  Input,
  Label,
  RadioGroup,
  RadioGroupItem,
  Select,
  Textarea,
  formActionsClass,
  hintClass,
  panelClass,
  surfaceClass,
} from "@openbastion/ui";
import { MockScreen } from "../components/MockScreen";
import { StepUpChallenge } from "../components/StepUpChallenge";
import { PROTOCOL_LABEL, SESSIONS } from "../fixtures/sessions";
import type { RouteId } from "../routes";

type ShadowStatus = "idle" | "pending_consent" | "active" | "rejected" | "expired" | "ended";

const DURATIONS = [5, 10, 15, 30, 60];
const OBSERVATION_LINES = [
  "production=# select pid, state from pg_stat_activity where state <> 'idle';",
  "  pid  | state  | wait_event_type",
  "-------+--------+-----------------",
  " 48213 | active | Lock",
  " 48240 | active | IO",
  "(2 lignes)",
  "",
  "— vue en lecture seule : aucune touche n'est envoyée à la cible —",
];

export function ShadowingScreen({ onNavigate }: { onNavigate: (id: RouteId) => void }) {
  const session = SESSIONS[0];
  const [status, setStatus] = useState<ShadowStatus>("idle");
  const [justification, setJustification] = useState("");
  const [ticket, setTicket] = useState("");
  const [duration, setDuration] = useState(15);
  const [formError, setFormError] = useState<string>();
  const [stepUpOpen, setStepUpOpen] = useState(false);
  const [history, setHistory] = useState<string[]>([]);

  function record(label: string) {
    setHistory((entries) => [...entries, label]);
  }

  function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    const missing: string[] = [];
    if (!justification.trim()) missing.push("motif");
    if (!ticket.trim()) missing.push("ticket");
    if (missing.length > 0) {
      setFormError(`Champs obligatoires manquants : ${missing.join(", ")}.`);
      return;
    }
    setFormError(undefined);
    setStepUpOpen(true);
  }

  function afterStepUp() {
    setStepUpOpen(false);
    setStatus("pending_consent");
    record("Second facteur vérifié (simulé)");
    record("Demande envoyée — en attente du consentement de l'utilisateur");
  }

  function reset() {
    setStatus("idle");
    setJustification("");
    setTicket("");
    setFormError(undefined);
    setHistory([]);
  }

  return (
    <AppPage
      title="Supervision et shadowing"
      subtitle="Demander l'observation en lecture seule d'une session active — données simulées."
      hints={[
        "L'observation (ADR-0205) est en lecture seule : aucune entrée n'est injectée. Les politiques sont distinctes pour observer et pour prendre la main.",
        "La prise en main (ADR-0206 : contrôle partagé ou exclusif) n'existe pas côté serveur : elle est explicitement indisponible ici.",
      ]}
    >
      <section className={surfaceClass} aria-label="Session supervisée">
        <div className={panelClass}>
          <div className="flex flex-wrap items-center justify-between gap-2">
            <div className="min-w-0">
              <p className="m-0 text-[0.86rem] font-semibold text-fg">
                {session.requester} · {session.account}
              </p>
              <p className="m-0 break-all text-[0.8rem] text-fg-secondary">
                {PROTOCOL_LABEL[session.protocol]} · {session.target} · <span className="font-mono">{session.id}</span>
              </p>
            </div>
            <Badge tone="success">Session active (simulé)</Badge>
          </div>
          <p className={hintClass}>
            Demandeur de la session : {session.requester} — c'est lui qui reçoit la demande de consentement.
          </p>
        </div>
      </section>

      {status === "idle" ? (
        <section className={surfaceClass} aria-label="Demande d'observation">
          <form className={`${panelClass} grid gap-4`} onSubmit={submit} noValidate>
            <RadioGroup defaultValue="observation" label="Mode de supervision" className="grid gap-2">
              <RadioGroupItem
                value="observation"
                label={
                  <span>
                    <strong>Observation (Shadow)</strong> — lecture seule, aucune entrée injectée.{" "}
                    <Badge tone="success">Disponible — ADR-0205</Badge>
                  </span>
                }
              />
              <RadioGroupItem
                value="shared"
                disabled
                label={
                  <span>
                    <strong>Contrôle partagé</strong> — administrateur et utilisateur agissent.{" "}
                    <Badge tone="neutral">Non disponible — ADR-0206</Badge>
                  </span>
                }
              />
              <RadioGroupItem
                value="exclusive"
                disabled
                label={
                  <span>
                    <strong>Contrôle exclusif</strong> — entrées de l'utilisateur suspendues.{" "}
                    <Badge tone="neutral">Non disponible — ADR-0206</Badge>
                  </span>
                }
              />
            </RadioGroup>

            <div className="grid gap-1">
              <Label htmlFor="shadow-justification">Motif (obligatoire)</Label>
              <Textarea
                id="shadow-justification"
                value={justification}
                onChange={(event) => setJustification(event.target.value)}
                placeholder="Pourquoi cette observation est nécessaire"
                aria-invalid={formError?.includes("motif") ? true : undefined}
              />
            </div>
            <div className="grid gap-3 sm:grid-cols-2">
              <div className="grid gap-1">
                <Label htmlFor="shadow-ticket">Ticket (obligatoire)</Label>
                <Input
                  id="shadow-ticket"
                  value={ticket}
                  onChange={(event) => setTicket(event.target.value)}
                  placeholder="INC-0000"
                  aria-invalid={formError?.includes("ticket") ? true : undefined}
                />
              </div>
              <div className="grid gap-1">
                <Label htmlFor="shadow-duration">Durée maximale</Label>
                <Select
                  id="shadow-duration"
                  value={String(duration)}
                  onChange={(event) => setDuration(Number(event.target.value))}
                >
                  {DURATIONS.map((minutes) => (
                    <option key={minutes} value={minutes}>{minutes} minutes</option>
                  ))}
                </Select>
              </div>
            </div>

            {formError ? <Alert tone="danger">{formError}</Alert> : null}

            <div className={formActionsClass}>
              <Button type="submit" variant="primary">Demander l'observation</Button>
            </div>
            <p className={hintClass}>
              Un second facteur (step-up MFA) est demandé avant l'envoi. L'interface n'annonce jamais « contrôle obtenu »
              avant la confirmation du serveur.
            </p>
          </form>
        </section>
      ) : null}

      {status === "pending_consent" ? (
        <section className={surfaceClass} aria-label="Demande envoyée">
          <div className={panelClass}>
            <Alert tone="info">
              Demande envoyée — <strong>en attente du consentement de l'utilisateur</strong> (mode explicite). Aucune image
              n'est affichée tant que l'accord n'est pas donné.
            </Alert>
            <p className={hintClass}>
              Dans la maquette, choisissez la réponse de l'utilisateur pour parcourir les états :
            </p>
            <div className="flex flex-wrap gap-2">
              <Button
                variant="primary"
                onClick={() => {
                  setStatus("active");
                  record("Consentement donné — observation active (lecture seule)");
                }}
              >
                L'utilisateur consent (simulé)
              </Button>
              <Button
                variant="danger"
                onClick={() => {
                  setStatus("rejected");
                  record("Refusée par l'utilisateur");
                }}
              >
                L'utilisateur refuse (simulé)
              </Button>
              <Button
                onClick={() => {
                  setStatus("expired");
                  record("Expirée sans réponse");
                }}
              >
                Laisser expirer (simulé)
              </Button>
              <Button
                onClick={() => {
                  setStatus("ended");
                  record("Demande retirée avant réponse");
                }}
              >
                Retirer la demande (simulé)
              </Button>
            </div>
          </div>
        </section>
      ) : null}

      {status === "active" ? (
        <section className={surfaceClass} aria-label="Observation active">
          <div className={panelClass}>
            <div className="flex flex-wrap items-center justify-between gap-2">
              <Alert tone="success">
                Observation active — <strong>lecture seule</strong>, aucune entrée n'est transmise à la cible (simulé).
              </Alert>
            </div>
            <MockScreen
              title={`Observation — ${session.account}`}
              subtitle={`Motif : ${justification.trim()} · Ticket : ${ticket.trim()} · Durée : ${duration} min`}
              lines={OBSERVATION_LINES}
            >
              <div className="pointer-events-none absolute inset-x-0 top-0 flex justify-center p-2">
                <span className="rounded-pill border border-warning bg-warning-subtle px-3 py-1 text-[0.76rem] font-semibold text-warning">
                  OBSERVATION — LECTURE SEULE (simulé)
                </span>
              </div>
            </MockScreen>

            <div className="grid gap-2 rounded-md border border-edge bg-surface-muted p-3">
              <strong className="text-[0.86rem]">Côté utilisateur — bannière non masquable (simulé)</strong>
              <p className="m-0 text-[0.82rem] text-fg-secondary">
                « {session.requester} : votre session est observée en lecture seule par <strong>admin.demo</strong> — motif :{" "}
                {justification.trim()} — ticket {ticket.trim()} — durée maximale {duration} min. »
              </p>
            </div>

            <div className="flex flex-wrap gap-2">
              <Button
                variant="danger"
                onClick={() => {
                  setStatus("ended");
                  record("Observation terminée");
                }}
              >
                Mettre fin à l'observation
              </Button>
              <Button disabled title="Non disponible — ADR-0206 (aucune capacité serveur)">
                Prendre la main — non disponible
              </Button>
              <Button variant="ghost" onClick={() => onNavigate("clipboard")}>
                Voir les politiques presse-papiers
              </Button>
            </div>
            <p className={hintClass}>
              « Prendre la main » reste désactivé : la prise en main (ADR-0206) demande un ADR accepté et du développement
              serveur ; rien n'est proposé avant livraison.
            </p>
          </div>
        </section>
      ) : null}

      {status === "rejected" ? (
        <Alert tone="danger">
          Demande refusée — l'utilisateur a refusé l'observation (simulé). Aucune image n'a été affichée.
        </Alert>
      ) : null}
      {status === "expired" ? (
        <Alert tone="warning">Demande expirée sans réponse — aucune observation n'a eu lieu (simulé).</Alert>
      ) : null}
      {status === "ended" ? (
        <Alert tone="info">
          Observation terminée — la session continue. L'observation et sa fin sont inscrites à l'audit (simulé).
        </Alert>
      ) : null}

      {status !== "idle" ? (
        <div className={formActionsClass}>
          <Button onClick={reset}>Nouvelle demande</Button>
        </div>
      ) : null}

      {history.length > 0 ? (
        <section className={surfaceClass} aria-label="Journal des états">
          <div className={panelClass}>
            <strong className="text-[0.86rem]">États traversés (simulé)</strong>
            <ol className="m-0 grid list-none gap-1 p-0 text-[0.84rem]">
              {history.map((entry, index) => (
                <li key={`${index}-${entry}`} className="flex gap-2">
                  <span className="tabular-nums text-fg-secondary">{index + 1}.</span>
                  <span>{entry}</span>
                </li>
              ))}
            </ol>
          </div>
        </section>
      ) : null}

      <Dialog open={stepUpOpen} onOpenChange={setStepUpOpen}>
        <DialogContent>
          <DialogTitle>Confirmez votre identité</DialogTitle>
          <DialogDescription>
            Second facteur exigé avant l'envoi de la demande d'observation.
          </DialogDescription>
          <StepUpChallenge
            context={`Action sensible : observer la session de ${session.requester} sur ${session.account}.`}
            onVerified={afterStepUp}
            onCancel={() => setStepUpOpen(false)}
          />
        </DialogContent>
      </Dialog>
    </AppPage>
  );
}
