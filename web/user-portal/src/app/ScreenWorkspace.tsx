import { createContext, useCallback, useContext, useEffect, useMemo, useRef, useState, type ReactNode } from "react";
import { ScreenView } from "@openbastion/screen";
import { Alert, Button, mutedTextClass, cn } from "@openbastion/ui";
import { ApiError, type Api } from "../shared/api";
import { text } from "../shared/text";
import { holderOf, validScreenAttach, type MySession } from "../pages/sessions/sessions";
import { screenWorkspaceClass, screenWorkspaceCountClass, screenWorkspaceHeaderClass, screenWorkspaceNoteClass, screenWorkspaceNoticeClass, screenWorkspacePanelClass, screenWorkspaceRecordedClass, screenWorkspaceTabClass, screenWorkspaceTabsClass, screenWorkspaceToastClass, screenWorkspaceTakeoverClass } from "./screen-workspace-classes";

type ScreenPhase = "connecting" | "live" | "ended";
type WorkspaceNotice = { message: string; tone: "warning" | "danger" | "success" };
type OpenScreen = { session: MySession; attach: string; accountName: string; generation: number; phase: ScreenPhase };
type TakeoverStatus = "pending_consent" | "notification_required" | "approved" | "active" | "rejected" | "ended" | "expired" | "revoked";
type TakeoverRequestView = { id: string; sessionId: string; adminUserId: string; requesterUserId: string; status: TakeoverStatus; consentMode: string; mode: "shared" | "exclusive"; justification: string; ticketReference: string; durationMinutes: number };
type WorkspaceContextValue = {
  openScreen: (session: MySession, accountName: string) => Promise<boolean>;
  closeScreen: (sessionId: string) => void;
  terminatedSessionIds: ReadonlySet<string>;
};

const WorkspaceContext = createContext<WorkspaceContextValue | null>(null);
const MAX_OPEN_SCREENS = 4;

export function useScreenWorkspace(): WorkspaceContextValue {
  const value = useContext(WorkspaceContext);
  if (!value) throw new Error("useScreenWorkspace must be used inside ScreenWorkspaceProvider");
  return value;
}

function connectionProblem(error: unknown): WorkspaceNotice {
  if (!(error instanceof ApiError)) return { message: text.sessions.errors.unexpected, tone: "danger" };
  switch (error.status) {
    case 401: return { message: text.catalogue.expired, tone: "warning" };
    case 403: return { message: text.sessions.errors.forbidden, tone: "danger" };
    case 404: return { message: text.sessions.errors.notFound, tone: "danger" };
    case 409: return { message: text.sessions.errors.connectConflict, tone: "warning" };
    case 429: return { message: text.sessions.errors.tooMany(error.retryAfter), tone: "warning" };
    case 503: return { message: text.sessions.errors.connectUnavailable, tone: "danger" };
    default: return { message: text.sessions.errors.unexpected, tone: "danger" };
  }
}

export function ScreenWorkspaceProvider({ api, children }: { api: Api; children: ReactNode }) {
  const [screens, setScreens] = useState<OpenScreen[]>([]);
  const [activeId, setActiveId] = useState<string | null>(null);
  const [notice, setNotice] = useState<WorkspaceNotice | null>(null);
  const [terminatedSessionIds, setTerminatedSessionIds] = useState<ReadonlySet<string>>(() => new Set());
  const [takeoverRequests, setTakeoverRequests] = useState<Record<string, TakeoverRequestView>>({});
  const [takeoverBusy, setTakeoverBusy] = useState<Record<string, boolean>>({});
  const acknowledgedNotifications = useRef(new Set<string>());
  const screensRef = useRef<OpenScreen[]>([]);
  const opening = useRef(new Set<string>());
  const takeoverEnabled = import.meta.env.VITE_SESSION_TAKEOVER_ENABLED === "true";

  const refreshTakeovers = useCallback(async () => {
    if (!takeoverEnabled) return;
    const current = screensRef.current.filter((item) => item.session.status === "active" && (item.session.protocol === "rdp" || item.session.protocol === "vnc"));
    const results = await Promise.all(current.map(async (item) => {
      try {
        const raw = await api.request<unknown>("GET", `/sessions/${encodeURIComponent(item.session.id)}/takeover-requests`);
        if (!raw || typeof raw !== "object") return [item.session.id, null] as const;
        const request = (raw as Record<string, unknown>).request as TakeoverRequestView | null | undefined;
        if (!request || request.sessionId !== item.session.id || request.requesterUserId !== holderOf(item.session) || typeof request.id !== "string") return [item.session.id, null] as const;
        return [item.session.id, request] as const;
      } catch { return [item.session.id, undefined] as const; }
    }));
    setTakeoverRequests((previous) => {
      const next = { ...previous };
      for (const [sessionId, request] of results) {
        if (request === undefined) continue; // preserve the last server-confirmed banner on transient failure
        if (request === null) delete next[sessionId];
        else next[sessionId] = request;
      }
      return next;
    });
  }, [api, takeoverEnabled]);

  useEffect(() => {
    if (!takeoverEnabled) return;
    void refreshTakeovers();
    const interval = window.setInterval(() => void refreshTakeovers(), 2000);
    return () => window.clearInterval(interval);
  }, [refreshTakeovers, takeoverEnabled]);

  const takeoverAction = useCallback(async (sessionId: string, requestId: string, action: "decision" | "notification-ack" | "restore", body?: Record<string, unknown>) => {
    setTakeoverBusy((current) => ({ ...current, [sessionId]: true }));
    try {
      await api.request<unknown>("POST", `/sessions/${encodeURIComponent(sessionId)}/takeover-requests/${encodeURIComponent(requestId)}/${action}`, body);
      await refreshTakeovers();
      return true;
    } catch (error) {
      setNotice(connectionProblem(error));
      return false;
    } finally {
      setTakeoverBusy((current) => ({ ...current, [sessionId]: false }));
    }
  }, [api, refreshTakeovers]);

  useEffect(() => {
    if (!takeoverEnabled) return;
    for (const [sessionId, request] of Object.entries(takeoverRequests)) {
      const key = `${sessionId}:${request.id}`;
      if (request.status !== "notification_required" || acknowledgedNotifications.current.has(key)) continue;
      // The effect runs after the non-dismissible banner has been committed to the DOM.
      acknowledgedNotifications.current.add(key);
      void takeoverAction(sessionId, request.id, "notification-ack").then((ok) => { if (!ok) acknowledgedNotifications.current.delete(key); });
    }
  }, [takeoverAction, takeoverEnabled, takeoverRequests]);

  const replaceScreens = useCallback((next: OpenScreen[]) => {
    screensRef.current = next;
    setScreens(next);
    if (next.length === 0) setActiveId(null);
    else if (!next.some((item) => item.session.id === activeId)) setActiveId(next[next.length - 1].session.id);
  }, [activeId]);

  const updatePhase = useCallback((sessionId: string, phase: ScreenPhase) => {
    setScreens((current) => {
      const next = current.map((item) => item.session.id === sessionId ? { ...item, phase } : item);
      screensRef.current = next;
      return next;
    });
  }, []);

  const closeScreen = useCallback((sessionId: string) => {
    const takeover = takeoverRequests[sessionId];
    if (takeover && !["rejected", "ended", "expired", "revoked"].includes(takeover.status)) {
      setNotice({ message: text.screenWorkspace.takeover.keepVisible, tone: "warning" });
      return;
    }
    replaceScreens(screensRef.current.filter((item) => item.session.id !== sessionId));
  }, [replaceScreens, takeoverRequests]);

  const openScreen = useCallback(async (session: MySession, accountName: string) => {
    const existing = screensRef.current.find((item) => item.session.id === session.id);
    if (existing) { setActiveId(session.id); setNotice(null); return true; }
    if (opening.current.has(session.id)) return false;
    if (screensRef.current.length + opening.current.size >= MAX_OPEN_SCREENS) {
      setNotice({ message: text.screenWorkspace.limitReached, tone: "warning" });
      return false;
    }
    opening.current.add(session.id);
    setNotice(null);
    try {
      const attach = validScreenAttach(await api.connectScreen<unknown>(session.id), session);
      if (!attach) { setNotice({ message: text.sessions.errors.unexpectedAttach, tone: "danger" }); return false; }
      const next = [...screensRef.current, { session, attach: attach.attach, accountName, generation: 0, phase: "connecting" as const }];
      replaceScreens(next);
      setActiveId(session.id);
      void refreshTakeovers();
      return true;
    } catch (error) {
      setNotice(connectionProblem(error));
      return false;
    } finally {
      opening.current.delete(session.id);
    }
  }, [api, refreshTakeovers, replaceScreens]);

  const reconnect = useCallback(async (sessionId: string) => {
    const current = screensRef.current.find((item) => item.session.id === sessionId);
    if (!current || opening.current.has(sessionId)) return;
    opening.current.add(sessionId);
    setNotice(null);
    try {
      const attach = validScreenAttach(await api.connectScreen<unknown>(sessionId), current.session);
      if (!attach) { setNotice({ message: text.sessions.errors.unexpectedAttach, tone: "danger" }); return; }
      replaceScreens(screensRef.current.map((item) => item.session.id === sessionId ? { ...item, attach: attach.attach, generation: item.generation + 1, phase: "connecting" as const } : item));
      setActiveId(sessionId);
    } catch (error) {
      setNotice(connectionProblem(error));
    } finally {
      opening.current.delete(sessionId);
    }
  }, [api, replaceScreens]);

  const terminate = useCallback(async (sessionId: string) => {
    await api.request<unknown>("DELETE", `/sessions/${encodeURIComponent(sessionId)}`);
    setTakeoverRequests((current) => { const next = { ...current }; delete next[sessionId]; return next; });
    replaceScreens(screensRef.current.filter((item) => item.session.id !== sessionId));
    setTerminatedSessionIds((current) => new Set([...current, sessionId]));
    setNotice({ message: text.sessions.terminated(sessionId), tone: "success" });
  }, [api, replaceScreens]);

  const context = useMemo(() => ({ openScreen, closeScreen, terminatedSessionIds }), [openScreen, closeScreen, terminatedSessionIds]);

  return (
    <WorkspaceContext.Provider value={context}>
      {children}
      {screens.length > 0 || notice ? (
        <section className={screens.length > 0 ? screenWorkspaceClass : screenWorkspaceToastClass} aria-label={text.screenWorkspace.title}>
          {screens.length > 0 ? <header className={screenWorkspaceHeaderClass}>
            <div className={screenWorkspaceTabsClass} role="tablist" aria-label={text.screenWorkspace.tabs}>
              {screens.map((item) => (
                <div className={screenWorkspaceTabClass} key={item.session.id}>
                  <button type="button" role="tab" aria-selected={activeId === item.session.id} data-phase={item.phase} aria-controls={`screen-panel-${item.session.id}`} id={`screen-tab-${item.session.id}`} onClick={() => { setActiveId(item.session.id); setNotice(null); }}>
                    <span>{item.accountName}</span><small>{item.session.protocol.toUpperCase()}</small>
                    {activeId !== item.session.id && item.phase === "live" ? <span className={screenWorkspaceRecordedClass}>● {text.screenWorkspace.backgroundRecorded}</span> : null}
                  </button>
                  <Button type="button" variant="ghost" aria-label={text.screenWorkspace.closeTab(item.accountName)} disabled={Boolean(takeoverRequests[item.session.id] && !["rejected", "ended", "expired", "revoked"].includes(takeoverRequests[item.session.id].status))} onClick={() => closeScreen(item.session.id)}>×</Button>
                </div>
              ))}
            </div>
            <span className={screenWorkspaceCountClass}>{text.screenWorkspace.count(screens.length, MAX_OPEN_SCREENS)}</span>
          </header> : null}
          {notice ? <div className={screenWorkspaceNoticeClass}><Alert tone={notice.tone}>{notice.message}</Alert></div> : null}
          {takeoverEnabled ? screens.map((item) => {
            const request = takeoverRequests[item.session.id];
            if (!request) return null;
            const terminal = ["rejected", "ended", "expired", "revoked"].includes(request.status);
            return <div key={`takeover-${item.session.id}`} className={screenWorkspaceTakeoverClass} role="status" aria-live="polite" data-takeover-status={request.status}>
              <strong>{text.screenWorkspace.takeover.title} — {item.accountName}</strong>
              <p>{text.screenWorkspace.takeover.requestedBy(request.adminUserId, request.mode, request.durationMinutes)}</p>
              <p>{request.justification}</p>
              {request.ticketReference ? <p>{text.screenWorkspace.takeover.ticket(request.ticketReference)}</p> : null}
              {request.status === "pending_consent" ? <div className="flex gap-2">
                <Button type="button" disabled={Boolean(takeoverBusy[item.session.id])} onClick={() => void takeoverAction(item.session.id, request.id, "decision", { decision: "approve" })}>{text.screenWorkspace.takeover.approve}</Button>
                <Button type="button" variant="danger" disabled={Boolean(takeoverBusy[item.session.id])} onClick={() => void takeoverAction(item.session.id, request.id, "decision", { decision: "reject" })}>{text.screenWorkspace.takeover.reject}</Button>
              </div> : null}
              {request.status === "notification_required" ? <p>{text.screenWorkspace.takeover.notification}</p> : null}
              {request.status === "approved" ? <p>{request.consentMode === "notification_only" ? text.screenWorkspace.takeover.notificationAcknowledged : text.screenWorkspace.takeover.approved}</p> : null}
              {request.status === "active" ? <div className="flex items-center justify-between gap-2"><p>{text.screenWorkspace.takeover.active}</p><Button type="button" variant="danger" disabled={Boolean(takeoverBusy[item.session.id])} onClick={() => void takeoverAction(item.session.id, request.id, "restore")}>{text.screenWorkspace.takeover.restore}</Button></div> : null}
              {terminal ? <p>{text.screenWorkspace.takeover.terminal(request.status)}</p> : null}
            </div>;
          }) : null}
          {screens.map((item) => {
            const selected = activeId === item.session.id;
            return (
              <div className={screenWorkspacePanelClass} key={item.session.id} id={`screen-panel-${item.session.id}`} role="tabpanel" aria-labelledby={`screen-tab-${item.session.id}`} hidden={!selected}>
                <h2 id={selected ? "portal-screen-title" : undefined}>{text.sessions.screenTitle(item.accountName)}</h2>
                <ScreenView
                  key={`${item.session.id}:${item.generation}`}
                  attach={item.attach}
                  text={text.screen}
                  active={selected}
                  onPhaseChange={(phase) => updatePhase(item.session.id, phase)}
                  onReconnect={() => void reconnect(item.session.id)}
                  onClose={takeoverRequests[item.session.id] && !["rejected", "ended", "expired", "revoked"].includes(takeoverRequests[item.session.id].status) ? undefined : () => closeScreen(item.session.id)}
                  hud={{ account: item.accountName, protocol: item.session.protocol as "rdp" | "vnc", expiresAt: item.session.expiresAt, onTerminate: () => terminate(item.session.id) }}
                />
                <p className={cn(mutedTextClass, screenWorkspaceNoteClass)}>{text.sessions.screenNoTransfer}</p>
              </div>
            );
          })}
        </section>
      ) : null}
    </WorkspaceContext.Provider>
  );
}
