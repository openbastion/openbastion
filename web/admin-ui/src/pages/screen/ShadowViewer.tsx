import { useEffect, useRef, useState } from "react";
import { attachUrl, decodeScreenMessage, type ScreenMessage } from "@openbastion/screen";
import { Button, cn, hintClass, surfaceClass, panelClass } from "@openbastion/ui";
import { shadowViewerCanvasClass, shadowViewerClass, shadowViewerHeadingClass } from "../sessions/shadow-classes";
import { useAppTranslation } from "../../shared/i18n";

// The Shadow channel is deliberately separate from the operator screen protocol. It sends one
// application ticket after the same-origin WebSocket opens and never installs input handlers.
export function ShadowViewer({ sessionId, protocol, attach, ticket, onStop }: {
  sessionId: string;
  protocol: "rdp" | "vnc";
  attach: string;
  ticket: string;
  onStop: () => void;
}) {
  const { t } = useAppTranslation();
  const canvas = useRef<HTMLCanvasElement>(null);
  const [status, setStatus] = useState<"connecting" | "live" | "ended">("connecting");
  const [problem, setProblem] = useState<string>();
  useEffect(() => {
    const url = attachUrl(attach, window.location);
    if (!url || new URL(url).pathname !== `${attach}`) {
      setStatus("ended"); setProblem(t("sessions.shadow.unreadable")); return;
    }
    const socket = new WebSocket(url, "openbastion.shadow.v1");
    socket.binaryType = "arraybuffer";
    let closed = false;
    let helloSeen = false;
    let lastSequence = 0n;
    let painting = Promise.resolve();
    const fail = (message: string) => {
      if (closed) return;
      closed = true; setStatus("ended"); setProblem(message);
      socket.close(1008, "shadow protocol violation");
    };
    socket.onopen = () => {
      // This is the only client message permitted by the Shadow contract.
      socket.send(JSON.stringify({ ticket }));
    };
    socket.onmessage = (event: MessageEvent) => {
      if (closed || !(event.data instanceof ArrayBuffer)) { fail(t("sessions.shadow.unreadable")); return; }
      let message: ScreenMessage;
      try { message = decodeScreenMessage(event.data); }
      catch { fail(t("sessions.shadow.unreadable")); return; }
      painting = painting.then(async () => {
        if (closed) return;
        if (message.type === "hello") {
          if (helloSeen || message.sessionId !== sessionId || message.protocol !== protocol || message.pasteKey ||
              message.clipboardToTarget || message.clipboardFromTarget || message.resizable) {
            fail(t("sessions.shadow.capabilityViolation")); return;
          }
          helloSeen = true;
          return;
        }
        if (!helloSeen || message.sequence <= lastSequence || message.type === "clipboard") {
          fail(t("sessions.shadow.capabilityViolation")); return;
        }
        lastSequence = message.sequence;
        const target = canvas.current;
        if (!target) { fail(t("sessions.shadow.unreadable")); return; }
        if (message.type === "frame") {
          const bitmap = await createImageBitmap(new Blob([message.png], { type: "image/png" }));
          if (closed) { bitmap.close(); return; }
          target.width = message.width; target.height = message.height;
          const context = target.getContext("2d");
          if (!context) { bitmap.close(); fail(t("sessions.shadow.unreadable")); return; }
          context.clearRect(0, 0, target.width, target.height);
          context.drawImage(bitmap, 0, 0); bitmap.close(); setStatus("live");
          return;
        }
        if (message.type === "delta") {
          if (target.width !== message.width || target.height !== message.height || target.width === 0 || target.height === 0) {
            fail(t("sessions.shadow.unreadable")); return;
          }
          const context = target.getContext("2d");
          if (!context) { fail(t("sessions.shadow.unreadable")); return; }
          for (const rect of message.rects) {
            const bitmap = await createImageBitmap(new Blob([rect.png], { type: "image/png" }));
            if (closed) { bitmap.close(); return; }
            context.clearRect(rect.x, rect.y, rect.width, rect.height);
            context.drawImage(bitmap, rect.x, rect.y); bitmap.close();
          }
          setStatus("live");
          return;
        }
        if (message.type === "end") {
          closed = true; setStatus("ended"); setProblem(message.text || t("sessions.shadow.ended"));
          socket.close(1000, "shadow ended");
        }
      }).catch(() => fail(t("sessions.shadow.unreadable")));
    };
    socket.onerror = () => { if (!closed) { setStatus("ended"); setProblem(t("sessions.shadow.unavailable")); } };
    socket.onclose = () => {
      if (!closed) { closed = true; setStatus("ended"); setProblem(t("sessions.shadow.closed")); }
    };
    return () => { closed = true; socket.close(1000, "viewer closed"); };
  }, [attach, protocol, sessionId, t, ticket]);

  return (
    <section className={cn(surfaceClass, panelClass, shadowViewerClass)} aria-label={t("sessions.shadow.viewerTitle")}>
      <div className={shadowViewerHeadingClass}>
        <div>
          <h3>{t("sessions.shadow.viewerTitle")}</h3>
          <p data-slot="hint" className={hintClass} role="status">{status === "live" ? t("sessions.shadow.live") : status === "connecting" ? t("sessions.shadow.connecting") : problem ?? t("sessions.shadow.ended")}</p>
        </div>
        <Button type="button" variant="danger" onClick={onStop}>{t("sessions.shadow.stop")}</Button>
      </div>
      <canvas ref={canvas} role="img" aria-label={t("sessions.shadow.canvasLabel")} tabIndex={-1} draggable={false} className={shadowViewerCanvasClass} />
    </section>
  );
}
