import { useMemo } from "react";
import { ScreenView, type ScreenDeps, type ScreenText } from "@openbastion/screen";
import { OperatorPaste } from "./OperatorPaste";
import { endMessage } from "./protocol";
import { useAppTranslation } from "../../shared/i18n";

// The Admin UI's screen (ADR-0071): the shared screen client (@openbastion/screen, ADR-0162), in the
// Admin UI's words and language, with the secret paste only the Admin UI offers (ADR-0133). What
// the operator and the browser tests see is what it was before the move.
export { attachUrl, RESIZE_DEBOUNCE_MS, type ScreenDeps, type ScreenSocket } from "@openbastion/screen";

export function ScreenViewer({ attach, ticket, requestTicket, onReconnect, onClose, onPhaseChange, deps, hud }: {
  attach: string;
  ticket?: string;
  requestTicket?: () => Promise<string>;
  onReconnect: () => void;
  onClose: () => void;
  onPhaseChange?: (phase: "connecting" | "live" | "ended") => void;
  deps?: ScreenDeps;
  hud?: { account: string; protocol: "rdp" | "vnc"; expiresAt: string; onTerminate: () => Promise<void> | void };
}) {
  const { t, i18n } = useAppTranslation();
  const text = useMemo<ScreenText>(() => ({
    close: t("screen.close"),
    ctrlAltDel: t("screen.ctrlAltDel"),
    relativePointerEnter: t("screen.relativePointer.enter"),
    relativePointerExit: t("screen.relativePointer.exit"),
    reconnect: t("screen.reconnect"),
    connecting: t("screen.connecting"),
    waitingFirstFrame: t("screen.waitingFirstFrame"),
    live: t("screen.live"),
    liveUntil: (until) => t("screen.liveUntil", { until: until.toLocaleString(i18n.language) }),
    liveHint: t("screen.liveHint"),
    keyboardEscapeHint: t("screen.keyboardEscapeHint"),
    screenReaderHint: t("screen.screenReaderHint"),
    unreadable: t("screen.unreadable"),
    closedWithoutEnd: t("screen.closedWithoutEnd"),
    end: endMessage,
    roleDescription: t("screen.roleDescription"),
    canvasAria: t("screen.canvasAria"),
    hud: {
      recorded: t("screen.hud.recorded"),
      pin: t("screen.hud.pin"),
      unpin: t("screen.hud.unpin"),
      display: t("screen.hud.display"),
      fullscreen: t("screen.hud.fullscreen"),
      exitFullscreen: t("screen.hud.exitFullscreen"),
      fit: t("screen.hud.fit"),
      actualSize: t("screen.hud.actualSize"),
      input: t("screen.hud.input"),
      clipboard: t("screen.hud.clipboard"),
      releaseKeyboard: t("screen.hud.releaseKeyboard"),
      terminate: t("screen.hud.terminate"),
      terminateLabel: t("screen.hud.terminateLabel"),
      confirmTerminate: t("screen.hud.confirmTerminate"),
      cancel: t("screen.hud.cancel"),
      terminating: t("screen.hud.terminating"),
      terminateFailed: t("screen.hud.terminateFailed"),
      remaining: (minutes) => t("screen.hud.remaining", { minutes }),
      metrics: (width, height, frames, bytes) => t("screen.hud.metrics", {
        count: frames,
        width,
        height,
        frames,
        size: bytes < 1024
          ? t("screen.hud.bytes", { value: bytes })
          : bytes < 1_048_576
            ? t("screen.hud.kib", { value: new Intl.NumberFormat(i18n.language, { maximumFractionDigits: 1 }).format(bytes / 1024) })
            : t("screen.hud.mib", { value: new Intl.NumberFormat(i18n.language, { maximumFractionDigits: 1 }).format(bytes / 1_048_576) }),
      }),
    },
    clipboard: {
      aria: t("screen.clipboard.aria"),
      hint: t("screen.clipboard.hint"),
      pasteToTarget: t("screen.clipboard.pasteToTarget"),
      copyFromTarget: t("screen.clipboard.copyFromTarget"),
      pasteLabel: t("screen.clipboard.pasteLabel"),
      counter: (count, max) => t("screen.clipboard.counter", { count, max }),
      send: t("screen.clipboard.send"),
      cancel: t("common.actions.cancel"),
      noRead: t("screen.clipboard.noRead"),
      invalid: (max) => t("screen.clipboard.invalid", { max }),
      sent: t("screen.clipboard.sent"),
      copied: t("screen.clipboard.copied"),
      writeRefused: t("screen.clipboard.writeRefused"),
      historyAria: t("screen.clipboard.historyAria"),
      pastedToTarget: t("screen.pastedToTarget"),
      copiedFromTarget: t("screen.copiedFromTarget"),
    },
  }), [t, i18n.language]);
  return (
    <ScreenView
      attach={attach}
      ticket={ticket}
      requestTicket={requestTicket}
      text={text}
      onPhaseChange={onPhaseChange}
      onReconnect={onReconnect}
      onClose={onClose}
      deps={deps}
      hud={hud}
      renderPaste={(offer) => <OperatorPaste sessionId={offer.sessionId} protocol={offer.protocol} pasteKey={offer.key} send={offer.send} />}
    />
  );
}
