import { act, cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { Workbench, aggregateCommand, documentActions, findCommand, insertCommand, isDrasticDocument, members, pretty } from "@openbastion/workbench";
import type { WorkbenchSocket } from "@openbastion/workbench";

afterEach(cleanup);

type Request = { type: string; id: string; what?: string; text?: string; collection?: string };
type Answer = Record<string, unknown>;

const base = { type: "result", state: "ok", durationMs: 2, transaction: "idle", columns: [], rows: [], truncated: false, rowCount: 0 };
const documents = (...all: string[]): Answer => ({ columns: [{ name: "document", type: "bson" }], rows: all.map((d) => [d]) });

// A proxy in front of two collections.
function start({ mode = "read_write", language = "fr", collections, answer = () => documents('{"ok":1.0}') }: { mode?: string; language?: "fr" | "en"; collections?: () => Answer; answer?: (text: string) => Answer | null }) {
  const asked: Request[] = [];
  const openSocket = () => {
    const say = (data: object) => queueMicrotask(() => act(() => { socket.onmessage?.call(socket as WebSocket, { data: JSON.stringify(data) } as MessageEvent); }));
    const read = (m: Request): Answer => (m.what === "collections"
      ? collections?.() ?? documents('{"name":"orders","type":"collection"}', '{"name":"a\\"<b>","type":"view"}')
      : documents('{"v":2,"key":{"_id":1},"name":"_id_"}'));
    const socket: WorkbenchSocket = {
      send: (data) => {
        const m = JSON.parse(String(data)) as Request;
        if (m.type === "attach") return say({ type: "ready", protocol: "mongodb", mode, version: "MongoDB 8.0.40" });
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
const write = (label: string, value: string) => fireEvent.change(screen.getByRole("textbox", { name: label }), { target: { value } });
const tab = (name: string) => fireEvent.mouseDown(screen.getByRole("tab", { name }), { button: 0 });
const choose = async (name: string) => fireEvent.click(await screen.findByRole("button", { name }));
const command = async (text: string) => {
  await screen.findByRole("button", { name: "orders" });
  tab("Commande");
  write("Commande", text);
  fireEvent.click(button("Exécuter"));
};

describe("the workbench of a MongoDB session", () => {
  it("searches a collection with what is written, and shows documents as text", async () => {
    const hostile = '{"_id":1,"a":"<img src=x onerror=\\"window.hacked=1\\">"}';
    const w = start({ answer: () => documents(hostile, '{"_id":2}') });
    await choose("orders");
    write("Filtre", '{"a": {"$gt": {"$numberLong": "9007199254740993"}}}');
    write("Projection", '{"a": 1}');
    write("Tri", '{"_id": -1}');
    write("Nombre à passer", "5");
    fireEvent.click(button("Exécuter"));
    expect(await screen.findByText("2 documents")).toBeTruthy();
    expect(w.commands()).toEqual(['{"find": "orders", "filter": {"a": {"$gt": {"$numberLong": "9007199254740993"}}}, "projection": {"a": 1}, "sort": {"_id": -1}, "skip": 5, "limit": 50}']);
    fireEvent.click(button(/Document 1/));
    expect(within(screen.getByRole("dialog")).getByLabelText("Document").textContent).toContain('"a": "<img');
    expect(document.querySelector("img")).toBeNull();
  });

  it("names a collection as it is, reads its indexes, and asks for a plan without running", async () => {
    const w = start({});
    await choose('a"<b> vue');
    tab("Index");
    expect(await screen.findByLabelText("_id_")).toBeTruthy();
    expect(w.reads("collection_indexes")[0].collection).toBe('a"<b>');
    fireEvent.click(button("Plan d'exécution"));
    await waitFor(() => expect(w.commands()).toEqual(['{"explain": {"find": "a\\"<b>", "filter": {}, "limit": 50}, "verbosity": "queryPlanner"}']));
  });

  it("sends nothing it cannot write, and says which field", async () => {
    const w = start({});
    await screen.findByRole("button", { name: "orders" });
    fireEvent.click(button("Exécuter"));
    expect(screen.getByText("Nommez une collection.")).toBeTruthy();
    await choose("orders");
    for (const [label, value, says] of [["Filtre", "{a: 1}", "Le filtre n'est pas"], ["Projection", "[]", "La projection n'est pas"], ["Tri", "1", "Le tri n'est pas"], ["Nombre au plus", "1.5", "Le nombre de documents"], ["Nombre à passer", "-1", "Le nombre à passer"]]) {
      write(label, value);
      fireEvent.click(button("Exécuter"));
      expect(screen.getByText(new RegExp(says))).toBeTruthy();
      write(label, "");
    }
    tab("Agrégation");
    write("Étapes", "{}");
    fireEvent.click(button("Exécuter"));
    expect(screen.getByText(/Les étapes ne sont pas/)).toBeTruthy();
    write("Étapes", '[{"$count": "n"}]');
    fireEvent.keyDown(screen.getByLabelText("Étapes"), { key: "Enter", ctrlKey: true });
    await waitFor(() => expect(w.commands()).toEqual(['{"aggregate": "orders", "pipeline": [{"$count": "n"}], "cursor": {}}']));
  });

  it("changes, removes or adds a document by a command that is shown first", async () => {
    const shown = '{"_id":{"$oid":"0123456789abcdef01234567"},"n":{"$numberLong":"9007199254740993"},"d":1.0}';
    const w = start({ answer: (text) => (text.startsWith('{"find"') ? documents(shown) : documents('{"n":1,"ok":1.0}')) });
    await choose("orders");
    const open = async () => { fireEvent.click(button("Exécuter")); fireEvent.click(await screen.findByRole("button", { name: /Document 1.*_id/ })); };
    await open();
    fireEvent.click(button("Modifier"));
    const field = screen.getByRole("textbox", { name: "Document" }) as HTMLTextAreaElement;
    expect(field.value).toContain('"n": { "$numberLong": "9007199254740993" }');
    expect(field.value).toContain('"d": 1.0');
    fireEvent.change(field, { target: { value: "{" } });
    expect((button("Exécuter cette commande") as HTMLButtonElement).disabled).toBe(true);
    fireEvent.change(field, { target: { value: '{"d":2.0}' } });
    const replace = '{"update": "orders", "updates": [{"q": {"_id": {"$eq": {"$oid":"0123456789abcdef01234567"}}}, "u": {"d":2.0}}]}';
    expect(screen.getByLabelText("Commande qui sera exécutée").textContent).toBe(replace);
    expect(w.commands()).toHaveLength(1);
    fireEvent.click(button("Exécuter cette commande"));
    await waitFor(() => expect(w.commands().at(-1)).toBe(replace));
    await open();
    fireEvent.click(button("Supprimer"));
    fireEvent.click(button("Exécuter cette commande"));
    await waitFor(() => expect(w.commands().at(-1)).toBe('{"delete": "orders", "deletes": [{"q": {"_id": {"$eq": {"$oid":"0123456789abcdef01234567"}}}, "limit": 1}]}'));
    fireEvent.click(await screen.findByRole("button", { name: "Ajouter un document" }));
    fireEvent.change(screen.getByRole("textbox", { name: "Document" }), { target: { value: '{"a":1}' } });
    fireEvent.click(button("Exécuter cette commande"));
    await waitFor(() => expect(w.commands().at(-1)).toBe('{"insert": "orders", "documents": [{"a":1}]}'));
    await waitFor(() => expect(w.reads("collections")).toHaveLength(2)); // it may have made the collection
  });

  it("changes no document that is not whole: a projection, stages, one cut short or that is not all text", async () => {
    let cut = false, quoted = false;
    start({ answer: () => ({ ...documents('{"_id":1,"a":2}'), ...(cut ? { cut: [[0, 0]] } : {}), ...(quoted ? { quoted: [[0, 0]] } : {}) }) });
    await choose("orders");
    const actions = async () => {
      fireEvent.click(button("Exécuter"));
      await waitFor(() => expect((button("Exécuter") as HTMLButtonElement).disabled).toBe(false));
      fireEvent.click(await screen.findByRole("button", { name: /Document 1/ }));
      const all = screen.queryByRole("button", { name: "Modifier" }) !== null;
      fireEvent.click(button("Fermer"));
      return all;
    };
    expect(await actions()).toBe(true);
    write("Projection", '{"a": 1}');
    expect(await actions()).toBe(false);
    write("Projection", "");
    cut = true;
    expect(await actions()).toBe(false);
    cut = false;
    quoted = true;
    expect(await actions()).toBe(false);
    quoted = false;
    tab("Agrégation");
    expect(await actions()).toBe(false);
  });

  it("offers no change in read only", async () => {
    start({ mode: "read_only", answer: () => documents('{"_id":1}') });
    await choose("orders");
    expect(screen.queryByRole("button", { name: "Ajouter un document" })).toBeNull();
    expect(screen.queryByRole("button", { name: "Ouvrir une transaction" })).toBeNull();
    fireEvent.click(button("Exécuter"));
    fireEvent.click(await screen.findByRole("button", { name: /Document 1/ }));
    expect(screen.queryByRole("button", { name: "Modifier" })).toBeNull();
    expect(screen.queryByRole("button", { name: "Supprimer" })).toBeNull();
  });

  it("asks before what touches a whole collection, and says why a command did not leave", async () => {
    const w = start({ answer: () => ({ state: "refused", code: "command_refused" }) });
    await command('{"drop": "orders"}');
    fireEvent.click(within(await screen.findByRole("alertdialog")).getByRole("button", { name: "Ne pas exécuter" }));
    expect(w.commands()).toEqual([]);
    write("Commande", '{"hello": 1}');
    fireEvent.click(button("Exécuter"));
    expect(await screen.findByText(/nomme une autre base/)).toBeTruthy();
  });

  it("says that the collections could not be read, or are not all there", async () => {
    let state = "error";
    start({ collections: () => ({ ...documents('{"name":"orders","type":"collection"}'), state, truncated: true }) });
    expect(await screen.findByText("Lecture impossible.")).toBeTruthy();
    state = "ok";
    fireEvent.click(button("Actualiser"));
    expect(await screen.findByText("Toutes les collections ne sont pas montrées.")).toBeTruthy();
  });

  it("speaks English", async () => {
    start({ language: "en", mode: "read_only" });
    expect(await screen.findByText("Only commands that read are sent, without JavaScript.")).toBeTruthy();
    expect(screen.getByRole("tab", { name: "Aggregation" })).toBeTruthy();
    expect(screen.getByLabelText("Filter")).toBeTruthy();
  });
});

describe("the commands of MongoDB", () => {
  it("reads the members of a document as they are written", () => {
    expect(members(' {"a" : 1.0, "b":{"c":[1,{"d":"}, \\" x"}]}, "e\\"":[ ] , "f":{}}')).toEqual([{ name: "a", value: "1.0" }, { name: "b", value: '{"c":[1,{"d":"}, \\" x"}]}' }, { name: 'e"', value: "[]" }, { name: "f", value: "{}" }]);
    expect(members("{}")).toEqual([]);
    for (const other of ["", "[]", "1", '{"a":1', "null", '"a"']) expect(members(other), other).toBeNull();
  });

  it("lays a document out without changing a value of it", () => {
    const text = '{"_id":{"$oid":"0a"},"n":12345678901234567890.10,"l":[1.0,[],{}],"s":"a: {b, [\\"","d":{"$date":{"$numberLong":"-1"}},"o":{"$or":1,"x":2}}';
    expect(pretty(text)).toContain('"_id": { "$oid": "0a" }');
    expect(pretty(text).replace(/("(?:[^"\\]|\\.)*")|\s+/g, "$1")).toBe(text);
    expect(pretty('{"a":"cut')).toBe('{"a":"cut');
  });

  it("does not let a field leave its place", () => {
    expect(findCommand({ collection: "o", filter: '{}, "x": 1', projection: "", sort: "", limit: "", skip: "" })).toEqual({ wrong: "filter" });
    expect(findCommand({ collection: 'o", "x": "', filter: "", projection: "", sort: "", limit: "", skip: "" })).toEqual({ command: '{"find": "o\\", \\"x\\": \\""}' });
    expect(aggregateCommand("o", '[]], "x": [1]')).toEqual({ wrong: "pipeline" });
    expect(insertCommand("o", '{}], "x": [{}')).toBeNull();
    expect(documentActions("o", '{"a":1}')).toBeNull();
    expect(documentActions("o", '{"_id":1}')?.replace("{}, 1")).toBeNull();
  });

  it("tells what touches a whole collection", () => {
    for (const yes of ['{"drop":"o"}', '{"dropDatabase":1}', '{"delete":"o","deletes":[{"q":{},"limit":0}]}', '{"update":"o","updates":[{"q":{},"u":{},"multi":true}]}', '{"aggregate":"o","pipeline":[{"$match":{}},{"$out":"z"}]}', '{"aggregate":"o","pipeline":[{"$merge":"z"}]}']) expect(isDrasticDocument(yes), yes).toBe(true);
    for (const no of ['{"find":"o"}', '{"delete":"o","deletes":[{"q":{"a":1},"limit":0}]}', '{"delete":"o","deletes":[{"q":{},"limit":1}]}', '{"update":"o","updates":[{"q":{},"u":{}}]}', '{"aggregate":"o","pipeline":[]}', "nope", "[]", "{}", '{"find":"drop"}', '{"delete":"o","deletes":1}']) expect(isDrasticDocument(no), no).toBe(false);
  });
});
