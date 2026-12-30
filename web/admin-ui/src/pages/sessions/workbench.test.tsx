import { act, cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { EditorView } from "@codemirror/view";
import { Workbench } from "@openbastion/workbench";
import type { WorkbenchSocket } from "@openbastion/workbench";

afterEach(cleanup);
// jsdom lays nothing out; the editor measures its text.
Range.prototype.getClientRects = () => [] as unknown as DOMRectList;

type Request = { type: string; id: string; what?: string; text?: string };

const base = { type: "result", state: "ok", durationMs: 2, transaction: "idle", columns: [], rows: [], cut: [], truncated: false, rowCount: 0 };
const table = (names: string[], rows: (string | null)[][]) => ({ columns: names.map((name) => ({ name, type: "text" })), rows });
const catalogue: Record<string, object> = {
  schemas: table(["schema"], [["public"]]),
  relations: table(["name", "kind", "estimated_rows", "comment"], [["customers", "table", "2", null]]),
  columns: table(["name", "type", "not_null", "default", "comment"], [["id", "integer", "true", null, null], ["name", "text", "false", null, null]]),
  indexes: table(["name", "primary_key", "unique", "definition"], []),
  constraints: table(["name", "definition"], [["customers_pkey", "PRIMARY KEY (id)"]]),
};

// A proxy that answers the explorer from a small catalogue, and each statement with `answer`.
function start(answer: (text: string) => object | null, mode = "read_write") {
  const asked: Request[] = [];
  const sockets: WorkbenchSocket[] = [];
  const connect = vi.fn(async () => ({ attach: "/sessions/s1/workbench", ticket: "ticket" }));
  const openSocket = () => {
    const say = (data: object) => queueMicrotask(() => act(() => { socket.onmessage?.call(socket as WebSocket, { data: JSON.stringify(data) } as MessageEvent); }));
    const socket: WorkbenchSocket = {
      send: (data) => {
        const m = JSON.parse(String(data)) as Request;
        if (m.type === "attach") return say({ type: "ready", protocol: "postgresql", mode, version: "16.4" });
        asked.push(m);
        if (m.type === "cancel") return say({ ...base, id: m.id, state: "cancelled", code: "57014" });
        const got = m.type === "explore" ? catalogue[m.what!] : answer(m.text!);
        if (got) say({ ...base, id: m.id, ...got });
      },
      close: vi.fn(), onopen: null, onmessage: null, onclose: null, onerror: null,
    };
    sockets.push(socket);
    queueMicrotask(() => socket.onopen?.call(socket as WebSocket, new Event("open")));
    return socket;
  };
  const view = render(<Workbench connect={connect} language="fr" describe={() => "refus dit par l'application"} openSocket={openSocket} />);
  const write = (text: string) => {
    const root = document.querySelector<HTMLElement>('[role="tabpanel"][data-state="active"] [data-slot="workbench-editor"]')!.shadowRoot!;
    const editor = EditorView.findFromDOM(root.querySelector<HTMLElement>(".cm-editor")!)!;
    act(() => editor.dispatch({ changes: { from: 0, to: editor.state.doc.length, insert: text }, selection: { anchor: text.length } }));
  };
  return { ...view, asked, sockets, connect, write, queries: () => asked.filter((m) => m.type === "query").map((m) => m.text) };
}
const button = (name: string | RegExp) => screen.getByRole("button", { name });

describe("the workbench of a session", () => {
  it("shows what the database answers as text, and never as a page", async () => {
    const hostile = '<img src=x onerror="window.hacked=1">';
    const w = start(() => ({ ...table([hostile], [[hostile], [null]]), notices: [hostile] }));
    await screen.findByRole("button", { name: /customers/ });
    w.write("SELECT 1");
    fireEvent.click(button("Exécuter"));
    await screen.findByText("NULL");
    expect(document.body.textContent!.split(hostile).length - 1).toBeGreaterThanOrEqual(3);
    expect(document.querySelector("img")).toBeNull();
    expect((window as { hacked?: number }).hacked).toBeUndefined();
    expect(screen.queryByRole("link")).toBeNull();
  });

  it("shows where the database found the error", async () => {
    const w = start(() => ({ state: "error", code: "42703", failure: { message: "column x does not exist", position: 8 } }));
    await screen.findByRole("button", { name: /customers/ });
    w.write("SELECT x");
    fireEvent.click(button("Exécuter"));
    expect(await screen.findByText("column x does not exist")).toBeTruthy();
    expect(screen.getByText("Ligne 1, colonne 8")).toBeTruthy();
    expect(screen.getByText("42703")).toBeTruthy();
  });

  it("asks before a statement that writes every row, and sends nothing without the answer", async () => {
    const w = start(() => ({ tag: "DELETE 2" }));
    await screen.findByRole("button", { name: /customers/ });
    w.write("DELETE FROM customers");
    fireEvent.click(button("Exécuter"));
    const dialog = await screen.findByRole("alertdialog");
    expect(within(dialog).getByText("DELETE FROM customers")).toBeTruthy();
    fireEvent.click(within(dialog).getByRole("button", { name: "Ne pas exécuter" }));
    expect(w.queries()).toEqual([]);
    fireEvent.click(button("Exécuter"));
    fireEvent.click(within(await screen.findByRole("alertdialog")).getByRole("button", { name: "Exécuter" }));
    await screen.findByText("DELETE 2");
    expect(w.queries()).toEqual(["DELETE FROM customers"]);
  });

  it("changes a cell by a statement it shows first", async () => {
    const w = start((text) => (text.startsWith("SELECT") ? table(["id", "name"], [["7", "Ada"]]) : { tag: "UPDATE 1" }));
    fireEvent.click(await screen.findByRole("button", { name: /customers/ }));
    await screen.findByText("PRIMARY KEY (id)");
    fireEvent.click(button("Voir les lignes"));
    fireEvent.click(await screen.findByRole("button", { name: /name, ligne 1/ }));
    fireEvent.click(button("Modifier"));
    fireEvent.change(screen.getByLabelText("Nouvelle valeur"), { target: { value: "O'Hara" } });
    const written = `UPDATE "public"."customers" SET "name" = 'O''Hara' WHERE "id" = '7'`;
    expect(screen.getByText(written)).toBeTruthy();
    expect(w.queries()).toHaveLength(1);
    fireEvent.click(button("Exécuter cette requête"));
    await waitFor(() => expect(w.queries()).toEqual(['SELECT * FROM "public"."customers" LIMIT 100', written]));
  });

  it("offers neither a change nor a transaction in read only", async () => {
    const w = start(() => table(["id", "name"], [["7", "Ada"]]), "read_only");
    fireEvent.click(await screen.findByRole("button", { name: /customers/ }));
    await screen.findByText("PRIMARY KEY (id)");
    fireEvent.click(button("Voir les lignes"));
    fireEvent.click(await screen.findByRole("button", { name: /name, ligne 1/ }));
    expect(screen.queryByRole("button", { name: "Modifier" })).toBeNull();
    fireEvent.click(button("Fermer"));
    expect(screen.queryByRole("button", { name: "Ouvrir une transaction" })).toBeNull();
    expect(w.queries()).toHaveLength(1);
  });

  it("stops a statement, on a click", async () => {
    const w = start(() => null);
    await screen.findByRole("button", { name: /customers/ });
    w.write("SELECT pg_sleep(60)");
    fireEvent.click(button("Exécuter"));
    fireEvent.click(await screen.findByRole("button", { name: "Arrêter" }));
    expect(await screen.findByText("Arrêtée")).toBeTruthy();
  });

  it("says why it ended and reopens only on a click, without the statement", async () => {
    const w = start(() => null);
    await screen.findByRole("button", { name: /customers/ });
    w.write("SELECT 1");
    fireEvent.click(button("Exécuter"));
    act(() => { w.sockets[0].onmessage!.call(w.sockets[0] as WebSocket, { data: '{"type":"end","code":"recording_lost"}' } as MessageEvent); });
    expect(await screen.findByText(/L'enregistrement n'est plus assuré/)).toBeTruthy();
    expect(w.connect).toHaveBeenCalledOnce();
    fireEvent.click(button("Ouvrir une nouvelle connexion"));
    await waitFor(() => expect(w.sockets).toHaveLength(2));
    await screen.findByRole("button", { name: /customers/ });
    expect(w.queries()).toEqual(["SELECT 1"]);
  });

  it("says why the account of a session is not there", async () => {
    for (const [code, says] of [["session_account_failed", /n'a pas pu être créé/], ["session_accounts_pending", /restent à supprimer/], ["session_accounts_limit", /a ouvert trop de connexions/]] as const) {
      const w = start(() => null);
      await screen.findByRole("button", { name: /customers/ });
      act(() => { w.sockets[0].onmessage!.call(w.sockets[0] as WebSocket, { data: JSON.stringify({ type: "end", code }) } as MessageEvent); });
      expect(await screen.findByText(says)).toBeTruthy();
      w.unmount();
    }
  });

  it("opens four connections at most, and closes them all on leaving", async () => {
    const w = start(() => null);
    await waitFor(() => expect(w.sockets).toHaveLength(1));
    for (let n = 2; n <= 4; n++) {
      fireEvent.click(button("Nouvelle connexion"));
      await waitFor(() => expect(w.sockets).toHaveLength(n));
    }
    expect((button("Nouvelle connexion") as HTMLButtonElement).disabled).toBe(true);
    w.unmount();
    for (const socket of w.sockets) expect(socket.close).toHaveBeenCalled();
  });

  it("says a refused connection in the application's words", async () => {
    render(<Workbench connect={() => Promise.reject(new Error("secret detail"))} language="en" describe={() => "refus dit par l'application"} />);
    expect(await screen.findByText(/refus dit par l'application/)).toBeTruthy();
    expect(screen.queryByText(/secret detail/)).toBeNull();
  });
});
