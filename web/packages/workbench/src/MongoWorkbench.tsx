import { useCallback, useEffect, useId, useRef, useState, type KeyboardEvent, type ReactNode } from "react";
import { Alert, Button, Input, Tabs, TabsContent, TabsList, TabsTrigger, Textarea, formActionsClass, mutedTextClass } from "@openbastion/ui";
import type { WorkbenchConnection } from "./connection";
import { itemClass, listClass } from "./Explorer";
import { aggregateCommand, changesCollections, documentActions, explainCommand, findCommand, insertCommand, isDrasticDocument, members, pretty, showsWhole, type Search, type Written } from "./mongo";
import { AskFirst, Ending, Frame, Head, RunControls, WriteDialog, useStatements } from "./parts";
import type { Result } from "./protocol";
import { ResultView, codeClass } from "./ResultView";
import type { MongoText } from "./text";

type Way = "find" | "aggregate" | "command";
interface Shown { statement: string; result: Result; /** The collection whose whole documents are shown. */ whole: string | null }

const nothing: Search = { collection: "", filter: "{}", projection: "", sort: "", limit: "50", skip: "" };

/** One connection of the MongoDB workbench: the collections, a search, stages or a command, and the documents they gave. */
export function MongoWorkbench({ connection, text, describe, onReopen }: { connection: WorkbenchConnection; text: MongoText; describe: (problem: unknown) => ReactNode; onReopen: () => void }) {
  const statements = useStatements(connection, text, isDrasticDocument);
  const { state, idle, send, mustAsk } = statements;
  const [way, setWay] = useState<Way>("find");
  const [search, setSearch] = useState(nothing);
  const [pipeline, setPipeline] = useState("[]");
  const [command, setCommand] = useState("");
  const [wrong, setWrong] = useState<string | null>(null);
  const [shown, setShown] = useState<Shown | null>(null);
  const [view, setView] = useState("result");
  const [adding, setAdding] = useState(false);
  const [changed, setChanged] = useState(0);
  const { collection } = search;

  const run = useCallback(async (statement: string, whole: string | null = null) => {
    const result = await send(statement);
    if (!result) return;
    setShown({ statement, result, whole });
    setView("result");
    if (result.state !== "refused" && changesCollections(statement)) setChanged((n) => n + 1);
  }, [send]);

  const written = (): Written => (way === "find" ? findCommand(search) : way === "aggregate" ? aggregateCommand(collection, pipeline) : { command: command.trim() });
  const start = (plan: boolean) => {
    if (!idle) return;
    const w = written();
    setWrong("wrong" in w ? text.wrong[w.wrong] : null);
    if ("wrong" in w) return;
    if (plan) return void run(explainCommand(w.command));
    if (!mustAsk(w.command)) void run(w.command, way === "find" && showsWhole(search) ? collection : null);
  };
  const keys = (e: KeyboardEvent) => {
    if (e.key !== "Enter" || !(e.ctrlKey || e.metaKey) || e.nativeEvent.isComposing) return;
    e.preventDefault();
    start(false);
  };
  const field = (name: keyof Search) => ({ value: search[name], autoComplete: "off", spellCheck: false, className: "font-mono", onChange: (e: { target: { value: string } }) => setSearch({ ...search, [name]: e.target.value }) });

  if (state.phase === "connecting") return <p role="status">{text.connecting}</p>;
  const ended = <Ending state={state} text={text} describe={describe} onReopen={onReopen} />;
  if (state.mode === null) return ended;
  const writes = state.mode === "read_write";

  return (
    <div className="grid gap-3 min-w-0">
      <Head mode={state.mode} version={state.version} text={text} />
      {ended}
      <div className="grid gap-4 [align-items:start] min-w-0 lg:[grid-template-columns:minmax(14rem,18rem)_minmax(0,1fr)]">
        <Collections connection={connection} chosen={collection} text={text} reload={changed} onChoose={(name) => setSearch((s) => ({ ...s, collection: name }))} />
        <div className="grid gap-3 min-w-0">
          <form className="grid gap-3 min-w-0" onSubmit={(e) => { e.preventDefault(); start(false); }} onKeyDown={keys}>
            <Tabs value={way} onValueChange={(v) => { setWay(v as Way); setWrong(null); }}>
              <TabsList aria-label={text.ways}>{(["find", "aggregate", "command"] as const).map((w) => <TabsTrigger key={w} value={w}>{text.way[w]}</TabsTrigger>)}</TabsList>
              <TabsContent value="find" className="grid gap-3">
                <label className="grid gap-1">{text.collection}<Input {...field("collection")} /></label>
                <label className="grid gap-1">{text.filter}<Textarea rows={3} {...field("filter")} /></label>
                <div className="grid gap-3 sm:grid-cols-2">
                  <label className="grid gap-1">{text.projection}<Input {...field("projection")} /></label>
                  <label className="grid gap-1">{text.sort}<Input {...field("sort")} /></label>
                  <label className="grid gap-1">{text.limitTo}<Input inputMode="numeric" {...field("limit")} /></label>
                  <label className="grid gap-1">{text.skip}<Input inputMode="numeric" {...field("skip")} /></label>
                </div>
              </TabsContent>
              <TabsContent value="aggregate" className="grid gap-3">
                <label className="grid gap-1">{text.collection}<Input {...field("collection")} /></label>
                <label className="grid gap-1">{text.pipeline}<Textarea rows={6} className="font-mono" value={pipeline} spellCheck={false} onChange={(e) => setPipeline(e.target.value)} /></label>
              </TabsContent>
              <TabsContent value="command">
                <label className="grid gap-1">{text.editor}<Textarea rows={6} className="font-mono" value={command} spellCheck={false} onChange={(e) => setCommand(e.target.value)} /></label>
              </TabsContent>
            </Tabs>
          </form>
          <RunControls connection={connection} state={state} text={text} idle={idle} timeout={statements.timeout} onTimeout={statements.setTimeoutSeconds} onRun={() => start(false)}>
            {way === "command" ? null : <Button type="button" variant="secondary" disabled={!idle} onClick={() => start(true)}>{text.explain}</Button>}
            {writes ? <Button type="button" variant="secondary" disabled={!idle || collection === ""} onClick={() => setAdding(true)}>{text.insert}</Button> : null}
          </RunControls>
          <p className={`${mutedTextClass} m-0`}>{text.runHint}</p>
          {wrong ? <Alert tone="warning">{wrong}</Alert> : null}
          {statements.notice ? <Alert tone="warning">{statements.notice}</Alert> : null}
          <Tabs value={view} onValueChange={setView}>
            <TabsList aria-label={text.result}><TabsTrigger value="result">{text.result}</TabsTrigger><TabsTrigger value="indexes">{text.indexes}</TabsTrigger></TabsList>
            <TabsContent value="result">
              {shown ? (
                <ResultView key={shown.result.id} statement={shown.statement} result={shown.result} text={text} dialect={null} editable={null} onRun={() => undefined}
                  detail={([row], onClose) => <DocumentDialog shown={shown} row={row} writes={writes && idle} text={text} onRun={(c) => void run(c)} onClose={onClose} />} />
              ) : <p>{text.noResult}</p>}
            </TabsContent>
            <TabsContent value="indexes">{collection === "" ? <p>{text.chooseCollection}</p> : <Indexes key={collection} connection={connection} collection={collection} text={text} />}</TabsContent>
          </Tabs>
        </div>
      </div>
      {adding ? <WriteDialog title={text.insert} label={text.document} initial="{}" long text={text} write={(v) => insertCommand(collection, v)} onRun={(c) => void run(c)} onClose={() => setAdding(false)} /> : null}
      <AskFirst statement={statements.asking} text={text} onRun={(s) => void run(s)} onLeave={() => statements.setAsking(null)} />
    </div>
  );
}

// One document: the whole of it, then what may be done to it.
function DocumentDialog({ shown, row, writes, text, onRun, onClose }: { shown: Shown; row: number; writes: boolean; text: MongoText; onRun: (command: string) => void; onClose: () => void }) {
  const [doing, setDoing] = useState<"replace" | "remove" | null>(null);
  const value = shown.result.rows[row][0] ?? "", place = `${row},0`;
  const cut = shown.result.cut.has(place), lossy = shown.result.quoted.has(place);
  const actions = shown.whole !== null && !cut && !lossy ? documentActions(shown.whole, value) : null;
  const title = text.cell("", row + 1);
  if (doing === "replace" && actions) return <WriteDialog title={title} label={text.document} initial={pretty(value)} long text={text} write={actions.replace} onRun={onRun} onClose={onClose} />;
  if (doing === "remove" && actions) return <WriteDialog title={title} text={text} write={() => actions.remove} onRun={onRun} onClose={onClose} />;
  return (
    <Frame title={title} description={shown.whole ?? shown.result.columns[0].name} onClose={onClose}>
      <pre className={codeClass} tabIndex={0} aria-label={text.cellTitle}>{pretty(value)}</pre>
      {cut ? <p className={mutedTextClass}>{text.cellCut}</p> : lossy ? <p className={mutedTextClass}>{text.cellLossy}</p> : writes && !actions ? <p className={mutedTextClass}>{text.notReplaced}</p> : null}
      <div className={formActionsClass}>
        {writes && actions ? <><Button type="button" variant="secondary" onClick={() => setDoing("replace")}>{text.edit}</Button><Button type="button" variant="secondary" onClick={() => setDoing("remove")}>{text.remove}</Button></> : null}
        <Button type="button" variant="ghost" onClick={onClose}>{text.close}</Button>
      </div>
    </Frame>
  );
}

type Read<T> = { phase: "loading" } | { phase: "failed" } | { phase: "ready"; value: T; truncated: boolean };

/** A read of the explorer, again when asked; the last one asked for is the one shown. */
function useRead<T>(ask: () => Promise<Result>, take: (r: Result) => T): [Read<T>, () => void] {
  const [read, setRead] = useState<Read<T>>({ phase: "loading" });
  const turn = useRef(0);
  const last = useRef({ ask, take });
  last.current = { ask, take };
  const load = useCallback(() => {
    const mine = ++turn.current;
    setRead({ phase: "loading" });
    last.current.ask().then(
      (r) => { if (turn.current === mine) setRead(r.state === "ok" ? { phase: "ready", value: last.current.take(r), truncated: r.truncated } : { phase: "failed" }); },
      () => { if (turn.current === mine) setRead({ phase: "failed" }); },
    );
  }, []);
  return [read, load];
}

const textOf = (document: string, name: string): string => {
  const value: unknown = JSON.parse(members(document)?.find((m) => m.name === name)?.value ?? '""');
  return typeof value === "string" ? value : "";
};

/** The collections the account sees (ADR-0237 §6): each read is recorded. */
function Collections({ connection, chosen, text, reload, onChoose }: { connection: WorkbenchConnection; chosen: string; text: MongoText; reload: number; onChoose: (name: string) => void }) {
  const title = useId();
  const [read, load] = useRead(() => connection.read({ what: "collections" }), (r) =>
    r.rows.map(([d], i) => (r.cut.has(`${i},0`) ? { name: "", type: "" } : { name: textOf(d ?? "", "name"), type: textOf(d ?? "", "type") })).filter((c) => c.name !== "").sort((a, b) => (a.name < b.name ? -1 : 1)));
  useEffect(load, [load, reload]);
  return (
    <nav aria-labelledby={title} className="grid gap-2 content-start min-w-0 max-h-[40vh] lg:max-h-[70vh] overflow-auto p-2 border border-edge rounded-md bg-surface">
      <div className="flex flex-wrap items-center justify-between gap-2"><strong id={title}>{text.collections}</strong><Button type="button" variant="ghost" disabled={read.phase === "loading"} onClick={load}>{text.reload}</Button></div>
      {read.phase === "loading" ? <p role="status" className="m-0">{text.loading}</p> : null}
      {read.phase === "failed" ? <p role="alert" className="m-0">{text.readFailed}</p> : null}
      {read.phase === "ready" && read.value.length === 0 ? <p className="m-0">{text.noCollection}</p> : null}
      {read.phase === "ready" && read.truncated ? <p className={`${mutedTextClass} m-0`}>{text.someCollections}</p> : null}
      {read.phase === "ready" ? (
        <ul className={listClass}>
          {read.value.map((c) => (
            <li key={c.name}><button type="button" className={itemClass} aria-current={chosen === c.name ? "true" : undefined} onClick={() => onChoose(c.name)}>{c.name}{c.type === "collection" ? null : <>{" "}<span className={mutedTextClass}>{text.type(c.type)}</span></>}</button></li>
          ))}
        </ul>
      ) : null}
    </nav>
  );
}

function Indexes({ connection, collection, text }: { connection: WorkbenchConnection; collection: string; text: MongoText }) {
  const [read, load] = useRead(() => connection.read({ what: "collection_indexes", collection }), (r) => r.rows.map(([d]) => d ?? ""));
  useEffect(load, [load]);
  return (
    <div className="grid gap-2 min-w-0">
      <div><Button type="button" variant="ghost" disabled={read.phase === "loading"} onClick={load}>{text.reload}</Button></div>
      {read.phase === "loading" ? <p role="status">{text.loading}</p> : null}
      {read.phase === "failed" ? <Alert tone="danger">{text.readFailed}</Alert> : null}
      {read.phase === "ready" ? read.value.map((index, i) => <pre key={i} className={codeClass} tabIndex={0} aria-label={textOf(index, "name")}>{pretty(index)}</pre>) : null}
    </div>
  );
}
