import { useMemo, useState } from "react";
import { Badge, Button, Callout, Input, Label, Select, Surface, Textarea } from "../design/ui";
import { PageHeader } from "../components/PageHeader";
import { PORTAL_RESOURCES } from "../fixtures/portal";

const REQUESTS = [
  { id: "req-2026-1842", resource: "pg-prod-eu-01", protocol: "Base de données", status: "En attente", tone: "warn" as const, submitted: "Aujourd'hui · 09:42", reason: "Diagnostic incident INC-4844" },
  { id: "req-2026-1791", resource: "srv-fin-01", protocol: "RDP", status: "Approuvée", tone: "ok" as const, submitted: "Hier · 16:18", reason: "Clôture mensuelle" },
  { id: "req-2026-1704", resource: "app-k8s-staging", protocol: "Kubernetes", status: "Refusée", tone: "danger" as const, submitted: "23 déc. · 11:06", reason: "Analyse de déploiement" },
];

export function AccessRequestsScreen() {
  const [resourceId, setResourceId] = useState(PORTAL_RESOURCES[0]?.id ?? "");
  const [duration, setDuration] = useState("1h");
  const [ticket, setTicket] = useState("");
  const [justification, setJustification] = useState("");
  const [notice, setNotice] = useState<string | null>(null);
  const [submitted, setSubmitted] = useState(false);
  const selected = useMemo(() => PORTAL_RESOURCES.find((resource) => resource.id === resourceId), [resourceId]);

  function submit(event: React.FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (!selected || justification.trim().length < 12) return;
    setSubmitted(true);
    setNotice(`Demande de démonstration préparée pour ${selected.name}. Aucune requête n'a été envoyée au serveur.`);
  }

  return (
    <div className="screen">
      <PageHeader
        eyebrow="Chapitre 19 · Portail"
        title="Demandes d'accès"
        subtitle="Demander un accès temporaire à une ressource et suivre les décisions — données de démonstration."
        hints={[
          "Le serveur reste seul décisionnaire : éligibilité, approbations, durée maximale et droits sont revalidés côté backend.",
          "Cette maquette ne soumet aucune demande réelle et ne délivre aucun secret ni accès direct à une cible.",
        ]}
      />

      {notice ? <Callout tone="info" role="status">{notice}</Callout> : null}

      <Surface title="Nouvelle demande d'accès" sub="La justification est obligatoire ; la référence de ticket dépend de la politique de la ressource.">
        <form className="access-request-form" onSubmit={submit}>
          <div className="field">
            <Label htmlFor="request-resource">Ressource autorisée dans le catalogue</Label>
            <Select id="request-resource" value={resourceId} onChange={(event) => { setResourceId(event.target.value); setSubmitted(false); }}>
              {PORTAL_RESOURCES.map((resource) => <option key={resource.id} value={resource.id}>{resource.name} · {resource.kind}</option>)}
            </Select>
            {selected ? <p className="hint">{selected.subtitle} · état : {selected.state === "online" ? "En ligne" : selected.state === "degraded" ? "Dégradée" : selected.state === "offline" ? "Hors ligne" : "Maintenance"}</p> : null}
          </div>
          <div className="access-request-form__row">
            <div className="field">
              <Label htmlFor="request-duration">Durée demandée</Label>
              <Select id="request-duration" value={duration} onChange={(event) => setDuration(event.target.value)}>
                <option value="30m">30 minutes</option><option value="1h">1 heure</option><option value="2h">2 heures</option><option value="4h">4 heures</option>
              </Select>
            </div>
            <div className="field">
              <Label htmlFor="request-ticket">Ticket / changement (si requis)</Label>
              <Input id="request-ticket" value={ticket} maxLength={128} placeholder="INC-4844 ou CHG-2041" onChange={(event) => setTicket(event.target.value)} />
            </div>
          </div>
          <div className="field">
            <Label htmlFor="request-justification">Justification (12 caractères minimum)</Label>
            <Textarea id="request-justification" rows={4} maxLength={1000} value={justification} placeholder="Décrivez l'intervention, son objectif et le périmètre nécessaire…" onChange={(event) => { setJustification(event.target.value); setSubmitted(false); }} required minLength={12} />
            <p className="hint">{justification.trim().length}/1000 caractères · la demande réelle devra être horodatée et auditée.</p>
          </div>
          <div className="row-between access-request-form__footer">
            <span className="hint">Compte et protocole déterminés par la politique serveur.</span>
            <Button type="submit" variant="primary" disabled={!selected || justification.trim().length < 12}>Préparer la demande</Button>
          </div>
          {submitted ? <Callout tone="success" role="status">Formulaire valide pour la démonstration. Aucun accès n'est accordé et aucune demande n'a été créée.</Callout> : null}
        </form>
      </Surface>

      <Surface title="Mes demandes récentes" sub="Historique illustratif ; les décisions réelles doivent être relues depuis l'API.">
        <div className="access-request-list">
          {REQUESTS.map((request) => (
            <article className="access-request-item" key={request.id}>
              <div className="access-request-item__main">
                <div className="row access-request-item__title"><strong>{request.resource}</strong><Badge tone={request.tone}>{request.status}</Badge></div>
                <p className="hint">{request.protocol} · {request.reason}</p>
                <p className="hint">{request.id} · {request.submitted}</p>
              </div>
              <Button size="sm" variant="subtle" onClick={() => setNotice(`${request.id} : détail de démonstration uniquement ; aucune donnée serveur n'est consultée.`)}>Détails</Button>
            </article>
          ))}
        </div>
      </Surface>
    </div>
  );
}
