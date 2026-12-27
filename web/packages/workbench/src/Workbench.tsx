import { useCallback, useEffect, useMemo, useRef, useState, useSyncExternalStore, type ReactNode } from "react";
import { Button, Tabs, TabsContent, TabsList, TabsTrigger, mutedTextClass } from "@openbastion/ui";
import { WorkbenchConnection, type Connect, type OpenSocket } from "./connection";
import { MAX_CONNECTIONS } from "./protocol";
import { MONGODB } from "./mongo";
import { MongoWorkbench } from "./MongoWorkbench";
import { REDIS } from "./redis";
import { RedisWorkbench } from "./RedisWorkbench";
import { SqlWorkbench } from "./SqlWorkbench";
import { mongoText, redisText, sqlserverText, workbenchText, type WorkbenchLanguage } from "./text";

interface Tab { id: number; connection: WorkbenchConnection }

/**
 * The workbench of one session: a tab is a connection to the target, four at most (ADR-0237 §3).
 * `connect` asks the application's API for one; the workbench knows no route and holds no token.
 * Leaving it closes every connection.
 */
export function Workbench({ connect, language, describe, openSocket }: {
  connect: Connect;
  language: WorkbenchLanguage;
  /** What a refused connection means, in the application's words. */
  describe: (problem: unknown) => ReactNode;
  openSocket?: OpenSocket;
}) {
  const text = useMemo(() => workbenchText(language), [language]);
  const ask = useRef(connect);
  ask.current = connect;
  const next = useRef(1);
  const [tabs, setTabs] = useState<readonly Tab[]>([]);
  const [current, setCurrent] = useState("");
  const live = useRef<readonly Tab[]>([]);
  const keep = useCallback((all: readonly Tab[]) => { live.current = all; setTabs(all); }, []);

  const add = useCallback((instead?: Tab) => {
    if (!instead && live.current.length >= MAX_CONNECTIONS) return;
    const tab = { id: next.current++, connection: new WorkbenchConnection(() => ask.current(), openSocket) };
    instead?.connection.dispose();
    keep(instead ? live.current.map((t) => (t === instead ? tab : t)) : [...live.current, tab]);
    setCurrent(String(tab.id));
  }, [keep, openSocket]);

  useEffect(() => {
    add();
    return () => { for (const t of live.current) t.connection.dispose(); live.current = []; };
  }, [add]);

  const close = (tab: Tab) => {
    const at = live.current.indexOf(tab);
    tab.connection.dispose();
    const rest = live.current.filter((t) => t !== tab);
    keep(rest);
    if (current === String(tab.id)) setCurrent(String(rest[Math.min(at, rest.length - 1)]?.id ?? ""));
  };

  return (
    <div className="grid gap-3 min-w-0">
      <p className={`${mutedTextClass} m-0`}>{text.recorded}</p>
      <Tabs value={current} onValueChange={setCurrent} activationMode="manual">
        <div className="flex flex-wrap items-center gap-2">
          <TabsList aria-label={text.tabs}>{tabs.map((t) => <TabsTrigger key={t.id} value={String(t.id)}>{text.tab(t.id)}</TabsTrigger>)}</TabsList>
          <Button type="button" variant="secondary" disabled={tabs.length >= MAX_CONNECTIONS} title={tabs.length >= MAX_CONNECTIONS ? text.limit(MAX_CONNECTIONS) : undefined} onClick={() => add()}>{text.newTab}</Button>
          {tabs.filter((t) => String(t.id) === current).map((t) => <Button key={t.id} type="button" variant="ghost" onClick={() => close(t)}>{text.closeTab(t.id)}</Button>)}
        </div>
        {/* Every tab stays in the page: what is written in one is there on the way back. */}
        {tabs.map((t) => <TabsContent key={t.id} value={String(t.id)} forceMount className="data-[state=inactive]:hidden"><OneConnection connection={t.connection} language={language} describe={describe} onReopen={() => add(t)} /></TabsContent>)}
      </Tabs>
      {tabs.length === 0 ? <p>{text.noTab}</p> : null}
    </div>
  );
}

/** The workbench its target calls for, which the proxy says once it is open. */
function OneConnection({ connection, language, describe, onReopen }: { connection: WorkbenchConnection; language: WorkbenchLanguage; describe: (problem: unknown) => ReactNode; onReopen: () => void }) {
  const { protocol } = useSyncExternalStore(connection.subscribe, connection.snapshot);
  const texts = useMemo(() => ({ sql: workbenchText(language), redis: redisText(language), mongo: mongoText(language), sqlserver: sqlserverText(language) }), [language]);
  if (protocol === MONGODB) return <MongoWorkbench connection={connection} text={texts.mongo} describe={describe} onReopen={onReopen} />;
  return protocol === REDIS
    ? <RedisWorkbench connection={connection} text={texts.redis} describe={describe} onReopen={onReopen} />
    : <SqlWorkbench connection={connection} text={protocol === "sqlserver" ? texts.sqlserver : texts.sql} describe={describe} onReopen={onReopen} />;
}
