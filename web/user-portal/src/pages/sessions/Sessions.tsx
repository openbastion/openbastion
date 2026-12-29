import { useCallback, useEffect, useRef, useState } from "react";
import { Alert, Badge, Button, Select, Table, TableBody, TableCaption, TableCell, TableHead, TableHeader, TableRow, mutedTextClass } from "@openbastion/ui";
import { ApiError, type Api } from "../../shared/api";
import { conditionsProblem } from "../../shared/conditions";
import { text } from "../../shared/text";
import { localeCode } from "../../shared/i18n/language";
import { holderOf, isPodProtocol, isScreenProtocol, isWorkbenchProtocol, loadPage, validPage, remainingMinutes, sessionStatuses, statusTone, validSession, validTicket, validShadowRequestNotice, type ShadowRequestNotice, type MySession, type SshTicket } from "./sessions";
import { TicketPanel } from "./TicketPanel";
import { useScreenWorkspace } from "../../app/ScreenWorkspace";
import { portalActionsClass, portalConfirmClass, portalLinkButtonClass, portalPageClass, portalSearchClass, portalSectionHeadClass, portalSessionsLayoutClass, portalSessionsMainClass, portalShadowActionsClass, portalShadowNoticeClass, portalTableActionsClass, portalTableCardClass, portalTableContainerClass } from "../../app/portal-classes";

// The portal's sessions (ADR-0075, UP-04): the caller's history from GET /me/sessions, and the
// requester's actions — connecting an SSH session (a one-time ticket, shown and never kept),
// opening the screen of an RDP or VNC session (UP-05, ADR-0162: a one-time attach the Gateway keeps
// in an HttpOnly cookie, and the shared @openbastion/screen), and terminating one, after a
// confirmation that names it. Each click sends one request; a
// mutation whose answer is ambiguous is never replayed on its own (ADR-0075 § 6). The server
// decides each of them: what the page offers grants nothing.

type List =
  | { phase: "loading" }
  | { phase: "ready"; sessions: MySession[]; next: string }
  | { phase: "expired" }
  | { phase: "unavailable" };

type Notice = { tone: "success" | "warning" | "danger"; message: string };

const when = () => new Intl.DateTimeFormat(localeCode(), { dateStyle: "short", timeStyle: "short" });

function actionProblem(err: unknown, kind: "connect" | "terminate"): Notice {
  const t = text.sessions.errors;
  if (!(err instanceof ApiError)) return { tone: "danger", message: t.unexpected };
  const closed = conditionsProblem(err);
  if (closed) return { tone: "warning", message: closed };
  switch (err.status) {
    case 401: return { tone: "warning", message: text.catalogue.expired };
    case 403: return { tone: "danger", message: t.forbidden };
    case 404: return { tone: "danger", message: t.notFound };
    case 409: return { tone: "warning", message: kind === "connect" ? t.connectConflict : t.terminateConflict };
    case 429: return { tone: "warning", message: t.tooMany(err.retryAfter) };
    case 503: return { tone: "danger", message: kind === "connect" ? t.connectUnavailable : t.terminateUnavailable };
    default: return { tone: "danger", message: t.unexpected };
  }
}

export function Sessions({ api, requester, accountNames, onSignOut, onOpenTerminal, terminalEnabled, onOpenSFTP, sftpEnabled, onOpenWorkbench, onOpenDetail }: {
  api: Api;
  requester: string;
  accountNames: ReadonlyMap<string, string>;
  onSignOut: () => void;
  onOpenTerminal: (sessionId: string) => void;
  terminalEnabled: boolean;
  onOpenSFTP: (sessionId: string) => void;
  sftpEnabled: boolean;
  onOpenWorkbench: (sessionId: string) => void;
  onOpenDetail: (sessionId: string) => void;
}) {
  const [status, setStatus] = useState("");
  const [list, setList] = useState<List>({ phase: "loading" });
  const [loadingMore, setLoadingMore] = useState(false);
  const [notice, setNotice] = useState<Notice | null>(null);
  const [confirming, setConfirming] = useState<string | null>(null);
  const [busy, setBusy] = useState<string | null>(null);
  const [ticket, setTicket] = useState<{ sessionId: string; ticket: SshTicket } | null>(null);
  const [shadowNotices,setShadowNotices]=useState<Record<string,ShadowRequestNotice>>({});
  const [shadowAckBusy,setShadowAckBusy]=useState<string|null>(null);
  const [shadowAckError,setShadowAckError]=useState<string|null>(null);
  // The screen shown: the session and its attach path. Opening one first takes the previous screen
  // away, so that a reopened screen is a new one, on a new socket (the attach is single use).
  const [now, setNow] = useState(() => Date.now());
  const inFlight = useRef<AbortController | null>(null);
  const acting = useRef(false);
  const { openScreen: openInWorkspace, closeScreen, terminatedSessionIds } = useScreenWorkspace();
  const seenTerminations = useRef(terminatedSessionIds.size);

  useEffect(() => {
    const timer = window.setInterval(() => setNow(Date.now()), 30_000);
    return () => window.clearInterval(timer);
  }, []);

  const load = useCallback((before: string, filter: string, current: MySession[]) => {
    inFlight.current?.abort();
    const ctl = new AbortController();
    inFlight.current = ctl;
    if (before) setLoadingMore(true);
    else setList({ phase: "loading" });
    loadPage(api, requester, filter, before, ctl.signal)
      .then((page) => {
        if (ctl.signal.aborted) return;
        // A page outside the contract hides the list whole, the pages before it included.
        setList(page ? { phase: "ready", sessions: [...current, ...page.sessions], next: page.next } : { phase: "unavailable" });
      })
      .catch((err) => {
        if (ctl.signal.aborted) return;
        setList(err instanceof ApiError && err.status === 401 ? { phase: "expired" } : { phase: "unavailable" });
      })
      .finally(() => { if (!ctl.signal.aborted) setLoadingMore(false); });
  }, [api, requester]);

  useEffect(() => {
    load("", status, []);
    return () => inFlight.current?.abort();
  }, [load, status]);

  // Shadow consent and notification notices are shown persistently to the session requester.
  // This independent active-session query is deliberately not tied to the visible status filter or
  // current page: filtering/paging the table must never hide an active security notification.
  useEffect(()=>{
    let disposed=false;let controller:AbortController|null=null;
    const refresh=()=>{
      controller?.abort();controller=new AbortController();const signal=controller.signal;
      void api.request<unknown>("GET","/me/sessions?limit=100&status=active",undefined,signal).then(async raw=>{const page=validPage(raw,requester,100);
        if(!page||disposed||signal.aborted)return;
        const eligible=page.sessions.filter(s=>s.status==="active"&&isScreenProtocol(s.protocol));
        const results=await Promise.all(eligible.map(async session=>{
          try{const raw=await api.request<unknown>("GET",`/sessions/${encodeURIComponent(session.id)}/shadow-requests`,undefined,signal);return [session.id,validShadowRequestNotice(raw,session,requester)] as const;}
          catch{return [session.id,null] as const;}
        }));
        if(disposed||signal.aborted)return;const next:Record<string,ShadowRequestNotice>={};for(const [sessionId,notice] of results){if(notice)next[sessionId]=notice;}setShadowNotices(next);
      }).catch(()=>{/* Keep the last verified banner during a transient read failure. */});
    };
    refresh();const timer=window.setInterval(refresh,15_000);
    return()=>{disposed=true;window.clearInterval(timer);controller?.abort();};
  },[api,requester]);

  async function acknowledgeShadow(sessionId: string, requestId: string) {
    if (shadowAckBusy) return;
    setShadowAckBusy(sessionId); setShadowAckError(null);
    try {
      const result = await api.acknowledgeShadowNotification<{ changed: boolean }>(sessionId, requestId);
      if (!result || typeof result.changed !== "boolean") throw new Error("invalid acknowledgement response");
      setShadowNotices(previous => {
        const notice = previous[sessionId];
        return notice ? { ...previous, [sessionId]: { ...notice, status: "approved" } } : previous;
      });
    } catch (err) {
      setShadowAckError(err instanceof ApiError && err.status === 401 ? text.catalogue.expired : text.sessions.shadow.ackUnavailable);
    } finally { setShadowAckBusy(null); }
  }

  async function endShadow(sessionId: string, requestId: string) {
    if (shadowAckBusy) return;
    setShadowAckBusy(sessionId); setShadowAckError(null);
    try {
      const result = await api.endShadowObservation<{ changed: boolean }>(sessionId, requestId);
      if (!result || typeof result.changed !== "boolean") throw new Error("invalid Shadow end response");
      setShadowNotices(previous => {
        const notice = previous[sessionId];
        if (!notice) return previous;
        const next = { ...previous }; delete next[sessionId]; return next;
      });
    } catch (err) {
      setShadowAckError(err instanceof ApiError && err.status === 401 ? text.catalogue.expired : text.sessions.shadow.revokeUnavailable);
    } finally { setShadowAckBusy(null); }
  }

  async function decideShadow(sessionId: string, requestId: string, decision: "approve" | "reject") {
    if (shadowAckBusy) return;
    setShadowAckBusy(sessionId); setShadowAckError(null);
    try {
      const result = await api.decideShadowRequest<{ changed: boolean }>(sessionId, requestId, decision);
      if (!result || typeof result.changed !== "boolean") throw new Error("invalid decision response");
      setShadowNotices(previous => {
        const notice = previous[sessionId];
        return notice ? { ...previous, [sessionId]: { ...notice, status: decision === "approve" ? "approved" : "rejected" } } : previous;
      });
    } catch (err) {
      setShadowAckError(err instanceof ApiError && err.status === 401 ? text.catalogue.expired : text.sessions.shadow.decisionUnavailable);
    } finally { setShadowAckBusy(null); }
  }

  useEffect(() => {
    if (terminatedSessionIds.size <= seenTerminations.current) return;
    seenTerminations.current = terminatedSessionIds.size;
    load("", status, []);
  }, [terminatedSessionIds, load, status]);

  const reload = () => load("", status, []);
  const hideTicket = useCallback(() => setTicket(null), []);

  async function connect(s: MySession) {
    if (acting.current) return;
    acting.current = true;
    setBusy(s.id);
    setNotice(null);
    setTicket(null);
    try {
      const t = validTicket(await api.request<unknown>("POST", `/sessions/${encodeURIComponent(s.id)}/connect`));
      if (t) setTicket({ sessionId: s.id, ticket: t });
      else setNotice({ tone: "danger", message: text.sessions.errors.unexpectedTicket });
    } catch (err) {
      setNotice(actionProblem(err, "connect"));
    } finally {
      acting.current = false;
      setBusy(null);
    }
  }

  // One click, one POST /connect: the answer must be this session's own attach, or nothing opens.
  // Reopening after the screen ended is another click, never a replay of its own.
  async function openScreen(s: MySession) {
    if (acting.current) return;
    acting.current = true;
    setBusy(s.id);
    setNotice(null);
    setTicket(null);
    try {
      await openInWorkspace(s, name(s) ?? s.privilegedAccountId);
    } catch (err) {
      setNotice(actionProblem(err, "connect"));
    } finally {
      acting.current = false;
      setBusy(null);
    }
  }

  async function terminate(s: MySession) {
    if (acting.current) return;
    acting.current = true;
    setBusy(s.id);
    setNotice(null);
    try {
      const ended = validSession(await api.request<unknown>("DELETE", `/sessions/${encodeURIComponent(s.id)}`));
      setConfirming(null);
      if (ticket?.sessionId === s.id) setTicket(null);
      closeScreen(s.id);
      setNotice({ tone: "success", message: text.sessions.terminated(s.id) });
      if (ended && ended.id === s.id && holderOf(ended) === requester) {
        setList((l) => (l.phase === "ready" ? { ...l, sessions: l.sessions.map((x) => (x.id === s.id ? ended : x)) } : l));
      } else {
        reload();
      }
    } catch (err) {
      setConfirming(null);
      setNotice(actionProblem(err, "terminate"));
      if (err instanceof ApiError && err.status === 409) reload();
    } finally {
      acting.current = false;
      setBusy(null);
    }
  }

  const name = (s: MySession) => accountNames.get(s.privilegedAccountId);

  return (
    <section className={portalPageClass} aria-labelledby="portal-sessions-title" aria-busy={list.phase === "loading"}>
      <div className={portalSectionHeadClass}>
        <h1 id="portal-sessions-title">{text.sessions.title}</h1>
        <Button type="button" variant="secondary" onClick={reload} disabled={list.phase === "loading"}>{text.resources.reload}</Button>
      </div>
      <p className={mutedTextClass}>{text.sessions.intro}</p>
      <div className={portalSessionsLayoutClass}>
      <div className={portalSessionsMainClass}>
      <label className={portalSearchClass}>
        <span>{text.sessions.filter}</span>
        <Select value={status} onChange={(e) => { setStatus(e.target.value); setConfirming(null); }}>
          <option value="">{text.sessions.allStatuses}</option>
          {sessionStatuses.map((st) => <option key={st} value={st}>{text.sessions.status[st]}</option>)}
        </Select>
      </label>
      {notice ? <Alert tone={notice.tone}>{notice.message}</Alert> : null}
      {Object.values(shadowNotices).map(shadow => {
        const needsDecision = shadow.consentMode === "explicit" && shadow.status === "pending_consent";
        const needsAcknowledgement = shadow.consentMode === "notification_only" && shadow.status === "notification_required";
        const message = needsDecision ? text.sessions.shadow.consentPending
          : needsAcknowledgement ? text.sessions.shadow.pending
          : shadow.status === "rejected" ? text.sessions.shadow.rejected
          : shadow.status === "active" ? text.sessions.shadow.active
          : shadow.consentMode === "explicit" ? text.sessions.shadow.approved
          : text.sessions.shadow.acknowledged;
        return (
          <Alert key={shadow.id} tone={needsDecision || needsAcknowledgement ? "warning" : shadow.status === "rejected" ? "danger" : "info"}>
            <div className={portalShadowNoticeClass} role={needsDecision || needsAcknowledgement ? "alert" : "status"} aria-live={needsDecision || needsAcknowledgement ? "assertive" : "polite"}>
              <strong>{text.sessions.shadow.title}</strong>
              <p>{message}</p>
              <p>{text.sessions.shadow.observer}: <code>{shadow.observerUserId}</code></p>
              <p>{text.sessions.shadow.justification}: {shadow.justification}</p>
              <p>{text.sessions.shadow.ticket}: <code>{shadow.ticketReference}</code> · {text.sessions.shadow.duration}: {shadow.durationMinutes} min</p>
              {shadowAckError ? <p role="alert">{shadowAckError}</p> : null}
              {needsDecision ? (
                <div className={portalShadowActionsClass}>
                  <Button type="button" variant="primary" disabled={shadowAckBusy !== null} onClick={() => void decideShadow(shadow.sessionId, shadow.id, "approve")}>{shadowAckBusy === shadow.sessionId ? text.sessions.shadow.deciding : text.sessions.shadow.approve}</Button>
                  <Button type="button" variant="danger" disabled={shadowAckBusy !== null} onClick={() => void decideShadow(shadow.sessionId, shadow.id, "reject")}>{text.sessions.shadow.reject}</Button>
                </div>
              ) : null}
              {needsAcknowledgement ? <Button type="button" variant="secondary" disabled={shadowAckBusy !== null} onClick={() => void acknowledgeShadow(shadow.sessionId, shadow.id)}>{shadowAckBusy === shadow.sessionId ? text.sessions.shadow.acknowledging : text.sessions.shadow.acknowledge}</Button> : null}
              {shadow.status === "active" ? <Button type="button" variant="danger" disabled={shadowAckBusy !== null} onClick={() => void endShadow(shadow.sessionId, shadow.id)}>{shadowAckBusy === shadow.sessionId ? text.sessions.shadow.revoking : text.sessions.shadow.revoke}</Button> : null}
            </div>
          </Alert>
        );
      })}
      {list.phase === "loading" ? <p role="status">{text.sessions.loading}</p> : null}
      {list.phase === "expired" ? (
        <Alert tone="warning">
          {text.catalogue.expired}{" "}
          <Button type="button" variant="ghost" onClick={onSignOut}>{text.catalogue.signInAgain}</Button>
        </Alert>
      ) : null}
      {list.phase === "unavailable" ? <Alert tone="danger">{text.sessions.errors.listUnavailable}</Alert> : null}
      {list.phase === "ready" && list.sessions.length === 0 ? <p role="status">{status ? text.sessions.emptyFiltered : text.sessions.empty}</p> : null}
      {list.phase === "ready" && list.sessions.length > 0 ? (
        <div className={portalTableCardClass}>
        <Table containerClassName={portalTableContainerClass}>
          <TableCaption>{text.sessions.caption}</TableCaption>
          <TableHeader>
            <TableRow>
              <TableHead>{text.sessions.account}</TableHead>
              <TableHead>{text.resources.protocol}</TableHead>
              <TableHead>{text.sessions.state}</TableHead>
              <TableHead>{text.sessions.deadline}</TableHead>
              <TableHead>{text.sessions.justification}</TableHead>
              <TableHead>{text.sessions.actions}</TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            {list.sessions.map((s) => (
              <TableRow key={s.id}>
                <TableCell>
                  {name(s) ? <>{name(s)} <br /></> : null}
                  <code>{s.privilegedAccountId}</code>
                  <br /><span className={mutedTextClass}>{text.sessions.sessionId} <button type="button" className={portalLinkButtonClass} onClick={() => onOpenDetail(s.id)}><code>{s.id}</code></button></span>
                  {s.onBehalfOf ? <><br /><span className={mutedTextClass}>{text.sessions.openedBy} <code>{s.requestedBy}</code></span></> : null}
                </TableCell>
                <TableCell>{s.protocol}</TableCell>
                <TableCell>
                  <Badge tone={statusTone[s.status]}>{text.sessions.status[s.status]}</Badge>
                  {s.breakGlass ? <> <Badge tone="warning">{text.sessions.breakGlass}</Badge></> : null}
                  {s.approvalRequired ? <> <Badge tone="neutral">{text.sessions.approvalRequired}</Badge></> : null}
                  {s.onBehalfOf ? <> <Badge tone="info">{text.sessions.adminInitiated}</Badge></> : null}
                </TableCell>
                <TableCell>
                  <time dateTime={s.expiresAt}>{when().format(new Date(s.expiresAt))}</time>
                  {s.status === "active" ? <><br /><span className={mutedTextClass}>{text.sessions.remaining(remainingMinutes(s.expiresAt, now))}</span></> : null}
                  {s.status === "pending_approval" ? <><br /><span className={mutedTextClass}>{text.sessions.decisionBy}</span></> : null}
                </TableCell>
                <TableCell>{s.justification || "—"}</TableCell>
                <TableCell className={portalTableActionsClass}>
                  <SessionActions
                    s={s}
                    busy={busy}
                    confirming={confirming === s.id}
                    onConnect={() => void connect(s)}
                    onOpenTerminal={() => onOpenTerminal(s.id)}
                    terminalEnabled={terminalEnabled}
                    onOpenSFTP={() => onOpenSFTP(s.id)}
                    sftpEnabled={sftpEnabled}
                    onOpenScreen={() => void openScreen(s)}
                    onOpenWorkbench={() => onOpenWorkbench(s.id)}
                    onAskTerminate={() => { setConfirming(s.id); setNotice(null); }}
                    onCancel={() => setConfirming(null)}
                    onTerminate={() => void terminate(s)}
                    label={name(s) ?? s.privilegedAccountId}
                  />
                </TableCell>
              </TableRow>
            ))}
          </TableBody>
        </Table>
        </div>
      ) : null}
      {list.phase === "ready" && list.next ? (
        <div>
          <Button type="button" variant="secondary" disabled={loadingMore} onClick={() => load(list.next, status, list.sessions)}>{text.sessions.more}</Button>
        </div>
      ) : null}
      </div>
      {ticket ? (
        <TicketPanel sessionId={ticket.sessionId} ticket={ticket.ticket} onDone={hideTicket} />
      ) : null}
      </div>
    </section>
  );
}

function SessionActions({ s, busy, confirming, onConnect, onOpenTerminal, terminalEnabled, onOpenSFTP, sftpEnabled, onOpenScreen, onOpenWorkbench, onAskTerminate, onCancel, onTerminate, label }: {
  s: MySession;
  busy: string | null;
  confirming: boolean;
  onConnect: () => void;
  onOpenTerminal: () => void;
  terminalEnabled: boolean;
  onOpenSFTP: () => void;
  sftpEnabled: boolean;
  onOpenScreen: () => void;
  onOpenWorkbench: () => void;
  onAskTerminate: () => void;
  onCancel: () => void;
  onTerminate: () => void;
  label: string;
}) {
  if (s.status !== "active") return <span className={mutedTextClass}>—</span>;
  const working = busy !== null;
  if (confirming) {
    return (
      <div role="group" aria-label={text.sessions.confirmLabel(label)} className={portalConfirmClass}>
        <p>{text.sessions.confirm(label)}</p>
        <Button type="button" variant="danger" disabled={working} onClick={onTerminate}>{busy === s.id ? text.sessions.terminating : text.sessions.confirmTerminate}</Button>
        <Button type="button" variant="ghost" disabled={working} onClick={onCancel}>{text.sessions.cancel}</Button>
      </div>
    );
  }
  return (
    <div className={portalActionsClass}>
      {s.protocol === "ssh" ? (
        <>
        {terminalEnabled ? <Button type="button" variant="primary" disabled={working} aria-label={text.terminal.open} onClick={onOpenTerminal}>{text.terminal.open}</Button> : null}
        {sftpEnabled ? <Button type="button" variant="secondary" disabled={working} aria-label={text.sftp.open} onClick={onOpenSFTP}>{text.sftp.open}</Button> : null}
        <Button type="button" variant="secondary" disabled={working} aria-label={text.sessions.connectLabel(label)} onClick={onConnect}>
          {busy === s.id ? text.sessions.connecting : text.sessions.connect}
        </Button>
        </>
      ) : isScreenProtocol(s.protocol) ? (
        <Button type="button" variant="primary" disabled={working} aria-label={text.sessions.openScreenLabel(label)} onClick={onOpenScreen}>
          {busy === s.id ? text.sessions.openingScreen : text.sessions.openScreen}
        </Button>
      ) : isWorkbenchProtocol(s.protocol) ? (
        <Button type="button" variant="primary" disabled={working} aria-label={text.workbench.openLabel(label)} onClick={onOpenWorkbench}>{text.workbench.open}</Button>
      ) : isPodProtocol(s.protocol) ? (
        <Button type="button" variant="primary" disabled={working} aria-label={text.terminal.openLabel(label)} onClick={onOpenTerminal}>{text.terminal.open}</Button>
      ) : null}
      <Button type="button" variant="ghost" disabled={working} aria-label={text.sessions.terminateLabel(label)} onClick={onAskTerminate}>{text.sessions.terminate}</Button>
    </div>
  );
}
