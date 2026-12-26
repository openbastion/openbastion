import { useMemo } from "react";
import { CommandReviews, cn, surfaceClass, type CommandReviewLabels } from "@openbastion/ui";
import { useSignedIn } from "../../shared/session";
import { useAppTranslation } from "../../shared/i18n";
import { referencePanelClass } from "../../shared/ui/reference-classes";

// ADR-0228 (c3): the SSH lines that wait for this caller's decision. The screen is the User Portal's:
// one component holds the rule that a line is approved only after it was read.
export function SessionCommandReviews() {
  const { api, who } = useSignedIn();
  const { t, i18n } = useAppTranslation();
  const labels = useMemo<CommandReviewLabels>(() => {
    const k = (name: string, values: Record<string, unknown> = {}) => t(`sessions.commandReviews.${name}`, values);
    return {
      title: k("title"), intro: k("intro"), reload: k("reload"), loading: k("loading"), empty: k("empty"), truncated: k("truncated"),
      reviewOf: (program) => k("reviewOf", { program }),
      account: k("account"), requester: k("requester"), initiator: k("initiator"), session: k("session"), deadline: k("deadline"), rule: k("rule"),
      read: k("read"), readLabel: (id) => k("readLabel", { id }), reading: k("reading"), linesLabel: (id) => k("linesLabel", { id }), notAscii: k("notAscii"),
      approve: k("approve"), approveLabel: (id) => k("approveLabel", { id }), reject: k("reject"), rejectLabel: (id) => k("rejectLabel", { id }),
      confirmLabel: (id) => k("confirmLabel", { id }), confirmApprove: (requester, account) => k("confirmApprove", { requester, account }),
      confirmApproveButton: k("confirmApproveButton"), cancel: k("cancel"), deciding: k("deciding"),
      approved: (account) => k("approved", { account }), rejected: (account) => k("rejected", { account }), gone: k("gone"),
      errors: {
        list: k("errors.list"), expired: k("errors.expired"), lines: k("errors.lines"), unshowable: k("errors.unshowable"), forbidden: k("errors.forbidden"),
        tooMany: (seconds) => (seconds ? k("errors.tooManyIn", { seconds }) : k("errors.tooMany")),
        unavailable: k("errors.unavailable"), ambiguous: k("errors.ambiguous"),
      },
    };
  }, [t]);
  return <CommandReviews api={api} me={who?.sub ?? ""} labels={labels} locale={i18n.language} headingLevel={3} className={cn(surfaceClass, referencePanelClass, "grid min-w-0 gap-3 p-5")} />;
}
