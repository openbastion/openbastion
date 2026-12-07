import { useEffect } from "react";
import { Alert, Button } from "@openbastion/ui";
import { text } from "../../shared/text";
import { localeCode } from "../../shared/i18n/language";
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
        <dd><time dateTime={ticket.expiresAt}>{new Date(ticket.expiresAt).toLocaleTimeString(localeCode())}</time></dd>
      </dl>
      <p className="ob-muted">{text.ticket.once}</p>
      <TransferCommands host={ticket.host} port={ticket.port} />
      <Button type="button" variant="secondary" onClick={onDone}>{text.ticket.hide}</Button>
    </Alert>
  );
}

// How to transfer files over the same proxy (ADR-0170): only what the SSH Proxy accepts (SFTP,
// scp, rsync — ADR-0038, ADR-0082), and what is kept of a transfer, said before the first one.
// Nothing here carries a file: the user's own client does, through the proxy.
function TransferCommands({ host, port }: { host: string; port: number }) {
  const t = text.ticket.transfers;
  return (
    <section aria-label={t.title}>
      <h3>{t.title}</h3>
      <p>{t.intro}</p>
      <dl className="portal-identity">
        <dt>{t.sftp}</dt>
        <dd><code>{`sftp -P ${port} ${host}`}</code></dd>
        <dt>{t.scpUp}</dt>
        <dd><code>{`scp -P ${port} ${t.file} ${host}:${t.path}`}</code></dd>
        <dt>{t.scpDown}</dt>
        <dd><code>{`scp -P ${port} ${host}:${t.path} ${t.file}`}</code></dd>
        <dt>{t.rsync}</dt>
        <dd><code>{`rsync -a -e 'ssh -p ${port}' ${t.folder}/ ${host}:${t.path}/`}</code></dd>
      </dl>
      <p className="ob-muted">{t.kept}</p>
    </section>
  );
}
