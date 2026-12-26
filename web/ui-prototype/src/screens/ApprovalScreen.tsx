import { useState } from "react";
import { Badge, Button, Callout, EmptyState, Surface } from "../design/ui";
import { Refresh } from "../design/icons";
import { PageHeader } from "../components/PageHeader";
import { PROTOCOL_LABEL } from "../fixtures/sessions";
import { APPROVAL_REQUESTS, type ApprovalRequest } from "../fixtures/security";

type Decision = "approve" | "reject";
type Notice = { tone: "success" | "danger" | "warning" | "info"; text: string };

export function ApprovalScreen() {
  const [pending, setPending] = useState<ApprovalRequest[]>(APPROVAL_REQUESTS);
  const [decided, setDecided] = useState<{ id: string; decision: Decision }[]>([]);
  const [confirm, setConfirm] = useState<{ id: string; decision: Decision } | null>(null);
  const [notice, setNotice] = useState<Notice | null>(null);
  const [readCount, setReadCount] = useState(0);

  function decide(request: ApprovalRequest, decision: Decision) {
    setPending((items) => items.filter((item) => item.id !== request.id));
    setDecided((items) => [...items, { id: request.id, decision }]);
    setConfirm(null);
    setNotice(
      decision === "approve"
        ? {
            tone: "success",
            text: `Demande approuvée (simulé) — la session de ${request.requester} sur ${request.account} est active pour la durée demandée, à partir de maintenant.`,
          }
        : {
            tone: "danger",
            text: `Demande rejetée (simulé) — la demande de ${request.requester} sur ${request.account} est refusée définitivement.`,
          },
    );
  }

  function replay() {
    setPending(APPROVAL_REQUESTS);
    setDecided([]);
    setConfirm(null);
    setNotice(null);
  }

  return (
    <div className="screen">
      <PageHeader
        eyebrow="Chapitre 09 · Sécurité"
        title="Demandes à décider"
        subtitle="Approbation de connexion : décider une demande de session — données simulées."
        hints={[
          "Le serveur décide tout : la liste ne montre que ce que l'appelant peut approuver maintenant, jamais ses propres demandes.",
          "Approuver ne donne pas accès à la session : seul le demandeur peut s'y connecter.",
        ]}
        actions={
          <Button variant="primary" onClick={() => setReadCount((count) => count + 1)}>
            <Refresh size={15} /> Actualiser (simulé)
          </Button>
        }
      />

      <p className="stat-line" role="status">
        <span className="pulse-dot" style={{ color: "var(--ok)" }} aria-hidden="true" />
        Dernière lecture : 21:47:12 (simulée). Actualisée {readCount} fois dans cette maquette.
      </p>

      {notice ? (
        <Callout tone={notice.tone} role="status">
          {notice.text}
        </Callout>
      ) : null}

      {pending.length === 0 ? (
        <EmptyState>
          <p>Aucune demande ne vous attend.</p>
          <Button variant="primary" onClick={replay}>
            Rejouer la maquette
          </Button>
        </EmptyState>
      ) : (
        <div className="request-list">
          {pending.map((request) => {
            const confirming = confirm?.id === request.id ? confirm : null;
            return (
              <article key={request.id} className="request-card" aria-label={`Demande de ${request.requester}`}>
                <header className="request-card__head">
                  <div className="min-w-0">
                    <h2 className="request-card__title">
                      {request.account} <span className="muted">— {request.requester}</span>
                    </h2>
                    <p className="request-card__id">Identifiant {request.id}</p>
                  </div>
                  <div className="row">
                    <Badge tone={request.kind === "urgence" ? "danger" : "info"} dot>
                      {request.kind === "urgence" ? "Urgence (break-glass)" : "Demande ordinaire"}
                    </Badge>
                    <Badge tone="neutral">{PROTOCOL_LABEL[request.protocol]}</Badge>
                  </div>
                </header>

                <dl className="detail-list">
                  <dt>Compte</dt>
                  <dd>
                    {request.account} <span className="muted">({request.accountId})</span>
                  </dd>
                  <dt>Demandeur</dt>
                  <dd>
                    {request.requester} <span className="muted">({request.requesterId})</span>
                  </dd>
                  <dt>Protocole</dt>
                  <dd>{PROTOCOL_LABEL[request.protocol]}</dd>
                  <dt>Justification</dt>
                  <dd>{request.justification}</dd>
                  <dt>Référence</dt>
                  <dd className="mono">{request.reference}</dd>
                  <dt>Échéance</dt>
                  <dd className="tabular">{request.expiresAt}</dd>
                </dl>

                {confirming ? (
                  <div
                    className="confirm-box"
                    role="group"
                    aria-label="Confirmation de la décision"
                  >
                    <strong>
                      {confirming.decision === "approve" ? "Approuver la demande ?" : "Rejeter la demande ?"}
                    </strong>
                    <p>
                      {confirming.decision === "approve"
                        ? `La session deviendra active pour la durée demandée, à partir de maintenant, pour ${request.requester} sur ${request.account}.`
                        : `La demande sera refusée définitivement. ${request.requester} devra en créer une nouvelle.`}
                    </p>
                    <div className="row-end">
                      <Button size="sm" onClick={() => setConfirm(null)}>
                        Annuler
                      </Button>
                      <Button
                        size="sm"
                        variant={confirming.decision === "approve" ? "primary" : "danger"}
                        onClick={() => decide(request, confirming.decision)}
                      >
                        {confirming.decision === "approve" ? "Confirmer l'approbation" : "Confirmer le rejet"}
                      </Button>
                    </div>
                  </div>
                ) : (
                  <div className="row">
                    <Button variant="primary" onClick={() => setConfirm({ id: request.id, decision: "approve" })}>
                      Approuver
                    </Button>
                    <Button variant="danger" onClick={() => setConfirm({ id: request.id, decision: "reject" })}>
                      Rejeter
                    </Button>
                  </div>
                )}
              </article>
            );
          })}
        </div>
      )}

      <Surface aria-label="Refus serveur simulés">
        <div className="stack-sm">
          <h2 className="surface__title">Simuler un refus serveur</h2>
          <p className="hint">
            Une décision par clic, jamais renvoyée d'elle-même. Ces boutons montrent les réponses d'erreur sans modifier
            la liste (sauf 409, où la liste est relue).
          </p>
          <div className="row">
            <Button
              size="sm"
              onClick={() =>
                setNotice({
                  tone: "danger",
                  text: "403 — Vous n'avez pas ce droit : votre propre demande, ou politique d'approbation absente. Aucun détail sur la ressource n'est donné.",
                })
              }
            >
              403 — refus
            </Button>
            <Button
              size="sm"
              onClick={() =>
                setNotice({
                  tone: "warning",
                  text: "409 — État changé ailleurs : la demande n'attend plus de décision. La liste est relue avant toute nouvelle action.",
                })
              }
            >
              409 — état changé
            </Button>
            <Button
              size="sm"
              onClick={() =>
                setNotice({
                  tone: "warning",
                  text: "429 — Trop d'actions de session en peu de temps : réessayer après le délai donné.",
                })
              }
            >
              429 — trop d'actions
            </Button>
            <Button
              size="sm"
              onClick={() =>
                setNotice({
                  tone: "danger",
                  text: "503 — Service indisponible : la décision n'a pas été prise ; la demande attend toujours. Réessai manuel.",
                })
              }
            >
              503 — indisponible
            </Button>
          </div>
        </div>
      </Surface>

      {decided.length > 0 ? (
        <Surface aria-label="Décisions prises dans la maquette">
          <div className="stack-sm">
            <h2 className="surface__title">Décisions prises dans cette maquette (simulé)</h2>
            <ul className="decision-list">
              {decided.map((entry, index) => (
                <li key={`${entry.id}-${index}`}>
                  <Badge tone={entry.decision === "approve" ? "ok" : "danger"}>
                    {entry.decision === "approve" ? "Approuvée" : "Rejetée"}
                  </Badge>
                  <span className="mono break">{entry.id}</span>
                </li>
              ))}
            </ul>
            {pending.length === 0 ? (
              <div className="row-end">
                <Button variant="ghost" size="sm" onClick={replay}>
                  Rejouer la maquette
                </Button>
              </div>
            ) : null}
          </div>
        </Surface>
      ) : null}
    </div>
  );
}
