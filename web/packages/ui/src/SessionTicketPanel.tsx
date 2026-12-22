import { useEffect } from "react";
import { Alert } from "./components/Alert";
import { Button } from "./components/Button";

export interface SessionConnectionTicket {
  host: string;
  port: number;
  ticket: string;
  expiresAt: string;
}

export interface SessionTicketLabels {
  title: string;
  intro: (sessionId: string) => string;
  command: string;
  password: string;
  until: string;
  once: string;
  hide: string;
  transfers: {
    title: string;
    intro: string;
    sftp: string;
    scpUp: string;
    scpDown: string;
    rsync: string;
    file: string;
    path: string;
    folder: string;
    kept: string;
  };
}

// A one-time SSH connection ticket. The caller owns its lifetime; this panel only renders it and
// asks the caller to discard it on expiry or dismissal. No storage, URL, clipboard or logging.
export function SessionTicketPanel({
  sessionId,
  ticket,
  labels,
  locale,
  detailsClassName,
  className,
  onDone,
}: {
  sessionId: string;
  ticket: SessionConnectionTicket;
  labels: SessionTicketLabels;
  locale: string;
  detailsClassName?: string;
  className?: string;
  onDone: () => void;
}) {
  useEffect(() => {
    let timer: number | undefined;
    const expire = () => {
      const remaining = Date.parse(ticket.expiresAt) - Date.now();
      if (remaining <= 0) { onDone(); return; }
      timer = window.setTimeout(expire, Math.min(remaining, 2_147_000_000));
    };
    expire();
    return () => { if (timer !== undefined) window.clearTimeout(timer); };
  }, [ticket.expiresAt, onDone]);

  const transfer = labels.transfers;
  return (
    <Alert tone="info" role="region" aria-label={labels.title} className={className}>
      {/* Alert lays its children out in a row, for an icon beside a message: the panel is one
          column inside it, or its title, details and commands are squeezed side by side. */}
      <div data-slot="session-ticket" className="grid min-w-0 flex-1 gap-3 [&_h2]:m-0 [&_h3]:m-0 [&_p]:m-0">
      <h2>{labels.title}</h2>
      <p>{labels.intro(sessionId)}</p>
      <dl className={detailsClassName}>
        <dt>{labels.command}</dt>
        <dd><code>{`ssh -p ${ticket.port} ${ticket.host}`}</code></dd>
        <dt>{labels.password}</dt>
        <dd><code data-testid="ssh-ticket">{ticket.ticket}</code></dd>
        <dt>{labels.until}</dt>
        <dd><time dateTime={ticket.expiresAt}>{new Date(ticket.expiresAt).toLocaleTimeString(locale)}</time></dd>
      </dl>
      <p>{labels.once}</p>
      <section aria-label={transfer.title} className="grid gap-2">
        <h3>{transfer.title}</h3>
        <p>{transfer.intro}</p>
        <dl className={detailsClassName}>
          <dt>{transfer.sftp}</dt>
          <dd><code>{`sftp -P ${ticket.port} ${ticket.host}`}</code></dd>
          <dt>{transfer.scpUp}</dt>
          <dd><code>{`scp -P ${ticket.port} ${transfer.file} ${ticket.host}:${transfer.path}`}</code></dd>
          <dt>{transfer.scpDown}</dt>
          <dd><code>{`scp -P ${ticket.port} ${ticket.host}:${transfer.path} ${transfer.file}`}</code></dd>
          <dt>{transfer.rsync}</dt>
          <dd><code>{`rsync -a -e 'ssh -p ${ticket.port}' ${transfer.folder}/ ${ticket.host}:${transfer.path}/`}</code></dd>
        </dl>
        <p>{transfer.kept}</p>
      </section>
      <Button type="button" variant="secondary" className="justify-self-start" onClick={onDone}>{labels.hide}</Button>
      </div>
    </Alert>
  );
}
