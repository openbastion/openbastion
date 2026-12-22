import { FormEvent, useState } from "react";
import {
  Badge,
  Button,
  Callout,
  Input,
  Label,
  Modal,
  Select,
  Surface,
  Textarea,
} from "../design/ui";
import { Eye } from "../design/icons";
import { PageHeader } from "../components/PageHeader";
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
    <div className="screen">
      <PageHeader
        eyebrow="Chapitre 04 · Sessions"
        title="Supervision et shadowing"
        subtitle="Demander l'observation en lecture seule d'une session active — données simulées."
        hints={[
          "L'observation (ADR-0205) est en lecture seule : aucune entrée n'est injectée. Les politiques sont distinctes pour observer et pour prendre la main.",
          "La prise en main (ADR-0206 : contrôle partagé ou exclusif) n'existe pas côté serveur : elle est explicitement indisponible ici.",
        ]}
      />

      <Surface aria-label="Session supervisée">
        <div className="row-between">
          <div className="min-w-0">
            <p className="surface__title">
              {session.requester} · {session.account}
            </p>
            <p className="surface__sub break">
              {PROTOCOL_LABEL[session.protocol]} · {session.target} · <span className="mono">{session.id}</span>
            </p>
          </div>
          <Badge tone="ok" dot>
            Session active (simulé)
          </Badge>
        </div>
        <p className="hint" style={{ marginTop: "0.5rem" }}>
          Demandeur de la session : {session.requester} — c'est lui qui reçoit la demande de consentement.
        </p>
      </Surface>

      {status === "idle" ? (
        <Surface aria-label="Demande d'observation">
          <form className="form-grid" onSubmit={submit} noValidate>
            <fieldset style={{ border: 0, padding: 0, margin: 0, display: "grid", gap: "0.45rem" }}>
              <legend className="label" style={{ marginBottom: "0.45rem" }}>
                Mode de supervision
              </legend>
              <label className="radio-card">
                <input type="radio" name="shadow-mode" value="observation" defaultChecked />
                <span>
                  <strong>Observation (Shadow)</strong> — lecture seule, aucune entrée injectée.{" "}
                  <Badge tone="ok">Disponible — ADR-0205</Badge>
                </span>
              </label>
              <label className="radio-card">
                <input type="radio" name="shadow-mode" value="shared" disabled />
                <span>
                  <strong>Contrôle partagé</strong> — administrateur et utilisateur agissent.{" "}
                  <Badge tone="neutral">Non disponible — ADR-0206</Badge>
                </span>
              </label>
              <label className="radio-card">
                <input type="radio" name="shadow-mode" value="exclusive" disabled />
                <span>
                  <strong>Contrôle exclusif</strong> — entrées de l'utilisateur suspendues.{" "}
                  <Badge tone="neutral">Non disponible — ADR-0206</Badge>
                </span>
              </label>
            </fieldset>

            <div className="field">
              <Label htmlFor="shadow-justification">Motif (obligatoire)</Label>
              <Textarea
                id="shadow-justification"
                value={justification}
                onChange={(event) => setJustification(event.target.value)}
                placeholder="Pourquoi cette observation est nécessaire"
                aria-invalid={formError?.includes("motif") ? true : undefined}
              />
            </div>
            <div className="form-grid form-grid--2">
              <div className="field">
                <Label htmlFor="shadow-ticket">Ticket (obligatoire)</Label>
                <Input
                  id="shadow-ticket"
                  value={ticket}
                  onChange={(event) => setTicket(event.target.value)}
                  placeholder="INC-0000"
                  aria-invalid={formError?.includes("ticket") ? true : undefined}
                />
              </div>
              <div className="field">
                <Label htmlFor="shadow-duration">Durée maximale</Label>
                <Select
                  id="shadow-duration"
                  value={String(duration)}
                  onChange={(event) => setDuration(Number(event.target.value))}
                >
                  {DURATIONS.map((minutes) => (
                    <option key={minutes} value={minutes}>
                      {minutes} minutes
                    </option>
                  ))}
                </Select>
              </div>
            </div>

            {formError ? <Callout tone="danger">{formError}</Callout> : null}

            <div className="row">
              <Button type="submit" variant="primary">
                <Eye size={15} /> Demander l'observation
              </Button>
            </div>
            <p className="hint">
              Un second facteur (step-up MFA) est demandé avant l'envoi. L'interface n'annonce jamais « contrôle
              obtenu » avant la confirmation du serveur.
            </p>
          </form>
        </Surface>
      ) : null}

      {status === "pending_consent" ? (
        <Surface aria-label="Demande envoyée">
          <div className="stack-sm">
            <Callout tone="info">
              Demande envoyée — <strong>en attente du consentement de l'utilisateur</strong> (mode explicite). Aucune
              image n'est affichée tant que l'accord n'est pas donné.
            </Callout>
            <p className="hint">
              Dans la maquette, choisissez la réponse de l'utilisateur pour parcourir les états :
            </p>
            <div className="row">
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
        </Surface>
      ) : null}

      {status === "active" ? (
        <Surface aria-label="Observation active">
          <div className="stack-sm">
            <Callout tone="success">
              Observation active — <strong>lecture seule</strong>, aucune entrée n'est transmise à la cible (simulé).
            </Callout>
            <MockScreen
              title={`Observation — ${session.account}`}
              subtitle={`Motif : ${justification.trim()} · Ticket : ${ticket.trim()} · Durée : ${duration} min`}
              lines={OBSERVATION_LINES}
            >
              <div style={{ display: "flex", justifyContent: "center", padding: "0.6rem" }}>
                <span className="obs-banner">Observation — lecture seule (simulé)</span>
              </div>
            </MockScreen>

            <div
              style={{
                display: "grid",
                gap: "0.25rem",
                padding: "0.75rem 0.85rem",
                border: "1px solid var(--line)",
                borderRadius: "var(--radius-md)",
                background: "var(--surface-2)",
              }}
            >
              <strong style={{ fontSize: "0.84rem" }}>Côté utilisateur — bannière non masquable (simulé)</strong>
              <p className="secondary small">
                « {session.requester} : votre session est observée en lecture seule par <strong>admin.demo</strong> —
                motif : {justification.trim()} — ticket {ticket.trim()} — durée maximale {duration} min. »
              </p>
            </div>

            <div className="row">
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
            <p className="hint">
              « Prendre la main » reste désactivé : la prise en main (ADR-0206) demande un ADR accepté et du
              développement serveur ; rien n'est proposé avant livraison.
            </p>
          </div>
        </Surface>
      ) : null}

      {status === "rejected" ? (
        <Callout tone="danger" role="status">
          Demande refusée — l'utilisateur a refusé l'observation (simulé). Aucune image n'a été affichée.
        </Callout>
      ) : null}
      {status === "expired" ? (
        <Callout tone="warning" role="status">
          Demande expirée sans réponse — aucune observation n'a eu lieu (simulé).
        </Callout>
      ) : null}
      {status === "ended" ? (
        <Callout tone="info" role="status">
          Observation terminée — la session continue. L'observation et sa fin sont inscrites à l'audit (simulé).
        </Callout>
      ) : null}

      {status !== "idle" ? (
        <div className="row">
          <Button onClick={reset}>Nouvelle demande</Button>
        </div>
      ) : null}

      {history.length > 0 ? (
        <Surface aria-label="Journal des états">
          <div className="stack-sm">
            <strong style={{ fontSize: "0.84rem" }}>États traversés (simulé)</strong>
            <ol className="history-list">
              {history.map((entry, index) => (
                <li key={`${index}-${entry}`}>
                  <span>{index + 1}.</span>
                  <span>{entry}</span>
                </li>
              ))}
            </ol>
          </div>
        </Surface>
      ) : null}

      <Modal
        open={stepUpOpen}
        onClose={() => setStepUpOpen(false)}
        title="Confirmez votre identité"
        description="Second facteur exigé avant l'envoi de la demande d'observation."
      >
        <StepUpChallenge
          context={`Action sensible : observer la session de ${session.requester} sur ${session.account}.`}
          onVerified={afterStepUp}
          onCancel={() => setStepUpOpen(false)}
        />
      </Modal>
    </div>
  );
}
