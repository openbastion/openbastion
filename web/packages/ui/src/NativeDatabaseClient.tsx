import { useEffect, useRef, useState } from "react";
import { Alert } from "./components/Alert";
import { Button } from "./components/Button";

// The engines whose native clients the Database Proxy serves (ADR-0139, ADR-0237).
const engines = ["postgresql", "mysql", "redis", "mongodb", "sqlserver"] as const;
export type NativeDatabaseEngine = (typeof engines)[number];

export const hasNativeDatabaseClient = (protocol: string): protocol is NativeDatabaseEngine => (engines as readonly string[]).includes(protocol);

// What POST /sessions/{id}/connect answers for a person's own database client.
export interface NativeDatabaseTicket {
  engine: NativeDatabaseEngine;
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
  // How a client of the engine checks the server, and what its software has to be told.
  engines: Record<NativeDatabaseEngine, { certificate: string; software: string }>;
  invalid: string;
  hide: string;
}

// A name an account may have, and no character that a page or a terminal would not show.
const isName = (v: unknown): v is string => typeof v === "string" && v !== "" && v.length <= 128 && !/[\p{Cc}\p{Cf}\p{Zl}\p{Zp}]/u.test(v);

// readNativeDatabaseTicket holds the answer to its contract: anything else is never shown as a
// credential, nor put in a command that a person will paste in a terminal.
export function readNativeDatabaseTicket(value: unknown): NativeDatabaseTicket | null {
  if (!value || typeof value !== "object" || Array.isArray(value)) return null;
  const t = value as Record<string, unknown>;
  if (typeof t.protocol !== "string" || !hasNativeDatabaseClient(t.protocol) || !isName(t.databaseUser) || !isName(t.databaseName)) return null;
  if (typeof t.ticket !== "string" || !/^[A-Za-z0-9_-]{20,512}$/.test(t.ticket)) return null;
  if (typeof t.expiresAt !== "string" || Number.isNaN(Date.parse(t.expiresAt)) || typeof t.proxyEndpoint !== "string") return null;
  const endpoint = /^(?:\[([0-9A-Fa-f:.]+)\]|([A-Za-z0-9.-]+)):(\d{1,5})$/.exec(t.proxyEndpoint);
  if (!endpoint) return null;
  const port = Number(endpoint[3]);
  if (port < 1 || port > 65535) return null;
  return { engine: t.protocol, host: endpoint[1] ?? endpoint[2], port, ticket: t.ticket, expiresAt: t.expiresAt, user: t.databaseUser, database: t.databaseName };
}

// nativeDatabaseCommand never holds the ticket: a command line is kept in a history, and seen by other
// processes.
export function nativeDatabaseCommand(t: NativeDatabaseTicket): string {
  return { postgresql: psql, mysql, redis: redisCli, mongodb: mongosh, sqlserver: sqlcmd }[t.engine](t);
}

const plain = /^[A-Za-z0-9_.-]+$/;
// In double quotes every terminal reads it; a name with anything else in it is for a POSIX shell.
const posix = (v: string) => `'${v.replace(/'/g, `'\\''`)}'`;

function redisCli(t: NativeDatabaseTicket): string {
  const user = plain.test(t.user) && !t.user.startsWith("-") ? t.user : posix(t.user);
  return `redis-cli --tls -h ${t.host} -p ${t.port} --sni ${t.host} --user ${user} --askpass${/^[1-9]\d*$/.test(t.database) ? ` -n ${t.database}` : ""}`;
}

// The options that take a value hold it, so that a name is never read as one of them.
function mysql(t: NativeDatabaseTicket): string {
  const value = (v: string) => (plain.test(v) ? v : posix(v));
  return `mysql --host=${t.host} --port=${t.port} --user=${value(t.user)} --database=${value(t.database)} --ssl-mode=VERIFY_IDENTITY --password`;
}

// The name of a database holds no quote nor sign of a terminal once it is written for a URL, or is quoted.
function mongosh(t: NativeDatabaseTicket): string {
  const host = t.host.includes(":") ? `[${t.host}]` : t.host;
  const url = `mongodb://${host}:${t.port}/${encodeURIComponent(t.database)}?tls=true&maxPoolSize=1`;
  return `mongosh ${plain.test(t.database) ? `"${url}"` : posix(url)} --username=${plain.test(t.user) ? t.user : posix(t.user)} --authenticationMechanism=PLAIN`;
}

// PowerShell reads a comma as the start of a list, unless it is quoted.
function sqlcmd(t: NativeDatabaseTicket): string {
  const value = (v: string) => (plain.test(v) ? v : posix(v));
  return `sqlcmd -S "tcp:${t.host},${t.port}" -U ${value(t.user)} -d ${value(t.database)} -N`;
}

function psql(t: NativeDatabaseTicket): string {
  const value = (v: string) => (plain.test(v) ? v : `'${v.replace(/[\\']/g, "\\$&")}'`);
  const parameters = `host=${t.host} port=${t.port} user=${value(t.user)} dbname=${value(t.database)} sslmode=verify-full`;
  return plain.test(t.user) && plain.test(t.database) ? `psql "${parameters}"` : `psql ${posix(parameters)}`;
}

// The way into a database session with the person's own software. The ticket is asked for on a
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
              <dd><code>{nativeDatabaseCommand(ticket)}</code></dd>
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
            <p>{labels.engines[ticket.engine].certificate}</p>
            <p>{labels.engines[ticket.engine].software}</p>
            <Button type="button" variant="secondary" className="justify-self-start" onClick={() => setTicket(null)}>{labels.hide}</Button>
          </div>
        </Alert>
      ) : null}
    </div>
  );
}
