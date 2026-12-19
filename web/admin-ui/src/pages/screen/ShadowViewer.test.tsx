import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { act, fireEvent, render } from "@testing-library/react";
import { ShadowViewer } from "./ShadowViewer";

const mocks = vi.hoisted(() => ({ attachUrl: vi.fn(), decode: vi.fn() }));
vi.mock("@openbastion/screen", () => ({ attachUrl: mocks.attachUrl, decodeScreenMessage: mocks.decode }));

class FakeWebSocket {
  static current: FakeWebSocket;
  binaryType = "";
  onopen: ((event: Event) => void) | null = null;
  onmessage: ((event: MessageEvent) => void) | null = null;
  onclose: ((event: CloseEvent) => void) | null = null;
  onerror: ((event: Event) => void) | null = null;
  send = vi.fn();
  close = vi.fn();
  constructor(public readonly url: string, public readonly protocol: string) { FakeWebSocket.current = this; }
}

beforeEach(() => {
  mocks.attachUrl.mockReturnValue("ws://localhost/sessions/sess_shadow/shadow");
  mocks.decode.mockReturnValue({ type: "hello", protocol: "rdp", sessionId: "sess_shadow", pointerDrawn: true, resizable: false, clipboardToTarget: false, clipboardFromTarget: false, expiresAt: new Date(), });
  vi.stubGlobal("WebSocket", FakeWebSocket);
});
afterEach(() => vi.unstubAllGlobals());

describe("Admin UI — ShadowViewer", () => {
  it("sends only the one-use application ticket and never installs input handlers", () => {
    const { container } = render(<ShadowViewer sessionId="sess_shadow" protocol="rdp" attach="/sessions/sess_shadow/shadow" ticket={"t".repeat(48)} onStop={vi.fn()} />);
    const socket = FakeWebSocket.current;
    expect(socket.protocol).toBe("openbastion.shadow.v1");
    act(() => socket.onopen?.(new Event("open")));
    expect(socket.send).toHaveBeenCalledTimes(1);
    expect(socket.send).toHaveBeenCalledWith(JSON.stringify({ ticket: "t".repeat(48) }));
    act(() => socket.onmessage?.({ data: new ArrayBuffer(32) } as MessageEvent));
    const canvas = container.querySelector("canvas");
    expect(canvas).toBeTruthy();
    fireEvent.keyDown(canvas!, { key: "a" });
    fireEvent.pointerDown(canvas!, { button: 0 });
    fireEvent.wheel(canvas!, { deltaY: 10 });
    expect(socket.send).toHaveBeenCalledTimes(1);
  });

  it("closes if the proxy advertises a clipboard capability", async () => {
    mocks.decode.mockReturnValueOnce({ type: "hello", protocol: "rdp", sessionId: "sess_shadow", pointerDrawn: true, resizable: false, clipboardToTarget: true, clipboardFromTarget: false, expiresAt: new Date() });
    render(<ShadowViewer sessionId="sess_shadow" protocol="rdp" attach="/sessions/sess_shadow/shadow" ticket={"t".repeat(48)} onStop={vi.fn()} />);
    const socket = FakeWebSocket.current;
    act(() => socket.onopen?.(new Event("open")));
    await act(async () => {
      socket.onmessage?.({ data: new ArrayBuffer(32) } as MessageEvent);
      await Promise.resolve();
    });
    expect(socket.close).toHaveBeenCalledWith(1008, "shadow protocol violation");
  });
});
