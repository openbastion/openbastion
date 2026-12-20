import { AppLegalNotice, legalSource } from "@openbastion/ui";
import { useAppTranslation } from "./i18n";

// The AGPL offer of source of this build: its exact revision when one was stamped, the repository
// otherwise (legalSource validates both before they become a link).
const source = legalSource(__OPENBASTION_SOURCE_REPOSITORY__, __OPENBASTION_SOURCE_REVISION__);
// The licence line is the same in every language: it names the licence, it is not translated.
const notice = "© 2026 OpenBastion — GNU Affero General Public License v3.0 (AGPL-3.0-only)";

function sourceLabel(t: ReturnType<typeof useAppTranslation>["t"]): string {
  return source.revision ? t("legal.source", { revision: source.revision.slice(0, 12) }) : t("legal.sourceUnknown");
}

export function LegalLinks({ className = "" }: { className?: string }) {
  const { t } = useAppTranslation();
  return (
    <nav className={className} aria-label={t("legal.licenseAria")}>
      <a href={source.sourceURL} target="_blank" rel="noopener noreferrer">{sourceLabel(t)}</a>
      <a href={source.licenseURL} target="_blank" rel="noopener noreferrer">{t("legal.license")}</a>
    </nav>
  );
}

// The AGPL source and licence notice (ADR-0167, family 19): the shell's footer in the workspace grid
// and the page's own footer on the OIDC callback. The markup is the design system's (AppLegalNotice),
// so the User Portal renders the same footer with its own words.
export function LegalNotice() {
  const { t } = useAppTranslation();
  return (
    <AppLegalNotice
      notice={notice}
      label={t("legal.aria")}
      linksLabel={t("legal.licenseAria")}
      links={[
        { href: source.sourceURL, label: sourceLabel(t) },
        { href: source.licenseURL, label: t("legal.license") },
      ]}
    />
  );
}
