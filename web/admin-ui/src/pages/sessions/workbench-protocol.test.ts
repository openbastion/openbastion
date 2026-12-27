import { describe, expect, it, vi } from "vitest";
import { EditorState } from "@codemirror/state";
import { sql } from "@codemirror/lang-sql";
import { readAttach, readAttachTicket, readMessage, workbenchUrl } from "@openbastion/workbench";
import { Ended, WorkbenchConnection, tooLong, type WorkbenchSocket } from "@openbastion/workbench";
import { dialectOf, isDrastic, primaryKey, selectRows, updateCell } from "@openbastion/workbench";
import { statementAt } from "@openbastion/workbench";
import { lineAndColumn } from "@openbastion/workbench";

const result = (id: string, more: object = {}) => JSON.stringify({ type: "result", id, state: "ok", durationMs: 3, transaction: "idle", columns: [{ name: "n", type: "text" }], rows: [["1"]], cut: null, truncated: false, rowCount: 1, ...more });
const ready = JSON.stringify({ type: "ready", protocol: "postgresql", mode: "read_write", version: "16.4" });

describe("what a workbench accepts from its connection", () => {
  it("reads the three messages, and nothing else", () => {
    expect(readMessage(ready)).toMatchObject({ mode: "read_write" });
    expect(readMessage('{"type":"end","code":"revoked"}')).toEqual({ type: "end", code: "revoked" });
    expect(readMessage(result("r1", { columns: null, rows: null }))).toMatchObject({ columns: [], rows: [] });
    for (const bad of [new ArrayBuffer(2), "", "[]", "null", '{"type":"other"}', '{"type":"ready","protocol":"postgresql","mode":"admin","version":"1"}', '{"type":"end"}',
      result("r1", { state: "fine" }), result("r1", { transaction: "x" }), result("r1", { rows: [["1", "2"]] }), result("r1", { rows: [[1]] }), result("r1", { rows: [[{ html: "x" }]] }),
      result("r1", { cut: [[0]] }), result("r1", { durationMs: -1 }), result("r1", { notices: [1] }), result("r1", { failure: { message: 1 } }), result("r1", { truncated: "no" })]) {
      expect(readMessage(bad), String(bad)).toBeNull();
    }
  });

  it("attaches to this origin's workbench only", () => {
    const here = { protocol: "https:", host: "bastion.example", origin: "https://bastion.example" };
    expect(workbenchUrl("/sessions/s1/workbench", here)).toBe("wss://bastion.example/sessions/s1/workbench");
    for (const bad of ["https://evil.example/sessions/s1/workbench", "//evil.example/sessions/s1/workbench", "/sessions/s1/screen", "/sessions/s1/workbench?x=1", "/sessions/s1/workbench#x", "/sessions/../s1/x/workbench"]) {
      expect(workbenchUrl(bad, here), bad).toBeNull();
    }
  });

  it("holds the attach and its ticket to that session", () => {
    const answer = { attach: "/sessions/s1/workbench", attachId: "a".repeat(32), channel: "workbench", expiresAt: "2026-12-26T10:00:20Z", protocol: "postgresql" };
    const attach = readAttach(answer, "s1")!;
    expect(attach.attachId).toBe(answer.attachId);
    for (const bad of [{ ...answer, attach: "/sessions/s2/workbench" }, { ...answer, channel: "terminal" }, { ...answer, attachId: "a" }, { ...answer, more: 1 }]) expect(readAttach(bad, "s1")).toBeNull();
    const now = Date.parse("2026-12-26T10:00:00Z");
    const issued = { attachId: answer.attachId, channel: "workbench", expiresAt: answer.expiresAt, protocol: "postgresql", ticket: "t".repeat(43) };
    expect(readAttachTicket(issued, attach, now)).toBe(issued.ticket);
    for (const bad of [{ ...issued, attachId: "b".repeat(32) }, { ...issued, protocol: "mysql" }, { ...issued, channel: "sftp" }, { ...issued, ticket: "short" }, { ...issued, expiresAt: "2026-12-26T09:59:59Z" }, { ...issued, expiresAt: "2026-12-26T10:00:31Z" }]) {
      expect(readAttachTicket(bad, attach, now)).toBeNull();
    }
  });
});

function opened() {
  const sent: Record<string, unknown>[] = [];
  const socket: WorkbenchSocket = { send: (d) => { sent.push(JSON.parse(String(d))); }, close: vi.fn(), onopen: null, onmessage: null, onclose: null, onerror: null };
  const open = vi.fn((_url: string, _protocol: string) => socket);
  const connect = vi.fn(async () => ({ attach: "/sessions/s1/workbench", ticket: "the-ticket" }));
  const connection = new WorkbenchConnection(connect, open);
  const say = (data: string) => socket.onmessage!.call(socket as WebSocket, { data } as MessageEvent);
  const start = async () => {
    await vi.waitFor(() => expect(open).toHaveBeenCalledOnce());
    socket.onopen!.call(socket as WebSocket, new Event("open"));
    say(ready);
  };
  return { connection, connect, open, socket, sent, say, start };
}

describe("a connection of the workbench", () => {
  it("says the ticket first, never in the address, and one statement at a time", async () => {
    const c = opened();
    const early = c.connection.explore("schemas");
    await c.start();
    expect(c.open.mock.calls[0]).toEqual([expect.not.stringContaining("the-ticket"), "openbastion.workbench.v1"]);
    expect(c.sent).toEqual([{ type: "attach", ticket: "the-ticket" }, { type: "explore", id: "r1", what: "schemas" }]);
    const asked = c.connection.query("SELECT 1", 300);
    await expect(c.connection.query("SELECT 2")).rejects.toThrow();
    expect(c.sent).toHaveLength(2);
    c.connection.cancel(); // it has not left: nothing to cancel at the proxy
    expect(c.sent).toHaveLength(2);
    c.say(result("r1"));
    await early;
    expect(c.sent[2]).toEqual({ type: "query", id: "r2", text: "SELECT 1", timeoutSeconds: 300 });
    c.connection.cancel();
    c.connection.cancel();
    expect(c.sent.slice(3)).toEqual([{ type: "cancel", id: "r2" }]);
    c.say(result("r2", { state: "cancelled", transaction: "failed" }));
    expect((await asked).state).toBe("cancelled");
    expect(c.connection.snapshot()).toMatchObject({ running: null, transaction: "failed" });
  });

  it("never reconnects and never sends a statement again", async () => {
    const c = opened();
    await c.start();
    const asked = c.connection.query("INSERT INTO t VALUES (1)");
    const waiting = c.connection.explore("schemas");
    c.socket.onclose!.call(c.socket as WebSocket, new CloseEvent("close"));
    await expect(asked).rejects.toBeInstanceOf(Ended);
    await expect(waiting).rejects.toBeInstanceOf(Ended);
    await expect(c.connection.query("SELECT 1")).rejects.toBeInstanceOf(Ended);
    expect(c.connection.snapshot()).toMatchObject({ phase: "ended", end: "connection_lost", running: null });
    expect(c.connect).toHaveBeenCalledOnce();
    expect(c.open).toHaveBeenCalledOnce();
    expect(c.sent.filter((m) => m.type === "query")).toHaveLength(1);
  });

  it("closes on a message it cannot read, or an answer it did not ask for", async () => {
    for (const message of ["{}", result("r9"), ready]) {
      const c = opened();
      await c.start();
      c.say(message);
      expect(c.connection.snapshot()).toMatchObject({ phase: "ended", end: "unreadable" });
      expect(c.socket.close).toHaveBeenCalled();
    }
  });

  it("says when the proxy undid a transaction, and opens nothing once closed", async () => {
    const c = opened();
    await c.start();
    c.say(result("", { state: "ok", transaction: "idle" }));
    expect(c.connection.snapshot().undone).toBe(true);
    const late = opened();
    late.connection.dispose();
    await new Promise((resolve) => setTimeout(resolve, 0));
    expect(late.connect).toHaveBeenCalledOnce();
    expect(late.open).not.toHaveBeenCalled();
  });

  it("measures a statement in bytes", () => {
    expect(tooLong("é".repeat(131_072))).toBe(false);
    expect(tooLong("é".repeat(131_072) + "a")).toBe(true);
  });
});

describe("the statements the workbench writes", () => {
  const pg = dialectOf("postgresql");
  it("quotes names and values, whatever they hold", () => {
    const relation = { schema: "public", name: 'a"; DROP TABLE b; --' };
    expect(selectRows(pg, relation)).toBe('SELECT * FROM "public"."a""; DROP TABLE b; --" LIMIT 100');
    expect(updateCell(pg, { schema: "s", name: "t" }, { name: "c", type: "text", value: "O'Neil\\'; --" }, [{ name: "id", type: "integer", value: "1" }, { name: "k", type: "text", value: "x'" }])).toBe(`UPDATE "s"."t" SET "c" = E'O''Neil\\\\''; --' WHERE "id" = '1' AND "k" = 'x'''`);
    expect(updateCell(pg, { schema: "s", name: "t" }, { name: "c", type: "text", value: null }, [{ name: "id", type: "integer", value: "1" }])).toBe(`UPDATE "s"."t" SET "c" = NULL WHERE "id" = '1'`);
  });

  it("writes MySQL its own way, whatever the target is set to", () => {
    const my = dialectOf("mysql");
    expect(selectRows(my, { schema: "db", name: "a`; DROP TABLE b; --" })).toBe("SELECT * FROM `db`.`a``; DROP TABLE b; --` LIMIT 100");
    const update = (value: string | null, type: string, key = { name: "id", type: "int", value: "1" }) => updateCell(my, { schema: "s", name: "t" }, { name: "c", type, value }, [key]);
    expect(update("O'Neil", "varchar")).toBe("UPDATE `s`.`t` SET `c` = 'O''Neil' WHERE `id` = '1'");
    expect(update("é\\'; --", "varchar")).toBe("UPDATE `s`.`t` SET `c` = CONVERT(0xc3a95c273b202d2d USING utf8mb4) WHERE `id` = '1'");
    expect(update(null, "blob", { name: "id", type: "binary", value: "0x00ff" })).toBe("UPDATE `s`.`t` SET `c` = NULL WHERE `id` = 0x00ff");
    expect(update("0x01; DROP TABLE t", "blob")).toBe("UPDATE `s`.`t` SET `c` = '0x01; DROP TABLE t' WHERE `id` = '1'");
    expect(update("0x01", "varchar")).toBe("UPDATE `s`.`t` SET `c` = '0x01' WHERE `id` = '1'");
    expect(primaryKey(["UNIQUE (`x`)", "PRIMARY KEY (`id`, `Le ``nom``, x`)"])).toEqual(["id", "Le `nom`, x"]);
    expect(isDrastic("UPDATE `where` SET a = 1")).toBe(true);
  });

  it("reads a primary key as the catalogue writes it", () => {
    expect(primaryKey(["CHECK (x)", 'PRIMARY KEY (id, "Le ""nom"", x")'])).toEqual(["id", 'Le "nom", x']);
    expect(primaryKey(["PRIMARY KEY (id) INCLUDE (n)"])).toEqual(["id"]);
    expect(primaryKey([null, "UNIQUE (id)"])).toEqual([]);
  });

  it("asks before what removes an object or writes every row", () => {
    for (const s of ["DROP TABLE t", " truncate t", "ALTER TABLE t DROP c", "DELETE FROM t", "UPDATE t SET a = 1 -- where", "UPDATE t SET a = 'where'", "WITH x AS (SELECT 1) DELETE FROM t"]) expect(isDrastic(s), s).toBe(true);
    for (const s of ["SELECT 1", "DELETE FROM t WHERE id = 1", "UPDATE t SET a = 1 WHERE id = 1", "SELECT * FROM t FOR UPDATE", "INSERT INTO t VALUES ('drop')", "SELECT 'delete from t'"]) expect(isDrastic(s), s).toBe(false);
  });

  it("takes the statement at the cursor, not a semicolon inside a string", () => {
    const doc = "SELECT 'a;b';\nSELECT 2;\n";
    const at = (anchor: number, head = anchor) => statementAt(EditorState.create({ doc, selection: { anchor, head }, extensions: [sql({ dialect: pg.editor })] }), pg);
    expect(at(3)).toBe("SELECT 'a;b';");
    expect(at(16)).toBe("SELECT 2;");
    expect(at(doc.length)).toBe("SELECT 2;");
    expect(at(0, 6)).toBe("SELECT");
  });

  it("finds the place the database names, in characters", () => {
    expect(lineAndColumn("SELECT '😀',\n  x", 15)).toEqual([2, 3]);
  });
});
