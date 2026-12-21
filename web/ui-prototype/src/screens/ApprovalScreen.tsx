import { useState } from "react";
import {
  Alert,
  AppPage,
  Badge,
  Button,
  cn,
  detailListClass,
  emptyStateClass,
  hintClass,
  panelClass,
  surfaceClass,
} from "@openbastion/ui";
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
    <AppPage
      title="Demandes à décider"
      subtitle="Approbation de connexion : décider une demande de session — données simulées."
      hints={[
        "Le serveur décide tout : la liste ne montre que ce que l'appelant peut approuver maintenant, jamais ses propres demandes.",
        "Approuver ne donne pas accès à la session : seul le demandeur peut s'y connecter.",
      ]}
      actions={
        <Button onClick={() => setReadCount((count) => count + 1)}>Actualiser (simulé)</Button>
      }
    >
      <p className={hintClass} role="status">
        Dernière lecture : 21:47:12 (simulée). Actualisée {readCount} fois dans cette maquette.
      </p>

      {notice ? <Alert tone={notice.tone}>{notice.text}</Alert> : null}

      {pending.length === 0 ? (
        <div className={emptyStateClass}>
          <div className="grid justify-items-center gap-2">
            <p className="m-0">Aucune demande ne vous attend.</p>
            <Button onClick={replay}>Rejouer la maquette</Button>
          </div>
        </div>
      ) : (
        <div className="grid gap-4">
          {pending.map((request) => {
            const confirming = confirm?.id === request.id ? confirm : null;
            return (
              <article key={request.id} className={surfaceClass} aria-label={`Demande de ${request.requester}`}>
                <div className={`${panelClass} grid gap-3`}>
                  <header className="flex flex-wrap items-center justify-between gap-2">
                    <div className="min-w-0">
                      <h2 className="m-0 text-[0.95rem] font-semibold text-fg">
                        {request.account} <span className="text-fg-secondary">— {request.requester}</span>
                      </h2>
                      <p className="m-0 text-[0.78rem] text-fg-secondary">
                        Identifiant <span className="font-mono">{request.id}</span>
                      </p>
                    </div>
                    <div className="flex flex-wrap items-center gap-2">
                      <Badge tone={request.kind === "urgence" ? "danger" : "info"}>
                        {request.kind === "urgence" ? "Urgence (break-glass)" : "Demande ordinaire"}
                      </Badge>
                      <Badge tone="neutral">{PROTOCOL_LABEL[request.protocol]}</Badge>
                    </div>
                  </header>

                  <dl className={detailListClass}>
                    <dt>Compte</dt>
                    <dd className="m-0">{request.account} <span className="text-fg-secondary">({request.accountId})</span></dd>
                    <dt>Demandeur</dt>
                    <dd className="m-0">{request.requester} <span className="text-fg-secondary">({request.requesterId})</span></dd>
                    <dt>Protocole</dt>
                    <dd className="m-0">{PROTOCOL_LABEL[request.protocol]}</dd>
                    <dt>Justification</dt>
                    <dd className="m-0">{request.justification}</dd>
                    <dt>Référence</dt>
                    <dd className="m-0">{request.reference}</dd>
                    <dt>Échéance</dt>
                    <dd className="m-0 tabular-nums">{request.expiresAt}</dd>
                  </dl>

                  {confirming ? (
                    <div className="grid gap-2 rounded-md border border-warning bg-warning-subtle p-3" role="group" aria-label="Confirmation de la décision">
                      <strong className="text-[0.88rem] text-fg">
                        {confirming.decision === "approve" ? "Approuver la demande ?" : "Rejeter la demande ?"}
                      </strong>
                      <p className="m-0 text-[0.84rem] text-fg-secondary">
                        {confirming.decision === "approve"
                          ? `La session deviendra active pour la durée demandée, à partir de maintenant, pour ${request.requester} sur ${request.account}.`
                          : `La demande sera refusée définitivement. ${request.requester} devra en créer une nouvelle.`}
                      </p>
                      <div className="flex flex-wrap justify-end gap-2">
                        <Button onClick={() => setConfirm(null)}>Annuler</Button>
                        <Button
                          variant={confirming.decision === "approve" ? "primary" : "danger"}
                          onClick={() => decide(request, confirming.decision)}
                        >
                          {confirming.decision === "approve" ? "Confirmer l'approbation" : "Confirmer le rejet"}
                        </Button>
                      </div>
                    </div>
                  ) : (
                    <div className="flex flex-wrap gap-2">
                      <Button variant="primary" onClick={() => setConfirm({ id: request.id, decision: "approve" })}>
                        Approuver
                      </Button>
                      <Button variant="danger" onClick={() => setConfirm({ id: request.id, decision: "reject" })}>
                        Rejeter
                      </Button>
                    </div>
                  )}
                </div>
              </article>
            );
          })}
        </div>
      )}

      <section className={surfaceClass} aria-label="Refus serveur simulés">
        <div className={`${panelClass} grid gap-3`}>
          <h2 className="m-0 text-[0.95rem] font-semibold text-fg">Simuler un refus serveur</h2>
          <p className={hintClass}>
            Une décision par clic, jamais renvoyée d'elle-même. Ces boutons montrent les réponses d'erreur sans modifier la
            liste (sauf 409, où la liste est relue).
          </p>
          <div className="flex flex-wrap gap-2">
            <Button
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
      </section>

      {decided.length > 0 ? (
        <section className={surfaceClass} aria-label="Décisions prises dans la maquette">
          <div className={`${panelClass} grid gap-2`}>
            <h2 className="m-0 text-[0.95rem] font-semibold text-fg">Décisions prises dans cette maquette (simulé)</h2>
            <ul className="m-0 grid list-none gap-1 p-0 text-[0.84rem]">
              {decided.map((entry, index) => (
                <li key={`${entry.id}-${index}`} className="flex flex-wrap items-center gap-2">
                  <Badge tone={entry.decision === "approve" ? "success" : "danger"}>
                    {entry.decision === "approve" ? "Approuvée" : "Rejetée"}
                  </Badge>
                  <span className="font-mono break-all">{entry.id}</span>
                </li>
              ))}
            </ul>
          </div>
        </section>
      ) : null}

      {decided.length > 0 && pending.length === 0 ? (
        <div className={cn("flex justify-end")}>
          <Button variant="ghost" onClick={replay}>Rejouer la maquette</Button>
        </div>
      ) : null}
    </AppPage>
  );
}
