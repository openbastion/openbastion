import { describe, expect, it } from "vitest";
import { Api } from "./api";

describe("browser terminal API transport", () => {
  it("sends both attach preparation requests with the Bearer and same-origin cookie", async () => {
    const calls: Array<{ method: string; path: string; credentials?: RequestCredentials; headers?: HeadersInit; body?: string }> = [];
    const api = new Api(async (path, init) => {
      calls.push({ method: init?.method ?? "GET", path, credentials: init?.credentials, headers: init?.headers, body: init?.body as string | undefined });
      return new Response(JSON.stringify({ accepted: true }), { status: 200, headers: { "Content-Type": "application/json" } });
    });
    api.setToken("bearer-kept-in-memory");
    await api.connectTerminal("session/one");
    await api.createTerminalAttachTicket("session/one", "a".repeat(32));

    expect(calls.map(({ method, path, credentials }) => ({ method, path, credentials }))).toEqual([
      { method: "POST", path: "/sessions/session%2Fone/connect", credentials: "same-origin" },
      { method: "POST", path: "/sessions/session%2Fone/attach-ticket", credentials: "same-origin" },
    ]);
    expect(JSON.parse(calls[0].body!)).toEqual({ transport: "web_terminal" });
    expect(JSON.parse(calls[1].body!)).toEqual({ attachId: "a".repeat(32) });
    for (const call of calls) {
      expect(new Headers(call.headers).get("Authorization")).toBe("Bearer bearer-kept-in-memory");
      expect(call.path).not.toContain("?");
    }
  });
});


describe("browser SFTP API transport", () => {
  it("keeps the Bearer in memory and sends both attach requests with same-origin cookies", async () => {
    const calls: Array<{ method: string; path: string; credentials?: RequestCredentials; headers?: HeadersInit; body?: string }> = [];
    const api = new Api(async (path, init) => {
      calls.push({ method: init?.method ?? "GET", path, credentials: init?.credentials, headers: init?.headers, body: init?.body as string | undefined });
      return new Response(JSON.stringify({ accepted: true }), { status: 200, headers: { "Content-Type": "application/json" } });
    });
    api.setToken("bearer-kept-in-memory");
    await api.connectSFTP("session/one");
    await api.createSFTPAttachTicket("session/one", "b".repeat(32));
    expect(calls.map(({ method, path, credentials }) => ({ method, path, credentials }))).toEqual([
      { method: "POST", path: "/sessions/session%2Fone/connect", credentials: "same-origin" },
      { method: "POST", path: "/sessions/session%2Fone/sftp/attach-ticket", credentials: "same-origin" },
    ]);
    expect(JSON.parse(calls[0].body!)).toEqual({ transport: "web_sftp" });
    expect(JSON.parse(calls[1].body!)).toEqual({ attachId: "b".repeat(32) });
    for (const call of calls) {
      expect(new Headers(call.headers).get("Authorization")).toBe("Bearer bearer-kept-in-memory");
      expect(call.path).not.toContain("?");
    }
  });
});
