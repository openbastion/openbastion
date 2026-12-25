import { useEffect, useState } from "react";
import { useParams } from "react-router";
import { Alert, Badge, Button, mutedTextClass } from "@openbastion/ui";
import { ApiError, type Api } from "../../shared/api";
import { text } from "../../shared/text";
import { localeCode } from "../../shared/i18n/language";
import { loadOwnSession, statusTone, type MySession } from "../sessions/sessions";
import { timelineOf } from "./timeline";
import { portalCardClass, portalActionsClass, portalIdentityClass, portalResourcesClass, portalSectionHeadClass, portalTimelineClass } from "../../app/portal-classes";

// One request of the caller, at its own address (ADR-0137, ADR-0183): the session the Broker
// recorded, read back with GET /sessions/{id} — the requester may always read their own. The
// timeline comes from what the API returned and nothing else (UP-03): no step is invented, and a
// decision is shown only when the server dated it.
type View =
  | { phase: "loading" }
  | { phase: "ready"; session: MySession }
  | { phase: "missing" }
  | { phase: "expired" }
  | { phase: "unavailable" };

const when = () => new Intl.DateTimeFormat(localeCode(), { dateStyle: "short", timeStyle: "short" });

export function RequestDetail({ api, requester, accountNames, onSignOut, onBack, onSessions }: {
  api: Api;
  requester: string;
  accountNames: ReadonlyMap<string, string>;
  onSignOut: () => void;
  onBack: () => void;
  onSessions: () => void;
}) {
  const { requestId = "" } = useParams();
  const [view, setView] = useState<View>({ phase: "loading" });

  useEffect(() => {
    const ctl = new AbortController();
    setView({ phase: "loading" });
    loadOwnSession(api, requester, requestId, ctl.signal)
      .then((read) => {
        if (ctl.signal.aborted) return;
        if (read === "missing") setView({ phase: "missing" });
        else if (read === "expired") setView({ phase: "expired" });
        else if (read === "unavailable") setView({ phase: "unavailable" });
        else setView({ phase: "ready", session: read });
      })
      .catch((err) => { if (!ctl.signal.aborted) setView(err instanceof ApiError && err.status === 401 ? { phase: "expired" } : { phase: "unavailable" }); });
    return () => ctl.abort();
  }, [api, requester, requestId]);

  const t = text.requestDetail;
  return (
    <section className={`${portalCardClass} ${portalResourcesClass}`} aria-labelledby="portal-request-detail-title" aria-busy={view.phase === "loading"}>
      <div className={portalSectionHeadClass}>
        <h1 id="portal-request-detail-title">{t.title}</h1>
        <Button type="button" variant="secondary" onClick={onBack}>{t.back}</Button>
      </div>
      {view.phase === "loading" ? <p role="status">{t.loading}</p> : null}
      {view.phase === "expired" ? <Alert tone="warning">{text.catalogue.expired} <Button type="button" variant="ghost" onClick={onSignOut}>{text.catalogue.signInAgain}</Button></Alert> : null}
      {view.phase === "missing" ? <Alert tone="warning">{t.missing} <span className={mutedTextClass}>{t.missingHelp}</span></Alert> : null}
      {view.phase === "unavailable" ? <Alert tone="danger">{text.sessions.errors.listUnavailable}</Alert> : null}
      {view.phase === "ready" ? <RequestBody session={view.session} accountName={accountNames.get(view.session.privilegedAccountId) || view.session.privilegedAccountId} onBack={onBack} onSessions={onSessions} /> : null}
    </section>
  );
}

function RequestBody({ session, accountName, onBack, onSessions }: { session: MySession; accountName: string; onBack: () => void; onSessions: () => void }) {
  const t = text.requestDetail;
  return (
    <>
      <dl className={portalIdentityClass}>
        <dt>{t.account}</dt><dd>{accountName} <code>{session.privilegedAccountId}</code></dd>
        <dt>{t.status}</dt><dd><Badge tone={statusTone[session.status]}>{text.sessions.status[session.status]}</Badge>{session.breakGlass ? <> <Badge tone="warning">{text.sessions.breakGlass}</Badge></> : null}{session.onBehalfOf ? <> <Badge tone="info">{text.sessions.adminInitiated}</Badge></> : null}</dd>
        {session.onBehalfOf ? <><dt>{text.sessions.openedBy}</dt><dd><code>{session.requestedBy}</code></dd></> : null}
        <dt>{t.justification}</dt><dd>{session.justification || "—"}</dd>
        <dt>{t.ticket}</dt><dd>{session.ticket ? <code>{session.ticket}</code> : "—"}</dd>
        <dt>{t.createdAt}</dt><dd>{session.createdAt ? <time dateTime={session.createdAt}>{when().format(new Date(session.createdAt))}</time> : "—"}</dd>
        <dt>{t.deadline}</dt><dd><time dateTime={session.expiresAt}>{when().format(new Date(session.expiresAt))}</time></dd>
        <dt>{t.decidedAt}</dt><dd>{session.decidedAt ? <time dateTime={session.decidedAt}>{when().format(new Date(session.decidedAt))}</time> : "—"}</dd>
      </dl>
      <h2>{t.timeline}</h2>
      <ol className={portalTimelineClass} aria-label={text.requests.timelineLabel(session.id)}>
        {timelineOf(session).map((step, i) => (
          <li key={i} aria-current={step.current ? "step" : undefined}>
            {text.requests.step[step.kind]}
            {step.at ? <> <time dateTime={step.at}>{when().format(new Date(step.at))}</time></> : null}
          </li>
        ))}
      </ol>
      <div className={portalActionsClass}>
        {session.status === "active" ? <Button type="button" variant="primary" onClick={onSessions}>{t.toSessions}</Button> : null}
        <Button type="button" variant="secondary" onClick={onBack}>{t.toRequests}</Button>
      </div>
    </>
  );
}
