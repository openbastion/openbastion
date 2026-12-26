import { useCallback, useRef, useState, type KeyboardEvent, type ReactNode } from "react";
import { Alert, Input, Tabs, TabsContent, TabsList, TabsTrigger, mutedTextClass } from "@openbastion/ui";
import type { WorkbenchConnection } from "./connection";
import { KeyExplorer, type Key } from "./KeyExplorer";
import { KeyView } from "./KeyView";
import { AskFirst, Ending, Head, RunControls, TransactionBar, useStatements } from "./parts";
import type { Result } from "./protocol";
import { isDrasticCommand } from "./redis";
import { ResultView } from "./ResultView";
import type { RedisText } from "./text";

const words = { begin: "MULTI", commit: "EXEC", rollback: "DISCARD" };
const REMEMBERED = 100;

/** One connection of the Redis workbench: the keys, the command line, and what the target answered. */
export function RedisWorkbench({ connection, text, describe, onReopen }: { connection: WorkbenchConnection; text: RedisText; describe: (problem: unknown) => ReactNode; onReopen: () => void }) {
  const statements = useStatements(connection, text, isDrasticCommand);
  const { state, idle, send, mustAsk } = statements;
  const [line, setLine] = useState("");
  const past = useRef<string[]>([]);
  const at = useRef(0);
  const [shown, setShown] = useState<{ statement: string; result: Result } | null>(null);
  const [key, setKey] = useState<(Key & { argument: string }) | null>(null);
  const [view, setView] = useState("result");
  const [changes, setChanges] = useState(0);
  const [keysChanged, setKeysChanged] = useState(0);

  const run = useCallback(async (statement: string) => {
    const result = await send(statement);
    if (!result) return;
    setShown({ statement, result });
    setView("result");
  }, [send]);

  // A change made from a key stays on that key, once it is made: a transaction only queues it.
  const change = async (command: string) => {
    const result = await send(command);
    if (!result) return;
    setShown({ statement: command, result });
    if (result.state !== "ok" || result.transaction !== "idle") return setView("result");
    setChanges((n) => n + 1);
    if (/^UNLINK /.test(command)) setKeysChanged((n) => n + 1);
  };

  const runLine = () => {
    const statement = line.trim();
    if (!idle) return;
    if (statement !== "" && past.current.at(-1) !== statement) past.current = [...past.current, statement].slice(-REMEMBERED);
    at.current = past.current.length;
    if (!mustAsk(statement)) void run(statement);
  };

  const recall = (e: KeyboardEvent) => {
    const step = e.key === "ArrowUp" ? -1 : e.key === "ArrowDown" ? 1 : 0;
    if (step === 0 || e.nativeEvent.isComposing) return;
    e.preventDefault();
    at.current = Math.min(past.current.length, Math.max(0, at.current + step));
    setLine(past.current[at.current] ?? "");
  };

  if (state.phase === "connecting") return <p role="status">{text.connecting}</p>;
  const ended = <Ending state={state} text={text} describe={describe} onReopen={onReopen} />;
  if (state.mode === null) return ended;

  return (
    <div className="grid gap-3 min-w-0">
      <Head mode={state.mode} version={state.version} text={text} />
      {ended}
      <div className="grid gap-4 [align-items:start] min-w-0 lg:[grid-template-columns:minmax(14rem,18rem)_minmax(0,1fr)]">
        <KeyExplorer connection={connection} chosen={key?.argument ?? null} text={text} reload={keysChanged} paused={state.transaction !== "idle"} onChoose={(k) => { if (k.argument !== null) { setKey({ ...k, argument: k.argument }); setView("key"); } }} />
        <div className="grid gap-3 min-w-0">
          <form className="grid gap-3" onSubmit={(e) => { e.preventDefault(); runLine(); }}>
            <label className="grid gap-1">{text.editor}<Input value={line} autoComplete="off" autoCapitalize="none" spellCheck={false} className="font-mono" onChange={(e) => setLine(e.target.value)} onKeyDown={recall} /></label>
          </form>
          <RunControls connection={connection} state={state} text={text} idle={idle} timeout={statements.timeout} onTimeout={statements.setTimeoutSeconds} onRun={runLine} />
          <p className={`${mutedTextClass} m-0`}>{text.runHint}</p>
          <TransactionBar state={state} text={text} idle={idle} words={words} onRun={(s) => void run(s)} />
          {state.undone ? <Alert tone="warning">{text.undone}</Alert> : null}
          {statements.notice ? <Alert tone="warning">{statements.notice}</Alert> : null}
          <Tabs value={view} onValueChange={setView}>
            <TabsList aria-label={text.result}><TabsTrigger value="result">{text.result}</TabsTrigger><TabsTrigger value="key">{text.key}</TabsTrigger></TabsList>
            <TabsContent value="result">
              {shown ? <ResultView key={shown.result.id} statement={shown.statement} result={shown.result} text={text} dialect={null} editable={null} onRun={() => undefined} /> : <p>{text.noResult}</p>}
            </TabsContent>
            <TabsContent value="key">
              {key ? <KeyView key={key.argument} connection={connection} name={key} writes={state.mode === "read_write"} disabled={!idle} paused={state.transaction !== "idle"} reload={changes} text={text} onRun={(c) => void change(c)} /> : <p>{text.chooseKey}</p>}
            </TabsContent>
          </Tabs>
        </div>
      </div>
      <AskFirst statement={statements.asking} text={text} onRun={(s) => void run(s)} onLeave={() => statements.setAsking(null)} />
    </div>
  );
}
