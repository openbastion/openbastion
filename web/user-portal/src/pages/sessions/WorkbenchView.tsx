import { useEffect, useState } from "react";
import { Workbench, readAttach, readAttachTicket } from "@openbastion/workbench";
import { Alert, Button, mutedTextClass } from "@openbastion/ui";
import type { Api } from "../../shared/api";
import { useLanguage } from "../../shared/i18n/language";
import { text } from "../../shared/text";
import { portalSectionHeadClass, portalTerminalClass } from "../../app/portal-classes";
import { connectionProblem } from "./connectionProblem";
import { loadOwnSession, type SessionRead } from "./sessions";

// The database workbench of one of the person's sessions (ADR-0237): the shared workbench, given a
// connection by this portal's API. Each click on a new connection is one POST /connect.
export function WorkbenchView({ api, sessionId, requester, accountNames, onClose }: { api: Api; sessionId: string; requester: string; accountNames: ReadonlyMap<string, string>; onClose: () => void }) {
  const language = useLanguage();
  const [session, setSession] = useState<SessionRead | "loading">("loading");
  useEffect(() => {
    const controller = new AbortController();
    setSession("loading");
    void loadOwnSession(api, requester, sessionId, controller.signal).then((read) => { if (!controller.signal.aborted) setSession(read); });
    return () => controller.abort();
  }, [api, requester, sessionId]);

  const connect = async () => {
    const attach = readAttach(await api.connectWorkbench<unknown>(sessionId), sessionId);
    const ticket = attach && readAttachTicket(await api.createWorkbenchAttachTicket<unknown>(sessionId, attach.attachId), attach);
    if (!attach || !ticket) throw new Error("invalid workbench attach");
    return { attach: attach.attach, ticket };
  };

  const found = typeof session === "object" ? session : null;
  return (
    <section className={portalTerminalClass} aria-labelledby="portal-workbench-title">
      <header className={portalSectionHeadClass}>
        <div>
          <h1 id="portal-workbench-title">{text.workbench.title}</h1>
          <p className={mutedTextClass}>{found ? <>{accountNames.get(found.privilegedAccountId) || found.privilegedAccountId} · </> : null}{text.sessions.sessionId} <code>{sessionId}</code></p>
        </div>
        <Button type="button" variant="secondary" onClick={onClose}>{text.workbench.close}</Button>
      </header>
      {session === "loading" ? <p role="status">{text.workbench.loading}</p> : null}
      {typeof session === "string" && session !== "loading" ? <Alert tone="danger">{session === "expired" ? text.catalogue.expired : session === "missing" ? text.sessions.errors.notFound : text.sessions.errors.listUnavailable}</Alert> : null}
      {found && found.status !== "active" ? <Alert tone="warning">{text.workbench.notActive}</Alert> : null}
      {found?.status === "active" ? <Workbench key={sessionId} connect={connect} language={language} describe={(problem) => connectionProblem(problem).message} /> : null}
    </section>
  );
}
