import { act, cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { EditorView } from "@codemirror/view";
import { Workbench, batchAt, dialectOf, isDrastic, primaryKey, selectRows, updateCell } from "@openbastion/workbench";
import type { WorkbenchSocket } from "@openbastion/workbench";

afterEach(cleanup);
// jsdom lays nothing out; the editor measures its text.
Range.prototype.getClientRects = () => [] as unknown as DOMRectList;

type Request = { type: string; id: string; what?: string; text?: string };
const base = { type: "result", state: "ok", durationMs: 2, transaction: "idle", columns: [], rows: [], cut: [], truncated: false, rowCount: 0 };
const table = (names: [string, string][], rows: (string | null)[][]) => ({ columns: names.map(([name, type]) => ({ name, type })), rows });
const text = (...names: string[]) => names.map((n): [string, string] => [n, "nvarchar"]);
const catalogue: Record<string, object> = {
  schemas: table(text("schema"), [["it's"], ["sys"]]),
  relations: table(text("name", "kind", "estimated_rows", "comment"), [["a]b", "table", "2", null]]),
  columns: table(text("name", "type"), [["x]y, z", "nvarchar(20)"], ["raw", "varbinary(8)"], ["any", "sql_variant"]]),
  indexes: table(text("name", "definition"), []),
  constraints: table(text("name", "definition"), [["pk", "PRIMARY KEY ([x]]y, z])"]]),
};

function start(answer: (text: string) => object | null, mode = "read_write", language: "fr" | "en" = "fr") {
  const asked: Request[] = [];
  const openSocket = () => {
    const say = (data: object) => queueMicrotask(() => act(() => { socket.onmessage?.call(socket as WebSocket, { data: JSON.stringify(data) } as MessageEvent); }));
    const socket: WorkbenchSocket = {
      send: (data) => {
        const m = JSON.parse(String(data)) as Request;
        if (m.type === "attach") return say({ type: "ready", protocol: "sqlserver", mode, version: "Microsoft SQL Server 16.0" });
        asked.push(m);
        const got = m.type === "explore" ? catalogue[m.what!] : answer(m.text!);
        if (got) say({ ...base, id: m.id, ...got });
      },
      close: vi.fn(), onopen: null, onmessage: null, onclose: null, onerror: null,
    };
    queueMicrotask(() => socket.onopen?.call(socket as WebSocket, new Event("open")));
    return socket;
  };
  render(<Workbench connect={async () => ({ attach: "/sessions/s1/workbench", ticket: "ticket" })} language={language} describe={() => "refus"} openSocket={openSocket} />);
  const editor = () => EditorView.findFromDOM(document.querySelector<HTMLElement>('[data-slot="workbench-editor"]')!.shadowRoot!.querySelector<HTMLElement>(".cm-editor")!)!;
  const write = (value: string, at = value.length) => act(() => editor().dispatch({ changes: { from: 0, to: editor().state.doc.length, insert: value }, selection: { anchor: at } }));
  return { write, written: () => editor().state.doc.toString(), queries: () => asked.filter((m) => m.type === "query").map((m) => m.text) };
}
const button = (name: string | RegExp) => screen.getByRole("button", { name });

describe("the workbench of SQL Server", () => {
  it("runs the batch at the cursor, and never sends GO", async () => {
    const w = start(() => ({}));
    await screen.findByRole("button", { name: /a\]b/ });
    w.write("DECLARE @a int = 1;\nSELECT @a;\nGO\nSELECT 2\n go 3 -- again\n", 12);
    fireEvent.click(button("Exécuter"));
    await screen.findByText("Terminée");
    expect(w.queries()).toEqual(["DECLARE @a int = 1;\nSELECT @a;"]);
  });

  it("asks for a plan as the proxy reads it, and shows its lines, then what the server reckons", async () => {
    const w = start(() => table([["StmtText", "nvarchar"], ["EstimateRows", "real"]], [["SELECT 1", null], ["  |--Constant Scan", "1"]]));
    await screen.findByRole("button", { name: /a\]b/ });
    w.write("SELECT 1");
    fireEvent.click(button("Plan d'exécution"));
    await waitFor(() => expect(w.queries()).toEqual(["SET SHOWPLAN_ALL ON\nGO\nSELECT 1"]));
    expect((await screen.findByLabelText("Plan d'exécution")).textContent).toBe("SELECT 1\n  |--Constant Scan");
    expect(screen.getByRole("button", { name: /EstimateRows, ligne 2/ })).toBeTruthy();
  });

  it("changes a cell by a statement it shows first, but not one whose type it would change", async () => {
    const w = start((s) => (s.startsWith("SELECT") ? table([["x]y, z", "nvarchar"], ["raw", "varbinary"], ["any", "sql_variant"]], [["l'é", "0x00ff", "1"]]) : {}));
    fireEvent.click(await screen.findByRole("button", { name: /a\]b/ }));
    await screen.findByText("PRIMARY KEY ([x]]y, z])");
    w.write("SELECT 1\ngo");
    fireEvent.click(button("Voir les lignes"));
    fireEvent.click(await screen.findByRole("button", { name: /any, ligne 1/ }));
    expect(screen.queryByRole("button", { name: "Modifier" })).toBeNull();
    fireEvent.click(button("Fermer"));
    expect(w.written()).toBe("SELECT 1\ngo\nSELECT TOP (100) * FROM [it's].[a]]b]");
    fireEvent.click(button(/raw, ligne 1/));
    fireEvent.click(button("Modifier"));
    fireEvent.change(screen.getByLabelText("Nouvelle valeur"), { target: { value: "0x01" } });
    const statement = "UPDATE [it's].[a]]b] SET [raw] = 0x01 WHERE [x]]y, z] = N'l''é'";
    expect(within(screen.getByRole("dialog")).getByText(statement)).toBeTruthy();
    fireEvent.click(button("Exécuter cette requête"));
    await waitFor(() => expect(w.queries()).toEqual(["SELECT TOP (100) * FROM [it's].[a]]b]", statement]));
  });

  it("adds a batch after the one that is written", async () => {
    const w = start(() => ({}));
    fireEvent.click(await screen.findByRole("button", { name: /a\]b/ }));
    await screen.findByText("PRIMARY KEY ([x]]y, z])");
    w.write("SELECT 1");
    fireEvent.click(button("Voir les lignes"));
    await waitFor(() => expect(w.written()).toBe("SELECT 1\nGO\nSELECT TOP (100) * FROM [it's].[a]]b]"));
  });

  it("begins, commits and undoes in its own words", async () => {
    const w = start((s) => ({ transaction: s === "BEGIN TRANSACTION" ? "open" : "idle" }));
    await screen.findByRole("button", { name: /a\]b/ });
    fireEvent.click(button("Ouvrir une transaction"));
    fireEvent.click(await screen.findByRole("button", { name: "Valider" }));
    await waitFor(() => expect(w.queries()).toEqual(["BEGIN TRANSACTION", "COMMIT"]));
  });

  it.each([["fr", /il ne peut que lire/, /Une ligne GO/], ["en", /it can only read/, /says GO/]] as const)("says in %s what reading only means there", async (language, mode, hint) => {
    start(() => ({}), "read_only", language);
    expect(await screen.findByText(mode)).toBeTruthy();
    expect(screen.getByText(hint)).toBeTruthy();
  });
});

describe("the statements written for SQL Server", () => {
  const ms = dialectOf("sqlserver");
  const update = (value: string | null, type: string) => updateCell(ms, { schema: "s", name: "t" }, { name: "c", type, value }, [{ name: "id", type: "int", value: "1" }]);
  it("quotes names and values, whatever they hold", () => {
    expect(selectRows(ms, { schema: "dbo", name: "a]; DROP TABLE b; --" })).toBe("SELECT TOP (100) * FROM [dbo].[a]]; DROP TABLE b; --]");
    expect(update("l'é\\'; --", "varchar")).toBe("UPDATE [s].[t] SET [c] = N'l''é\\''; --' WHERE [id] = N'1'");
    expect(update(null, "int")).toBe("UPDATE [s].[t] SET [c] = NULL WHERE [id] = N'1'");
    expect(update("0x", "varbinary")).toBe("UPDATE [s].[t] SET [c] = 0x WHERE [id] = N'1'");
    expect(update("0x01; DROP TABLE t", "varbinary")).toBe("UPDATE [s].[t] SET [c] = N'0x01; DROP TABLE t' WHERE [id] = N'1'");
    expect(update("0x01", "varchar")).toBe("UPDATE [s].[t] SET [c] = N'0x01' WHERE [id] = N'1'");
    expect(primaryKey(["UNIQUE ([x])", "PRIMARY KEY ([id], [Le [nom]], x)])"])).toEqual(["id", "Le [nom], x)"]);
  });

  it("asks first, wherever the statement is in the batch", () => {
    for (const s of ["SELECT 1; DROP TABLE t", "SELECT 1\nTRUNCATE TABLE t", "DELETE t", "BEGIN TRANSACTION\nDELETE TOP (5) FROM t\nCOMMIT", "UPDATE [where] SET a = 1", "SELECT a FROM t WHERE a = 1\nDELETE FROM t"]) expect(isDrastic(s), s).toBe(true);
    for (const s of ["SELECT 1\nSELECT 2", "DELETE t WHERE a = 1", "UPDATE t\nSET a = 1\nFROM t\nWHERE a = 2", "SELECT [drop]\nFROM t", "DELETE FROM t WHERE a IN (\nSELECT 1)"]) expect(isDrastic(s), s).toBe(false);
  });

  it("cuts a text in batches", () => {
    const doc = "SELECT 1\nGO\n\nSELECT 'go'\n  ,2\nGo 5\nSELECT 3 AS\ngo_on\n";
    expect([0, 8, 11].map((at) => batchAt(doc, at))).toEqual(["SELECT 1", "SELECT 1", "SELECT 1"]);
    expect([12, 20, 34].map((at) => batchAt(doc, at))).toEqual(Array(3).fill("SELECT 'go'\n  ,2"));
    expect(batchAt(doc, doc.length)).toBe("SELECT 3 AS\ngo_on");
    expect(batchAt("SELECT 1\nGO\n\n", 13)).toBe("SELECT 1");
    expect(batchAt("GO\nGO", 5)).toBe("");
    expect(batchAt("GO\nSELECT 1\nGO -- end\nSELECT 2", 0)).toBe("SELECT 1");
  });
});
