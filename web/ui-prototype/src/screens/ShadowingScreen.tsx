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
type InterventionMode = "shadow" | "shared" | "exclusive";

const DURATIONS = [5, 10, 15, 30, 60];
const ADMIN_NAME = "admin.demo";

const MODE_LABEL: Record<InterventionMode, string> = {
  shadow: "Observation (Shadow)",
  shared: "Contrôle partagé (Shared Take-Over)",
  exclusive: "Contrôle exclusif (Exclusive Take-Over)",
};

const MODE_BANNER: Record<InterventionMode, string> = {
  shadow: "Observation — lecture seule (simulé)",
  shared: "Contrôle partagé — administrateur et utilisateur agissent (simulé)",
  exclusive: "Contrôle exclusif — vos entrées sont suspendues (simulé)",
};

const MODE_DESCRIPTION: Record<InterventionMode, string> = {
  shadow: "lecture seule du flux, aucune entrée n'est transmise à la cible",
  shared: "l'administrateur et l'utilisateur partagent le contrôle",
  exclusive: "les entrées de l'utilisateur sont suspendues pendant l'intervention",
};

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
  const [mode, setMode] = useState<InterventionMode>("shadow");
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
    record(`Second facteur vérifié (simulé) — ${MODE_LABEL[mode]}`);
    record("Demande envoyée — en attente du consentement de l'utilisateur");
  }

  function reset() {
    setStatus("idle");
    setMode("shadow");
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
        subtitle="Observation en lecture seule et prise en main partagée ou exclusive — données simulées."
        hints={[
          "L'observation (ADR-0205) est en lecture seule : aucune entrée n'est injectée.",
          "La prise en main (ADR-0206) est partagée ou exclusive : motif et ticket obligatoires, Step-Up MFA, durée maximale, notification ou consentement de l'utilisateur.",
          "Une bannière persistante informe l'utilisateur du mode et de l'identité de l'administrateur ; le serveur réévalue chaque autorisation.",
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
          Demandeur de la session : {session.requester} — c'est lui qui reçoit la demande de consentement ou la
          notification d'intervention. Cible sensible : Step-Up MFA exigé (simulé).
        </p>
      </Surface>

      {status === "idle" ? (
        <Surface aria-label="Demande d'intervention">
          <form className="form-grid" onSubmit={submit} noValidate>
            <fieldset style={{ border: 0, padding: 0, margin: 0, display: "grid", gap: "0.45rem" }}>
              <legend className="label" style={{ marginBottom: "0.45rem" }}>
                Mode d'intervention
              </legend>
              <label className="radio-card">
                <input
                  type="radio"
                  name="shadow-mode"
                  value="shadow"
                  checked={mode === "shadow"}
                  onChange={() => setMode("shadow")}
                />
                <span>
                  <strong>Observation (Shadow)</strong> — lecture seule, aucune entrée injectée.{" "}
                  <Badge tone="ok">ADR-0205</Badge>
                </span>
              </label>
              <label className="radio-card">
                <input
                  type="radio"
                  name="shadow-mode"
                  value="shared"
                  checked={mode === "shared"}
                  onChange={() => setMode("shared")}
                />
                <span>
                  <strong>Contrôle partagé (Shared Take-Over)</strong> — administrateur et utilisateur agissent.{" "}
                  <Badge tone="info">ADR-0206</Badge>
                </span>
              </label>
              <label className="radio-card">
                <input
                  type="radio"
                  name="shadow-mode"
                  value="exclusive"
                  checked={mode === "exclusive"}
                  onChange={() => setMode("exclusive")}
                />
                <span>
                  <strong>Contrôle exclusif (Exclusive Take-Over)</strong> — entrées de l'utilisateur suspendues.{" "}
                  <Badge tone="warn">ADR-0206</Badge>
                </span>
              </label>
            </fieldset>

            <div className="field">
              <Label htmlFor="shadow-justification">Motif (obligatoire)</Label>
              <Textarea
                id="shadow-justification"
                value={justification}
                onChange={(event) => setJustification(event.target.value)}
                placeholder="Pourquoi cette intervention est nécessaire (référence incident)"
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
                <Eye size={15} /> Demander — {MODE_LABEL[mode]}
              </Button>
            </div>
            <p className="hint">
              Un second facteur (step-up MFA) est demandé avant l'envoi. L'interface n'annonce jamais « contrôle
              obtenu » avant la confirmation du serveur et le consentement ou la notification de l'utilisateur.
            </p>
          </form>
        </Surface>
      ) : null}

      {status === "pending_consent" ? (
        <Surface aria-label="Demande envoyée">
          <div className="stack-sm">
            <Callout tone="info">
              Demande envoyée — <strong>en attente du consentement de l'utilisateur</strong> (mode explicite) pour{" "}
              {MODE_LABEL[mode]}. Aucune image n'est affichée tant que l'accord n'est pas donné.
            </Callout>
            <p className="hint">
              Dans la maquette, choisissez la réponse de l'utilisateur pour parcourir les états :
            </p>
            <div className="row">
              <Button
                variant="primary"
                onClick={() => {
                  setStatus("active");
                  record(`Consentement donné — ${MODE_LABEL[mode]} actif`);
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
        <Surface aria-label="Intervention active">
          <div className="stack-sm">
            <Callout tone={mode === "shadow" ? "success" : "warning"}>
              {MODE_LABEL[mode]} actif — {MODE_DESCRIPTION[mode]} (simulé).
            </Callout>
            <MockScreen
              title={`${MODE_LABEL[mode]} — ${session.account}`}
              subtitle={`Motif : ${justification.trim()} · Ticket : ${ticket.trim()} · Durée : ${duration} min`}
              lines={OBSERVATION_LINES}
            >
              <div style={{ display: "flex", justifyContent: "center", padding: "0.6rem" }}>
                <span className="obs-banner">{MODE_BANNER[mode]}</span>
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
              <strong style={{ fontSize: "0.84rem" }}>Côté utilisateur — bannière persistante (simulé)</strong>
              <p className="secondary small">
                « {session.requester} : {MODE_LABEL[mode]} par <strong>@{ADMIN_NAME}</strong> — mode{" "}
                <strong>{mode === "shadow" ? "Observation" : mode === "shared" ? "Partagé" : "Exclusif"}</strong> —
                motif : {justification.trim()} — ticket {ticket.trim()} — durée maximale {duration} min. »
              </p>
              <p className="hint">
                Selon la politique locale, l'utilisateur peut reprendre le contrôle ou signaler l'intervention.
              </p>
            </div>

            <div className="row">
              <Button
                variant="danger"
                onClick={() => {
                  setStatus("ended");
                  record(`${MODE_LABEL[mode]} terminé`);
                }}
              >
                Mettre fin à l'intervention
              </Button>
              {mode !== "shadow" ? (
                <Button
                  onClick={() => {
                    setStatus("ended");
                    record("Contrôle repris par l'utilisateur (simulé)");
                  }}
                >
                  Reprendre le contrôle (utilisateur)
                </Button>
              ) : null}
              <Button
                variant="ghost"
                onClick={() => record("Signalement utilisateur enregistré (simulé)")}
              >
                Signaler l'intervention (utilisateur)
              </Button>
              <Button variant="ghost" onClick={() => onNavigate("clipboard")}>
                Voir les politiques presse-papiers
              </Button>
            </div>
            <p className="hint">
              En production, chaque transition (début, refus, reprise, fin, expiration) est décidée par le serveur et
              inscrite à l'audit ; rien n'est accordé sans confirmation.
            </p>
          </div>
        </Surface>
      ) : null}

      {status === "rejected" ? (
        <Callout tone="danger" role="status">
          Demande refusée — l'utilisateur a refusé l'intervention (simulé). Aucune image n'a été affichée.
        </Callout>
      ) : null}
      {status === "expired" ? (
        <Callout tone="warning" role="status">
          Demande expirée sans réponse — aucune intervention n'a eu lieu (simulé).
        </Callout>
      ) : null}
      {status === "ended" ? (
        <Callout tone="info" role="status">
          Intervention terminée — la session continue. Le début, la fin et la reprise éventuelle sont inscrits à
          l'audit (simulé).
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
            <h2 className="surface__title">Journal des états (simulé)</h2>
            <ol className="history-list">
              {history.map((entry, index) => (
                <li key={`${index}-${entry}`}>{entry}</li>
              ))}
            </ol>
          </div>
        </Surface>
      ) : null}

      <Modal
        open={stepUpOpen}
        onClose={() => setStepUpOpen(false)}
        variant="narrow"
        title="Step-Up MFA"
        description={`${MODE_LABEL[mode]} — cible sensible : vérification du second facteur avant l'envoi.`}
      >
        <StepUpChallenge
          context={`${MODE_LABEL[mode]} de la session de ${session.requester} sur ${session.account} (motif et ticket validés).`}
          onVerified={afterStepUp}
        />
      </Modal>
    </div>
  );
}
