import { act, cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { NativeDatabaseClient, hasNativeDatabaseClient, nativeDatabaseCommand, readNativeDatabaseTicket, type NativeDatabaseLabels } from "@openbastion/ui";
import { ApiError } from "../../shared/api";
import fr from "../../shared/i18n/locales/fr";

afterEach(() => { cleanup(); vi.useRealTimers(); });

const answer = () => ({ protocol: "postgresql", proxyEndpoint: "bastion.example.org:5433", ticket: "T".repeat(43), expiresAt: new Date(Date.now() + 300_000).toISOString(), databaseUser: "app", databaseName: "shop" });
const labels = fr.workbench.native as NativeDatabaseLabels;
const show = (request: () => Promise<unknown>) => render(<NativeDatabaseClient request={request} describe={(p) => (p instanceof ApiError ? `refus ${p.status}` : "refus")} labels={labels} locale="fr-FR" />);
const button = () => screen.getByRole("button", { name: labels.open });

describe("a database client of the person's own (ADR-0139)", () => {
  it("asks on a click only, and keeps the ticket out of the command", async () => {
    const request = vi.fn(async () => answer());
    show(request);
    expect(request).not.toHaveBeenCalled();
    const open = button();
    fireEvent.click(open);
    fireEvent.click(open);
    const command = await screen.findByText('psql "host=bastion.example.org port=5433 user=app dbname=shop sslmode=verify-full"');
    expect(request).toHaveBeenCalledTimes(1);
    expect(command.textContent).not.toContain("T".repeat(43));
    expect(screen.getByTestId("native-ticket").textContent).toBe("T".repeat(43));
    expect(Object.keys(localStorage).length + Object.keys(sessionStorage).length).toBe(0);
    fireEvent.click(screen.getByRole("button", { name: labels.hide }));
    expect(screen.queryByTestId("native-ticket")).toBeNull();
  });

  it("forgets the ticket when it ends", async () => {
    vi.useFakeTimers();
    show(async () => answer());
    await act(async () => { fireEvent.click(button()); });
    expect(screen.getByTestId("native-ticket")).toBeTruthy();
    act(() => { vi.advanceTimersByTime(300_001); });
    expect(screen.queryByTestId("native-ticket")).toBeNull();
  });

  it("says a refusal, and shows nothing of an answer outside its contract", async () => {
    show(async () => { throw new ApiError(409, "internal words"); });
    fireEvent.click(button());
    await screen.findByText("refus 409");
    cleanup();
    show(async () => ({ ...answer(), proxyEndpoint: "bastion.example.org:5433; rm -rf ~" }));
    fireEvent.click(button());
    await screen.findByText(labels.invalid);
    expect(document.body.textContent).not.toContain("T".repeat(43));
  });

  it("takes nothing that is not the ticket of an engine it knows", () => {
    expect(readNativeDatabaseTicket(answer())).toMatchObject({ engine: "postgresql", host: "bastion.example.org", port: 5433, user: "app", database: "shop" });
    expect(readNativeDatabaseTicket({ ...answer(), proxyEndpoint: "[2001:db8::1]:5433" })?.host).toBe("2001:db8::1");
    for (const wrong of [{ protocol: "ssh" }, { protocol: "toString" }, { protocol: ["redis"] }, { protocol: undefined }, { ticket: "" }, { ticket: "a b".repeat(10) }, { databaseUser: "" }, { databaseName: undefined }, { databaseUser: "a\nb" }, { databaseUser: "a\u202eb" }, { expiresAt: "soon" }, { proxyEndpoint: "db" }, { proxyEndpoint: "db:0" }, { proxyEndpoint: "db:70000" }, { proxyEndpoint: "$(id):5433" }]) {
      expect(readNativeDatabaseTicket({ ...answer(), ...wrong }), JSON.stringify(wrong)).toBeNull();
    }
    for (const wrong of [null, "x", [], 3]) expect(readNativeDatabaseTicket(wrong)).toBeNull();
  });

  it("writes a name with anything in it as one argument, that no shell reads", () => {
    const t = { ...readNativeDatabaseTicket(answer())!, user: "o'neil", database: "$(id) \\x" };
    expect(nativeDatabaseCommand(t)).toBe(String.raw`psql 'host=bastion.example.org port=5433 user='\''o\'\''neil'\'' dbname='\''$(id) \\x'\'' sslmode=verify-full'`);
    expect(nativeDatabaseCommand({ ...t, engine: "mysql" })).toBe(String.raw`mysql --host=bastion.example.org --port=5433 --user='o'\''neil' --database='$(id) \x' --ssl-mode=VERIFY_IDENTITY --password`);
    expect(nativeDatabaseCommand({ ...t, engine: "mongodb" })).toBe(String.raw`mongosh 'mongodb://bastion.example.org:5433/%24(id)%20%5Cx?tls=true&maxPoolSize=1' --username='o'\''neil' --authenticationMechanism=PLAIN`);
    expect(nativeDatabaseCommand({ ...t, engine: "mongodb", host: "2001:db8::1", user: "app", database: "shop" })).toBe('mongosh "mongodb://[2001:db8::1]:5433/shop?tls=true&maxPoolSize=1" --username=app --authenticationMechanism=PLAIN');
    expect(nativeDatabaseCommand({ ...t, engine: "sqlserver" })).toBe(String.raw`sqlcmd -S "tcp:bastion.example.org,5433" -U 'o'\''neil' -d '$(id) \x' -N`);
    expect(nativeDatabaseCommand({ ...t, engine: "sqlserver", user: "app", database: "shop" })).toBe('sqlcmd -S "tcp:bastion.example.org,5433" -U app -d shop -N');
    expect(nativeDatabaseCommand({ ...t, engine: "redis" })).toBe(String.raw`redis-cli --tls -h bastion.example.org -p 5433 --sni bastion.example.org --user 'o'\''neil' --askpass`);
  });

  it("writes the command of each engine, and says how its client checks the server", async () => {
    expect(["postgresql", "mysql", "redis", "mongodb", "sqlserver", "ssh"].map(hasNativeDatabaseClient)).toEqual([true, true, true, true, true, false]);
    show(async () => ({ ...answer(), protocol: "redis", databaseName: "3" }));
    fireEvent.click(button());
    await screen.findByText("redis-cli --tls -h bastion.example.org -p 5433 --sni bastion.example.org --user app --askpass -n 3");
    expect(document.body.textContent).toContain(labels.engines.redis.certificate);
    expect(document.body.textContent).not.toContain(labels.engines.postgresql.certificate);
  });
});
