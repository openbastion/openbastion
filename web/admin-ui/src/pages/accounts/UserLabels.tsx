import { Badge, type BadgeTone } from "@openbastion/ui";
import { useAppTranslation } from "../../shared/i18n";
import type { UserAccount, UserState } from "./userAccounts";

const stateTones = { active: "success", pending: "warning", disabled: "danger" } as const satisfies Record<UserState, BadgeTone>;

export function UserStateBadge({ state }: { state: UserState }) {
  const { t } = useAppTranslation();
  return <Badge tone={stateTones[state]}>{t(`users.states.${state}`)}</Badge>;
}

export function UserSource({ user }: { user: UserAccount }) {
  const { t } = useAppTranslation();
  return <>{t(`users.sources.${user.identitySource}`)}{user.identityProvider ? <> <code>{user.identityProvider}</code></> : null}</>;
}
