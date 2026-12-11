import { KeyboardEvent, MouseEvent, PointerEvent, ReactNode, WheelEvent, useCallback, useEffect, useId, useRef, useState } from "react";
import { MAX_CLIPBOARD_TEXT_LENGTH, SUBPROTOCOL, clampResize, decodeScreenMessage, encodeClipboard, encodeKey, encodePointer, encodePointerRelative, encodeReleaseAll, encodeResize, encodeScancode } from "./protocol";
import { keysymOf, rfbButtons, scancodeOf } from "./keys";
import { Alert as InlineNotice, Button, Label, Textarea, formActionsClass, hintClass } from "@openbastion/ui";

// What the screen says, given by the application (ADR-0162 §2): each keeps its words and language.
export interface ScreenText {
  close: string;
  ctrlAltDel: string;
  relativePointerEnter: string;
  relativePointerExit: string;
  reconnect: string;
  connecting: string;
  waitingFirstFrame: string;
  live: string;
  liveUntil: (until: Date) => string;
  liveHint: string;
  keyboardEscapeHint: string;
  screenReaderHint: string;
  // An attach or a stream the page cannot read, and a socket closed without an END.
  unreadable: string;
  closedWithoutEnd: string;
  // What an END code (ADR-0071 §12) means for the person at the screen.
  end: (code: string) => string;
  roleDescription: string;
  canvasAria: string;
  clipboard: {
    aria: string;
    hint: string;
    pasteToTarget: string;
    copyFromTarget: string;
    pasteLabel: string;
    counter: (count: number, max: number) => string;
    send: string;
    cancel: string;
    noRead: string;
    invalid: (max: number) => string;
    sent: string;
    copied: string;
    writeRefused: string;
    historyAria: string;
    pastedToTarget: string;
    copiedFromTarget: string;
  };
}

// The proxy's key for a person's secret paste (ADR-0133), as the HELLO gives it: an application
// that offers that paste renders it; the screen itself knows nothing of it.
export interface PasteOffer { sessionId: string; protocol: "rdp" | "vnc"; key: Uint8Array; send: (message: Uint8Array<ArrayBuffer>) => void }

export type ScreenSocket = Pick<WebSocket, "send" | "close" | "readyState" | "binaryType" | "onopen" | "onmessage" | "onclose" | "onerror">;

export interface ScreenDeps {
  // new WebSocket: the Gateway authenticates this upgrade by the one-use HttpOnly cookie that
  // POST /connect has just set, never by anything this page holds or a URL carries (ADR-0071 §7).
  open: (url: string, protocol: string) => ScreenSocket;
  // Decodes without an <img>: the page's policy allows no blob: image, and needs none.
  decode: (png: Uint8Array<ArrayBuffer>) => Promise<ImageBitmap>;
  draw: (canvas: HTMLCanvasElement, image: ImageBitmap, width: number, height: number) => void;
  // Puts a rectangle of a partial frame in place: its pixels replace those under it, without
  // blending (ADR-0092 §6).
  patch: (canvas: HTMLCanvasElement, image: ImageBitmap, x: number, y: number) => void;
  // The room the page has for the screen, in CSS pixels (ADR-0095): what a resizable session is
  // asked to be. Without it, the browser's own measure.
  measure?: (area: HTMLElement) => { width: number; height: number };
  // The operator's clipboard (ADR-0096 §6): read only when they ask to paste, written only when they
  // ask to copy. Without them, the browser's.
  readClipboard?: () => Promise<string>;
  writeClipboard?: (text: string) => Promise<void>;
}

// A text that crossed the clipboard, as the proxy showed it once recorded.
interface ClipboardEntry {
  sequence: bigint;
  direction: "to-target" | "from-target";
  text: string;
}

// The transfers the panel lists, the latest first.
const CLIPBOARD_HISTORY = 5;

// What stands with the canvas once the page is scrolled to it (the buttons and a line of status):
// left out of the window's height.
const SCREEN_CHROME = 112;
// A resize is sent once the window has stopped moving for this long; the proxy paces them too.
export const RESIZE_DEBOUNCE_MS = 500;

// The room for the screen: the width of its area, and the window's height less what stands with it.
// Not the height below the area's place in the page: the screen sits below the session's form, and
// the operator scrolls to it (CI of pull request 157: 480 pixels high, the bounds' least, for a 1000-pixel
// window).
function measureArea(area: HTMLElement): { width: number; height: number } {
  return { width: area.clientWidth, height: window.innerHeight - SCREEN_CHROME };
}

const browserDeps: ScreenDeps = {
  open: (url, protocol) => new WebSocket(url, protocol),
  decode: (png) => createImageBitmap(new Blob([png], { type: "image/png" })),
  draw: (canvas, image, width, height) => {
    if (canvas.width !== width) canvas.width = width;
    if (canvas.height !== height) canvas.height = height;
    canvas.getContext("2d")?.drawImage(image, 0, 0);
  },
  patch: (canvas, image, x, y) => {
    const context = canvas.getContext("2d");
    context?.clearRect(x, y, image.width, image.height);
    context?.drawImage(image, x, y);
  },
};

// A path on this very origin, or nothing: the page opens no socket anywhere else.
export function attachUrl(attach: string, location: { protocol: string; host: string; origin: string }): string | null {
  let url: URL;
  try {
    url = new URL(attach, location.origin);
  } catch {
    return null;
  }
  if (url.origin !== location.origin || !url.pathname.startsWith("/sessions/") || url.search !== "") return null;
  return `${location.protocol === "https:" ? "wss:" : "ws:"}//${location.host}${url.pathname}`;
}

type Phase = { name: "connecting" } | { name: "live"; expiresAt?: Date } | { name: "ended"; message: string };



// The screen of a graphical session: a canvas that shows exactly the PNG frames the Video Recorder
// has acknowledged, and the keyboard and the pointer sent back as bounded events (ADR-0071 §4, §6).
// Nothing typed is kept, logged or shown. The attach is single use: a lost connection does not come
// back on its own, the person asks for a new one (onReconnect, another POST /connect). The screen
// knows no route but the attach it is given, holds no token and stores nothing (ADR-0162 §2).
export function ScreenView({ attach, text, onReconnect, onClose, renderPaste, deps = browserDeps }: {
  attach: string;
  text: ScreenText;
  onReconnect: () => void;
  onClose: () => void;
  renderPaste?: (offer: PasteOffer) => ReactNode;
  deps?: ScreenDeps;
}) {
  // The words of the moment, read where the socket's handlers need them: a new text object at each
  // render must not open the screen again.
  const words = useRef(text);
  words.current = text;
  const canvas = useRef<HTMLCanvasElement>(null);
  const area = useRef<HTMLDivElement>(null);
  const hintId = useId();
  const socket = useRef<ScreenSocket | null>(null);
  const frame = useRef<{ width: number; height: number } | null>(null);
  const pressed = useRef(new Map<string, number>());
  // The session's protocol, as the proxy's HELLO says: RDP takes scancodes, VNC keysyms (ADR-0088).
  const protocol = useRef<"rdp" | "vnc" | null>(null);
  const moveFrame = useRef<number | null>(null);
  const pendingMove = useRef<Uint8Array<ArrayBuffer> | null>(null);
  const buttons = useRef(0);
  const relativePointerActive = useRef(false);
  const [relativePointerLocked, setRelativePointerLocked] = useState(false);
  const [phase, setPhase] = useState<Phase>({ name: "connecting" });
  const [isRDP, setIsRDP] = useState(false);
  // The pointer is in the frames (HELLO, ADR-0091): the browser's own arrow would be a second one.
  const [pointerDrawn, setPointerDrawn] = useState(false);
  const [resizable, setResizable] = useState(false);
  const [hasFrame, setHasFrame] = useState(false);
  // The clipboard's directions the HELLO allows, the transfers shown, and a text being pasted: shown
  // to the operator, and sent only when they confirm.
  const [clipboardTo, setClipboardTo] = useState(false);
  const [clipboardFrom, setClipboardFrom] = useState(false);
  const [clipboardEntries, setClipboardEntries] = useState<ClipboardEntry[]>([]);
  const [pasteDraft, setPasteDraft] = useState<string | null>(null);
  // The proxy's key for an operator's password (ADR-0133), and the session it belongs to, as the HELLO says.
  const [paste, setPaste] = useState<{ sessionId: string; protocol: "rdp" | "vnc"; key: Uint8Array } | null>(null);
  const [clipboardNotice, setClipboardNotice] = useState<{ tone: "info" | "danger" | "success"; text: string } | null>(null);

  const send = useCallback((message: Uint8Array<ArrayBuffer>) => {
    const ws = socket.current;
    if (ws && ws.readyState === 1) ws.send(message);
  }, []);

  useEffect(() => {
    const url = attachUrl(attach, window.location);
    if (!url) {
      setPhase({ name: "ended", message: words.current.unreadable });
      return;
    }
    const ws = deps.open(url, SUBPROTOCOL);
    ws.binaryType = "arraybuffer";
    socket.current = ws;
    let ended = false;
    let lastReceived = 0n;
    // The size of the screen the last key frame set, and that key frame's sequence: a partial frame
    // applies to the frame just before it, on that screen, and to nothing else (ADR-0092 §1).
    let screen: { width: number; height: number } | null = null;
    let latestKey = 0n;
    // Frames are painted one after the other, in order: a partial frame changes the screen the
    // frames before it made. What came before the latest key frame is not painted: that key frame
    // replaces it whole.
    let painting: Promise<void> = Promise.resolve();
    const finish = (message: string) => {
      if (ended) return;
      ended = true;
      if (canvas.current && document.pointerLockElement === canvas.current) document.exitPointerLock?.();
      relativePointerActive.current = false;
      setRelativePointerLocked(false);
      socket.current = null;
      setPhase({ name: "ended", message });
      ws.close();
    };
    ws.onmessage = (event) => {
      if (ended) return;
      let message;
      try {
        message = decodeScreenMessage(event.data as ArrayBuffer);
      } catch {
        finish(words.current.unreadable);
        return;
      }
      if (message.type === "hello") {
        protocol.current = message.protocol;
        setIsRDP(message.protocol === "rdp");
        setPointerDrawn(message.pointerDrawn);
        setResizable(message.resizable);
        setClipboardTo(message.clipboardToTarget);
        setClipboardFrom(message.clipboardFromTarget);
        setPaste(message.pasteKey ? { sessionId: message.sessionId, protocol: message.protocol, key: message.pasteKey } : null);
        setPhase({ name: "live", expiresAt: message.expiresAt });
      } else if (message.type === "end") {
        finish(words.current.end(message.text));
      } else {
        // Strictly increasing. Key frames may come with gaps (the proxy replaces what a slow page
        // has not taken yet); a partial frame never: it follows the frame before it, on its screen.
        if (message.sequence <= lastReceived) {
          finish(words.current.unreadable);
          return;
        }
        // A clipboard text (ADR-0096) takes its place in the sequence and leaves the screen as it
        // was: a partial frame after it still applies to that screen. Shown in increment 4.
        if (message.type === "clipboard") {
          lastReceived = message.sequence;
          const entry = { sequence: message.sequence, direction: message.direction, text: message.text };
          setClipboardEntries((entries) => [entry, ...entries].slice(0, CLIPBOARD_HISTORY));
          return;
        }
        if (message.type === "delta") {
          if (!screen || message.sequence !== lastReceived + 1n || message.width !== screen.width || message.height !== screen.height) {
            finish(words.current.unreadable);
            return;
          }
        } else {
          screen = { width: message.width, height: message.height };
          latestKey = message.sequence;
        }
        lastReceived = message.sequence;
        const received = message;
        painting = painting.then(async () => {
          if (ended || received.sequence < latestKey) return;
          if (received.type === "frame") {
            const image = await deps.decode(received.png);
            if (ended || received.sequence < latestKey || !canvas.current) {
              image.close();
              return;
            }
            deps.draw(canvas.current, image, received.width, received.height);
            image.close();
          } else {
            const images = await Promise.all(received.rects.map((rect) => deps.decode(rect.png)));
            try {
              if (images.some((image, i) => image.width !== received.rects[i].width || image.height !== received.rects[i].height)) {
                throw new Error("a rectangle of another size than announced");
              }
              if (ended || received.sequence < latestKey || !canvas.current) return;
              received.rects.forEach((rect, i) => deps.patch(canvas.current as HTMLCanvasElement, images[i], rect.x, rect.y));
            } finally {
              images.forEach((image) => image.close());
            }
          }
          frame.current = { width: received.width, height: received.height };
          setHasFrame(true);
        }).catch(() => finish(words.current.unreadable));
      }
    };
    const onPointerLockChange = () => {
      const locked = document.pointerLockElement === canvas.current;
      setRelativePointerLocked(locked);
      if (locked) {
        relativePointerActive.current = true;
        buttons.current = 0;
      } else if (relativePointerActive.current) {
        relativePointerActive.current = false;
        buttons.current = 0;
        pendingMove.current = null;
        if (moveFrame.current !== null) cancelAnimationFrame(moveFrame.current);
        moveFrame.current = null;
        send(encodeReleaseAll());
      }
    };
    document.addEventListener("pointerlockchange", onPointerLockChange);
    const onPointerLockError = () => setRelativePointerLocked(false);
    document.addEventListener("pointerlockerror", onPointerLockError);
    ws.onclose = () => finish(words.current.closedWithoutEnd);
    ws.onerror = () => finish(words.current.closedWithoutEnd);
    return () => {
      ended = true;
      document.removeEventListener("pointerlockchange", onPointerLockChange);
      document.removeEventListener("pointerlockerror", onPointerLockError);
      if (canvas.current && document.pointerLockElement === canvas.current) document.exitPointerLock?.();
      if (ws.readyState === 1) ws.send(encodeReleaseAll());
      ws.close();
      socket.current = null;
      if (moveFrame.current !== null) cancelAnimationFrame(moveFrame.current);
      moveFrame.current = null;
      pendingMove.current = null;
    };
  }, [attach, deps]);

  // A resizable session (ADR-0095) is asked for the size of the room the page has: once it says it
  // resizes, then each time the window has stopped changing size, and only when that size changes.
  useEffect(() => {
    if (!resizable) return;
    let last = "";
    let timer: ReturnType<typeof setTimeout> | null = null;
    const ask = () => {
      timer = null;
      if (!area.current) return;
      const measured = (deps.measure ?? measureArea)(area.current);
      const size = clampResize(measured.width, measured.height);
      const key = `${size.width}x${size.height}`;
      if (key === last) return;
      last = key;
      send(encodeResize(size.width, size.height));
    };
    const later = () => {
      if (timer !== null) clearTimeout(timer);
      timer = setTimeout(ask, RESIZE_DEBOUNCE_MS);
    };
    ask();
    window.addEventListener("resize", later);
    return () => {
      window.removeEventListener("resize", later);
      if (timer !== null) clearTimeout(timer);
    };
  }, [resizable, deps, send]);

  // Keyed by physical key: the release must name what the press named, even if Shift went up first.
  // RDP takes the physical key itself, VNC the character it gives here; before the HELLO, nothing.
  function onKeyDown(e: KeyboardEvent) {
    e.preventDefault();
    // The way out of the screen, by the keyboard alone (WCAG 2.1.2): Ctrl+Alt+Shift+Esc gives the
    // keyboard back to the page. Esc is not sent; the blur releases what the target holds down.
    if (e.key === "Escape" && e.ctrlKey && e.altKey && e.shiftKey) {
      const next = area.current?.querySelector<HTMLElement>("button");
      canvas.current?.blur();
      next?.focus();
      return;
    }
    const rdp = protocol.current === "rdp";
    if (protocol.current === null) return;
    const key = pressed.current.get(e.code) ?? (rdp ? scancodeOf(e.code) : keysymOf(e.key));
    if (key === null) return;
    pressed.current.set(e.code, key);
    send(rdp ? encodeScancode(key, true) : encodeKey(key, true));
  }

  function onKeyUp(e: KeyboardEvent) {
    e.preventDefault();
    const key = pressed.current.get(e.code);
    if (key === undefined) return;
    pressed.current.delete(e.code);
    send(protocol.current === "rdp" ? encodeScancode(key, false) : encodeKey(key, false));
  }

  // Paste (ADR-0096 §6): the operator's clipboard is read on their click, shown, and sent only when
  // they confirm. A browser that will not give it leaves an empty field to paste into by hand.
  async function startPaste() {
    setClipboardNotice(null);
    try {
      const read = deps.readClipboard ?? (() => navigator.clipboard.readText());
      setPasteDraft(await read());
    } catch {
      setPasteDraft("");
      setClipboardNotice({ tone: "info", text: text.clipboard.noRead });
    }
  }

  function sendPaste() {
    if (pasteDraft === null) return;
    const message = encodeClipboard(pasteDraft);
    if (!message) {
      setClipboardNotice({ tone: "danger", text: text.clipboard.invalid(MAX_CLIPBOARD_TEXT_LENGTH) });
      return;
    }
    send(message);
    setPasteDraft(null);
    setClipboardNotice({ tone: "info", text: text.clipboard.sent });
    canvas.current?.focus();
  }

  // Copy: the text the target copied, written to the operator's clipboard on their click.
  async function copyFromTarget(copied: string) {
    try {
      await (deps.writeClipboard ?? ((value: string) => navigator.clipboard.writeText(value)))(copied);
      setClipboardNotice({ tone: "success", text: text.clipboard.copied });
    } catch {
      setClipboardNotice({ tone: "danger", text: text.clipboard.writeRefused });
    }
  }

  const lastCopied = clipboardEntries.find((entry) => entry.direction === "from-target");

  // Ctrl+Alt+Del, which the browser keeps for itself (ADR-0071, consequences): pressed and released
  // in order, as scancodes, for an RDP session only.
  function ctrlAltDel() {
    if (protocol.current !== "rdp") return;
    for (const code of [0x1d, 0x38, 0xe053]) send(encodeScancode(code, true));
    for (const code of [0xe053, 0x38, 0x1d]) send(encodeScancode(code, false));
    canvas.current?.focus();
  }

  // No key stays down on the target because the operator looked elsewhere (ADR-0071 §6).
  function onBlur() {
    pressed.current.clear();
    buttons.current = 0;
    if (canvas.current && document.pointerLockElement === canvas.current) {
      relativePointerActive.current = false;
      setRelativePointerLocked(false);
      document.exitPointerLock?.();
    }
    pendingMove.current = null;
    send(encodeReleaseAll());
  }

  // Frame coordinates, inside the frame: the proxy closes the session on anything outside.
  function position(e: { clientX: number; clientY: number }): { x: number; y: number } | null {
    const f = frame.current;
    const c = canvas.current;
    if (!f || !c) return null;
    const box = c.getBoundingClientRect();
    if (box.width === 0 || box.height === 0) return null;
    const clamp = (v: number, size: number) => Math.min(size - 1, Math.max(0, Math.floor(v)));
    return { x: clamp(((e.clientX - box.left) * f.width) / box.width, f.width), y: clamp(((e.clientY - box.top) * f.height) / box.height, f.height) };
  }

  // Moves wait for the next animation frame, and only the latest leaves.
  function flushMove() {
    moveFrame.current = null;
    if (pendingMove.current) send(pendingMove.current);
    pendingMove.current = null;
  }

  function sendRelativeDelta(x: number, y: number, pressedButtons: number, force = false) {
    // Preserve every delta: unlike absolute positions, relative moves cannot be coalesced or dropped.
    let dx = Math.trunc(x), dy = Math.trunc(y);
    if (dx === 0 && dy === 0 && !force) return;
    let first = true;
    while (dx !== 0 || dy !== 0 || first) {
      const partX = Math.max(-32768, Math.min(32767, dx));
      const partY = Math.max(-32768, Math.min(32767, dy));
      send(encodePointerRelative(partX, partY, pressedButtons));
      dx -= partX; dy -= partY; first = false;
    }
  }

  function toggleRelativePointer() {
    if (document.pointerLockElement === canvas.current) {
      document.exitPointerLock();
      return;
    }
    canvas.current?.focus();
    const target = canvas.current;
    const request = target?.requestPointerLock;
    if (!target || !request) return;
    try {
      void Promise.resolve(request.call(target)).catch(() => setRelativePointerLocked(false));
    } catch {
      setRelativePointerLocked(false);
    }
  }

  function onPointerMove(e: PointerEvent) {
    if (document.pointerLockElement === canvas.current) return; // relative deltas arrive as mousemove
    const at = position(e);
    if (!at) return;
    pendingMove.current = encodePointer(at.x, at.y, buttons.current);
    if (moveFrame.current === null) moveFrame.current = requestAnimationFrame(flushMove);
  }

  function onMouseMove(e: MouseEvent<HTMLCanvasElement>) {
    if (document.pointerLockElement !== canvas.current) return;
    if ((e.buttons & ~0x07) !== 0) { document.exitPointerLock?.(); return; } // side buttons are not part of MOUSEREL
    buttons.current = e.buttons; // standard DOM primary, secondary and auxiliary buttons
    sendRelativeDelta(e.movementX, e.movementY, buttons.current);
  }

  function onPointerButtons(e: PointerEvent) {
    e.preventDefault();
    canvas.current?.focus();
    if (document.pointerLockElement === canvas.current) {
      if ((e.buttons & ~0x07) !== 0) { document.exitPointerLock?.(); return; } // side buttons are unsupported in relative mode
      buttons.current = e.buttons;
      sendRelativeDelta(0, 0, buttons.current, true);
      return;
    }
    buttons.current = rfbButtons(e.buttons);
    const at = position(e);
    if (!at) return;
    // A click is not coalesced, and carries its position: a move still waiting is older than it.
    pendingMove.current = null;
    send(encodePointer(at.x, at.y, buttons.current));
  }

  function onWheel(e: WheelEvent) {
    if (document.pointerLockElement === canvas.current) { e.preventDefault(); return; }
    const at = position(e);
    if (!at || e.deltaY === 0) return;
    send(encodePointer(at.x, at.y, buttons.current, e.deltaY < 0 ? 1 : -1));
  }

  function noMenu(e: MouseEvent) {
    e.preventDefault();
  }

  return (
    <div className="screen" ref={area}>
      <div className={formActionsClass}>
        <Button onClick={onClose}>{text.close}</Button>
        {phase.name === "live" && isRDP ? <Button onClick={ctrlAltDel}>{text.ctrlAltDel}</Button> : null}
        {phase.name === "live" && isRDP && hasFrame ? <Button onClick={toggleRelativePointer}>{relativePointerLocked ? text.relativePointerExit : text.relativePointerEnter}</Button> : null}
        {phase.name === "ended" ? <Button variant="primary" onClick={onReconnect}>{text.reconnect}</Button> : null}
      </div>
      {phase.name === "connecting" ? <InlineNotice tone="info">{text.connecting}</InlineNotice> : null}
      {phase.name === "live" && !hasFrame ? <InlineNotice tone="success">{text.waitingFirstFrame}</InlineNotice> : null}
      {phase.name === "live" && hasFrame ? (
        <p data-slot="hint" className={hintClass} role="status" id={hintId}>
          {phase.expiresAt
            ? text.liveUntil(phase.expiresAt)
            : text.live}
          {" "}{text.liveHint}
          {" "}{text.keyboardEscapeHint}
          {" "}{text.screenReaderHint}
        </p>
      ) : null}
      {phase.name === "ended" ? <InlineNotice tone="danger">{phase.message}</InlineNotice> : null}
      {phase.name === "live" && paste && renderPaste ? (
        <div className={`${formActionsClass} screen-operator-paste`}>
          {renderPaste({ sessionId: paste.sessionId, protocol: paste.protocol, key: paste.key, send })}
        </div>
      ) : null}
      {phase.name === "live" && (clipboardTo || clipboardFrom) ? (
        <section className="screen-clipboard" aria-label={text.clipboard.aria}>
          <p data-slot="hint" className={hintClass}>{text.clipboard.hint}</p>
          <div className={formActionsClass}>
            {clipboardTo && pasteDraft === null ? <Button onClick={startPaste}>{text.clipboard.pasteToTarget}</Button> : null}
            {clipboardFrom && lastCopied ? <Button onClick={() => copyFromTarget(lastCopied.text)}>{text.clipboard.copyFromTarget}</Button> : null}
          </div>
          {pasteDraft !== null ? (
            <div className="screen-clipboard-draft">
              <Label>
                {text.clipboard.pasteLabel}
                <Textarea value={pasteDraft} onChange={(e) => setPasteDraft(e.target.value)} rows={4} />
              </Label>
              <p data-slot="hint" className={hintClass}>
                {text.clipboard.counter(pasteDraft.length, MAX_CLIPBOARD_TEXT_LENGTH)}
              </p>
              <div className={formActionsClass}>
                <Button variant="primary" onClick={sendPaste}>{text.clipboard.send}</Button>
                <Button onClick={() => setPasteDraft(null)}>{text.clipboard.cancel}</Button>
              </div>
            </div>
          ) : null}
          {clipboardNotice ? <InlineNotice tone={clipboardNotice.tone}>{clipboardNotice.text}</InlineNotice> : null}
          {clipboardEntries.length > 0 ? (
            <ul className="screen-clipboard-history" aria-label={text.clipboard.historyAria}>
              {clipboardEntries.map((entry) => (
                <li key={entry.sequence.toString()}>
                  <span>{entry.direction === "to-target" ? text.clipboard.pastedToTarget : text.clipboard.copiedFromTarget}</span>
                  <pre>{entry.text}</pre>
                </li>
              ))}
            </ul>
          ) : null}
        </section>
      ) : null}
      <canvas
        ref={canvas}
        className={pointerDrawn ? "screen-canvas pointer-drawn" : "screen-canvas"}
        tabIndex={0}
        role="application"
        aria-roledescription={text.roleDescription}
        aria-label={text.canvasAria}
        aria-describedby={hintId}
        hidden={!hasFrame}
        onKeyDown={onKeyDown}
        onKeyUp={onKeyUp}
        onBlur={onBlur}
        onPointerMove={onPointerMove}
        onMouseMove={onMouseMove}
        onPointerDown={onPointerButtons}
        onPointerUp={onPointerButtons}
        onWheel={onWheel}
        onContextMenu={noMenu}
      />
    </div>
  );
}
