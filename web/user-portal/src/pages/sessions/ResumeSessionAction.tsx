import { useRef, useState } from "react";
import { useNavigate } from "react-router";
import { Alert, Button } from "@openbastion/ui";
import { ApiError, type Api } from "../../shared/api";
import { text } from "../../shared/text";
import { isPodProtocol, isScreenProtocol, isWorkbenchProtocol, terminalPath, validTicket, workbenchPath, type MySession, type SshTicket } from "./sessions";
import { TicketPanel } from "./TicketPanel";
import { useScreenWorkspace } from "../../app/ScreenWorkspace";
import { portalResumeActionClass } from "../../app/portal-classes";

export function ResumeSessionAction({ api, session, accountName }: { api: Api; session: MySession; accountName: string }) {
  const [busy, setBusy] = useState(false);
  const [ticket, setTicket] = useState<SshTicket | null>(null);
  const [problem, setProblem] = useState<string | null>(null);
  const acting = useRef(false);
  const navigate = useNavigate();
  const { openScreen: openInWorkspace } = useScreenWorkspace();

  async function resume() {
    if (acting.current) return;
    acting.current = true;
    setBusy(true); setProblem(null); setTicket(null);
    try {
      if (session.protocol === "ssh") {
        const value = validTicket(await api.request<unknown>("POST", `/sessions/${encodeURIComponent(session.id)}/connect`));
        if (value) setTicket(value); else setProblem(text.sessions.errors.unexpectedTicket);
      } else if (isScreenProtocol(session.protocol)) {
        await openInWorkspace(session, accountName);
      }
    } catch (err) {
      setProblem(err instanceof ApiError && err.status === 401 ? text.catalogue.expired : text.sessions.errors.connectUnavailable);
    } finally { acting.current = false; setBusy(false); }
  }

  if (isWorkbenchProtocol(session.protocol)) {
    return <div className={portalResumeActionClass}><Button type="button" variant="primary" aria-label={text.workbench.openLabel(accountName)} onClick={() => navigate(workbenchPath(session.id))}>{text.workbench.open}</Button></div>;
  }

  if (isPodProtocol(session.protocol)) {
    return <div className={portalResumeActionClass}><Button type="button" variant="primary" aria-label={text.terminal.openLabel(accountName)} onClick={() => navigate(terminalPath(session.id))}>{text.terminal.open}</Button></div>;
  }

  return (
    <div className={portalResumeActionClass}>
      <Button type="button" variant="primary" disabled={busy} aria-label={session.protocol === "ssh" ? text.sessions.connectLabel(accountName) : text.sessions.openScreenLabel(accountName)} onClick={() => void resume()}>
        {busy ? text.sessions.connecting : session.protocol === "ssh" ? text.sessions.connect : text.sessions.openScreen}
      </Button>
      {problem ? <Alert tone="danger">{problem}</Alert> : null}
      {ticket ? <TicketPanel sessionId={session.id} ticket={ticket} onDone={() => setTicket(null)} /> : null}
    </div>
  );
}
