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
    if (mode !== "shadow") {
      setFormError("Prise en main désactivée : les prérequis ADR-0206 ne sont pas validés. Seule l'observation en lecture seule est disponible.");
      return;
    }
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
    record(`Step-up de démonstration terminé — ${MODE_LABEL[mode]}`);
    record("Étape locale de consentement affichée — aucune requête réseau envoyée");
  }

  function reset() {
    setStatus("idle");
    setMode("shadow");
    setJustification("");
    setTicket("");
    setFormError(undefined);
    setStepUpOpen(false);
    setHistory([]);
  }

  return (
    <div className="screen">
      <PageHeader
        eyebrow="Chapitre 04 · Sessions"
        title="Supervision et shadowing"
        subtitle="Observation en lecture seule — les modes de prise en main restent indisponibles tant que les garde-fous ADR-0206 ne sont pas validés."
        hints={[
          "L'observation (ADR-0205) est strictement en lecture seule ; cette maquette ne transmet aucune entrée à la cible.",
          "Les modes partagés et exclusifs restent désactivés : canal d'entrée RDP/VNC, attribution des entrées et enregistrements au demandeur réel et à l'administrateur opérateur, bandeau persistant visible avec consentement explicite, et restitution E2E doivent être livrés et testés (ADR-0206).",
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
              <label className="radio-card radio-card--disabled">
                <input
                  type="radio"
                  name="shadow-mode"
                  value="shared"
                  disabled
                  checked={mode === "shared"}
                  onChange={() => setMode("shared")}
                />
                <span>
                  <strong>Contrôle partagé (Shared Take-Over)</strong> — non disponible tant que les prérequis ne sont pas validés.{" "}
                  <Badge tone="warn">Désactivé · ADR-0206</Badge>
                </span>
              </label>
              <label className="radio-card radio-card--disabled">
                <input
                  type="radio"
                  name="shadow-mode"
                  value="exclusive"
                  disabled
                  checked={mode === "exclusive"}
                  onChange={() => setMode("exclusive")}
                />
                <span>
                  <strong>Contrôle exclusif (Exclusive Take-Over)</strong> — non disponible tant que les prérequis ne sont pas validés.{" "}
                  <Badge tone="warn">Désactivé · ADR-0206</Badge>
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

            <Callout tone="warning">Les modes de contrôle partagé et exclusif sont volontairement indisponibles. Ils ne seront réactivés qu'après validation du canal d'entrée RDP/VNC, de l'attribution des entrées/enregistrements aux identités réelles, du bandeau persistant avec consentement explicite et de la restitution E2E (ADR-0206).</Callout>
            {formError ? <Callout tone="danger" role="alert">{formError}</Callout> : null}

            <div className="row">
              <Button type="submit" variant="primary">
                <Eye size={15} /> Préparer l'observation (maquette)
              </Button>
            </div>
            <p className="hint">
              Un défi step-up de démonstration est affiché avant le parcours local. Aucun facteur réel n'est vérifié et aucune demande n'est envoyée au serveur.
            </p>
          </form>
        </Surface>
      ) : null}

      {status === "pending_consent" ? (
        <Surface aria-label="Étape locale de consentement">
          <div className="stack-sm">
            <Callout tone="info">
              Étape de démonstration — <strong>choix de consentement simulé</strong> pour l'observation de {session.requester}. Aucune demande réseau n'a été envoyée et aucune image réelle n'est ouverte.
            </Callout>
            <p className="hint">
              Choisissez un état local pour parcourir les écrans de démonstration :
            </p>
            <div className="row">
              <Button
                variant="primary"
                onClick={() => {
                  setStatus("active");
                  record("État local : consentement de démonstration sélectionné pour l'observation");
                }}
              >
                Consentement de démonstration
              </Button>
              <Button
                variant="danger"
                onClick={() => {
                  setStatus("rejected");
                  record("État local : refus de démonstration sélectionné");
                }}
              >
                Refus de démonstration
              </Button>
              <Button
                onClick={() => {
                  setStatus("expired");
                  record("État local : expiration de démonstration sélectionnée");
                }}
              >
                Laisser expirer (simulé)
              </Button>
              <Button
                onClick={() => {
                  setStatus("ended");
                  record("État local : parcours retiré avant la réponse de démonstration");
                }}
              >
                Retirer la demande (simulé)
              </Button>
            </div>
          </div>
        </Surface>
      ) : null}

      {status === "active" ? (
        <Surface aria-label="Observation en lecture seule simulée">
          <div className="stack-sm">
            <Callout tone={mode === "shadow" ? "success" : "warning"}>
              Observation de démonstration — lecture seule du contenu fictif. Aucune entrée n'est transmise à une cible et aucune session réelle n'est ouverte.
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
              <strong style={{ fontSize: "0.84rem" }}>Aperçu de notification — illustration locale uniquement</strong>
              <p className="secondary small">
                « {session.requester} : {MODE_LABEL[mode]} par <strong>@{ADMIN_NAME}</strong> — mode{" "}
                <strong>{mode === "shadow" ? "Observation" : mode === "shared" ? "Partagé" : "Exclusif"}</strong> —
                motif : {justification.trim()} — ticket {ticket.trim()} — durée maximale {duration} min. »
              </p>
              <p className="hint">
                Illustration statique uniquement : aucun bandeau n'est envoyé à un poste utilisateur et aucune reprise de contrôle n'est exécutée.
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
                Terminer le parcours local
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
                Ajouter un signalement fictif
              </Button>
              <Button variant="ghost" onClick={() => onNavigate("clipboard")}>
                Voir les politiques presse-papiers
              </Button>
            </div>
            <p className="hint">
              En production, chaque transition est décidée et auditée par le serveur. Cette maquette ne démarre aucun flux réel et n'écrit aucun événement d'audit.
            </p>
          </div>
        </Surface>
      ) : null}

      {status === "rejected" ? (
        <Callout tone="danger" role="status">
          Refus de démonstration sélectionné — aucun consentement réel n'a été demandé et aucune image n'a été affichée.
        </Callout>
      ) : null}
      {status === "expired" ? (
        <Callout tone="warning" role="status">
          État « expiré » sélectionné dans la maquette — aucune demande réelle ni intervention n'a eu lieu.
        </Callout>
      ) : null}
      {status === "ended" ? (
        <Callout tone="info" role="status">
          Parcours d'observation terminé dans la maquette — aucune session réelle n'a été modifiée et aucun événement d'audit n'a été écrit.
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
            <h2 className="surface__title">Historique local de démonstration</h2>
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
