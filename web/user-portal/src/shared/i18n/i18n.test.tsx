import { afterEach, describe, expect, it } from "vitest";
import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { LanguageSwitcher } from "./LanguageSwitcher";
import { changeLanguage, currentLanguage, languageStorageKey, readLanguage, useLanguage } from "./language";
import { missingEnglishTranslations } from "./index";
import { text } from "../text";

afterEach(() => {
  cleanup();
  changeLanguage("fr");
  window.localStorage.clear();
});

function TranslatedHeading() {
  useLanguage();
  return <h1>{text.home.title}</h1>;
}

describe("User Portal internationalisation", () => {
  it("has an English translation for every static French source string", () => {
    expect(missingEnglishTranslations()).toEqual([]);
  });

  it("defaults to French and reads only supported persisted languages", () => {
    expect(currentLanguage()).toBe("fr");
    expect(readLanguage({ getItem: () => "de" })).toBe("fr");
    expect(readLanguage({ getItem: () => "en" })).toBe("en");
    expect(readLanguage({ getItem: () => { throw new Error("blocked"); } })).toBe("fr");
  });

  it("translates dynamic messages and list labels as well as static text", () => {
    changeLanguage("en");
    expect(text.auth.oidc.withProvider("Example IDP")).toBe("Sign in with Example IDP");
    expect(text.auth.enroll.progress(2, 3)).toBe("Step 2 of 3");
    expect(text.home.accounts(2, 1, false)).toBe("2 available accounts, 1 requiring approval.");
    expect(text.resources.shown(2, 5)).toBe("2 accounts shown out of 5.");
    expect(text.sessions.remaining(4)).toBe("4 minutes remaining");
    expect(text.sessions.connectLabel("db-01")).toBe("Connect to the session on db-01");
    expect(text.sessions.openScreenLabel("db-01")).toBe("Open the session screen on db-01");
    expect(text.screenWorkspace.count(2, 4)).toBe("2 / 4 screens");
    expect(text.screenWorkspace.backgroundRecorded).toBe("Recording in background");
    expect(text.screenWorkspace.closeTab("db-01")).toBe("Close db-01 screen");
    expect(text.sessions.screenTitle("db-01")).toBe("Session screen on db-01");
    expect(text.sessions.terminateLabel("db-01")).toBe("Terminate the session on db-01");
    expect(text.sessions.confirmLabel("s-123")).toBe("Confirm termination of the session on s-123");
    expect(text.sessions.confirm("db-01")).toContain("Terminate the session on db-01?");
    expect(text.sessions.terminated("s-123")).toBe("Session s-123 has been terminated.");
    expect(text.sessions.errors.tooMany(12)).toBe("Too many actions in a short time. Try again in 12 seconds.");
    expect(text.commandReviews.reviewOf("reboot")).toBe("Line with reboot");
    expect(text.commandReviews.confirmApprove("alice", "db-01")).toBe("Approve exactly what is shown? It will run once, in the session of alice on db-01.");
    expect(text.commandReviews.errors.tooMany(12)).toBe("Too many actions in a short time: try again in 12 s.");
    expect(text.screen.end("session_revoked")).toBe("The session was revoked.");
    expect(text.screen.clipboard.counter(3, 100)).toContain("3 / 100 characters");
    expect(text.requests.justificationHelp(10)).toBe("At least 10 characters: what you plan to do, and why.");
    expect(text.requests.granted("10:30")).toBe("Access granted until 10:30.");
    expect(text.requests.pending("10:30")).toContain("awaiting a decision no later than 10:30");
    expect(text.requests.invalid.justification(10)).toBe("Justification must be at least 10 characters.");
    expect(text.requests.invalid.duration(90)).toBe("Enter a whole number of minutes, from 1 to 90.");
    expect(text.requests.timelineLabel("r-1")).toBe("Timeline for request r-1");
    expect(text.requests.errors.tooFast(5)).toBe("Too many requests in a short time. Try again in 5 seconds.");
    expect(text.approvals.requestOn("prod-db")).toBe("Request for prod-db");
    expect(text.approvals.approveLabel("r-1")).toBe("Approve request r-1");
    expect(text.approvals.rejectLabel("r-1")).toBe("Reject request r-1");
    expect(text.approvals.confirmApprove("prod-db")).toContain("Approve access to prod-db?");
    expect(text.approvals.confirmReject("prod-db")).toContain("Reject the access request for prod-db?");
    expect(text.approvals.approved("r-1")).toContain("Request r-1 approved");
    expect(text.approvals.rejected("r-1")).toBe("Request r-1 rejected.");
    expect(text.ticket.intro("s-123")).toContain("Session s-123.");
    expect(text.activity.days(7)).toBe("Last 7 days");
    expect(text.activity.empty(7)).toBe("No activity in the last 7 days.");
    expect(text.activity.caption(7)).toContain("Your activity over the last 7 days");
    expect(text.activity.truncated(30)).toContain("Only the 200 most recent events");
    expect(text.activity.busy(8)).toContain("Try again in 8 seconds");
    expect(text.profile.keyCount(2)).toBe("2 keys");
    expect(text.profile.keyN(2)).toBe("Key 2");
    expect(text.profile.devices.renameAria("YubiKey")).toBe("Rename YubiKey");
    expect(text.profile.recovery.left(3)).toBe("3 of 10 recovery codes remaining");
    expect(text.screen.liveUntil(new Date("2026-12-07T10:00:00Z"))).toContain("Session recorded until");
    expect(text.auth.panel.title.join(" ")).toBe("Your privileged access. With trust built in.");
  });

  it.each([
    ["session_ended", "The session has ended."],
    ["session_revoked", "The session was revoked."],
    ["session_expired", "The session expired."],
    ["recording_unavailable", "The recording is unavailable: the session was not opened."],
    ["recording_lost", "The recording was lost: the session was disconnected."],
    ["input_invalid", "An input was rejected: the session was disconnected."],
    ["target_unreachable", "The target did not respond or refused the connection."],
    ["pin_missing", "The target is not recognised for this account: no secret was sent. Contact your account administrator."],
    ["pin_mismatch", "The target did not present the expected certificate: no secret was sent. Contact your account administrator."],
    ["tls_required", "The target does not accept an encrypted connection. Contact your account administrator."],
    ["nla_required", "The target does not accept the required authentication. Contact your account administrator."],
    ["protocol_version_unsupported", "The target protocol version is not supported."],
    ["codec_unsupported", "The target uses an unsupported encoding."],
    ["ticket_invalid", "This attachment is no longer valid: reopen the screen."],
    ["target_auth_failed", "The target rejected the account credentials. Contact your account administrator."],
    ["kerberos_failed", "Kerberos authentication failed. Contact your account administrator."],
    ["site_unreachable", "The site of the target does not answer. Try again later, or tell an administrator."],
    ["proxy_stopping", "The bastion is restarting. Reopen the screen in a moment."],
  ])("translates the session end reason %s", (code, expected) => {
    changeLanguage("en");
    expect(text.screen.end(code)).toBe(expected);
  });

  it("changes the whole subscribed UI immediately and remembers only the locale", () => {
    render(<><LanguageSwitcher /><TranslatedHeading /></>);
    expect(screen.getByRole("heading", { name: "Mon espace" })).toBeTruthy();
    fireEvent.change(screen.getByLabelText("Langue"), { target: { value: "en" } });
    expect(screen.getByRole("heading", { name: "My workspace" })).toBeTruthy();
    expect(document.documentElement.lang).toBe("en");
    expect(window.localStorage.getItem(languageStorageKey)).toBe("en");
    expect(window.localStorage.length).toBe(1);
    fireEvent.change(screen.getByLabelText("Language"), { target: { value: "fr" } });
    expect(screen.getByRole("heading", { name: "Mon espace" })).toBeTruthy();
    expect(document.documentElement.lang).toBe("fr");
  });
});
