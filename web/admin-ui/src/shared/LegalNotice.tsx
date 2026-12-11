import { useAppTranslation } from "./i18n";

const configuredRepository = __OPENBASTION_SOURCE_REPOSITORY__;
const hasValidRepository = /^https:\/\/github\.com\/[A-Za-z0-9_.-]+\/[A-Za-z0-9_.-]+$/.test(configuredRepository);
const repository = hasValidRepository ? configuredRepository : "https://github.com/openbastion/openbastion";
const revision = __OPENBASTION_SOURCE_REVISION__;
const hasExactRevision = hasValidRepository && /^[0-9a-f]{40}$/i.test(revision);
const sourceURL = hasExactRevision ? `${repository}/tree/${revision}` : repository;
const licenseURL = hasExactRevision ? `${repository}/blob/${revision}/LICENSE` : `${repository}/blob/main/LICENSE`;

export function LegalLinks({ className = "" }: { className?: string }) {
  const { t } = useAppTranslation();
  return (
    <nav className={className} aria-label={t("legal.licenseAria")}>
      <a href={sourceURL} target="_blank" rel="noopener noreferrer">
        {hasExactRevision
          ? t("legal.source", { revision: revision.slice(0, 12) })
          : t("legal.sourceUnknown")}
      </a>
      <a href={licenseURL} target="_blank" rel="noopener noreferrer">{t("legal.license")}</a>
    </nav>
  );
}

// The AGPL source and licence notice (ADR-0167, family 19). On its own (the OIDC callback) it is a
// wrapping row; in the workspace grid it is the content column's second row, at the weight of the
// grid's attribute rule it replaces. The dark theme keeps its own weight (0,3,0 and 0,3,1).
export const legalNoticeClass = [
  "flex items-center justify-between flex-wrap [gap:0.5rem_1rem] py-[0.75rem] px-[clamp(1rem,3vw,2rem)]",
  "[border-top:1px_solid_var(--ob-color-border-subtle)] text-fg-tertiary bg-surface text-[0.76rem]",
  "[&_nav]:flex [&_nav]:flex-wrap [&_nav]:[gap:0.35rem_1rem] [&_a]:text-accent-strong",
  "[@media(max-width:600px)]:items-start [@media(max-width:600px)]:flex-col",
  "[:root[data-theme=dark]_&]:bg-surface [:root[data-theme=dark]_&]:[border-color:var(--ob-color-border-subtle)] [:root[data-theme=dark]_&_a]:text-accent",
  "[[data-slot=app-workspace]>&]:[grid-column:2/-1] [[data-slot=app-workspace]>&]:[grid-row:2] [[data-slot=app-workspace]>&]:self-stretch [[data-slot=app-workspace]>&]:justify-self-stretch",
  "[[data-slot=app-workspace]>&]:box-border [[data-slot=app-workspace]>&]:w-full [[data-slot=app-workspace]>&]:max-w-none [[data-slot=app-workspace]>&]:min-w-0 [[data-slot=app-workspace]>&]:min-h-[3.5rem]",
  "[[data-slot=app-workspace]>&]:[padding:0.75rem_clamp(1rem,2.25vw,2rem)] [[data-slot=app-workspace]>&]:text-fg-tertiary [[data-slot=app-workspace]>&]:bg-surface",
  "[[data-slot=app-workspace]>&]:[border-top:1px_solid_var(--ob-color-border-subtle)] [[data-slot=app-workspace]>&_a]:text-accent-strong [[data-slot=app-workspace]>&_nav]:min-w-0",
].join(" ");

export function LegalNotice() {
  const { t } = useAppTranslation();
  return (
    <footer data-slot="legal-notice" className={legalNoticeClass} aria-label={t("legal.aria")}>
      <span>© 2026 OpenBastion — GNU Affero General Public License v3.0 (AGPL-3.0-only)</span>
      <LegalLinks />
    </footer>
  );
}
