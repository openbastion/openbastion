import { SessionTicketPanel } from "@openbastion/ui";
import { text } from "../../shared/text";
import { localeCode } from "../../shared/i18n/language";
import type { SshTicket } from "./sessions";
import { portalIdentityClass, portalTicketPanelClass } from "../../app/portal-classes";

// The portal and Admin UI render the same one-time ticket surface (ADR-0199). The portal supplies
// its own translations and layout class; ticket validation and lifetime remain with the caller.
export function TicketPanel({ sessionId, ticket, onDone }: { sessionId: string; ticket: SshTicket; onDone: () => void }) {
  return (
    <SessionTicketPanel
      sessionId={sessionId}
      ticket={ticket}
      labels={text.ticket}
      locale={localeCode()}
      detailsClassName={portalIdentityClass}
      className={portalTicketPanelClass}
      onDone={onDone}
    />
  );
}
