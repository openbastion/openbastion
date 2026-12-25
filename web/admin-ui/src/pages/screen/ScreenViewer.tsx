import { useMemo } from "react";
import { ScreenView, type ScreenDeps, type ScreenText } from "@openbastion/screen";
import { OperatorPaste } from "./OperatorPaste";
import { endMessage } from "./protocol";
import { useAppTranslation } from "../../shared/i18n";

// The Admin UI's screen (ADR-0071): the shared screen client (@openbastion/screen, ADR-0162), in the
// Admin UI's words and language, with the secret paste only the Admin UI offers (ADR-0133). What
// the operator and the browser tests see is what it was before the move.
export { attachUrl, RESIZE_DEBOUNCE_MS, type ScreenDeps, type ScreenSocket } from "@openbastion/screen";

export function ScreenViewer({ attach, ticket, requestTicket, onReconnect, onClose, onPhaseChange, deps }: { attach: string; ticket?: string; requestTicket?: () => Promise<string>; onReconnect: () => void; onClose: () => void; onPhaseChange?: (phase: "connecting" | "live" | "ended") => void; deps?: ScreenDeps }) {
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
      renderPaste={(offer) => <OperatorPaste sessionId={offer.sessionId} protocol={offer.protocol} pasteKey={offer.key} send={offer.send} />}
    />
  );
}
