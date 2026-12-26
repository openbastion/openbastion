import { useCallback, useEffect, useRef, useState, useSyncExternalStore, type ReactNode } from "react";
import { Alert, AppConfirmDialog, Badge, Button, Select, Tabs, TabsContent, TabsList, TabsTrigger, mutedTextClass } from "@openbastion/ui";
import { tooLong, type WorkbenchConnection } from "./connection";
import { Explorer, column } from "./Explorer";
import type { Result } from "./protocol";
import { ResultView, codeClass, type Editable } from "./ResultView";
import { SqlEditor, type Known, type SqlEditorHandle } from "./SqlEditor";
import { dialectOf, isDrastic, primaryKey, selectRows, type Relation } from "./sql";
import { endText, type WorkbenchText } from "./text";

type Shown = { statement: string; result: Result; editable: Editable | null };
type Structure = { relation: Relation; parts: { columns: Result; indexes: Result; constraints: Result } | "loading" | "failed" };

const TIMEOUTS = [0, 300, 900]; // seconds; 0: the installation's default

/** One connection of the SQL workbench: the explorer, the editor, and what the database answered. */
export function SqlWorkbench({ connection, text, describe, onReopen }: { connection: WorkbenchConnection; text: WorkbenchText; describe: (problem: unknown) => ReactNode; onReopen: () => void }) {
  const state = useSyncExternalStore(connection.subscribe, connection.snapshot);
  const dialect = dialectOf(state.protocol);
  const editor = useRef<SqlEditorHandle>(null);
  const [shown, setShown] = useState<Shown | null>(null);
  const [structure, setStructure] = useState<Structure | null>(null);
  const [view, setView] = useState("result");
  const [known, setKnown] = useState<Known>({});
  const [timeout, setTimeoutSeconds] = useState(0);
  const [asking, setAsking] = useState<string | null>(null);
  const [notice, setNotice] = useState<string | null>(null);
  const { running, transaction } = state;
  const ready = state.phase === "ready";
  const idle = ready && running === null;

  const run = useCallback(async (statement: string, editable: Editable | null = null) => {
    setNotice(null);
    if (statement === "") return setNotice(text.nothing);
    if (tooLong(statement)) return setNotice(text.tooLong);
    try {
      const result = await connection.query(statement, timeout || undefined);
      setShown({ statement, result, editable: result.state === "ok" ? editable : null });
      setView("result");
    } catch { /* the connection ended, and says it */ }
  }, [connection, timeout, text]);

  const runWritten = (write: (statement: string) => string = (s) => s) => {
    if (!idle) return;
    const statement = editor.current?.statement() ?? "";
    if (statement !== "" && state.mode === "read_write" && isDrastic(statement)) return setAsking(write(statement));
    void run(statement === "" ? "" : write(statement));
  };

  const onRelations = useCallback((schema: string, names: string[]) => {
    setKnown((all) => ({ ...all, [schema]: Object.fromEntries(names.map((name) => [name, all[schema]?.[name] ?? []])) }));
  }, []);

  const choose = useCallback(async (relation: Relation) => {
    setView("structure");
    setStructure({ relation, parts: "loading" });
    let parts: Structure["parts"] = "failed";
    try {
      const [columns, indexes, constraints] = await Promise.all((["columns", "indexes", "constraints"] as const).map((what) => connection.explore(what, relation.schema, relation.name)));
      if ([columns, indexes, constraints].every((r) => r.state === "ok")) {
        parts = { columns, indexes, constraints };
        setKnown((all) => ({ ...all, [relation.schema]: { ...all[relation.schema], [relation.name]: column(columns, "name").map((n) => n ?? "") } }));
      }
    } catch { /* the connection ended, and says it */ }
    setStructure((now) => (now?.relation === relation ? { relation, parts } : now));
  }, [connection]);

  const viewRows = (s: Structure) => {
    const statement = selectRows(dialect, s.relation);
    editor.current?.add(statement);
    const key = typeof s.parts === "object" ? primaryKey(column(s.parts.constraints, "definition")) : [];
    void run(statement, state.mode === "read_write" && key.length > 0 ? { relation: s.relation, key } : null);
  };

  if (state.phase === "connecting") return <p role="status">{text.connecting}</p>;
  const ended = state.phase === "ended" ? (
    <Alert tone={state.end === "closed" || state.end === "expired" ? "warning" : "danger"}>
      {state.problem !== null ? describe(state.problem) : endText(text, state.end)}{" "}
      <Button type="button" variant="secondary" onClick={onReopen}>{text.reopen}</Button>
    </Alert>
  ) : null;
  if (state.mode === null) return ended;

  return (
    <div className="grid gap-3 min-w-0">
      <p className="flex flex-wrap items-center gap-2 m-0">
        <Badge tone={state.mode === "read_write" ? "warning" : "info"}>{text.mode[state.mode]}</Badge>
        <span>{text.modeHint[state.mode]}</span>
        <span className={mutedTextClass}>{text.server(state.version)}</span>
      </p>
      {ended}
      <div className="grid gap-4 [align-items:start] min-w-0 lg:[grid-template-columns:minmax(14rem,18rem)_minmax(0,1fr)]">
        <Explorer connection={connection} home={dialect.home} chosen={structure?.relation ?? null} text={text} onRelations={onRelations} onChoose={(r) => void choose(r)} />
        <div className="grid gap-3 min-w-0">
          <SqlEditor ref={editor} dialect={dialect} known={known} label={text.editor} onRun={() => runWritten()} />
          <div className="flex flex-wrap [align-items:end] gap-2">
            {running ? (
              <><Button type="button" variant="danger" disabled={running.cancelling} onClick={() => connection.cancel()}>{running.cancelling ? text.cancelling : text.cancel}</Button><Elapsed since={running.since} text={text} /></>
            ) : (
              <><Button type="button" variant="primary" disabled={!idle} onClick={() => runWritten()}>{text.run}</Button>
                <Button type="button" variant="secondary" disabled={!idle} onClick={() => runWritten(dialect.explain)}>{text.explain}</Button></>
            )}
            <label className="grid gap-1">{text.timeout}
              <Select value={String(timeout)} onChange={(e) => setTimeoutSeconds(Number(e.target.value))}>{TIMEOUTS.map((s) => <option key={s} value={s}>{s === 0 ? text.timeoutDefault : text.minutes(s / 60)}</option>)}</Select>
            </label>
          </div>
          <p className={`${mutedTextClass} m-0`}>{text.runHint}</p>
          {state.mode === "read_write" ? (
            <div className="flex flex-wrap items-center gap-2" role="group" aria-label={text.transaction[transaction]}>
              <Badge tone={transaction === "idle" ? "neutral" : transaction === "open" ? "warning" : "danger"}>{text.transaction[transaction]}</Badge>
              {transaction === "idle" ? <Button type="button" variant="secondary" disabled={!idle} onClick={() => void run(dialect.begin)}>{text.begin}</Button> : (
                <>
                  {transaction === "open" ? <Button type="button" variant="primary" disabled={!idle} onClick={() => void run(dialect.commit)}>{text.commit}</Button> : null}
                  <Button type="button" variant="secondary" disabled={!idle} onClick={() => void run(dialect.rollback)}>{text.rollback}</Button>
                </>
              )}
            </div>
          ) : null}
          {state.undone ? <Alert tone="warning">{text.undone}</Alert> : null}
          {notice ? <Alert tone="warning">{notice}</Alert> : null}
          <Tabs value={view} onValueChange={setView}>
            <TabsList aria-label={text.result}><TabsTrigger value="result">{text.result}</TabsTrigger><TabsTrigger value="structure">{text.structure}</TabsTrigger></TabsList>
            <TabsContent value="result">
              {shown ? <ResultView key={shown.result.id} statement={shown.statement} result={shown.result} text={text} dialect={dialect} editable={idle ? shown.editable : null} onRun={(s) => void run(s)} /> : <p>{text.noResult}</p>}
            </TabsContent>
            <TabsContent value="structure">
              {structure ? <StructureView structure={structure} text={text} disabled={!idle} onRows={() => viewRows(structure)} /> : <p>{text.noStructure}</p>}
            </TabsContent>
          </Tabs>
        </div>
      </div>
      {asking !== null ? (
        <AppConfirmDialog title={text.confirmTitle} description={text.confirmText} confirmLabel={text.confirm} cancelLabel={text.keep} workingLabel={text.confirm}
          onConfirm={async () => { void run(asking); return true; }} onCancel={() => setAsking(null)}>
          <pre className={codeClass}><code>{asking}</code></pre>
        </AppConfirmDialog>
      ) : null}
    </div>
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

function StructureView({ structure, text, disabled, onRows }: { structure: Structure; text: WorkbenchText; disabled: boolean; onRows: () => void }) {
  const { relation, parts } = structure;
  return (
    <div className="grid gap-3 min-w-0">
      <div className="flex flex-wrap items-center gap-2"><strong className="[overflow-wrap:anywhere]">{relation.schema}.{relation.name}</strong><Button type="button" variant="secondary" disabled={disabled || parts === "loading"} onClick={onRows}>{text.viewRows}</Button></div>
      {parts === "loading" ? <p role="status">{text.loading}</p> : null}
      {parts === "failed" ? <Alert tone="danger">{text.readFailed}</Alert> : null}
      {typeof parts === "object" ? (["columns", "indexes", "constraints"] as const).map((what) => <Catalogue key={what} title={text[what]} result={parts[what]} empty={text.empty} />) : null}
    </div>
  );
}

function Catalogue({ title, result, empty }: { title: string; result: Result; empty: string }) {
  if (result.rows.length === 0) return <section><h3>{title}</h3><p>{empty}</p></section>;
  return (
    <section className="min-w-0">
      <h3>{title}</h3>
      <div className="overflow-auto"><table aria-label={title}>
        <thead><tr>{result.columns.map((c) => <th key={c.name} scope="col" className="text-left py-1 pr-4">{c.name}</th>)}</tr></thead>
        <tbody>{result.rows.map((row, r) => <tr key={r}>{row.map((v, c) => <td key={c} className="align-top py-1 pr-4">{v ?? "—"}</td>)}</tr>)}</tbody>
      </table></div>
    </section>
  );
}
