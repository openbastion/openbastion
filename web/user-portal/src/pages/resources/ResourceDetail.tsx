import { useEffect, useMemo, useState } from "react";
import { useNavigate, useParams } from "react-router";
import { Alert, Badge, Button, mutedTextClass } from "@openbastion/ui";
import type { Api } from "../../shared/api";
import { whyClosed } from "../../shared/conditions";
import { text } from "../../shared/text";
import { CatalogueProblem } from "./CatalogueProblem";
import { useFavorites } from "./favorites";
import { loadPage, type MySession } from "../sessions/sessions";
import { ResumeSessionAction } from "../sessions/ResumeSessionAction";
import type { Catalogue } from "./catalogue";
import { portalCardClass, portalActionsClass, portalIdentityClass, portalResourcesClass, portalSectionHeadClass } from "../../app/portal-classes";

// One resource of the caller's catalogue, at its own address (ADR-0137, ADR-0183). Everything it
// shows comes from GET /me/accounts and the caller's own sessions: the portal knows neither the
// target's address nor the account's secret, and no policy detail is exposed to it — the
// Authorization Service decides at each request. A resource that is not in the catalogue is not
// described: the page does not say whether it exists (ADR-0161).
type SessionRead = { phase: "loading" } | { phase: "ready"; sessions: MySession[] } | { phase: "unavailable" };

export function ResourceDetail({ api, requester, catalogue, onSignOut, onBack }: {
  api: Api;
  requester: string;
  catalogue: Catalogue;
  onSignOut: () => void;
  onBack: () => void;
}) {
  const { resourceId = "" } = useParams();
  const navigate = useNavigate();
  const favorites = useFavorites(requester);
  const [read, setRead] = useState<SessionRead>({ phase: "loading" });

  useEffect(() => {
    const ctl = new AbortController();
    setRead({ phase: "loading" });
    Promise.all([
      loadPage(api, requester, "active", "", ctl.signal),
      loadPage(api, requester, "pending_approval", "", ctl.signal),
    ]).then((pages) => {
      if (ctl.signal.aborted) return;
      if (pages.some((page) => page === null)) { setRead({ phase: "unavailable" }); return; }
      setRead({ phase: "ready", sessions: pages.flatMap((page) => page?.sessions ?? []) });
    }).catch(() => { if (!ctl.signal.aborted) setRead({ phase: "unavailable" }); });
    return () => ctl.abort();
  }, [api, requester]);

  const account = catalogue.status === "ready" ? catalogue.accounts.find((a) => a.id === resourceId) : undefined;
  const session = useMemo(() => read.phase === "ready" ? read.sessions.find((s) => s.privilegedAccountId === resourceId) : undefined, [read, resourceId]);
  const t = text.resource;
  const title = account?.name || account?.id || resourceId;

  return (
    <section className={`${portalCardClass} ${portalResourcesClass}`} aria-labelledby="portal-resource-title" aria-busy={catalogue.status === "loading"}>
      <div className={portalSectionHeadClass}>
        <h1 id="portal-resource-title">{catalogue.status === "ready" && account ? title : t.title}</h1>
        <Button type="button" variant="secondary" onClick={onBack}>{t.back}</Button>
      </div>
      {catalogue.status === "loading" ? <p role="status">{text.resources.loading}</p> : null}
      {catalogue.status !== "loading" && catalogue.status !== "ready" ? <CatalogueProblem status={catalogue.status} onSignOut={onSignOut} /> : null}
      {catalogue.status === "ready" && !account ? <Alert tone="warning">{t.missing}</Alert> : null}
      {account ? (
        <>
          <dl className={portalIdentityClass}>
            <dt>{t.name}</dt><dd>{account.name || "—"}</dd>
            <dt>{t.id}</dt><dd><code>{account.id}</code></dd>
            <dt>{t.protocol}</dt><dd><Badge tone="neutral">{account.protocol.toUpperCase()}</Badge></dd>
            <dt>{t.approval}</dt><dd>{account.approvalRequired ? <Badge tone="warning">{t.approvalRequired}</Badge> : <Badge tone="neutral">{t.approvalNone}</Badge>}</dd>
          </dl>
          <div className={portalActionsClass}>
            <Button
              type="button"
              variant="ghost"
              aria-pressed={favorites.ids.has(account.id)}
              aria-label={favorites.ids.has(account.id) ? text.resources.unfavorite : text.resources.favorite}
              onClick={() => favorites.toggle(account.id)}
            >
              {favorites.ids.has(account.id) ? "★" : "☆"} {favorites.ids.has(account.id) ? text.resources.unfavorite : text.resources.favorite}
            </Button>
          </div>
          <h2>{t.conditions}</h2>
          {account.unmet ? <Alert tone="warning">{text.conditions.now(whyClosed(account.unmet))}</Alert> : null}
          <p>{account.approvalRequired ? t.conditionsApproval : t.conditionsNone}</p>
          <p className={mutedTextClass}>{t.decidedByServer}</p>
          {read.phase === "loading" ? <p role="status">{text.sessions.loading}</p> : null}
          {read.phase === "unavailable" ? <p className={mutedTextClass}>{text.resources.actionUnavailable}</p> : null}
          {read.phase === "ready" ? (
            session?.status === "active" ? (
              <Alert tone="info">
                <p>{t.sessionActive}</p>
                <div className={portalActionsClass}>
                  <ResumeSessionAction api={api} session={session} accountName={title} />
                  <Button type="button" variant="secondary" onClick={() => navigate(`/sessions/${encodeURIComponent(session.id)}`)}>{t.openSession}</Button>
                </div>
              </Alert>
            ) : session?.status === "pending_approval" ? (
              <Alert tone="warning">
                <p>{t.sessionPending}</p>
                <Button type="button" variant="secondary" onClick={() => navigate(`/requests/${encodeURIComponent(session.id)}`)}>{t.followRequest}</Button>
              </Alert>
            ) : (
              <Button type="button" variant="primary" onClick={() => navigate(`/requests?account=${encodeURIComponent(account.id)}`)}>{t.requestAccess}</Button>
            )
          ) : null}
        </>
      ) : null}
    </section>
  );
}
