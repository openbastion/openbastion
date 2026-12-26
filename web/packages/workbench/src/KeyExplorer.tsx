import { useCallback, useEffect, useRef, useState } from "react";
import { Button, Input, mutedTextClass } from "@openbastion/ui";
import type { WorkbenchConnection } from "./connection";
import { itemClass, listClass } from "./Explorer";
import { argumentOf } from "./redis";
import type { RedisText } from "./text";

/** A key: as it is shown, and as the argument that names it; null when its name is too long to. */
export interface Key { label: string; argument: string | null }

// A search with nothing to show goes on by itself this many times: the target looks at some keys each
// time, and says those that match.
const ROUNDS = 10;

/** The keys, by prefix (ADR-0237 §6): each read is a recorded SCAN, which looks at a part of them. */
export function KeyExplorer({ connection, chosen, text, reload, paused, onChoose }: { connection: WorkbenchConnection; chosen: string | null; text: RedisText; reload: number; paused: boolean; onChoose: (key: Key) => void }) {
  const [draft, setDraft] = useState("");
  const [prefix, setPrefix] = useState("");
  const [keys, setKeys] = useState<readonly Key[]>([]);
  const [cursor, setCursor] = useState<string | null>(null);
  const [phase, setPhase] = useState<"loading" | "failed" | "ready">("loading");
  const search = useRef(0);

  const read = useCallback(async (wanted: string, from: string, before: readonly Key[]) => {
    const mine = ++search.current;
    setPhase("loading");
    const found = new Map(before.map((k) => [k.argument ?? k.label, k]));
    let next: string | null = from;
    try {
      for (let round = 0; round < ROUNDS && next !== null; round++) {
        const r = await connection.read({ what: "keys", ...(wanted ? { prefix: wanted } : {}), ...(next ? { cursor: next } : {}) });
        if (search.current !== mine) return;
        if (r.state !== "ok") return setPhase("failed");
        r.rows.forEach((row, i) => {
          const argument = argumentOf(r, i, 0), label = row[0] ?? "";
          found.set(argument ?? label, { label: label === "" ? '""' : label, argument }); // a scan may say a key twice
        });
        next = r.next || null;
        if (found.size > before.length) break;
      }
    } catch {
      if (search.current === mine) setPhase("failed");
      return;
    }
    setKeys([...found.values()]);
    setCursor(next);
    setPhase("ready");
  }, [connection]);

  // A transaction would take these reads for its own.
  useEffect(() => { if (!paused) void read(prefix, "", []); }, [read, prefix, reload, paused]);

  return (
    <nav aria-label={text.explorer} className="grid gap-2 content-start min-w-0 max-h-[40vh] lg:max-h-[70vh] overflow-auto p-2 border border-edge rounded-md bg-surface">
      <form className="grid gap-2" onSubmit={(e) => { e.preventDefault(); if (draft === prefix) void read(prefix, "", []); else setPrefix(draft); }}>
        <label className="grid gap-1">{text.prefix}<Input value={draft} autoComplete="off" spellCheck={false} maxLength={1000} onChange={(e) => setDraft(e.target.value)} /></label>
        <Button type="submit" variant="secondary" disabled={paused || phase === "loading"}>{text.search}</Button>
      </form>
      {paused ? <p role="status" className="m-0">{text.paused}</p> : null}
      {phase === "loading" && !paused ? <p role="status" className="m-0">{text.loading}</p> : null}
      {phase === "failed" ? <p role="alert" className="m-0">{text.readFailed}</p> : null}
      {phase === "ready" ? <p role="status" className={`${mutedTextClass} m-0`}>{keys.length === 0 ? text.noKey : text.keysShown(keys.length)}{cursor !== null ? ` ${text.keysUnfinished}` : ""}</p> : null}
      <ul className={listClass} aria-label={text.keys}>
        {keys.map((k) => (
          <li key={k.argument ?? k.label}>
            <button type="button" className={itemClass} disabled={paused || k.argument === null} aria-current={k.argument !== null && chosen === k.argument ? "true" : undefined} onClick={() => onChoose(k)}>{k.label}</button>
          </li>
        ))}
      </ul>
      {phase === "ready" && cursor !== null ? <Button type="button" variant="ghost" disabled={paused} onClick={() => void read(prefix, cursor, keys)}>{text.moreKeys}</Button> : null}
    </nav>
  );
}
