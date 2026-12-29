import { describe, expect, it } from "vitest";
import { fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { Api } from "../../shared/api";
import { SignedInContext } from "../../shared/session";
import { CapabilitiesContext, capabilitiesFrom } from "../../shared/capabilities";
import { fakeApi } from "../../test-helpers";
import { Accounts } from "./Accounts";

const page = (items: unknown[]) => ({ body: { items, page: 1, pageSize: 20, totalItems: items.length } });
const ssh = { id: "acc_ssh", name: "database", username: "operator", targetHost: "db.example:22", protocol: "ssh", rotationPolicy: "manual", createdAt: "2026-12-01T10:00:00Z", commandPolicy: { rules: [], otherwise: "allow" } };
const withRules = { ...ssh, commandPolicy: { rules: [{ command: "reboot", outcome: "deny" }, { command: "passwd", outcome: "alert" }], otherwise: "allow" } };
const put = "PUT /vault/accounts/acc_ssh/command-policy";
const trial = "POST /vault/accounts/acc_ssh/command-policy/trial";
const answer = (over: object) => ({ effect: "sent", rule: 0, otherwise: false, unreadable: "", open: false, ...over });

function show(api: Api, allowed = true) {
  render(
    <SignedInContext.Provider value={{ api, who: null, signOut: () => {} }}>
      <CapabilitiesContext.Provider value={capabilitiesFrom("ready", { "accounts.list": true, "accounts.commandPolicy": allowed })}>
        <Accounts />
      </CapabilitiesContext.Provider>
    </SignedInContext.Provider>,
  );
  fireEvent.mouseDown(screen.getByRole("tab", { name: /Comptes/ }), { button: 0 });
}

async function openDialog(routes: Parameters<typeof fakeApi>[0], account: object = ssh) {
  const fake = fakeApi({ "GET /vault/accounts": page([account]), ...routes });
  show(fake.api);
  fireEvent.click(await screen.findByRole("button", { name: "Commandes" }));
  return { ...fake, form: within(await screen.findByRole("dialog")) };
}

const type = (field: HTMLElement, value: string) => fireEvent.change(field, { target: { value } });

describe("ADR-0228 command policy of an account", () => {
  it("saves the rules in their order and says that a refusal changes the terminal", async () => {
    const { calls, form } = await openDialog({ [put]: { body: {} } });
    expect(form.getByText("Aucune règle.")).toBeTruthy();
    expect(form.queryByText(/Cette politique peut refuser/)).toBeNull();
    for (const [i, command] of ["systemctl stop", "passwd"].entries()) {
      fireEvent.click(form.getByRole("button", { name: "Ajouter une règle" }));
      type(form.getByLabelText(`Règle ${i + 1} : commande`), command);
    }
    expect(form.getByText(/Cette politique peut refuser/)).toBeTruthy();
    type(form.getByLabelText("Règle 2 : issue"), "alert");
    type(form.getByLabelText("Toute autre commande"), "deny");
    fireEvent.click(form.getByRole("button", { name: "Enregistrer la politique" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(screen.getByText("acc_ssh : politique de commande enregistrée")).toBeTruthy();
    expect(calls.find((c) => c.method === "PUT")).toMatchObject({
      path: "/vault/accounts/acc_ssh/command-policy",
      body: { commandPolicy: { rules: [{ command: "systemctl stop", outcome: "deny" }, { command: "passwd", outcome: "alert" }], otherwise: "deny" } },
    });
  });

  it("warns for a list of permitted commands too, and not for signals alone", async () => {
    const { form } = await openDialog({}, withRules);
    expect(form.getByText(/Cette politique peut refuser/)).toBeTruthy();
    fireEvent.click(form.getByRole("button", { name: "Supprimer la règle 1" }));
    expect((form.getByLabelText("Règle 1 : commande") as HTMLInputElement).value).toBe("passwd");
    expect(form.queryByText(/Cette politique peut refuser/)).toBeNull();
    type(form.getByLabelText("Toute autre commande"), "deny");
    expect(form.getByText(/Cette politique peut refuser/)).toBeTruthy();
  });

  it("shows a line to approve as such, and saves it unchanged", async () => {
    const { calls, form } = await openDialog({ [put]: { body: {} }, [trial]: { body: { results: [answer({ effect: "reviewed", rule: 1 })] } } },
      { ...ssh, commandPolicy: { rules: [{ command: "reboot", outcome: "review" }], otherwise: "allow" } });
    expect((form.getByLabelText("Règle 1 : issue") as HTMLSelectElement).selectedOptions[0].textContent).toBe("Faire approuver");
    expect(form.getByText(/Cette politique peut refuser ou faire attendre/)).toBeTruthy();
    type(form.getByLabelText("Lignes à essayer, une par ligne"), "reboot");
    fireEvent.click(form.getByRole("button", { name: "Essayer" }));
    expect((await form.findByRole("listitem")).textContent).toBe("À approuverrebootrègle 1, reboot");
    fireEvent.click(form.getByRole("button", { name: "Enregistrer la politique" }));
    await waitFor(() => expect(calls.find((c) => c.method === "PUT")?.body).toEqual({ commandPolicy: { rules: [{ command: "reboot", outcome: "review" }], otherwise: "allow" } }));
  });

  it("keeps the field that is being typed in", async () => {
    const { form } = await openDialog({}, withRules);
    const field = form.getByLabelText("Règle 1 : commande");
    type(field, "poweroff");
    expect(form.getByLabelText("Règle 1 : commande")).toBe(field);
  });

  it("tries lines under the policy on screen, saves nothing, and forgets an answer that no longer holds", async () => {
    const { calls, form } = await openDialog({
      [trial]: { body: { results: [
        answer({}),
        answer({ effect: "refused", rule: 1 }),
        answer({ effect: "alerted", rule: 2, unreadable: "the name of a command is computed" }),
        answer({ effect: "refused", otherwise: true }),
        answer({ effect: "refused", unreadable: "a reason of tomorrow" }),
        answer({ open: true }),
        answer({ effect: "refused", unreadable: "it holds a letter outside ASCII, which a shell may take for a key" }),
      ] } },
    }, withRules);
    type(form.getByLabelText("Règle 1 : commande"), "poweroff");
    type(form.getByLabelText("Lignes à essayer, une par ligne"), "id\nsudo poweroff\npasswd; $X\n\necho )\nif true\nls é\n\n");
    fireEvent.click(form.getByRole("button", { name: "Essayer" }));
    const items = (await form.findAllByRole("listitem")).map((li) => li.textContent);
    expect(items).toEqual([
      "Transmiseid",
      "Refuséesudo poweroffrègle 1, poweroff",
      "Signaléepasswd; $Xrègle 2, passwd ; la session est marquée non vérifiée : nom de commande calculé",
      "Refusée(ligne vide)aucune règle ne permet une de ses commandes",
      "Refuséeecho )a reason of tomorrow",
      "Transmiseif truele shell attend la suite",
      "Refuséels élettre hors ASCII, qu'un shell peut prendre pour une touche",
    ]);
    expect(calls.filter((c) => c.method !== "GET")).toMatchObject([{ method: "POST", body: {
      commandPolicy: { rules: [{ command: "poweroff", outcome: "deny" }, { command: "passwd", outcome: "alert" }], otherwise: "allow" },
      lines: ["id", "sudo poweroff", "passwd; $X", "", "echo )", "if true", "ls é"],
    } }]);
    type(form.getByLabelText("Règle 1 : issue"), "alert");
    expect(form.queryAllByRole("listitem")).toEqual([]);
    fireEvent.click(form.getByRole("button", { name: "Essayer" }));
    await form.findAllByRole("listitem");
    type(form.getByLabelText("Lignes à essayer, une par ligne"), "ls");
    expect(form.queryAllByRole("listitem")).toEqual([]);
  });

  it("asks for a command and for lines before it asks the Vault", async () => {
    const { calls, form } = await openDialog({});
    const lines = form.getByLabelText("Lignes à essayer, une par ligne");
    fireEvent.click(form.getByRole("button", { name: "Essayer" }));
    expect(form.getByText("Écrivez au moins une ligne à essayer.")).toBeTruthy();
    type(lines, Array(21).fill("ls").join("\n"));
    fireEvent.click(form.getByRole("button", { name: "Essayer" }));
    expect(form.getByText("20 lignes au plus.")).toBeTruthy();
    type(lines, "ls");
    fireEvent.click(form.getByRole("button", { name: "Ajouter une règle" }));
    for (const name of ["Essayer", "Enregistrer la politique"]) {
      fireEvent.click(form.getByRole("button", { name }));
      expect(form.getByText("Chaque règle nomme une commande.")).toBeTruthy();
    }
    expect(calls.some((c) => c.method !== "GET")).toBe(false);
  });

  it("shows what the Vault refuses, and keeps the draft", async () => {
    const { form } = await openDialog({ [put]: { status: 400, body: { message: "rule 1: \"/sbin/reboot\" is a path" } } }, withRules);
    type(form.getByLabelText("Règle 1 : commande"), "/sbin/reboot");
    fireEvent.click(form.getByRole("button", { name: "Enregistrer la politique" }));
    expect(await form.findByText(/400/)).toBeTruthy();
    expect((form.getByLabelText("Règle 1 : commande") as HTMLInputElement).value).toBe("/sbin/reboot");
  });

  it("is offered on Kubernetes accounts too, and saved there", async () => {
    const pod = { ...withRules, id: "acc_pod", protocol: "kubernetes", kubernetes: { namespace: "shop", pod: "web-0", container: "app", command: ["/bin/sh"] } };
    const { calls, form } = await openDialog({ "PUT /vault/accounts/acc_pod/command-policy": { body: {} } }, pod);
    fireEvent.click(form.getByRole("button", { name: "Enregistrer la politique" }));
    await waitFor(() => expect(calls.find((c) => c.method === "PUT")?.path).toBe("/vault/accounts/acc_pod/command-policy"));
  });

  it("is offered on accounts with a shell only, and greyed without the right", async () => {
    const rdp = { ...ssh, id: "acc_rdp", protocol: "rdp" };
    show(fakeApi({ "GET /vault/accounts": page([rdp, ssh]) }).api, false);
    const buttons = await screen.findAllByRole("button", { name: "Commandes" });
    expect(buttons).toHaveLength(1);
    expect((buttons[0] as HTMLButtonElement).disabled).toBe(true);
  });
});
