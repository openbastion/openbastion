import { act, cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { Workbench, isDrasticCommand, quoteArgument, readMessage } from "@openbastion/workbench";
import type { WorkbenchSocket } from "@openbastion/workbench";

afterEach(cleanup);

type Request = { type: string; id: string; what?: string; text?: string; prefix?: string; key?: string; kind?: string; cursor?: string };
type Answer = Record<string, unknown>;

const base = { type: "result", state: "ok", durationMs: 2, transaction: "idle", columns: [], rows: [], truncated: false, rowCount: 0 };
const table = (names: string[], rows: (string | null)[][]) => ({ columns: names.map((name) => ({ name, type: "string" })), rows });

// A proxy in front of a few keys: `kinds` says the type of each, `values` what each holds.
function start({ mode = "read_write", kinds = {}, values = {}, expiry = "-1", keys, language = "fr", answer = () => ({ tag: "OK" }) }: {
  language?: "fr" | "en"; mode?: string; kinds?: Record<string, string>; values?: Record<string, Answer>; expiry?: string; keys?: (r: Request) => Answer; answer?: (text: string) => Answer | null;
}) {
  const asked: Request[] = [];
  const openSocket = () => {
    const say = (data: object) => queueMicrotask(() => act(() => { socket.onmessage?.call(socket as WebSocket, { data: JSON.stringify(data) } as MessageEvent); }));
    const read = (m: Request): Answer => {
      switch (m.what) {
        case "keys": return keys ? keys(m) : table(["key"], Object.keys(kinds).map((k) => [k]));
        case "key_type": return { tag: kinds[m.key!] ?? "none" };
        case "key_expiry": return table(["value"], [[expiry]]);
        default: return values[m.key!];
      }
    };
    const socket: WorkbenchSocket = {
      send: (data) => {
        const m = JSON.parse(String(data)) as Request;
        if (m.type === "attach") return say({ type: "ready", protocol: "redis", mode, version: "redis 7.0.15" });
        asked.push(m);
        const got = m.type === "explore" ? read(m) : answer(m.text!);
        if (got) say({ ...base, id: m.id, ...got });
      },
      close: vi.fn(), onopen: null, onmessage: null, onclose: null, onerror: null,
    };
    queueMicrotask(() => socket.onopen?.call(socket as WebSocket, new Event("open")));
    return socket;
  };
  render(<Workbench connect={async () => ({ attach: "/sessions/s1/workbench", ticket: "ticket" })} language={language} describe={() => "refus"} openSocket={openSocket} />);
  return { asked, commands: () => asked.filter((m) => m.type === "query").map((m) => m.text), reads: (what: string) => asked.filter((m) => m.what === what) };
}
const button = (name: string | RegExp) => screen.getByRole("button", { name });
const type = async (command: string) => {
  const line = await screen.findByLabelText("Commande");
  fireEvent.change(line, { target: { value: command } });
  fireEvent.submit(line.closest("form")!);
  return line as HTMLInputElement;
};

describe("the workbench of a Redis session", () => {
  it("runs a command line, shows what comes back as text, and recalls it", async () => {
    const hostile = '<img src=x onerror="window.hacked=1">';
    const w = start({ answer: () => ({ ...table(["path", "type", "value"], [["1", "string", hostile], ["2", "nil", null], ["3", "string", '"\\x00"']]), quoted: [[2, 2]], next: "17" }) });
    const line = await type(`GET "a b"`);
    await screen.findByText("NULL");
    expect(document.querySelector("img")).toBeNull();
    expect(screen.getByText(/continue au curseur 17/)).toBeTruthy();
    fireEvent.click(button(/value, ligne 3/));
    expect(within(screen.getByRole("dialog")).getByText(/n'est pas du texte/)).toBeTruthy();
    fireEvent.click(button("Fermer"));
    expect(screen.queryByRole("button", { name: "Plan d'exécution" })).toBeNull();
    await type("PING");
    await waitFor(() => expect(w.commands()).toEqual([`GET "a b"`, "PING"]));
    fireEvent.change(line, { target: { value: "" } });
    fireEvent.keyDown(line, { key: "ArrowUp" });
    expect(line.value).toBe("PING");
    fireEvent.keyDown(line, { key: "ArrowUp" });
    fireEvent.keyDown(line, { key: "ArrowUp" });
    expect(line.value).toBe(`GET "a b"`);
    fireEvent.keyDown(line, { key: "ArrowDown" });
    fireEvent.keyDown(line, { key: "ArrowDown" });
    expect(line.value).toBe("");
  });

  it("asks before what touches the whole database, and sends nothing without the answer", async () => {
    const w = start({});
    await type("flushall");
    const dialog = await screen.findByRole("alertdialog");
    fireEvent.click(within(dialog).getByRole("button", { name: "Ne pas exécuter" }));
    expect(w.commands()).toEqual([]);
    await type("flushall");
    fireEvent.click(within(await screen.findByRole("alertdialog")).getByRole("button", { name: "Exécuter" }));
    await waitFor(() => expect(w.commands()).toEqual(["flushall"]));
  });

  it("looks for keys by prefix, goes on when nothing came, and says when it did not see them all", async () => {
    let rounds = 0;
    const w = start({ keys: (r) => {
      if (r.prefix !== "user:") return { ...table(["key"], [["a"]]), next: "9" };
      return ++rounds < 3 ? { ...table(["key"], []), next: String(rounds) } : rounds === 3 ? { ...table(["key"], [["user:1"], ["user:1"]]), next: "44" } : table(["key"], [["user:2"], ['"\\xff"']]);
    } });
    expect(await screen.findByText(/1 clé Toutes les clés n'ont pas été parcourues/)).toBeTruthy();
    fireEvent.change(screen.getByLabelText("Préfixe"), { target: { value: "user:" } });
    fireEvent.click(button("Chercher"));
    await screen.findByRole("button", { name: "user:1" });
    expect(screen.queryByRole("button", { name: "a" })).toBeNull();
    expect(w.reads("keys").slice(1).map((r) => r.cursor)).toEqual([undefined, "1", "2"]);
    fireEvent.click(button("Continuer la recherche"));
    await screen.findByRole("button", { name: "user:2" });
    expect(w.reads("keys").at(-1)).toMatchObject({ prefix: "user:", cursor: "44" });
    expect(screen.getByText("3 clés")).toBeTruthy();
    expect(screen.queryByRole("button", { name: "Continuer la recherche" })).toBeNull();
  });

  it("shows a key by its type, and names one that is not text by its bytes", async () => {
    const name = '"\\xff k"';
    const w = start({ keys: () => ({ ...table(["key"], [[name], ["a b"], ["cut"]]), quoted: [[0, 0]], cut: [[2, 0]] }), kinds: { [name]: "zset", '"a b"': "ReJSON-RL" }, values: { [name]: table(["member", "score"], [["m", "1.5"]]) }, expiry: "90500" });
    fireEvent.click(await screen.findByRole("button", { name }));
    expect(await screen.findByText("Ensemble trié")).toBeTruthy();
    expect(screen.getByText("Expire dans 91 s")).toBeTruthy();
    expect(w.reads("key_value")).toMatchObject([{ key: name, kind: "zset" }]);
    fireEvent.click(button("a b"));
    expect(await screen.findByText(/ne montre pas ce type \(ReJSON-RL\)/)).toBeTruthy();
    expect((button("cut") as HTMLButtonElement).disabled).toBe(true);
  });

  it.each([
    ["string", ["value"], ["Ada"], 0, "O'Hara é", `SET k "O'Hara é" KEEPTTL`],
    ["hash", ["field", "value"], ["the field", "1"], 1, "2", 'HSET k "the field" 2'],
    ["list", ["value"], ["Ada"], 0, "", 'LSET k 0 ""'],
    ["zset", ["member", "score"], ["m", "1"], 0, "2.5", "ZADD k XX 2.5 m"],
  ])("changes an entry of a %s by a command it shows first", async (kind, columns, row, last, value, written) => {
    const w = start({ kinds: { k: kind }, values: { k: table(columns, [row]) } });
    fireEvent.click(await screen.findByRole("button", { name: "k" }));
    fireEvent.click(await screen.findByRole("button", { name: new RegExp(`${columns[last]}, ligne 1`) }));
    fireEvent.click(button("Modifier"));
    fireEvent.change(screen.getByLabelText("Nouvelle valeur"), { target: { value } });
    expect(screen.getByText(written)).toBeTruthy();
    expect(w.commands()).toEqual([]);
    fireEvent.click(button("Exécuter cette commande"));
    await waitFor(() => expect(w.commands()).toEqual([written]));
    await waitFor(() => expect(w.reads("key_value")).toHaveLength(2)); // read again, and shown
    expect(screen.getByRole("tab", { name: "Clé" }).getAttribute("aria-selected")).toBe("true");
  });

  it.each([["hash", "HDEL k m"], ["set", "SREM k m"], ["zset", "ZREM k m"], ["stream", "XDEL k m"]])("removes an entry of a %s the same way", async (kind, written) => {
    const w = start({ kinds: { k: kind }, values: { k: table(["name", "more"], [["m", "x"]]) } });
    fireEvent.click(await screen.findByRole("button", { name: "k" }));
    fireEvent.click(await screen.findByRole("button", { name: /name, ligne 1/ }));
    fireEvent.click(button("Retirer cet élément"));
    expect(w.commands()).toEqual([]);
    fireEvent.click(button("Exécuter cette commande"));
    await waitFor(() => expect(w.commands()).toEqual([written]));
  });

  it("sets and removes an expiry, and deletes a key, only once confirmed", async () => {
    const w = start({ kinds: { k: "string" }, values: { k: table(["value"], [["v"]]) }, expiry: "1000" });
    fireEvent.click(await screen.findByRole("button", { name: "k" }));
    fireEvent.click(await screen.findByRole("button", { name: "Fixer une expiration" }));
    fireEvent.change(screen.getByLabelText("Durée en secondes"), { target: { value: "60 NX" } });
    expect((button("Exécuter cette commande") as HTMLButtonElement).disabled).toBe(true);
    fireEvent.change(screen.getByLabelText("Durée en secondes"), { target: { value: "60" } });
    for (const [open, command] of [["", "EXPIRE k 60"], ["Retirer l'expiration", "PERSIST k"], ["Supprimer la clé", "UNLINK k"]]) {
      if (open) {
        await waitFor(() => { fireEvent.click(button(open)); button("Exécuter cette commande"); }); // the key is read again first
      }
      expect(w.commands()).not.toContain(command);
      fireEvent.click(button("Exécuter cette commande"));
      await waitFor(() => expect(w.commands().at(-1)).toBe(command));
    }
    await waitFor(() => expect(w.reads("keys")).toHaveLength(2));
  });

  it("offers no change in read only, nor of a value that is not whole or not text", async () => {
    const value = table(["value"], [["v"]]);
    start({ mode: "read_only", kinds: { k: "string" }, values: { k: value } });
    fireEvent.click(await screen.findByRole("button", { name: "k" }));
    fireEvent.click(await screen.findByRole("button", { name: /value, ligne 1/ }));
    expect(screen.queryByRole("button", { name: "Modifier" })).toBeNull();
    fireEvent.click(button("Fermer"));
    for (const name of ["Supprimer la clé", "Fixer une expiration", "Ouvrir une transaction"]) expect(screen.queryByRole("button", { name })).toBeNull();
    for (const more of [{ cut: [[0, 0]] }, { quoted: [[0, 0]] }, table(["value"], [["a\r\nb"]])]) {
      cleanup();
      start({ kinds: { k: "string" }, values: { k: { ...value, ...more } } });
      fireEvent.click(await screen.findByRole("button", { name: "k" }));
      fireEvent.click(await screen.findByRole("button", { name: /value, ligne 1/ }));
      expect(screen.queryByRole("button", { name: "Modifier" })).toBeNull();
      expect(screen.getByText(/ne se modifie pas ici/)).toBeTruthy();
    }
  });

  it("reads a long key page by page, and changes the entry at its place", async () => {
    const full = table(["value"], Array.from({ length: 100 }, (_, i) => [`v${i}`]));
    const values: Record<string, Answer> = { k: full };
    const w = start({ kinds: { k: "list" }, values });
    fireEvent.click(await screen.findByRole("button", { name: "k" }));
    await screen.findByRole("button", { name: "Suite" });
    values.k = table(["value"], [["last"]]);
    fireEvent.click(button("Suite"));
    fireEvent.click(await screen.findByRole("button", { name: /value, ligne 1/ }));
    expect(w.reads("key_value").at(-1)).toMatchObject({ cursor: "100" });
    fireEvent.click(button("Modifier"));
    expect(screen.getByText("LSET k 100 last")).toBeTruthy();
    fireEvent.click(button("Fermer"));
    expect(screen.queryByRole("button", { name: "Suite" })).toBeNull();
    values.k = { ...table(["value"], [["a"], ["b"]]), truncated: true }; // too large for one answer: it goes on where it stopped
    fireEvent.click(button("Depuis le début"));
    fireEvent.click(await screen.findByRole("button", { name: "Suite" }));
    await waitFor(() => expect(w.reads("key_value").at(-1)).toMatchObject({ cursor: "2" }));
  });

  it("speaks English in its own words, not those of SQL", async () => {
    start({ language: "en" });
    expect(await screen.findByLabelText("Command")).toBeTruthy();
    expect(screen.getByText("No key.")).toBeTruthy();
  });

  it("reads no key during a transaction, and says how to end it", async () => {
    const w = start({ kinds: { k: "string" }, values: { k: table(["value"], [["v"]]) }, answer: (text) => ({ tag: "OK", transaction: text === "MULTI" ? "open" : "idle" }) });
    await screen.findByRole("button", { name: "k" });
    fireEvent.click(button("Ouvrir une transaction"));
    expect(await screen.findByText(/ne se lisent pas pendant une transaction/)).toBeTruthy();
    expect((button("k") as HTMLButtonElement).disabled).toBe(true);
    expect((button("Chercher") as HTMLButtonElement).disabled).toBe(true);
    const before = w.reads("keys").length;
    fireEvent.click(button("Abandonner la transaction"));
    await waitFor(() => expect(w.reads("keys")).toHaveLength(before + 1));
    expect(w.commands()).toEqual(["MULTI", "DISCARD"]);
  });
});

describe("the commands the Redis workbench writes", () => {
  it("quotes an argument so that it is that very text", () => {
    for (const [value, written] of [["plain:1", "plain:1"], ["é✓", "é✓"], ["", '""'], ["a b", '"a b"'], [`it's "q" \\`, `"it's \\"q\\" \\\\"`], ["\n\r\t", '"\\n\\r\\t"'], ["\0", '"\\x00"'], ["\u202e", '"\\xe2\\x80\\xae"'], ["k\nFLUSHALL", '"k\\nFLUSHALL"']]) {
      expect(quoteArgument(value)).toBe(written);
    }
  });

  it("asks before what touches everything", () => {
    for (const c of ["FLUSHDB", " flushall async", '"FLUSHALL"', "config  set x y", "KEYS *", "shutdown nosave", "script flush", "acl setuser x"]) expect(isDrasticCommand(c), c).toBe(true);
    for (const c of ["GET flushall", "DEL k", "CONFIG GET x", "SCRIPT LOAD x", "keyspace"]) expect(isDrasticCommand(c), c).toBe(false);
  });

  it("reads the marks of a result, and refuses what is not one", () => {
    const result = { ...base, id: "a", ...table(["value"], [["x"]]) };
    expect(readMessage(JSON.stringify({ ...result, quoted: [[0, 0]], next: "5" }))).toMatchObject({ quoted: new Set(["0,0"]), next: "5" });
    for (const bad of [{ quoted: "0,0" }, { quoted: [[0]] }, { quoted: [[0, -1]] }, { next: 5 }]) expect(readMessage(JSON.stringify({ ...result, ...bad }))).toBeNull();
  });
});
