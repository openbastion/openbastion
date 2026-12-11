import { Label, Select, cn, visuallyHiddenClass } from "@openbastion/ui";
import { changeLanguage, currentLanguage, Language, supportedLanguages, useAppTranslation } from "../i18n";

const names: Record<Language, string> = { fr: "Français", en: "English" };

// The language selector: a native select, so it is keyboard-usable and announced as a listbox
// without extra code. Changing it applies everywhere on the spot and is remembered per browser.
// Its frame and its select (ADR-0167, family 19): the select's rules are one element over the Select
// primitive's own utilities, its hover and focus one class more. The select already inherits its font
// (the Select primitive and the form controls' rule); only its size is set. The rule it replaces came
// after `select:focus` at the same weight and kept the quiet border on focus: so does the focus variant,
// except under the pointer, where the hover's border wins as it did. Callers reach it by attribute: the
// operator menu widens it, the sign-in page hides its label.
const languageSwitcherClass = [
  "inline-flex items-center",
  "[&_select]:min-h-[2.5rem] [&_select]:py-[0.4rem] [&_select]:px-[0.55rem] [&_select]:text-fg-secondary [&_select]:bg-surface",
  "[&_select]:[border:1px_solid_var(--ob-color-border-subtle)] [&_select]:rounded-sm [&_select]:text-[0.82rem]",
  "[&_select:hover]:text-fg [&_select:hover]:bg-surface-muted [&_select:hover]:border-edge-control",
  "[&_select:focus:not(:hover)]:border-edge",
  "[&_select:focus-visible]:[outline:2px_solid_var(--ob-color-focus)] [&_select:focus-visible]:[outline-offset:2px]",
].join(" ");

export function LanguageSwitcher({ className = "" }: { className?: string }) {
  // `useAppTranslation` subscribes to the i18n instance: a second selector (header and login page)
  // re-renders in step with the first, and the label follows the new language.
  const { t } = useAppTranslation();
  return (
    <Label data-language-switcher="" className={cn(languageSwitcherClass, className)}>
      <span data-language-switcher-label="" className={visuallyHiddenClass}>{t("common.language.label")}</span>
      <Select
        value={currentLanguage()}
        aria-label={t("common.language.label")}
        onChange={(event) => changeLanguage(event.target.value as Language)}
      >
        {supportedLanguages.map((code) => (
          <option key={code} value={code} lang={code}>
            {names[code]}
          </option>
        ))}
      </Select>
    </Label>
  );
}
