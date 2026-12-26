import { useCallback, useEffect, useRef, useState, type ReactNode } from "react";
import { Alert, Badge, Button, Dialog, DialogContent, DialogDescription, DialogTitle, Input, Table, TableBody, TableCaption, TableCell, TableHead, TableHeader, TableRow, Textarea, formActionsClass, mutedTextClass, visuallyHiddenClass } from "@openbastion/ui";
import type { WorkbenchConnection } from "./connection";
import type { Key } from "./KeyExplorer";
import { keyKinds, type KeyKind, type Result } from "./protocol";
import { entryActions, nextPage } from "./redis";
import { CELL, cellClass, codeClass } from "./ResultView";
import type { RedisText } from "./text";

type Content =
  | { phase: "loading" }
  | { phase: "failed" }
  | { phase: "gone" }
  | { phase: "other"; kind: string }
  | { phase: "ready"; kind: KeyKind; expiry: number; from: string; page: Result };

const isKind = (kind: string): kind is KeyKind => (keyKinds as readonly string[]).includes(kind);

/** One key: its type, its expiry and what it holds, a page at a time. Every change is a command, shown first. */
export function KeyView({ connection, name, writes, disabled, paused, reload, text, onRun }: { connection: WorkbenchConnection; name: Key & { argument: string }; writes: boolean; disabled: boolean; paused: boolean; reload: number; text: RedisText; onRun: (command: string) => void }) {
  const [content, setContent] = useState<Content>({ phase: "loading" });
  const [entry, setEntry] = useState<[number, number] | null>(null);
  const [asking, setAsking] = useState<"expiry" | "persist" | "remove" | null>(null);
  const turn = useRef(0);
  const key = name.argument;

  const load = useCallback(async (from: string) => {
    const mine = ++turn.current;
    const show = (c: Content) => { if (turn.current === mine) setContent(c); };
    setEntry(null);
    show({ phase: "loading" });
    try {
      const type = await connection.read({ what: "key_type", key });
      const kind = type.state === "ok" ? type.tag : undefined;
      if (kind === undefined) return show({ phase: "failed" });
      if (kind === "none") return show({ phase: "gone" });
      if (!isKind(kind)) return show({ phase: "other", kind });
      const [expiry, page] = await Promise.all([connection.read({ what: "key_expiry", key }), connection.read({ what: "key_value", key, kind, ...(from ? { cursor: from } : {}) })]);
      if (expiry.state !== "ok" || page.state !== "ok") return show({ phase: "failed" });
      show({ phase: "ready", kind, expiry: Number(expiry.rows[0]?.[0] ?? -1), from, page });
    } catch { show({ phase: "failed" }); }
  }, [connection, key]);

  useEffect(() => { if (!paused) void load(""); }, [load, reload, paused]);

  const next = content.phase === "ready" ? nextPage(content.kind, content.from, content.page) : null;
  return (
    <div className="grid gap-3 min-w-0">
      <div className="flex flex-wrap items-center gap-2">
        <strong className="[overflow-wrap:anywhere]">{name.label}</strong>
        {content.phase === "ready" ? <><Badge tone="info">{text.kinds[content.kind]}</Badge><span className={mutedTextClass}>{content.expiry < 0 ? text.noExpiry : text.expiry(Math.ceil(content.expiry / 1000))}</span></> : null}
        <Button type="button" variant="ghost" disabled={paused || content.phase === "loading"} onClick={() => void load("")}>{text.reload}</Button>
      </div>
      {paused ? <p role="status" className="m-0">{text.paused}</p> : null}
      {content.phase === "loading" && !paused ? <p role="status">{text.loading}</p> : null}
      {content.phase === "failed" ? <Alert tone="danger">{text.readFailed}</Alert> : null}
      {content.phase === "gone" ? <Alert tone="warning">{text.gone}</Alert> : null}
      {content.phase === "other" ? <Alert tone="info">{text.unknownKind(content.kind)}</Alert> : null}
      {content.phase === "ready" ? (
        <>
          {content.page.truncated ? <Alert tone="warning">{text.truncated}</Alert> : null}
          {content.page.rows.length === 0 ? <p>{next === null ? text.empty : text.emptyPage}</p> : <Entries page={content.page} text={text} onChoose={setEntry} />}
          {next !== null || content.from !== "" ? (
            <div className="flex flex-wrap gap-2">
              {content.from !== "" ? <Button type="button" variant="secondary" disabled={paused} onClick={() => void load("")}>{text.firstPage}</Button> : null}
              {next !== null ? <Button type="button" variant="secondary" disabled={paused} onClick={() => void load(next)}>{text.nextPage}</Button> : null}
            </div>
          ) : null}
        </>
      ) : null}
      {writes && (content.phase === "ready" || content.phase === "other") ? (
        <div className="flex flex-wrap gap-2">
          <Button type="button" variant="secondary" disabled={disabled} onClick={() => setAsking("expiry")}>{text.setExpiry}</Button>
          {content.phase === "ready" && content.expiry >= 0 ? <Button type="button" variant="secondary" disabled={disabled} onClick={() => setAsking("persist")}>{text.persist}</Button> : null}
          <Button type="button" variant="secondary" disabled={disabled} onClick={() => setAsking("remove")}>{text.removeKey}</Button>
        </div>
      ) : null}
      {entry !== null && content.phase === "ready" ? (
        <EntryDialog content={content} at={entry} keyArgument={key} writes={writes && !disabled} text={text} onRun={onRun} onClose={() => setEntry(null)} />
      ) : null}
      {asking === "expiry" ? (
        <WriteDialog title={text.setExpiry} label={text.seconds} initial="3600" text={text} write={(v) => (/^[1-9][0-9]{0,11}$/.test(v) ? `EXPIRE ${key} ${v}` : null)} onRun={onRun} onClose={() => setAsking(null)} />
      ) : null}
      {asking === "persist" ? <WriteDialog title={text.persist} text={text} write={() => `PERSIST ${key}`} onRun={onRun} onClose={() => setAsking(null)} /> : null}
      {asking === "remove" ? <WriteDialog title={text.removeKey} text={text} write={() => `UNLINK ${key}`} onRun={onRun} onClose={() => setAsking(null)} /> : null}
    </div>
  );
}

function Entries({ page, text, onChoose }: { page: Result; text: RedisText; onChoose: (at: [number, number]) => void }) {
  return (
    <Table containerClassName="max-h-[50vh] overflow-auto">
      <TableCaption className={visuallyHiddenClass}>{text.entries}</TableCaption>
      <TableHeader><TableRow><TableHead>{text.rowNumber}</TableHead>{page.columns.map((c) => <TableHead key={c.name}>{c.name}</TableHead>)}</TableRow></TableHeader>
      <TableBody>
        {page.rows.map((row, r) => (
          <TableRow key={r}>
            <TableCell className={mutedTextClass}>{r + 1}</TableCell>
            {row.map((value, c) => (
              <TableCell key={c}>
                <button type="button" className={cellClass} onClick={() => onChoose([r, c])}>
                  <span className={visuallyHiddenClass}>{text.cell(page.columns[c].name, r + 1)} : </span>
                  {(value ?? "").slice(0, CELL)}{(value ?? "").length > CELL || page.cut.has(`${r},${c}`) ? "…" : ""}
                </button>
              </TableCell>
            ))}
          </TableRow>
        ))}
      </TableBody>
    </Table>
  );
}

// One entry: its whole value, then what may be done to it.
function EntryDialog({ content, at: [row, col], keyArgument, writes, text, onRun, onClose }: { content: Content & { phase: "ready" }; at: [number, number]; keyArgument: string; writes: boolean; text: RedisText; onRun: (command: string) => void; onClose: () => void }) {
  const [doing, setDoing] = useState<"change" | "remove" | null>(null);
  const { page, kind, from } = content;
  const { change, remove } = entryActions(kind, keyArgument, from, page, row);
  const title = text.cell(page.columns[col].name, row + 1), place = `${row},${col}`;
  if (doing === "change" && change) return <WriteDialog title={title} label={text.value} initial={change.value} long text={text} write={change.write} onRun={onRun} onClose={onClose} />;
  if (doing === "remove" && remove) return <WriteDialog title={text.removeEntry} text={text} write={() => remove} onRun={onRun} onClose={onClose} />;
  const changes = kind === "string" || kind === "hash" || kind === "list" || kind === "zset";
  return (
    <Frame title={title} description={text.kinds[kind]} onClose={onClose}>
      <pre className={codeClass} tabIndex={0} aria-label={text.cellTitle}>{page.rows[row][col]}</pre>
      {page.cut.has(place) ? <p className={mutedTextClass}>{text.cellCut}</p> : null}
      {page.quoted.has(place) ? <p className={mutedTextClass}>{text.cellQuoted}</p> : null}
      {writes && changes && !change ? <p className={mutedTextClass}>{text.notChanged}</p> : null}
      <div className={formActionsClass}>
        {writes && change ? <Button type="button" variant="secondary" onClick={() => setDoing("change")}>{text.edit}</Button> : null}
        {writes && remove ? <Button type="button" variant="secondary" onClick={() => setDoing("remove")}>{text.removeEntry}</Button> : null}
        <Button type="button" variant="ghost" onClick={onClose}>{text.close}</Button>
      </div>
    </Frame>
  );
}

// A change is a command: written, shown, and run only once confirmed (ADR-0237 §6).
function WriteDialog({ title, label, initial = "", long = false, text, write, onRun, onClose }: { title: string; label?: string; initial?: string; long?: boolean; text: RedisText; write: (value: string) => string | null; onRun: (command: string) => void; onClose: () => void }) {
  const [value, setValue] = useState(initial);
  const command = write(value);
  return (
    <Frame title={title} description={text.willRun} onClose={onClose}>
      {label ? <label className="grid gap-1">{label}{long
        ? <Textarea value={value} spellCheck={false} onChange={(e) => setValue(e.target.value)} />
        : <Input value={value} inputMode="numeric" autoComplete="off" onChange={(e) => setValue(e.target.value)} />}</label> : null}
      <pre className={codeClass} tabIndex={0} aria-label={text.willRun}><code>{command ?? "…"}</code></pre>
      <div className={formActionsClass}>
        <Button type="button" variant="danger" disabled={command === null} onClick={() => { if (command !== null) onRun(command); onClose(); }}>{text.runThis}</Button>
        <Button type="button" variant="ghost" onClick={onClose}>{text.close}</Button>
      </div>
    </Frame>
  );
}

function Frame({ title, description, onClose, children }: { title: string; description: string; onClose: () => void; children: ReactNode }) {
  return <Dialog open onOpenChange={(open) => { if (!open) onClose(); }}><DialogContent><DialogTitle>{title}</DialogTitle><DialogDescription>{description}</DialogDescription>{children}</DialogContent></Dialog>;
}
