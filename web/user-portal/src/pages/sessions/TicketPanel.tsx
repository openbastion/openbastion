import { useEffect } from "react";
import { Alert, Button } from "@openbastion/ui";
import { text } from "../../shared/text";
import type { SshTicket } from "./sessions";

// The one-time SSH ticket (ADR-0075 § 6): shown in this panel and nowhere else — not in storage,
// a URL or a log — and dropped when it expires, when the panel is closed, or when the page goes.
// The target's secret never reaches the browser: the ticket is the password the SSH Proxy expects.
export function TicketPanel({ sessionId, ticket, onDone }: { sessionId: string; ticket: SshTicket; onDone: () => void }) {
  useEffect(() => {
    const left = Date.parse(ticket.expiresAt) - Date.now();
    const timer = window.setTimeout(onDone, Math.max(0, Math.min(left, 2_147_000_000)));
    return () => window.clearTimeout(timer);
  }, [ticket, onDone]);
  return (
    <Alert tone="info" role="region" aria-label={text.ticket.title}>
      <h2>{text.ticket.title}</h2>
      <p>{text.ticket.intro(sessionId)}</p>
      <dl className="portal-identity">
        <dt>{text.ticket.command}</dt>
        <dd><code>{`ssh -p ${ticket.port} ${ticket.host}`}</code></dd>
        <dt>{text.ticket.password}</dt>
        <dd><code data-testid="ssh-ticket">{ticket.ticket}</code></dd>
        <dt>{text.ticket.until}</dt>
        <dd><time dateTime={ticket.expiresAt}>{new Date(ticket.expiresAt).toLocaleTimeString("fr-FR")}</time></dd>
      </dl>
      <p className="ob-muted">{text.ticket.once}</p>
      <Button type="button" variant="secondary" onClick={onDone}>{text.ticket.hide}</Button>
    </Alert>
  );
}
