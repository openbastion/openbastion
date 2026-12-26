import { useCallback, useEffect, useState } from "react";
import { Button, mutedTextClass } from "@openbastion/ui";
import type { WorkbenchConnection } from "./connection";
import type { Result } from "./protocol";
import type { Relation } from "./sql";
import type { WorkbenchText } from "./text";

type Read<T> = { phase: "loading" } | { phase: "failed" } | { phase: "ready"; value: T };
interface Entry { name: string; kind: string; about: string | null }

// A value of the catalogue by its column's name: the proxy writes these statements, and their order
// is not part of the contract.
export const column = (r: Result, name: string): (string | null)[] => {
  const at = r.columns.findIndex((c) => c.name === name);
  return at < 0 ? [] : r.rows.map((row) => row[at]);
};

export const itemClass = "w-full text-left cursor-pointer bg-transparent border-0 rounded-sm py-1 px-2 text-fg [overflow-wrap:anywhere] hover:bg-surface-subtle aria-[current=true]:bg-accent-subtle focus-visible:[outline:2px_solid_var(--ob-color-focus)]";
export const listClass = "grid gap-0 m-0 p-0 list-none";

/** The schemas and what they hold (ADR-0237 §6): every read is a recorded statement of the proxy. */
export function Explorer({ connection, home, chosen, text, onRelations, onChoose }: {
  connection: WorkbenchConnection;
  home: string | null;
  chosen: Relation | null;
  text: WorkbenchText;
  onRelations: (schema: string, names: string[]) => void;
  onChoose: (relation: Relation) => void;
}) {
  const [schemas, setSchemas] = useState<Read<string[]>>({ phase: "loading" });
  const [open, setOpen] = useState<Record<string, Read<Entry[]>>>({});

  const openSchema = useCallback(async (schema: string) => {
    setOpen((all) => ({ ...all, [schema]: { phase: "loading" } }));
    let read: Read<Entry[]> = { phase: "failed" };
    try {
      const r = await connection.explore("relations", schema);
      if (r.state === "ok") {
        const kinds = column(r, "kind"), about = column(r, "estimated_rows");
        const value = column(r, "name").map((name, i) => ({ name: name ?? "", kind: kinds[i] ?? "", about: about[i] ?? null }));
        read = { phase: "ready", value };
        onRelations(schema, value.map((e) => e.name));
      }
    } catch { /* the connection ended, and the workbench says it */ }
    setOpen((all) => (schema in all ? { ...all, [schema]: read } : all));
  }, [connection, onRelations]);

  const load = useCallback(async () => {
    setSchemas({ phase: "loading" });
    setOpen({});
    try {
      const r = await connection.explore("schemas");
      if (r.state !== "ok") return setSchemas({ phase: "failed" });
      const names = column(r, "schema").filter((n): n is string => n !== null);
      setSchemas({ phase: "ready", value: names });
      const first = home ?? names[0];
      if (names.includes(first)) void openSchema(first);
    } catch { setSchemas({ phase: "failed" }); }
  }, [connection, home, openSchema]);

  useEffect(() => { void load(); }, [load]);

  const toggle = (schema: string) => {
    if (!(schema in open)) return void openSchema(schema);
    setOpen(({ [schema]: _gone, ...rest }) => rest);
  };

  return (
    <nav aria-label={text.explorer} className="grid gap-2 content-start min-w-0 max-h-[40vh] lg:max-h-[70vh] overflow-auto p-2 border border-edge rounded-md bg-surface">
      <div className="flex items-center justify-between gap-2"><strong>{text.schemas}</strong><Button type="button" variant="ghost" disabled={schemas.phase === "loading"} onClick={() => void load()}>{text.reload}</Button></div>
      {schemas.phase === "loading" ? <p role="status">{text.loading}</p> : null}
      {schemas.phase === "failed" ? <p role="alert">{text.readFailed}</p> : null}
      {schemas.phase === "ready" && schemas.value.length === 0 ? <p>{text.empty}</p> : null}
      {schemas.phase === "ready" ? (
        <ul className={listClass}>
          {schemas.value.map((schema) => {
            const inside = open[schema];
            return (
              <li key={schema}>
                <button type="button" className={itemClass} aria-expanded={inside !== undefined} onClick={() => toggle(schema)}><span aria-hidden="true">{inside ? "▾ " : "▸ "}</span>{schema}</button>
                {inside?.phase === "loading" ? <p role="status" className={mutedTextClass}>{text.loading}</p> : null}
                {inside?.phase === "failed" ? <p role="alert">{text.readFailed}</p> : null}
                {inside?.phase === "ready" ? (
                  <ul className={`${listClass} pl-4`}>
                    {inside.value.length === 0 ? <li className={mutedTextClass}>{text.empty}</li> : null}
                    {inside.value.map((e) => (
                      <li key={e.name}>
                        <button type="button" className={itemClass} aria-current={chosen?.schema === schema && chosen.name === e.name ? "true" : undefined} onClick={() => onChoose({ schema, name: e.name })}>
                          {e.name} <span className={mutedTextClass}>{e.kind}{e.about !== null && !e.about.startsWith("-") ? ` · ${text.rowsAbout(e.about)}` : ""}</span>
                        </button>
                      </li>
                    ))}
                  </ul>
                ) : null}
              </li>
            );
          })}
        </ul>
      ) : null}
    </nav>
  );
}
