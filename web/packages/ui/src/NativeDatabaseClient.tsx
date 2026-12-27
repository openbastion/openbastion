import { useEffect, useRef, useState } from "react";
import { Alert } from "./components/Alert";
import { Button } from "./components/Button";

// What POST /sessions/{id}/connect answers for a person's own PostgreSQL client (ADR-0139).
export interface NativeDatabaseTicket {
  host: string;
  port: number;
  ticket: string;
  expiresAt: string;
  user: string;
  database: string;
}

export interface NativeDatabaseLabels {
  open: string;
  opening: string;
  title: string;
  intro: string;
  command: string;
  host: string;
  port: string;
  user: string;
  database: string;
  password: string;
  until: string;
  once: string;
  certificate: string;
  graphical: string;
  invalid: string;
  hide: string;
}

// A name PostgreSQL may have, and no character that a page or a terminal would not show.
const isName = (v: unknown): v is string => typeof v === "string" && v !== "" && v.length <= 63 && !/[\p{Cc}\p{Cf}\p{Zl}\p{Zp}]/u.test(v);

// readNativeDatabaseTicket holds the answer to its contract: anything else is never shown as a
// credential, nor put in a command that a person will paste in a terminal.
export function readNativeDatabaseTicket(value: unknown): NativeDatabaseTicket | null {
  if (!value || typeof value !== "object" || Array.isArray(value)) return null;
  const t = value as Record<string, unknown>;
  if (t.protocol !== "postgresql" || !isName(t.databaseUser) || !isName(t.databaseName)) return null;
  if (typeof t.ticket !== "string" || !/^[A-Za-z0-9_-]{20,512}$/.test(t.ticket)) return null;
  if (typeof t.expiresAt !== "string" || Number.isNaN(Date.parse(t.expiresAt)) || typeof t.proxyEndpoint !== "string") return null;
  const endpoint = /^(?:\[([0-9A-Fa-f:.]+)\]|([A-Za-z0-9.-]+)):(\d{1,5})$/.exec(t.proxyEndpoint);
  if (!endpoint) return null;
  const port = Number(endpoint[3]);
  if (port < 1 || port > 65535) return null;
  return { host: endpoint[1] ?? endpoint[2], port, ticket: t.ticket, expiresAt: t.expiresAt, user: t.databaseUser, database: t.databaseName };
}

// psqlCommand never holds the ticket: a command line is kept in a history, and seen by other processes.
export function psqlCommand(t: NativeDatabaseTicket): string {
  const plain = /^[A-Za-z0-9_.-]+$/;
  const value = (v: string) => (plain.test(v) ? v : `'${v.replace(/[\\']/g, "\\$&")}'`);
  const parameters = `host=${t.host} port=${t.port} user=${value(t.user)} dbname=${value(t.database)} sslmode=verify-full`;
  // In double quotes every terminal reads it; a name with anything else in it is for a POSIX shell.
  return plain.test(t.user) && plain.test(t.database) ? `psql "${parameters}"` : `psql '${parameters.replace(/'/g, `'\\''`)}'`;
}

// The way into a PostgreSQL session with the person's own software. The ticket is asked for on a
// click, shown until it ends, and never kept: not in storage, a URL, the clipboard or a log.
export function NativeDatabaseClient({ request, describe, labels, locale, detailsClassName, className, disabled }: {
  request: () => Promise<unknown>;
  describe: (problem: unknown) => string;
  labels: NativeDatabaseLabels;
  locale: string;
  detailsClassName?: string;
  className?: string;
  disabled?: boolean;
}) {
  const [ticket, setTicket] = useState<NativeDatabaseTicket | null>(null);
  const [problem, setProblem] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  const asking = useRef(false);

  useEffect(() => {
    if (!ticket) return;
    const timer = window.setTimeout(() => setTicket(null), Math.min(Math.max(0, Date.parse(ticket.expiresAt) - Date.now()), 2_147_000_000));
    return () => window.clearTimeout(timer);
  }, [ticket]);

  async function ask() {
    if (asking.current) return;
    asking.current = true;
    setBusy(true); setProblem(null); setTicket(null);
    try {
      const answer = readNativeDatabaseTicket(await request());
      if (answer) setTicket(answer); else setProblem(labels.invalid);
    } catch (error) {
      setProblem(describe(error));
    } finally {
      asking.current = false;
      setBusy(false);
    }
  }

  return (
    <div data-slot="native-database" className="grid min-w-0 gap-3 justify-items-start">
      <Button type="button" variant="secondary" disabled={disabled || busy} onClick={() => void ask()}>{busy ? labels.opening : labels.open}</Button>
      {problem ? <Alert tone="danger">{problem}</Alert> : null}
      {ticket ? (
        <Alert tone="info" role="region" aria-label={labels.title} className={className}>
          <div className="grid min-w-0 flex-1 gap-3 [&_h3]:m-0 [&_p]:m-0">
            <h3>{labels.title}</h3>
            <p>{labels.intro}</p>
            <dl className={detailsClassName}>
              <dt>{labels.command}</dt>
              <dd><code>{psqlCommand(ticket)}</code></dd>
              <dt>{labels.host}</dt>
              <dd><code>{ticket.host}</code></dd>
              <dt>{labels.port}</dt>
              <dd><code>{ticket.port}</code></dd>
              <dt>{labels.user}</dt>
              <dd><code>{ticket.user}</code></dd>
              <dt>{labels.database}</dt>
              <dd><code>{ticket.database}</code></dd>
              <dt>{labels.password}</dt>
              <dd><code data-testid="native-ticket">{ticket.ticket}</code></dd>
              <dt>{labels.until}</dt>
              <dd><time dateTime={ticket.expiresAt}>{new Date(ticket.expiresAt).toLocaleTimeString(locale)}</time></dd>
            </dl>
            <p>{labels.once}</p>
            <p>{labels.certificate}</p>
            <p>{labels.graphical}</p>
            <Button type="button" variant="secondary" className="justify-self-start" onClick={() => setTicket(null)}>{labels.hide}</Button>
          </div>
        </Alert>
      ) : null}
    </div>
  );
}
