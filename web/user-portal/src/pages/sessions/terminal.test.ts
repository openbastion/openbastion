import { describe, expect, it, vi } from "vitest";
import { MAX_FRAME_BYTES, PASTE_PREVIEW_CHARS, pasteNeedsConfirmation, pastePreview, safeProgramStatusText, safeTerminalLink, terminalAttachSocket, terminalInputFrames, terminalWebSocketURL, validSnippet, validSnippetList, validSnippetListResponse, validTerminalAttach, validTerminalAttachAck, validTerminalAttachTicket } from "./terminal";

const id = "a".repeat(32);
const future = new Date(Date.now() + 10_000).toISOString();

describe("ADR-0201 terminal transport contract", () => {
  it("accepts only the same-origin path for this SSH session", () => {
    expect(validTerminalAttach({ protocol: "ssh", channel: "terminal", attach: `/sessions/s-1/terminal`, attachId: id, expiresAt: future }, "s-1")).not.toBeNull();
    // The Gateway names the channel since the SFTP increment: an answer without it, or for the other channel, is not a terminal's.
    expect(validTerminalAttach({ protocol: "ssh", attach: `/sessions/s-1/terminal`, attachId: id, expiresAt: future }, "s-1")).toBeNull();
    expect(validTerminalAttach({ protocol: "ssh", channel: "sftp", attach: `/sessions/s-1/terminal`, attachId: id, expiresAt: future }, "s-1")).toBeNull();
    expect(validTerminalAttach({ protocol: "ssh", channel: "terminal", attach: "https://evil.example/sessions/s-1/terminal", attachId: id, expiresAt: future }, "s-1")).toBeNull();
    expect(validTerminalAttach({ protocol: "ssh", channel: "terminal", attach: `//evil.example/sessions/s-1/terminal`, attachId: id, expiresAt: future }, "s-1")).toBeNull();
    expect(validTerminalAttach({ protocol: "ssh", channel: "terminal", attach: "/sessions/s-2/terminal", attachId: id, expiresAt: future }, "s-1")).toBeNull();
    expect(validTerminalAttach({ protocol: "ssh", channel: "terminal", attach: `/sessions/s-1/terminal?ticket=secret`, attachId: id, expiresAt: future }, "s-1")).toBeNull();
  });

  it("binds a short-lived attach ticket to the exact terminal attachId", () => {
    const ticket = "T".repeat(43);
    expect(validTerminalAttachTicket({ ticket, attachId: id, protocol: "ssh", channel: "terminal", expiresAt: future }, id)).not.toBeNull();
    expect(validTerminalAttachTicket({ ticket, attachId: "b".repeat(32), protocol: "ssh", channel: "terminal", expiresAt: future }, id)).toBeNull();
    expect(validTerminalAttachTicket({ ticket, attachId: id, protocol: "ssh", channel: "screen", expiresAt: future }, id)).toBeNull();
    expect(validTerminalAttachTicket({ ticket, attachId: id, protocol: "ssh", channel: "terminal", expiresAt: new Date(Date.now() + 60_000).toISOString() }, id)).toBeNull();
    expect(validTerminalAttachTicket({ ticket, attachId: id, protocol: "ssh", channel: "terminal", expiresAt: future, proxyTicket: "unexpected" }, id)).toBeNull();
  });

  it("requires the matching positive acknowledgement before attach activation", () => {
    expect(validTerminalAttachAck(JSON.stringify({ type: "attached", protocol: "ssh", channel: "terminal", attachId: id }), id)).toBe(true);
    expect(validTerminalAttachAck(JSON.stringify({ type: "attached", protocol: "ssh", channel: "terminal", attachId: "b".repeat(32) }), id)).toBe(false);
    expect(validTerminalAttachAck("not-json", id)).toBe(false);
    expect(validTerminalAttachAck(JSON.stringify({ type: "attached", protocol: "ssh", channel: "terminal", attachId: id, ticket: "unexpected" }), id)).toBe(false);
  });

  it("creates a same-origin WebSocket URL and rejects query-string credentials", () => {
    expect(terminalWebSocketURL("/sessions/s-1/terminal")).toMatch(/^ws:\/\//);
    expect(terminalWebSocketURL("https://evil.example/terminal")).toBeNull();
    expect(terminalWebSocketURL("/sessions/s-1/terminal?ticket=secret")).toBeNull();
  });

  it("adapts xterm string input to binary UTF-8 frames", () => {
    const send = vi.fn();
    const socket = { binaryType: "blob", readyState: WebSocket.OPEN, send, addEventListener: vi.fn(), removeEventListener: vi.fn() } as unknown as WebSocket;
    terminalAttachSocket(socket).send("whoami\r");
    expect(send).toHaveBeenCalledOnce();
    const sent = send.mock.calls[0][0] as Uint8Array;
    expect(Array.from(sent)).toEqual(Array.from(new TextEncoder().encode("whoami\r")));
  });

  it("closes the socket if the server sends text after the attach acknowledgement", () => {
    const close = vi.fn();
    let wrapped: EventListener | undefined;
    const socket = {
      binaryType: "arraybuffer", readyState: 1, send: vi.fn(), close,
      addEventListener: vi.fn((_type: string, listener: EventListener) => { wrapped = listener; }),
      removeEventListener: vi.fn(),
    } as unknown as WebSocket;
    const listener = vi.fn();
    terminalAttachSocket(socket).addEventListener("message", listener);
    wrapped?.({ data: "unframed terminal output" } as MessageEvent);
    expect(close).toHaveBeenCalledWith(1002, "unexpected non-binary frame");
    expect(listener).not.toHaveBeenCalled();
  });

  it("passes binary PTY output through to xterm", () => {
    let wrapped: EventListener | undefined;
    const socket = {
      binaryType: "arraybuffer", readyState: 1, send: vi.fn(), close: vi.fn(),
      addEventListener: vi.fn((_type: string, listener: EventListener) => { wrapped = listener; }),
      removeEventListener: vi.fn(),
    } as unknown as WebSocket;
    const listener = vi.fn();
    terminalAttachSocket(socket).addEventListener("message", listener);
    const output = new Uint8Array([0x6f, 0x6b]).buffer;
    wrapped?.({ data: output } as MessageEvent);
    expect(listener).toHaveBeenCalledOnce();
    expect(socket.close).not.toHaveBeenCalled();
  });

  it("removes invisible formatting and control characters from program status", () => {
    expect(safeProgramStatusText("deploy\u202E.exe\u0007\u2066\uFE0F ok")).toBe("deploy.exe ok");
  });

  it("allows only HTTPS links without embedded credentials", () => {
    expect(safeTerminalLink("https://docs.example/path")).toBe("https://docs.example/path");
    expect(safeTerminalLink("javascript:alert(1)")).toBeNull();
    expect(safeTerminalLink("https://user:pass@example.com")).toBeNull();
  });
});

describe("personal snippet response validation", () => {
  const valid = {
    id: "snp_" + "a".repeat(32),
    title: "Deploy",
    text: "kubectl get pods",
    createdAt: "2026-12-15T12:00:00Z",
    updatedAt: "2026-12-15T12:00:00Z",
  };

  it("accepts a bounded, single-line snippet and list", () => {
    expect(validSnippet(valid)).toEqual(valid);
    expect(validSnippetList([valid])).toEqual([valid]);
    expect(validSnippetListResponse({ snippets: [valid] })).toEqual([valid]);
    expect(validSnippetList([])).toEqual([]);
  });

  it("rejects malformed, multiline, oversized and duplicate records", () => {
    expect(validSnippet({ ...valid, id: "not-an-id" })).toBeNull();
    expect(validSnippet({ ...valid, text: "echo one\necho two" })).toBeNull();
    expect(validSnippet({ ...valid, text: "x".repeat(4097) })).toBeNull();
    expect(validSnippetList([valid, valid])).toBeNull();
    expect(validSnippetList(new Array(51).fill(valid))).toBeNull();
    expect(validSnippetListResponse({ snippets: [valid], ownerId: "attacker" })).toBeNull();
    expect(validSnippetListResponse([valid])).toBeNull();
  });
});

describe("ADR-0201 terminal input", () => {
  it("cuts a long input into frames the Gateway accepts: bounded, and UTF-8 each on its own", () => {
    const value = "a" + "é😀".repeat(40_000);
    const frames = terminalInputFrames(value);
    expect(frames.length).toBeGreaterThan(1);
    for (const frame of frames) {
      expect(frame.byteLength).toBeLessThanOrEqual(MAX_FRAME_BYTES);
      expect(() => new TextDecoder("utf-8", { fatal: true }).decode(frame)).not.toThrow();
    }
    expect(frames.map((frame) => new TextDecoder().decode(frame)).join("")).toBe(value);
    expect(terminalInputFrames("x".repeat(MAX_FRAME_BYTES))).toHaveLength(1);
    expect(terminalInputFrames("")).toHaveLength(0);
  });

  it("asks before pasting a line break or a control character, never for one plain line", () => {
    for (const value of ["a\nb", "a\r", "\u000f", "\u0003", "\u001b[A", "\u007f", "\u009b"]) expect(pasteNeedsConfirmation(value), JSON.stringify(value)).toBe(true);
    for (const value of ["", "ls -la", "a\tb", "é 日本 😀"]) expect(pasteNeedsConfirmation(value), JSON.stringify(value)).toBe(false);
  });

  it("shows a paste with nothing invisible in it", () => {
    expect(pastePreview("ls\r\nrm\u001b[A\u202ex\n")).toEqual({ text: "ls\nrm\u241b[A<U+202E>x\n", lines: 2, cut: false });
    expect(pastePreview("a".repeat(PASTE_PREVIEW_CHARS + 1))).toEqual({ text: "a".repeat(PASTE_PREVIEW_CHARS), lines: 1, cut: true });
  });
});
