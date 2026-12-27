import { useMemo, useState } from "react";
import { Badge, Button, Callout, Input, Label, Select, Surface, Textarea } from "../design/ui";
import { PageHeader } from "../components/PageHeader";
import { PORTAL_RESOURCES } from "../fixtures/portal";

const REQUESTS = [
  { id: "req-2026-1842", resource: "pg-prod-eu-01", protocol: "Base de données", status: "En attente", tone: "warn" as const, submitted: "Aujourd'hui · 09:42", reason: "Diagnostic incident INC-4844" },
  { id: "req-2026-1791", resource: "srv-fin-01", protocol: "RDP", status: "Approuvée", tone: "ok" as const, submitted: "Hier · 16:18", reason: "Clôture mensuelle" },
  { id: "req-2026-1704", resource: "app-k8s-staging", protocol: "Kubernetes", status: "Refusée", tone: "danger" as const, submitted: "23 déc. · 11:06", reason: "Analyse de déploiement" },
];

type Draft = { resourceId: string; resourceName: string; duration: string; ticket: string; justification: string };
type Notice = { tone: "info" | "success" | "warning" | "danger"; text: string };

export function AccessRequestsScreen() {
  const [resourceId, setResourceId] = useState(PORTAL_RESOURCES[0]?.id ?? "");
  const [duration, setDuration] = useState("1h");
  const [ticket, setTicket] = useState("");
  const [justification, setJustification] = useState("");
  const [notice, setNotice] = useState<Notice | null>(null);
  const [reviewOpen, setReviewOpen] = useState(false);
  const [prepared, setPrepared] = useState<Draft | null>(null);
  const [detailsId, setDetailsId] = useState<string | null>(null);
  const selected = useMemo(() => PORTAL_RESOURCES.find((resource) => resource.id === resourceId), [resourceId]);
  const trimmedJustification = justification.trim();
  const canReview = Boolean(selected && trimmedJustification.length >= 12);
  const selectedHistory = REQUESTS.find((request) => request.id === detailsId);

  function resetPreparation() {
    setReviewOpen(false);
    setPrepared(null);
    setNotice(null);
  }

  function updateDraft(update: () => void) {
    update();
    resetPreparation();
  }

  function review(event: React.FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (!selected || trimmedJustification.length < 12) {
      setNotice({ tone: "danger", text: "Vérifiez la ressource et fournissez une justification d'au moins 12 caractères utiles." });
      return;
    }
    setNotice({ tone: "info", text: "Vérifiez le récapitulatif avant de préparer le brouillon local. Aucun envoi n'a lieu à cette étape." });
    setReviewOpen(true);
  }

  function confirmPreparation() {
    if (!selected || trimmedJustification.length < 12) return;
    setPrepared({ resourceId, resourceName: selected.name, duration, ticket: ticket.trim(), justification: trimmedJustification });
    setReviewOpen(false);
    setNotice({ tone: "success", text: "Brouillon de démonstration préparé localement. Aucune demande n'a été envoyée, aucun ticket n'a été vérifié et aucun accès n'a été accordé." });
  }

  return (
    <div className="screen">
      <PageHeader
        eyebrow="Chapitre 19 · Portail"
        title="Demandes d'accès"
        subtitle="Préparer une demande temporaire, la vérifier et suivre les décisions — données de démonstration."
        hints={[
          "Le serveur reste seul décisionnaire : éligibilité, approbations, durée maximale et droits sont revalidés côté backend.",
          "Le ticket est une référence déclarative dans cette maquette ; aucune intégration ITSM ne le vérifie.",
          "Aucune demande réelle n'est soumise et aucun secret ou accès direct à une cible n'est délivré.",
        ]}
      />

      {notice ? <Callout tone={notice.tone} role="status">{notice.text}</Callout> : null}

      <Surface title="Nouvelle demande d'accès" sub="La justification est obligatoire ; les contraintes de durée et de ticket devront être appliquées par la politique serveur.">
        <form className="access-request-form" onSubmit={review}>
          <div className="field">
            <Label htmlFor="request-resource">Ressource autorisée dans le catalogue</Label>
            <Select id="request-resource" value={resourceId} onChange={(event) => updateDraft(() => setResourceId(event.target.value))}>
              {PORTAL_RESOURCES.map((resource) => <option key={resource.id} value={resource.id}>{resource.name} · {resource.kind}</option>)}
            </Select>
            {selected ? <p className="hint">{selected.subtitle} · état : {selected.state === "online" ? "En ligne" : selected.state === "degraded" ? "Dégradée" : selected.state === "offline" ? "Hors ligne" : "Maintenance"}</p> : null}
          </div>
          <div className="access-request-form__row">
            <div className="field">
              <Label htmlFor="request-duration">Durée demandée</Label>
              <Select id="request-duration" value={duration} onChange={(event) => updateDraft(() => setDuration(event.target.value))}>
                <option value="30m">30 minutes</option><option value="1h">1 heure</option><option value="2h">2 heures</option><option value="4h">4 heures</option>
              </Select>
            </div>
            <div className="field">
              <Label htmlFor="request-ticket">Ticket / changement (si requis)</Label>
              <Input id="request-ticket" value={ticket} maxLength={128} placeholder="INC-4844 ou CHG-2041" onChange={(event) => updateDraft(() => setTicket(event.target.value))} />
            </div>
          </div>
          <div className="field">
            <Label htmlFor="request-justification">Justification (12 caractères minimum)</Label>
            <Textarea id="request-justification" rows={4} maxLength={1000} value={justification} placeholder="Décrivez l'intervention, son objectif et le périmètre nécessaire…" onChange={(event) => updateDraft(() => setJustification(event.target.value))} required minLength={12} aria-describedby="request-justification-help" />
            <p id="request-justification-help" className="hint">{trimmedJustification.length}/1000 caractères utiles · espaces de début et de fin ignorés.</p>
          </div>
          <div className="row-between access-request-form__footer">
            <span className="hint">Compte et protocole déterminés par la politique serveur.</span>
            <Button type="submit" variant="primary" disabled={!canReview}>Vérifier la demande</Button>
          </div>
        </form>
      </Surface>

      {reviewOpen ? (
        <Surface title="Vérifier avant préparation" sub="Récapitulatif local : aucune donnée n'a encore été envoyée.">
          <dl className="detail-list access-request-review">
            <dt>Ressource</dt><dd>{selected?.name ?? "—"}</dd>
            <dt>Durée demandée</dt><dd>{duration}</dd>
            <dt>Ticket déclaré</dt><dd className="mono">{ticket.trim() || "Aucune référence"}</dd>
            <dt>Justification</dt><dd>{trimmedJustification}</dd>
          </dl>
          <Callout tone="warning">La disponibilité, la durée autorisée, la référence de ticket et les approbateurs ne sont pas vérifiés par la maquette. La confirmation ci-dessous ne crée qu'un brouillon local.</Callout>
          <div className="row-end">
            <Button onClick={() => setReviewOpen(false)}>Modifier</Button>
            <Button variant="primary" onClick={confirmPreparation}>Confirmer la préparation locale</Button>
          </div>
        </Surface>
      ) : null}

      {prepared ? (
        <Surface title="Brouillon de démonstration préparé" sub="État local uniquement — non transmis et non opposable.">
          <div className="row"><Badge tone="info">Brouillon local</Badge><span className="mono">{prepared.resourceId}</span></div>
          <dl className="detail-list access-request-review">
            <dt>Ressource</dt><dd>{prepared.resourceName}</dd>
            <dt>Durée</dt><dd>{prepared.duration}</dd>
            <dt>Ticket déclaré</dt><dd className="mono">{prepared.ticket || "—"}</dd>
            <dt>Justification</dt><dd>{prepared.justification}</dd>
          </dl>
          <div className="row-end"><Button variant="ghost" onClick={resetPreparation}>Modifier le brouillon</Button></div>
        </Surface>
      ) : null}

      <Surface title="Mes demandes récentes" sub="Historique illustratif ; ces lignes ne sont pas chargées depuis l'API.">
        <div className="access-request-list">
          {REQUESTS.map((request) => (
            <article className="access-request-item" key={request.id}>
              <div className="access-request-item__main">
                <div className="row access-request-item__title"><strong>{request.resource}</strong><Badge tone={request.tone}>{request.status}</Badge></div>
                <p className="hint">{request.protocol} · {request.reason}</p>
                <p className="hint">{request.id} · {request.submitted}</p>
              </div>
              <Button size="sm" variant="subtle" aria-expanded={detailsId === request.id} onClick={() => setDetailsId((id) => id === request.id ? null : request.id)}>{detailsId === request.id ? "Masquer" : "Détails"}</Button>
            </article>
          ))}
        </div>
        {selectedHistory ? (
          <div className="access-request-history-detail" role="region" aria-label={`Détail de ${selectedHistory.id}`}>
            <h3 className="surface__title">Détail de {selectedHistory.id}</h3>
            <dl className="detail-list">
              <dt>Ressource</dt><dd>{selectedHistory.resource}</dd>
              <dt>Type</dt><dd>{selectedHistory.protocol}</dd>
              <dt>État illustratif</dt><dd><Badge tone={selectedHistory.tone}>{selectedHistory.status}</Badge></dd>
              <dt>Justification</dt><dd>{selectedHistory.reason}</dd>
              <dt>Date illustrative</dt><dd>{selectedHistory.submitted}</dd>
            </dl>
            <p className="hint">Aucun détail complémentaire n'est consulté auprès du serveur.</p>
          </div>
        ) : null}
      </Surface>
    </div>
  );
}
