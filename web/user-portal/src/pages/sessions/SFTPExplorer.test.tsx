import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { act, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { Api } from "../../shared/api";

const mocks = vi.hoisted(() => ({
  init: vi.fn(async () => undefined),
  list: vi.fn(async () => [{ name: "private.txt", path: "private.txt", kind: "file" as const, size: 14 }]),
  upload: vi.fn(async () => undefined),
  download: vi.fn(async () => new Uint8Array([115, 101, 99, 114, 101, 116])),
  close: vi.fn(async () => undefined),
  downloadAttachment: vi.fn(),
  onWaiting: (_waiting: boolean) => undefined as void,
}));

vi.mock("./sftp", async (importOriginal) => {
  const actual = await importOriginal<typeof import("./sftp")>();
  return {
    ...actual,
    SFTPClient: class {
      init = mocks.init;
      list = mocks.list;
      upload = mocks.upload;
      download = mocks.download;
      close = mocks.close;
      constructor(_socket: WebSocket, onWaiting: (waiting: boolean) => void) { mocks.onWaiting = onWaiting; }
    },
    downloadAttachment: mocks.downloadAttachment,
  };
});

class FakeWebSocket extends EventTarget {
  static OPEN = 1;
  static CLOSED = 3;
  readyState = 0;
  binaryType: BinaryType = "arraybuffer";
  protocol = "openbastion.sftp.v1";
  constructor(_url: string, _protocol: string) {
    super();
    queueMicrotask(() => { this.readyState = FakeWebSocket.OPEN; this.dispatchEvent(new Event("open")); });
  }
  send(data: string | ArrayBufferLike | Blob | ArrayBufferView) {
    if (typeof data === "string") {
      const message = JSON.parse(data) as { type?: string };
      if (message.type === "attach") queueMicrotask(() => this.dispatchEvent(new MessageEvent("message", { data: JSON.stringify({ type: "attached", protocol: "ssh", channel: "sftp", attachId: "a".repeat(32) }) })));
    }
  }
  close() { this.readyState = FakeWebSocket.CLOSED; this.dispatchEvent(new Event("close")); }
}

function apiFor(policy: { uploadEnabled: boolean; downloadEnabled: boolean }): Api {
  return new Api(async (path) => {
    if (path === "/sessions/s-1/connect") return new Response(JSON.stringify({ protocol: "ssh", channel: "sftp", attach: "/sessions/s-1/sftp", attachId: "a".repeat(32), expiresAt: new Date(Date.now() + 60_000).toISOString(), browserSftpPolicy: policy }), { status: 200 });
    if (path === "/sessions/s-1/sftp/attach-ticket") return new Response(JSON.stringify({ ticket: "T".repeat(43), attachId: "a".repeat(32), protocol: "ssh", channel: "sftp", expiresAt: new Date(Date.now() + 10_000).toISOString() }), { status: 200 });
    return new Response("not found", { status: 404 });
  });
}

const SFTPExplorer = (await import("./SFTPExplorer")).SFTPExplorer;

describe("ADR-0202 SFTP explorer UI", () => {
  beforeEach(() => {
    vi.stubGlobal("WebSocket", FakeWebSocket);
    mocks.init.mockClear(); mocks.list.mockClear(); mocks.upload.mockClear(); mocks.download.mockClear(); mocks.close.mockClear(); mocks.downloadAttachment.mockClear();
  });
  afterEach(() => vi.unstubAllGlobals());

  it("shows only the upload control granted by the account and never previews file contents", async () => {
    const view = render(<SFTPExplorer api={apiFor({ uploadEnabled: true, downloadEnabled: false })} sessionId="s-1" onClose={vi.fn()} />);
    await screen.findByText("private.txt");
    expect(screen.getByRole("button", { name: "Envoyer un fichier" })).toBeTruthy();
    expect(screen.queryByRole("button", { name: "Télécharger" })).toBeNull();
    expect(view.container.querySelector("img, iframe, object, embed")).toBeNull();
    expect(screen.queryByText("secret")).toBeNull();
    const file = new File(["hello"], "hello.txt", { type: "text/plain" });
    fireEvent.change(view.container.querySelector('input[type="file"]')!, { target: { files: [file] } });
    await waitFor(() => expect(mocks.upload).toHaveBeenCalledWith("hello.txt", file));
    view.unmount();
  });

  it("shows only the download control granted by the account and returns a file attachment", async () => {
    const view = render(<SFTPExplorer api={apiFor({ uploadEnabled: false, downloadEnabled: true })} sessionId="s-1" onClose={vi.fn()} />);
    await screen.findByText("private.txt");
    expect(screen.queryByRole("button", { name: "Envoyer un fichier" })).toBeNull();
    fireEvent.click(screen.getByRole("button", { name: "Télécharger" }));
    await waitFor(() => expect(mocks.download).toHaveBeenCalledWith("private.txt", 14));
    await waitFor(() => expect(mocks.downloadAttachment).toHaveBeenCalledWith("private.txt", new Uint8Array([115, 101, 99, 114, 101, 116])));
    view.unmount();
  });

  it("says that an answer is awaited, and what closing does", async () => {
    const view = render(<SFTPExplorer api={apiFor({ uploadEnabled: true, downloadEnabled: true })} sessionId="s-1" onClose={vi.fn()} />);
    await screen.findByText("private.txt");
    expect(screen.queryByText(/En attente de réponse/)).toBeNull();
    act(() => mocks.onWaiting(true));
    expect(screen.getByText(/En attente de réponse/).closest('[role="status"]')?.textContent).toContain("Fermer l’explorateur abandonne un envoi qui n’a pas commencé.");
    act(() => mocks.onWaiting(false));
    expect(screen.queryByText(/En attente de réponse/)).toBeNull();
    view.unmount();
  });

  it("says that a file was sent once the directory is read again", async () => {
    mocks.upload.mockResolvedValue(undefined);
    const view = render(<SFTPExplorer api={apiFor({ uploadEnabled: true, downloadEnabled: true })} sessionId="s-1" onClose={vi.fn()} />);
    await screen.findByText("private.txt");
    fireEvent.change(screen.getByLabelText("Envoyer un fichier"), { target: { files: [new File(["x"], "sent.txt")] } });
    await screen.findByText("Envoi terminé.");
    expect(mocks.upload).toHaveBeenCalledWith("sent.txt", expect.anything());
    view.unmount();
  });
});
