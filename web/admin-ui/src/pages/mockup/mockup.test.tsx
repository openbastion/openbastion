import { afterEach, describe, expect, it } from "vitest";
import { render, screen, within } from "@testing-library/react";
import { DemoAuditEvents, DemoSessions } from "./index";
import * as production from "../../shared/demo-screens";
import en from "./locales/en";
import fr from "./locales/fr";
import { changeLanguage } from "../../shared/i18n";

function keysOf(value: unknown, prefix = ""): string[] {
  if (typeof value !== "object" || value === null) return [prefix];
  return Object.entries(value).flatMap(([key, child]) => keysOf(child, `${prefix}.${key}`)).sort();
}

describe("demonstration screens (ADR-0195)", () => {
  afterEach(() => changeLanguage("fr"));

  it("carry the badge, in both languages, with no missing text", () => {
    expect(keysOf(en)).toEqual(keysOf(fr));
    for (const [language, badge] of [["fr", "Données simulées"], ["en", "Simulated data"]] as const) {
      changeLanguage(language);
      for (const Screen of [DemoSessions!, DemoAuditEvents!]) {
        const { unmount } = render(<Screen />);
        const region = screen.getByRole("region");
        expect(within(region).getByText(badge)).toBeTruthy();
        expect(region.textContent).not.toMatch(/simulated\./);
        unmount();
      }
    }
  });

  it("replace a placeholder that exports the same names, all empty", () => {
    expect({ ...production }).toEqual({ DemoSessions: null, DemoAuditEvents: null });
  });
});
