import { createContext, useCallback, useContext, useMemo, useRef, useState, type ReactNode } from "react";
import { ScreenView } from "@openbastion/screen";
import { Alert, Button, mutedTextClass, cn } from "@openbastion/ui";
import { ApiError, type Api } from "../shared/api";
import { text } from "../shared/text";
import { validScreenAttach, type MySession } from "../pages/sessions/sessions";
import { screenWorkspaceClass, screenWorkspaceCountClass, screenWorkspaceHeaderClass, screenWorkspaceNoteClass, screenWorkspaceNoticeClass, screenWorkspacePanelClass, screenWorkspaceRecordedClass, screenWorkspaceTabClass, screenWorkspaceTabsClass, screenWorkspaceToastClass } from "./screen-workspace-classes";

type ScreenPhase = "connecting" | "live" | "ended";
type WorkspaceNotice = { message: string; tone: "warning" | "danger" | "success" };
type OpenScreen = { session: MySession; attach: string; accountName: string; generation: number; phase: ScreenPhase };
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
  const screensRef = useRef<OpenScreen[]>([]);
  const opening = useRef(new Set<string>());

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
    replaceScreens(screensRef.current.filter((item) => item.session.id !== sessionId));
  }, [replaceScreens]);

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
      return true;
    } catch (error) {
      setNotice(connectionProblem(error));
      return false;
    } finally {
      opening.current.delete(session.id);
    }
  }, [api, replaceScreens]);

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
    closeScreen(sessionId);
    setTerminatedSessionIds((current) => new Set([...current, sessionId]));
    setNotice({ message: text.sessions.terminated(sessionId), tone: "success" });
  }, [api, closeScreen]);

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
                  <Button type="button" variant="ghost" aria-label={text.screenWorkspace.closeTab(item.accountName)} onClick={() => closeScreen(item.session.id)}>×</Button>
                </div>
              ))}
            </div>
            <span className={screenWorkspaceCountClass}>{text.screenWorkspace.count(screens.length, MAX_OPEN_SCREENS)}</span>
          </header> : null}
          {notice ? <div className={screenWorkspaceNoticeClass}><Alert tone={notice.tone}>{notice.message}</Alert></div> : null}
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
                  onClose={() => closeScreen(item.session.id)}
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
