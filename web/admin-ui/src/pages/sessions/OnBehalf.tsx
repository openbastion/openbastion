import { Badge } from "@openbastion/ui";
import type { Session } from "../../shared/api";
import { useAppTranslation } from "../../shared/i18n";
import { referenceCellNoteClass } from "../../shared/ui/reference-classes";

// What a list says of a session an administrator opened for somebody else (ADR-0207): the badge and
// whose session it is. It reads onBehalfOf alone, never a role: an administrator who opens a session
// for themselves gets no badge.
export function OnBehalfNote({ session, person = (id) => id }: { session: Session; person?: (id: string) => string }) {
  const { t } = useAppTranslation();
  if (!session.onBehalfOf) return null;
  return (
    <span className={referenceCellNoteClass}>
      <Badge tone="info">{t("sessions.onBehalf.badge")}</Badge> {t("sessions.onBehalf.for", { who: person(session.onBehalfOf) })}
    </span>
  );
}

type Translate = ReturnType<typeof useAppTranslation>["t"];

// Who a decision names: the one who asked, and the person the session is for when they differ.
export function requesterText(session: Session, t: Translate): string {
  return session.onBehalfOf ? t("sessions.onBehalf.requester", { requester: session.requestedBy, holder: session.onBehalfOf }) : session.requestedBy;
}

// What the page says once a request is recorded.
export function requestOutcome(session: Session, t: Translate): string {
  const values = { id: session.id, status: session.status, expiresAt: session.expiresAt, holder: session.onBehalfOf };
  if (session.status === "pending_approval") return t(session.onBehalfOf ? "sessions.onBehalf.pendingApproval" : "sessions.request.pendingApproval", values);
  return t(session.onBehalfOf && session.status === "active" ? "sessions.onBehalf.opened" : "sessions.request.status", values);
}
