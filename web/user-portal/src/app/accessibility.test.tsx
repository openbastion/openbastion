import { afterEach, describe, expect, it } from "vitest";
import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import axe from "axe-core";
import { Api } from "../shared/api";
import { changeLanguage } from "../shared/i18n/language";
import { App } from "./App";

const encode = (value: unknown) => btoa(JSON.stringify(value)).replace(/=+$/, "").replace(/\+/g, "-").replace(/\//g, "_");
const token = `${encode({ alg: "HS256" })}.${encode({ sub: "user-a11y", username: "a11y", roles: ["operator"], exp: 9999999999 })}.sig`;

function portalApi() {
  return new Api(async (input, init) => {
    if (input === "/auth/login" && init?.method === "POST") {
      return new Response(JSON.stringify({ accessToken: token }), { status: 200 });
    }
    if (input === "/me/accounts") {
      return new Response(JSON.stringify({ accounts: [], truncated: false }), { status: 200 });
    }
    return new Response("not found", { status: 404 });
  });
}

async function expectNoAxeViolations(container: HTMLElement) {
  // jsdom cannot calculate rendered color contrast. That criterion is reserved for a real-browser
  // audit; all other axe rules in the selected WCAG tags remain enabled here.
  const results = await axe.run(container, { rules: { "color-contrast": { enabled: false } } });
  const report = results.violations.map((violation) => ({
    id: violation.id,
    impact: violation.impact,
    help: violation.help,
    nodes: violation.nodes.map((node) => ({ target: node.target, summary: node.failureSummary })),
  }));
  expect(report, JSON.stringify(report, null, 2)).toEqual([]);
}

afterEach(() => {
  cleanup();
  changeLanguage("fr");
  window.localStorage.clear();
});

describe("User Portal accessibility baseline (WCAG 2.2 AA automated checks)", () => {
  it("has no axe violations on the French sign-in screen", async () => {
    const { container } = render(<App api={portalApi()} />);
    expect(await screen.findByRole("heading", { name: "Connexion au portail" })).toBeTruthy();
    await expectNoAxeViolations(container);
  });

  it("checks every delivered self-service route in French and English", async () => {
    const { container } = render(<App api={portalApi()} />);
    fireEvent.change(screen.getByLabelText("Identifiant"), { target: { value: "a11y" } });
    fireEvent.click(screen.getByRole("button", { name: "Continuer" }));
    fireEvent.change(screen.getByLabelText("Mot de passe"), { target: { value: "not-a-real-password" } });
    fireEvent.click(screen.getByRole("button", { name: "Se connecter" }));
    expect(await screen.findByRole("heading", { name: "Mon espace", level: 1 })).toBeTruthy();

    const skipLink = screen.getByRole("link", { name: "Aller au contenu" });
    expect(skipLink.getAttribute("href")).toBe("#main-content");
    expect(document.getElementById("main-content")).not.toBeNull();
    const collapse = screen.getByRole("button", { name: "Replier la navigation" });
    expect(collapse.getAttribute("aria-controls")).toBe("portal-navigation");
    expect(document.getElementById(collapse.getAttribute("aria-controls")!)).not.toBeNull();

    const routes = [
      { nav: "Ressources", heading: "Mes ressources" },
      { nav: "Demandes", heading: "Demander un accès" },
      { nav: "Sessions", heading: "Mes sessions" },
      { nav: "Approbations", heading: "Demandes à décider" },
      { nav: "Activité", heading: "Mon activité" },
      { nav: "Notifications", heading: "Notifications" },
      { nav: "Sécurité", heading: "Sécurité" },
      { nav: "Profil", heading: "Mon profil" },
    ];
    for (const route of routes) {
      fireEvent.click(screen.getByRole("button", { name: route.nav }));
      expect(await screen.findByRole("heading", { name: route.heading, level: 1 })).toBeTruthy();
      await expectNoAxeViolations(container);
    }

    fireEvent.change(screen.getByLabelText("Langue"), { target: { value: "en" } });
    const englishRoutes = [
      { nav: "Resources", heading: "My resources" },
      { nav: "Requests", heading: "Request access" },
      { nav: "Sessions", heading: "My sessions" },
      { nav: "Approvals", heading: "Requests to review" },
      { nav: "Activity", heading: "My activity" },
      { nav: "Notifications", heading: "Notifications" },
      { nav: "Security", heading: "Security" },
      { nav: "Profile", heading: "My profile" },
    ];
    for (const route of englishRoutes) {
      fireEvent.click(screen.getByRole("button", { name: route.nav }));
      expect(await screen.findByRole("heading", { name: route.heading, level: 1 })).toBeTruthy();
      await expectNoAxeViolations(container);
    }
  });

  it("has no axe violations on the authenticated shell in French and English", async () => {
    const { container } = render(<App api={portalApi()} />);
    fireEvent.change(screen.getByLabelText("Identifiant"), { target: { value: "a11y" } });
    fireEvent.click(screen.getByRole("button", { name: "Continuer" }));
    fireEvent.change(screen.getByLabelText("Mot de passe"), { target: { value: "not-a-real-password" } });
    fireEvent.click(screen.getByRole("button", { name: "Se connecter" }));
    expect(await screen.findByRole("heading", { name: "Mon espace" })).toBeTruthy();
    await expectNoAxeViolations(container);

    fireEvent.change(screen.getByLabelText("Langue"), { target: { value: "en" } });
    expect(await screen.findByRole("heading", { name: "My workspace", level: 1 })).toBeTruthy();
    await expectNoAxeViolations(container);
  });
});
