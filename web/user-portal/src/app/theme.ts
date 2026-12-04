import type { AppThemePreference } from "@openbastion/ui";

// The theme is a non-sensitive, local preference (ADR-0075 § 3.1, principle 5): the system's by
// default. Storage may be refused; the portal then follows the system and keeps working.
const key = "openbastion.portal.theme";

export function readTheme(): AppThemePreference {
  try {
    const v = window.localStorage.getItem(key);
    return v === "light" || v === "dark" || v === "system" ? v : "system";
  } catch {
    return "system";
  }
}

export function storeTheme(theme: AppThemePreference): void {
  try {
    window.localStorage.setItem(key, theme);
  } catch {
    // A preference that cannot be kept lasts for this page only.
  }
}
