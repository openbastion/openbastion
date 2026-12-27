import { useEffect, useState } from "react";
import { useParams } from "react-router";
import { Alert, Badge, Button, NativeDatabaseClient, hasNativeDatabaseClient, mutedTextClass } from "@openbastion/ui";
import { ApiError, type Api } from "../../shared/api";
import { text } from "../../shared/text";
import { localeCode } from "../../shared/i18n/language";
import { loadActivity, type ActivityEvent } from "../activity/activity";
import { loadOwnSession, remainingMinutes, statusTone, type MySession } from "./sessions";
import { timelineOf } from "../requests/timeline";
import { ResumeSessionAction } from "./ResumeSessionAction";
import { connectionProblem } from "./connectionProblem";
import { portalCardClass, portalActionsClass, portalIdentityClass, portalResourcesClass, portalSectionHeadClass, portalTicketPanelClass, portalTimelineClass } from "../../app/portal-classes";

// One session of the caller, at its own address (ADR-0137, ADR-0183). It reads GET /sessions/{id}
// — the requester may always read their own — and their own audit events on that session
// (GET /me/activity): the caller's actions, never anyone else's, and never the recording, whose
// replay stays an audit permission of the Admin UI (ADR-0070). Connecting and terminating stay in
// "Mes sessions", where their confirmation lives; this page may resume an active session.
type View =
  | { phase: "loading" }
  | { phase: "ready"; session: MySession }
  | { phase: "missing" }
  | { phase: "expired" }
  | { phase: "unavailable" };

type Events =
  | { phase: "loading" }
  | { phase: "ready"; events: ActivityEvent[] }
  | { phase: "unavailable" };

// The server's own code for an installation that takes no native client (ADR-0139).
const isNativeDisabled = (problem: unknown): boolean => problem instanceof ApiError && problem.status === 409 && problem.message.includes("native database clients");

const when = () => new Intl.DateTimeFormat(localeCode(), { dateStyle: "short", timeStyle: "short" });

export function SessionDetail({ api, requester, accountNames, onSignOut, onBack, onSessions }: {
  api: Api;
  requester: string;
  accountNames: ReadonlyMap<string, string>;
  onSignOut: () => void;
  onBack: () => void;
  onSessions: () => void;
}) {
  const { sessionId = "" } = useParams();
  const [view, setView] = useState<View>({ phase: "loading" });
  const [events, setEvents] = useState<Events>({ phase: "loading" });

  useEffect(() => {
    const ctl = new AbortController();
    setView({ phase: "loading" });
    loadOwnSession(api, requester, sessionId, ctl.signal)
      .then((read) => {
        if (ctl.signal.aborted) return;
        if (read === "missing") setView({ phase: "missing" });
        else if (read === "expired") setView({ phase: "expired" });
        else if (read === "unavailable") setView({ phase: "unavailable" });
        else setView({ phase: "ready", session: read });
      })
      .catch((err) => { if (!ctl.signal.aborted) setView(err instanceof ApiError && err.status === 401 ? { phase: "expired" } : { phase: "unavailable" }); });
    return () => ctl.abort();
  }, [api, requester, sessionId]);

  // The caller's own audit events on this session (ADR-0163): read from the verified chain, the
  // newest first, over the widest span the route serves. A failure leaves the section honest.
  useEffect(() => {
    const ctl = new AbortController();
    setEvents({ phase: "loading" });
    loadActivity(api, 30, Date.now(), ctl.signal)
      .then((activity) => {
        if (ctl.signal.aborted) return;
        if (!activity) { setEvents({ phase: "unavailable" }); return; }
        setEvents({ phase: "ready", events: activity.events.filter((e) => e.resourceType === "session" && e.resourceId === sessionId) });
      })
      .catch(() => { if (!ctl.signal.aborted) setEvents({ phase: "unavailable" }); });
    return () => ctl.abort();
  }, [api, sessionId]);

  const t = text.sessionDetail;
  const name = view.phase === "ready" ? accountNames.get(view.session.privilegedAccountId) || view.session.privilegedAccountId : "";

  return (
    <section className={`${portalCardClass} ${portalResourcesClass}`} aria-labelledby="portal-session-detail-title" aria-busy={view.phase === "loading"}>
      <div className={portalSectionHeadClass}>
        <h1 id="portal-session-detail-title">{t.title}</h1>
        <Button type="button" variant="secondary" onClick={onBack}>{t.back}</Button>
      </div>
      {view.phase === "loading" ? <p role="status">{t.loading}</p> : null}
      {view.phase === "expired" ? <Alert tone="warning">{text.catalogue.expired} <Button type="button" variant="ghost" onClick={onSignOut}>{text.catalogue.signInAgain}</Button></Alert> : null}
      {view.phase === "missing" ? <Alert tone="warning">{t.missing} <span className={mutedTextClass}>{t.missingHelp}</span></Alert> : null}
      {view.phase === "unavailable" ? <Alert tone="danger">{text.sessions.errors.listUnavailable}</Alert> : null}
      {view.phase === "ready" ? (
        <>
          <dl className={portalIdentityClass}>
            <dt>{t.account}</dt><dd>{name} <code>{view.session.privilegedAccountId}</code></dd>
            <dt>{t.protocol}</dt><dd>{view.session.protocol.toUpperCase()}</dd>
            <dt>{t.status}</dt><dd><Badge tone={statusTone[view.session.status]}>{text.sessions.status[view.session.status]}</Badge>{view.session.breakGlass ? <> <Badge tone="warning">{text.sessions.breakGlass}</Badge></> : null}{view.session.onBehalfOf ? <> <Badge tone="info">{text.sessions.adminInitiated}</Badge></> : null}</dd>
            {view.session.onBehalfOf ? <><dt>{text.sessions.openedBy}</dt><dd><code>{view.session.requestedBy}</code></dd></> : null}
            <dt>{t.justification}</dt><dd>{view.session.justification || "—"}</dd>
            <dt>{t.ticket}</dt><dd>{view.session.ticket ? <code>{view.session.ticket}</code> : "—"}</dd>
            <dt>{t.startedAt}</dt><dd>{view.session.createdAt ? <time dateTime={view.session.createdAt}>{when().format(new Date(view.session.createdAt))}</time> : "—"}</dd>
            <dt>{t.deadline}</dt><dd><time dateTime={view.session.expiresAt}>{when().format(new Date(view.session.expiresAt))}</time>{view.session.status === "active" ? <> <span className={mutedTextClass}>{text.sessions.remaining(remainingMinutes(view.session.expiresAt, Date.now()))}</span></> : null}</dd>
            <dt>{t.decidedAt}</dt><dd>{view.session.decidedAt ? <time dateTime={view.session.decidedAt}>{when().format(new Date(view.session.decidedAt))}</time> : "—"}</dd>
          </dl>
          <h2>{t.timeline}</h2>
          <ol className={portalTimelineClass} aria-label={text.requests.timelineLabel(view.session.id)}>
            {timelineOf(view.session).map((step, i) => (
              <li key={i} aria-current={step.current ? "step" : undefined}>
                {text.requests.step[step.kind]}
                {step.at ? <> <time dateTime={step.at}>{when().format(new Date(step.at))}</time></> : null}
              </li>
            ))}
          </ol>
          <h2>{t.events}</h2>
          {events.phase === "loading" ? <p role="status">{text.activity.loading}</p> : null}
          {events.phase === "unavailable" ? <p className={mutedTextClass}>{t.eventsUnavailable}</p> : null}
          {events.phase === "ready" && events.events.length === 0 ? <p>{t.eventsEmpty}</p> : null}
          {events.phase === "ready" && events.events.length > 0 ? (
            <ul>
              {events.events.map((e) => <li key={e.id}><time dateTime={e.at}>{when().format(new Date(e.at))}</time> — <code>{e.action}</code> <Badge tone={e.result === "success" ? "success" : "danger"}>{e.result === "success" ? text.activity.success : text.activity.failure}</Badge></li>)}
            </ul>
          ) : null}
          <p className={mutedTextClass}>{t.eventsNote}</p>
          <p className={mutedTextClass}>{t.recording}</p>
          <div className={portalActionsClass}>
            {view.session.status === "active" ? <ResumeSessionAction api={api} session={view.session} accountName={name} /> : null}
            <Button type="button" variant="secondary" onClick={onSessions}>{t.toSessions}</Button>
          </div>
          {view.session.status === "active" && hasNativeDatabaseClient(view.session.protocol) ? (
            <NativeDatabaseClient
              key={view.session.id}
              request={() => api.connectNativeDatabase<unknown>(view.session.id)}
              describe={(problem) => (isNativeDisabled(problem) ? text.workbench.native.disabled : connectionProblem(problem).message)}
              labels={text.workbench.native}
              locale={localeCode()}
              detailsClassName={portalIdentityClass}
              className={portalTicketPanelClass}
            />
          ) : null}
        </>
      ) : null}
    </section>
  );
}
