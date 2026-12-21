import { Select } from "@openbastion/ui";
import { changeLanguage, currentLanguage, useLanguage, type Language } from "./language";
import { portalLanguageClass } from "../../app/portal-classes";

export function LanguageSwitcher({ className = "" }: { className?: string }) {
  const language = useLanguage();
  const label = language === "fr" ? "Langue" : "Language";
  return (
    <label className={`${portalLanguageClass} ${className}`}>
      <span>{label}</span>
      <Select aria-label={label} value={currentLanguage()} onChange={(event) => changeLanguage(event.target.value as Language)}>
        <option value="fr" lang="fr">Français</option>
        <option value="en" lang="en">English</option>
      </Select>
    </label>
  );
}
