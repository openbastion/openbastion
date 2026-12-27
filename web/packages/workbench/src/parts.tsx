import { useCallback, useEffect, useState, useSyncExternalStore, type ReactNode } from "react";
import { Alert, AppConfirmDialog, Badge, Button, Dialog, DialogContent, DialogDescription, DialogTitle, Input, Select, Textarea, formActionsClass, mutedTextClass } from "@openbastion/ui";
import { tooLong, type ConnectionState, type WorkbenchConnection } from "./connection";
import type { Mode, Result } from "./protocol";
import { codeClass } from "./ResultView";
import { endText, type WorkbenchText } from "./text";

// What every workbench has, whatever its target speaks.

const TIMEOUTS = [0, 300, 900]; // seconds; 0: the installation's default

/** The statements of a person on one connection: one at a time, asked about first when they are drastic. */
export function useStatements(connection: WorkbenchConnection, text: WorkbenchText, isDrastic: (statement: string) => boolean) {
  const state = useSyncExternalStore(connection.subscribe, connection.snapshot);
  const [timeout, setTimeoutSeconds] = useState(0);
  const [notice, setNotice] = useState<string | null>(null);
  const [asking, setAsking] = useState<string | null>(null);
  const idle = state.phase === "ready" && state.running === null;

  /** Runs it, and gives the answer, or nothing when it did not leave or the connection ended. */
  const send = useCallback(async (statement: string): Promise<Result | null> => {
    setNotice(null);
    const wrong = statement.trim() === "" ? text.nothing : tooLong(statement) ? text.tooLong : null;
    if (wrong) {
      setNotice(wrong);
      return null;
    }
    try {
      return await connection.query(statement, timeout || undefined);
    } catch {
      return null; // the connection ended, and says it
    }
  }, [connection, timeout, text]);

  /** Whether the person is asked first, for what was written; `whole` is what will run. */
  const mustAsk = (written: string, whole = written): boolean => {
    if (state.mode !== "read_write" || !isDrastic(written)) return false;
    setAsking(whole);
    return true;
  };
  return { state, idle, send, mustAsk, asking, setAsking, notice, timeout, setTimeoutSeconds };
}

export function Ending({ state, text, describe, onReopen }: { state: ConnectionState; text: WorkbenchText; describe: (problem: unknown) => ReactNode; onReopen: () => void }) {
  if (state.phase !== "ended") return null;
  return (
    <Alert tone={state.end === "closed" || state.end === "expired" ? "warning" : "danger"}>
      {state.problem !== null ? describe(state.problem) : endText(text, state.end)}{" "}
      <Button type="button" variant="secondary" onClick={onReopen}>{text.reopen}</Button>
    </Alert>
  );
}

export function Head({ mode, version, text }: { mode: Mode; version: string; text: WorkbenchText }) {
  return (
    <p className="flex flex-wrap items-center gap-2 m-0">
      <Badge tone={mode === "read_write" ? "warning" : "info"}>{text.mode[mode]}</Badge>
      <span>{text.modeHint[mode]}</span>
      <span className={mutedTextClass}>{text.server(version)}</span>
    </p>
  );
}

/** Run or stop, and the time a statement is given. */
export function RunControls({ connection, state, text, idle, timeout, onTimeout, onRun, children }: {
  connection: WorkbenchConnection; state: ConnectionState; text: WorkbenchText; idle: boolean; timeout: number; onTimeout: (seconds: number) => void; onRun: () => void; children?: ReactNode;
}) {
  const { running } = state;
  return (
    <div className="flex flex-wrap [align-items:end] gap-2">
      {running ? (
        <><Button type="button" variant="danger" disabled={running.cancelling} onClick={() => connection.cancel()}>{running.cancelling ? text.cancelling : text.cancel}</Button><Elapsed since={running.since} text={text} /></>
      ) : (
        <><Button type="button" variant="primary" disabled={!idle} onClick={onRun}>{text.run}</Button>{children}</>
      )}
      <label className="grid gap-1">{text.timeout}
        <Select value={String(timeout)} onChange={(e) => onTimeout(Number(e.target.value))}>{TIMEOUTS.map((s) => <option key={s} value={s}>{s === 0 ? text.timeoutDefault : text.minutes(s / 60)}</option>)}</Select>
      </label>
    </div>
  );
}

/** The transaction, in the words of the target. */
export function TransactionBar({ state, text, idle, words, onRun }: { state: ConnectionState; text: WorkbenchText; idle: boolean; words: { begin: string; commit: string; rollback: string }; onRun: (statement: string) => void }) {
  const { transaction } = state;
  if (state.mode !== "read_write") return null;
  return (
    <div className="flex flex-wrap items-center gap-2" role="group" aria-label={text.transaction[transaction]}>
      <Badge tone={transaction === "idle" ? "neutral" : transaction === "open" ? "warning" : "danger"}>{text.transaction[transaction]}</Badge>
      {transaction === "idle" ? <Button type="button" variant="secondary" disabled={!idle} onClick={() => onRun(words.begin)}>{text.begin}</Button> : (
        <>
          {transaction === "open" ? <Button type="button" variant="primary" disabled={!idle} onClick={() => onRun(words.commit)}>{text.commit}</Button> : null}
          <Button type="button" variant="secondary" disabled={!idle} onClick={() => onRun(words.rollback)}>{text.rollback}</Button>
        </>
      )}
    </div>
  );
}

export function AskFirst({ statement, text, onRun, onLeave }: { statement: string | null; text: WorkbenchText; onRun: (statement: string) => void; onLeave: () => void }) {
  if (statement === null) return null;
  return (
    <AppConfirmDialog title={text.confirmTitle} description={text.confirmText} confirmLabel={text.confirm} cancelLabel={text.keep} workingLabel={text.confirm}
      onConfirm={async () => { onRun(statement); return true; }} onCancel={onLeave}>
      <pre className={codeClass}><code>{statement}</code></pre>
    </AppConfirmDialog>
  );
}

function Elapsed({ since, text }: { since: number; text: WorkbenchText }) {
  const [now, setNow] = useState(() => Date.now());
  useEffect(() => {
    const timer = window.setInterval(() => setNow(Date.now()), 1000);
    return () => window.clearInterval(timer);
  }, []);
  return <span className={mutedTextClass}>{text.running(Math.max(0, Math.floor((now - since) / 1000)))}</span>;
}

/** What a change needs said, beside the words of every workbench. */
export type WriteText = WorkbenchText & { willRun: string; runThis: string };

// A change is a command: written, shown, and run only once confirmed (ADR-0237 §6).
export function WriteDialog({ title, label, initial = "", long = false, text, write, onRun, onClose }: { title: string; label?: string; initial?: string; long?: boolean; text: WriteText; write: (value: string) => string | null; onRun: (command: string) => void; onClose: () => void }) {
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

export function Frame({ title, description, onClose, children }: { title: string; description: string; onClose: () => void; children: ReactNode }) {
  return <Dialog open onOpenChange={(open) => { if (!open) onClose(); }}><DialogContent><DialogTitle>{title}</DialogTitle><DialogDescription>{description}</DialogDescription>{children}</DialogContent></Dialog>;
}
