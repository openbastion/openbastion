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

describe("personal snippets API", () => {
  it("uses the Gateway with the in-memory Bearer and no browser credentials", async () => {
    const calls: Array<{ method: string; path: string; credentials?: RequestCredentials; headers?: HeadersInit; body?: string }> = [];
    const item = { id: "snp_" + "a".repeat(32), title: "Deploy", text: "kubectl get pods", createdAt: "2026-12-15T12:00:00Z", updatedAt: "2026-12-15T12:00:00Z" };
    const api = new Api(async (path, init) => {
      calls.push({ method: init?.method ?? "GET", path, credentials: init?.credentials, headers: init?.headers, body: init?.body as string | undefined });
      return new Response(init?.method === "DELETE" ? null : JSON.stringify(path === "/snippets" && (init?.method ?? "GET") === "GET" ? { snippets: [item] } : item), { status: init?.method === "DELETE" ? 204 : 200 });
    });
    api.setToken("bearer-kept-in-memory");
    const listed = await api.listSnippets();
    expect(listed.snippets).toEqual([item]);
    await api.createSnippet({ title: "Deploy", text: "kubectl get pods" });
    await api.updateSnippet(item.id, { title: "Deploy", text: "kubectl get pods" });
    await api.deleteSnippet(item.id);

    expect(calls.map(({ method, path, credentials }) => ({ method, path, credentials }))).toEqual([
      { method: "GET", path: "/snippets", credentials: "omit" },
      { method: "POST", path: "/snippets", credentials: "omit" },
      { method: "PUT", path: "/snippets/" + item.id, credentials: "omit" },
      { method: "DELETE", path: "/snippets/" + item.id, credentials: "omit" },
    ]);
    expect(JSON.parse(calls[1].body!)).toEqual({ title: "Deploy", text: "kubectl get pods" });
    expect(JSON.parse(calls[2].body!)).toEqual({ title: "Deploy", text: "kubectl get pods" });
    for (const call of calls) {
      expect(new Headers(call.headers).get("Authorization")).toBe("Bearer bearer-kept-in-memory");
      expect(call.path).not.toContain("?");
    }
  });
});
