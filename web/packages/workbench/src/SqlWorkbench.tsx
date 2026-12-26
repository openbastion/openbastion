import { useCallback, useRef, useState, type ReactNode } from "react";
import { Alert, Button, Tabs, TabsContent, TabsList, TabsTrigger, mutedTextClass } from "@openbastion/ui";
import type { WorkbenchConnection } from "./connection";
import { Explorer, column } from "./Explorer";
import { AskFirst, Ending, Head, RunControls, TransactionBar, useStatements } from "./parts";
import type { Result } from "./protocol";
import { ResultView, type Editable } from "./ResultView";
import { SqlEditor, type Known, type SqlEditorHandle } from "./SqlEditor";
import { dialectOf, isDrastic, primaryKey, selectRows, type Relation } from "./sql";
import type { WorkbenchText } from "./text";

type Shown = { statement: string; result: Result; editable: Editable | null };
type Structure = { relation: Relation; parts: { columns: Result; indexes: Result; constraints: Result } | "loading" | "failed" };

/** One connection of the SQL workbench: the explorer, the editor, and what the database answered. */
export function SqlWorkbench({ connection, text, describe, onReopen }: { connection: WorkbenchConnection; text: WorkbenchText; describe: (problem: unknown) => ReactNode; onReopen: () => void }) {
  const statements = useStatements(connection, text, isDrastic);
  const { state, idle, send, mustAsk } = statements;
  const dialect = dialectOf(state.protocol);
  const editor = useRef<SqlEditorHandle>(null);
  const [shown, setShown] = useState<Shown | null>(null);
  const [structure, setStructure] = useState<Structure | null>(null);
  const [view, setView] = useState("result");
  const [known, setKnown] = useState<Known>({});

  const run = useCallback(async (statement: string, editable: Editable | null = null) => {
    const result = await send(statement);
    if (!result) return;
    setShown({ statement, result, editable: result.state === "ok" ? editable : null });
    setView("result");
  }, [send]);

  const runWritten = (write: (statement: string) => string = (s) => s) => {
    if (!idle) return;
    const statement = editor.current?.statement() ?? "";
    const whole = statement === "" ? "" : write(statement);
    if (!mustAsk(statement, whole)) void run(whole);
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
  const ended = <Ending state={state} text={text} describe={describe} onReopen={onReopen} />;
  if (state.mode === null) return ended;

  return (
    <div className="grid gap-3 min-w-0">
      <Head mode={state.mode} version={state.version} text={text} />
      {ended}
      <div className="grid gap-4 [align-items:start] min-w-0 lg:[grid-template-columns:minmax(14rem,18rem)_minmax(0,1fr)]">
        <Explorer connection={connection} home={dialect.home} chosen={structure?.relation ?? null} text={text} onRelations={onRelations} onChoose={(r) => void choose(r)} />
        <div className="grid gap-3 min-w-0">
          <SqlEditor ref={editor} dialect={dialect} known={known} label={text.editor} onRun={() => runWritten()} />
          <RunControls connection={connection} state={state} text={text} idle={idle} timeout={statements.timeout} onTimeout={statements.setTimeoutSeconds} onRun={() => runWritten()}>
            <Button type="button" variant="secondary" disabled={!idle} onClick={() => runWritten(dialect.explain)}>{text.explain}</Button>
          </RunControls>
          <p className={`${mutedTextClass} m-0`}>{text.runHint}</p>
          <TransactionBar state={state} text={text} idle={idle} words={dialect} onRun={(s) => void run(s)} />
          {state.undone ? <Alert tone="warning">{text.undone}</Alert> : null}
          {statements.notice ? <Alert tone="warning">{statements.notice}</Alert> : null}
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
      <AskFirst statement={statements.asking} text={text} onRun={(s) => void run(s)} onLeave={() => statements.setAsking(null)} />
    </div>
  );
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
