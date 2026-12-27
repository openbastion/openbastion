import { useEffect, useRef, useState } from "react";
import { Badge, Button, Callout, EmptyState, Label, Surface, Textarea } from "../design/ui";
import { Refresh } from "../design/icons";
import { PageHeader } from "../components/PageHeader";
import { PROTOCOL_LABEL } from "../fixtures/sessions";
import { APPROVAL_REQUESTS, type ApprovalRequest } from "../fixtures/security";

type Decision = "approve" | "reject";
type Notice = { tone: "success" | "danger" | "warning" | "info"; text: string };
type DecisionRecord = { id: string; decision: Decision; reason: string };

export function ApprovalScreen() {
  const [pending, setPending] = useState<ApprovalRequest[]>(APPROVAL_REQUESTS);
  const [decided, setDecided] = useState<DecisionRecord[]>([]);
  const [stale, setStale] = useState<ApprovalRequest[]>([]);
  const [confirm, setConfirm] = useState<{ id: string; decision: Decision } | null>(null);
  const [rejectionReason, setRejectionReason] = useState("");
  const [notice, setNotice] = useState<Notice | null>(null);
  const [readCount, setReadCount] = useState(0);
  const [refreshing, setRefreshing] = useState(false);
  const refreshTimer = useRef<number | null>(null);
  const [rateLimited, setRateLimited] = useState(false);

  useEffect(() => () => {
    if (refreshTimer.current !== null) window.clearTimeout(refreshTimer.current);
  }, []);

  function refreshQueue() {
    if (refreshing) return;
    setRefreshing(true);
    refreshTimer.current = window.setTimeout(() => {
      setReadCount((count) => count + 1);
      setRefreshing(false);
      refreshTimer.current = null;
    }, 350);
  }

  const confirmingRequest = pending.find((request) => request.id === confirm?.id);
  const canConfirm = Boolean(confirm && confirmingRequest && !rateLimited && (confirm.decision === "approve" || rejectionReason.trim().length >= 8));

  function beginDecision(request: ApprovalRequest, decision: Decision) {
    setConfirm({ id: request.id, decision });
    setRejectionReason("");
    setNotice(null);
  }

  function decide() {
    if (!confirm || !confirmingRequest || !canConfirm) return;
    const reason = confirm.decision === "reject" ? rejectionReason.trim() : "";
    setPending((items) => items.filter((item) => item.id !== confirm.id));
    setDecided((items) => [...items, { id: confirm.id, decision: confirm.decision, reason }]);
    setConfirm(null);
    setRejectionReason("");
    setNotice({
      tone: "info",
      text: confirm.decision === "approve"
        ? `Décision d'approbation préparée localement pour ${confirmingRequest.requester} (${confirmingRequest.id}). Aucun accès n'est accordé, aucune session n'est créée et rien n'est transmis au serveur.`
        : `Décision de rejet préparée localement pour ${confirmingRequest.requester} (${confirmingRequest.id}). Motif conservé uniquement dans cette maquette ; rien n'est transmis au serveur.`,
    });
  }

  function simulateServerResponse(status: 403 | 409 | 429 | 503) {
    const request = pending[0];
    if (status === 403) {
      setNotice({ tone: "danger", text: "403 — Autorisation refusée. La demande reste en attente ; aucun détail supplémentaire sur les droits ou la ressource n'est exposé." });
      return;
    }
    if (status === 409) {
      if (request) {
        setPending((items) => items.filter((item) => item.id !== request.id));
        setStale((items) => [...items, request]);
        if (confirm?.id === request.id) setConfirm(null);
      }
      setNotice({ tone: "warning", text: request
        ? `409 — État concurrent simulé : ${request.id} a été retirée de la file active après relecture de démonstration. Aucune décision n'a été prise par cet opérateur.`
        : "409 — Aucune demande en attente à réconcilier." });
      return;
    }
    if (status === 429) {
      setRateLimited(true);
      setConfirm(null);
      setNotice({ tone: "warning", text: "429 — Limite d'actions atteinte dans la maquette. Les décisions sont temporairement désactivées ; aucune action n'a été appliquée." });
      return;
    }
    setNotice({ tone: "danger", text: "503 — Service indisponible simulé. La demande reste en attente et aucune décision n'a été enregistrée. Réessayez manuellement après rétablissement." });
  }

  function replay() {
    setPending(APPROVAL_REQUESTS);
    setDecided([]);
    setStale([]);
    setConfirm(null);
    setRejectionReason("");
    setNotice(null);
    setRateLimited(false);
    setReadCount(0);
    setRefreshing(false);
    if (refreshTimer.current !== null) {
      window.clearTimeout(refreshTimer.current);
      refreshTimer.current = null;
    }
  }

  return (
    <div className="screen">
      <PageHeader
        eyebrow="Chapitre 09 · Sécurité"
        title="Demandes à décider"
        subtitle="Approbation de connexion : examiner, justifier et préparer une décision — données simulées."
        hints={[
          "Le serveur décide tout : la liste ne montre que ce que l'appelant peut approuver maintenant, jamais ses propres demandes.",
          "Une approbation ne crée pas une session et ne donne pas directement accès à la cible ; seul le demandeur peut initier sa connexion après validation serveur.",
          "Une décision réelle doit être atomique, autorisée et auditée côté serveur ; les changements concurrents sont traités comme des conflits.",
        ]}
        actions={
          <Button variant="primary" disabled={refreshing} onClick={refreshQueue}>
            <Refresh size={15} /> {refreshing ? "Relecture locale…" : "Relire la file (simulé)"}
          </Button>
        }
      />

      <p className="stat-line" role="status">
        <span className="pulse-dot" style={{ color: "var(--ok)" }} aria-hidden="true" />
        Instantané de démonstration · relectures locales : {readCount}.
      </p>

      {notice ? <Callout tone={notice.tone} role="status">{notice.text}</Callout> : null}
      {rateLimited ? (
        <Callout tone="warning" role="alert">
          Les actions sont bloquées dans ce scénario 429. Utilisez « Réinitialiser le scénario 429 » pour reprendre la démonstration ; aucune temporisation réelle n'est simulée.
          <div className="row" style={{ marginTop: "0.55rem" }}>
            <Button size="sm" onClick={() => { setRateLimited(false); setNotice({ tone: "info", text: "Scénario 429 réinitialisé localement. Les demandes encore en attente peuvent être examinées." }); }}>Réinitialiser le scénario 429</Button>
          </div>
        </Callout>
      ) : null}

      {pending.length === 0 ? (
        <EmptyState>
          <p>Aucune demande active dans cette file de démonstration.</p>
          <Button variant="primary" onClick={replay}>Réinitialiser la maquette</Button>
        </EmptyState>
      ) : (
        <div className="request-list">
          {pending.map((request) => {
            const confirming = confirm?.id === request.id ? confirm : null;
            return (
              <article key={request.id} className="request-card" aria-label={`Demande de ${request.requester}`}>
                <header className="request-card__head">
                  <div className="min-w-0">
                    <h2 className="request-card__title">{request.account} <span className="muted">— {request.requester}</span></h2>
                    <p className="request-card__id">Identifiant {request.id}</p>
                  </div>
                  <div className="row">
                    <Badge tone={request.kind === "urgence" ? "danger" : "info"} dot>{request.kind === "urgence" ? "Urgence (break-glass)" : "Demande ordinaire"}</Badge>
                    <Badge tone="neutral">{PROTOCOL_LABEL[request.protocol]}</Badge>
                  </div>
                </header>

                <dl className="detail-list">
                  <dt>Compte</dt><dd>{request.account} <span className="muted">({request.accountId})</span></dd>
                  <dt>Demandeur</dt><dd>{request.requester} <span className="muted">({request.requesterId})</span></dd>
                  <dt>Protocole</dt><dd>{PROTOCOL_LABEL[request.protocol]}</dd>
                  <dt>Justification</dt><dd>{request.justification}</dd>
                  <dt>Référence</dt><dd className="mono">{request.reference}</dd>
                  <dt>Échéance</dt><dd className="tabular">{request.expiresAt}</dd>
                </dl>

                {confirming ? (
                  <div className="confirm-box" role="group" aria-label="Confirmation de la décision">
                    <strong>{confirming.decision === "approve" ? "Préparer l'approbation ?" : "Préparer le rejet ?"}</strong>
                    <p>{confirming.decision === "approve"
                      ? `La maquette retirera ${request.id} de la file active et enregistrera une décision locale. Aucun accès ne sera créé.`
                      : `La maquette enregistrera un rejet local pour ${request.requester}. Le motif est obligatoire et ne sera pas transmis.`}</p>
                    {confirming.decision === "reject" ? (
                      <div className="field">
                        <Label htmlFor={`reject-reason-${request.id}`}>Motif du rejet (8 caractères minimum)</Label>
                        <Textarea id={`reject-reason-${request.id}`} rows={3} maxLength={500} value={rejectionReason} onChange={(event) => setRejectionReason(event.target.value)} placeholder="Expliquez la raison du rejet…" required minLength={8} />
                        <p className="hint">{rejectionReason.trim().length}/500 caractères</p>
                      </div>
                    ) : null}
                    <div className="row-end">
                      <Button size="sm" onClick={() => setConfirm(null)}>Annuler</Button>
                      <Button size="sm" variant={confirming.decision === "approve" ? "primary" : "danger"} disabled={!canConfirm} onClick={decide}>
                        {confirming.decision === "approve" ? "Confirmer dans la maquette" : "Confirmer le rejet local"}
                      </Button>
                    </div>
                  </div>
                ) : (
                  <div className="row">
                    <Button variant="primary" disabled={rateLimited} onClick={() => beginDecision(request, "approve")}>Approuver</Button>
                    <Button variant="danger" disabled={rateLimited} onClick={() => beginDecision(request, "reject")}>Rejeter</Button>
                  </div>
                )}
              </article>
            );
          })}
        </div>
      )}

      <Surface aria-label="Scénarios de réponse serveur">
        <div className="stack-sm">
          <h2 className="surface__title">Tester les réponses serveur</h2>
          <p className="hint">Ces commandes injectent un état de démonstration. Elles ne contactent aucun service et ne modifient jamais un compte réel.</p>
          <div className="row">
            <Button size="sm" onClick={() => simulateServerResponse(403)}>403 — interdit</Button>
            <Button size="sm" onClick={() => simulateServerResponse(409)}>409 — conflit</Button>
            <Button size="sm" onClick={() => simulateServerResponse(429)} disabled={rateLimited}>429 — limite</Button>
            <Button size="sm" onClick={() => simulateServerResponse(503)}>503 — indisponible</Button>
          </div>
        </div>
      </Surface>

      {stale.length > 0 ? (
        <Surface aria-label="Demandes réconciliées">
          <div className="stack-sm">
            <h2 className="surface__title">Demandes sorties de la file active</h2>
            <p className="hint">État concurrent simulé : ces demandes ne sont plus proposées à une décision locale.</p>
            <ul className="decision-list">
              {stale.map((request) => <li key={request.id}><Badge tone="warn">État modifié</Badge><span className="mono break">{request.id}</span><span>{request.requester}</span></li>)}
            </ul>
          </div>
        </Surface>
      ) : null}

      {decided.length > 0 ? (
        <Surface aria-label="Décisions prises dans la maquette">
          <div className="stack-sm">
            <h2 className="surface__title">Décisions locales préparées</h2>
            <p className="hint">Historique éphémère de cette démonstration, non transmis au backend et non opposable.</p>
            <ul className="decision-list">
              {decided.map((entry) => (
                <li key={entry.id}>
                  <Badge tone={entry.decision === "approve" ? "info" : "danger"}>{entry.decision === "approve" ? "Approbation préparée" : "Rejet préparé"}</Badge>
                  <span className="mono break">{entry.id}</span>
                  {entry.reason ? <span className="hint">Motif : {entry.reason}</span> : null}
                </li>
              ))}
            </ul>
          </div>
        </Surface>
      ) : null}

      <div className="row-end">
        <Button variant="ghost" size="sm" onClick={replay}>Réinitialiser tous les scénarios</Button>
      </div>
    </div>
  );
}
