import { describe, expect, it, vi } from "vitest";
import { act, fireEvent, render, screen, waitFor } from "@testing-library/react";
import postcss from "postcss";
import tailwind from "@tailwindcss/postcss";
import { AuthFlow, AuthShell, AuthText, PanelText, PortalKind } from "@openbastion/auth-ui";

// ADR-0168: one sign-in page for both applications. What the rendering bench cannot say: every
// class the page renders is a utility the token theme compiles (a typo in an arbitrary value draws
// nothing), and an application differs from the other by one attribute, never by a colour.
const cwd = (globalThis as unknown as { process: { cwd(): string } }).process.cwd();
const entry = `${cwd}/src/app/tailwind-probe.css`;
const selectorOf = (name: string) => "." + name.replace(/[^A-Za-z0-9_-]/g, (c) => `\\${c}`);

const panel: PanelText = {
  aria: "Présentation",
  brand: "OpenBastion",
  product: "PRIVILEGED ACCESS",
  eyebrow: "SECURE ACCESS",
  title: ["Ligne une.", "Ligne deux."],
  description: "Description.",
  securityTitle: "Garanties",
  guarantees: ["Une", "Deux"],
  footer: ["CONTEXTE", "Déploiement", "Licence"],
};

const text = (badge: string): AuthText => ({
  shell: { brand: "OpenBastion", badge, subtitle: "Sous-titre" },
  login: {
    eyebrow: "ACCÈS SÉCURISÉ",
    title: "Connexion",
    subtitle: "Accédez à votre espace.",
    orWithAccount: "ou avec votre compte",
    identifier: "Identifiant",
    continue: "Continuer",
    password: "Mot de passe",
    showPassword: "Afficher",
    hidePassword: "Masquer",
    capsLock: "Majuscules",
    changeIdentifier: "Changer",
    submit: "Se connecter",
    working: "Connexion…",
    assurance: "Vérification supplémentaire.",
  },
  secondFactor: {} as AuthText["secondFactor"],
  enroll: {} as AuthText["enroll"],
});

function page(portal: PortalKind, badge: string) {
  return (
    <AuthShell portal={portal} panel={panel} language={<span>fr</span>} help="Aide" legal={<a href="/x">Mentions</a>}>
      <AuthFlow
        portal={portal}
        text={text(badge)}
        signIn={vi.fn()}
        challengeOf={() => null}
        post={vi.fn()}
        renderError={() => null}
        onToken={vi.fn()}
        before={<button type="button">Fournisseur</button>}
        sources={{ legend: "Compte", options: [{ value: "ldap:", label: "Annuaire" }, { value: "local", label: "Local" }], value: "local", onChange: vi.fn() }}
        remember={{ label: "Se souvenir", initialIdentifier: "", checked: false, onChange: vi.fn() }}
      />
    </AuthShell>
  );
}

function classesOf(container: HTMLElement): string[] {
  const names = new Set<string>();
  // An icon's own classes (the "accent" of @openbastion/icons) are SVG's, not the theme's.
  container.querySelectorAll("[class]").forEach((el) => el.closest("svg") || el.classList.forEach((c) => names.add(c)));
  return [...names];
}

describe("the shared sign-in page (ADR-0168)", () => {
  it("tells the applications apart by data-portal alone: the same classes, the accent from the tokens", () => {
    const admin = render(page("admin-ui", "Badge"));
    const adminClasses = classesOf(admin.container).sort();
    expect(admin.container.querySelector("main")?.dataset.portal).toBe("admin");
    admin.unmount();
    const user = render(page("user-portal", "Badge"));
    expect(user.container.querySelector("main")?.dataset.portal).toBe("user");
    expect(classesOf(user.container).sort()).toEqual(adminClasses);
    // No state colour standing in for an application, and no colour written in a class.
    expect(adminClasses.filter((c) => /warning|#|rgb|hsl/.test(c))).toEqual([]);
  });

  it("renders, in both steps, only classes the token theme compiles", async () => {
    const { container } = render(page("admin-ui", "Badge"));
    const names = new Set(classesOf(container));
    fireEvent.change(screen.getByLabelText("Identifiant"), { target: { value: "alice" } });
    fireEvent.click(screen.getByRole("button", { name: "Continuer" }));
    classesOf(container).forEach((c) => names.add(c));
    expect(names.size).toBeGreaterThan(80);
    const source = `@import "./tailwind.css";\n@source not "../..";\n@source inline(${JSON.stringify([...names].join(" "))});\n`;
    const css = (await postcss([tailwind()]).process(source, { from: entry })).css;
    expect([...names].filter((n) => !css.includes(selectorOf(n)))).toEqual([]);
  });

  it("keeps the application's accent on hover: the primary variant's hover gives way (ADR-0168)", () => {
    render(page("admin-ui", "Badge"));
    fireEvent.change(screen.getByLabelText("Identifiant"), { target: { value: "alice" } });
    const classes = screen.getByRole("button", { name: "Continuer" }).className.split(" ");
    expect(classes).toContain("[&:hover:not(:disabled)]:bg-login-primary-strong");
    // No hover of the theme's accent left behind: it is more specific than a plain hover: and won.
    expect(classes.filter((c) => /hover.*(accent|on-accent)/.test(c))).toEqual([]);
  });

  it("hovers every button of the card on the page's tokens, never the theme's, in both steps", () => {
    const { container } = render(page("admin-ui", "Badge"));
    const hovers = new Set<string>();
    const read = () => container.querySelectorAll("button").forEach((b) => b.classList.forEach((c) => c.includes("hover") && hovers.add(c)));
    read();
    fireEvent.change(screen.getByLabelText("Identifiant"), { target: { value: "alice" } });
    fireEvent.click(screen.getByRole("button", { name: "Continuer" }));
    read();
    // The theme's tokens turn dark in the dark theme; the sign-in page stays light (ADR-0168 § 3).
    const fromTheTheme = [...hovers].filter((c) => /:(bg|text|border)-/.test(c) && !/:(bg|text|border)-(login-|transparent)/.test(c));
    expect(fromTheTheme).toEqual([]);
  });

  it("keeps a disabled button's colours under the pointer: styles.css's button:hover would win over a utility", () => {
    const { container } = render(page("admin-ui", "Badge"));
    fireEvent.change(screen.getByLabelText("Identifiant"), { target: { value: "alice" } });
    fireEvent.click(screen.getByRole("button", { name: "Continuer" }));
    // Every button of the card, at rest and disabled, says what its background is under the pointer.
    const buttons = [...container.querySelectorAll("form button")];
    expect(buttons.length).toBeGreaterThan(1);
    for (const b of buttons) expect([...b.classList].filter((c) => c.startsWith("[&:hover:disabled]:bg-")), b.textContent ?? "").toHaveLength(1);
  });

  it("offers the directory, the providers and the remembered identifier in the first step, the password in the second", () => {
    render(page("admin-ui", "Badge"));
    const providers = screen.getByRole("button", { name: "Fournisseur" });
    const form = screen.getByRole("form", { name: "Connexion" });
    expect(Boolean(providers.compareDocumentPosition(form) & Node.DOCUMENT_POSITION_FOLLOWING)).toBe(true);
    expect(screen.getByRole("group", { name: "Compte" })).toBeTruthy();
    expect(screen.getByRole("checkbox", { name: "Se souvenir" })).toBeTruthy();
    expect(screen.queryByLabelText("Mot de passe")).toBeNull();
    fireEvent.change(screen.getByLabelText("Identifiant"), { target: { value: "alice" } });
    fireEvent.click(screen.getByRole("button", { name: "Continuer" }));
    expect(screen.getByLabelText("Mot de passe")).toBeTruthy();
    expect(screen.queryByRole("group", { name: "Compte" })).toBeNull();
  });

  // The wait of the server's login budget (429, Retry-After): the page waits as long, says it, and
  // keeps no count of its own. Any identifier goes to the password: the page checks none alone.
  it("waits as long as a 429 says, on the page's tokens, and keeps no lock of its own", async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    try {
      const refusal = Object.assign(new Error("too many"), { wait: 61 });
      const signIn = vi.fn().mockRejectedValueOnce(refusal).mockRejectedValueOnce(new Error("wrong")).mockResolvedValue("tok");
      const onToken = vi.fn();
      const { container } = render(
        <AuthShell portal="admin-ui">
          <AuthFlow
            portal="admin-ui"
            text={{ ...text("Badge"), login: { ...text("Badge").login, retryIn: "Trop de tentatives. Réessayez dans {time}." } }}
            signIn={signIn}
            challengeOf={() => null}
            post={vi.fn()}
            renderError={(err) => <p role="alert">{String((err as Error).message)}</p>}
            onToken={onToken}
            retryAfterOf={(err) => (err as { wait?: number }).wait}
          />
        </AuthShell>,
      );
      // A local name, without "@": the password step, as before.
      fireEvent.change(screen.getByLabelText("Identifiant"), { target: { value: "operator" } });
      fireEvent.click(screen.getByRole("button", { name: "Continuer" }));
      fireEvent.change(screen.getByLabelText("Mot de passe"), { target: { value: "pw" } });
      fireEvent.click(screen.getByRole("button", { name: "Se connecter" }));

      const status = await screen.findByRole("status");
      expect(status.textContent).toContain("Trop de tentatives. Réessayez dans 1:01.");
      expect(screen.queryByRole("alert")).toBeNull(); // the wait says it; not twice
      fireEvent.change(screen.getByLabelText("Mot de passe"), { target: { value: "pw" } });
      const submit = screen.getByRole("button", { name: "Se connecter" }) as HTMLButtonElement;
      expect(submit.disabled).toBe(true);
      // One second per render: each tick schedules the next.
      const tick = async (seconds: number) => {
        for (let i = 0; i < seconds; i++) {
          await act(async () => {
            await vi.advanceTimersByTimeAsync(1000);
          });
        }
      };
      await tick(2);
      expect(status.querySelector('span[aria-hidden="true"]')?.textContent).toContain("0:59");
      // The classes of this state compile too, and none is a colour of its own.
      const names = classesOf(container);
      expect(names).toContain("motion-safe:animate-shake");
      expect(names.filter((n) => /amber|warning|red-|#/.test(n))).toEqual([]);
      const source = `@import "./tailwind.css";\n@source not "../..";\n@source inline(${JSON.stringify(names.join(" "))});\n`;
      const css = (await postcss([tailwind()]).process(source, { from: entry })).css;
      expect(names.filter((n) => !css.includes(selectorOf(n)))).toEqual([]);
      expect(css).toContain("var(--ob-motion-shake)");

      await tick(59);
      expect(screen.queryByRole("status")).toBeNull();
      expect(submit.disabled).toBe(false);
      // A refusal without a wait locks nothing: the server's budget is the only lock.
      fireEvent.click(submit);
      expect((await screen.findByRole("alert")).textContent).toBe("wrong");
      fireEvent.change(screen.getByLabelText("Mot de passe"), { target: { value: "pw" } });
      expect((screen.getByRole("button", { name: "Se connecter" }) as HTMLButtonElement).disabled).toBe(false);
      fireEvent.click(screen.getByRole("button", { name: "Se connecter" }));
      await waitFor(() => expect(onToken).toHaveBeenCalledWith("tok"));
    } finally {
      vi.useRealTimers();
    }
  });
});
