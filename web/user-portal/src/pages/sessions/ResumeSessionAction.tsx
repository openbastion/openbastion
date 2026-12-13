import { useRef, useState } from "react";
import { Alert, Button } from "@openbastion/ui";
import { ScreenView } from "@openbastion/screen";
import { ApiError, type Api } from "../../shared/api";
import { text } from "../../shared/text";
import { isScreenProtocol, validScreenAttach, validTicket, type MySession, type SshTicket } from "./sessions";
import { TicketPanel } from "./TicketPanel";

export function ResumeSessionAction({ api, session, accountName }: { api: Api; session: MySession; accountName: string }) {
  const [busy, setBusy] = useState(false);
  const [ticket, setTicket] = useState<SshTicket | null>(null);
  const [attach, setAttach] = useState<string | null>(null);
  const [problem, setProblem] = useState<string | null>(null);
  const [terminated, setTerminated] = useState(false);
  const acting = useRef(false);

  async function terminateScreenSession() {
    await api.request<unknown>("DELETE", `/sessions/${encodeURIComponent(session.id)}`);
    setAttach(null);
    setProblem(null);
    setTerminated(true);
  }

  async function resume() {
    if (acting.current) return;
    acting.current = true;
    setBusy(true); setProblem(null); setTerminated(false); setTicket(null); setAttach(null);
    try {
      if (session.protocol === "ssh") {
        const value = validTicket(await api.request<unknown>("POST", `/sessions/${encodeURIComponent(session.id)}/connect`));
        if (value) setTicket(value); else setProblem(text.sessions.errors.unexpectedTicket);
      } else if (isScreenProtocol(session.protocol)) {
        const value = validScreenAttach(await api.connectScreen<unknown>(session.id), session);
        if (value) setAttach(value.attach); else setProblem(text.sessions.errors.unexpectedAttach);
      }
    } catch (err) {
      setProblem(err instanceof ApiError && err.status === 401 ? text.catalogue.expired : text.sessions.errors.connectUnavailable);
    } finally { acting.current = false; setBusy(false); }
  }

  return (
    <div className="portal-resume-action">
      <Button type="button" variant="primary" disabled={busy || terminated} aria-label={session.protocol === "ssh" ? text.sessions.connectLabel(accountName) : text.sessions.openScreenLabel(accountName)} onClick={() => void resume()}>
        {busy ? text.sessions.connecting : session.protocol === "ssh" ? text.sessions.connect : text.sessions.openScreen}
      </Button>
      {problem ? <Alert tone="danger">{problem}</Alert> : null}
      {terminated ? <Alert tone="success">{text.sessions.terminated(session.id)}</Alert> : null}
      {ticket ? <TicketPanel sessionId={session.id} ticket={ticket} onDone={() => setTicket(null)} /> : null}
      {attach ? <section className="portal-screen" aria-label={text.sessions.screenTitle(accountName)}><ScreenView attach={attach} text={text.screen} onReconnect={() => void resume()} onClose={() => setAttach(null)} hud={{ account: accountName, protocol: session.protocol as "rdp" | "vnc", expiresAt: session.expiresAt, onTerminate: terminateScreenSession }} /></section> : null}
    </div>
  );
}
