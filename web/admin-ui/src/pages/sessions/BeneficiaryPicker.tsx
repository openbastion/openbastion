import { useEffect, useRef, useState } from "react";
import { Alert, Button, FormField, Input, Select } from "@openbastion/ui";
import { useCapabilities } from "../../shared/capabilities";
import { useAppTranslation } from "../../shared/i18n";
import { useSignedIn } from "../../shared/session";
import { refusalText, validUserPage, type UserAccount } from "../accounts/userAccounts";

type Found = { people: UserAccount[]; more: boolean };

// The person a session is opened for (ADR-0207), chosen from the directory search of ADR-0229, under
// its own right (users.read). Without that right the identifier is typed: the Broker checks the
// person either way, and this list grants nothing.
export function BeneficiaryPicker({ value, onChange, error }: { value: string; onChange: (id: string) => void; error?: string }) {
  const { t } = useAppTranslation();
  const { api, who } = useSignedIn();
  const { can } = useCapabilities();
  const [text, setText] = useState("");
  const [found, setFound] = useState<Found>();
  const [searching, setSearching] = useState(false);
  const [failure, setFailure] = useState<string>();
  const latest = useRef(0);
  useEffect(() => () => { latest.current += 1; }, []);

  if (!can("users.read")) {
    return (
      <FormField id="session-request-beneficiary" label={t("sessions.onBehalf.person")} description={t("sessions.onBehalf.personIdHelp")} error={error} required>
        <Input value={value} onChange={(event) => onChange(event.target.value)} maxLength={128} autoComplete="off" />
      </FormField>
    );
  }

  async function search() {
    const request = ++latest.current;
    setSearching(true);
    setFailure(undefined);
    // The person chosen before may not be in the next answer: nobody stays chosen out of sight.
    setFound(undefined);
    onChange("");
    try {
      const query = new URLSearchParams({ page: "1", state: "active" });
      if (text.trim()) query.set("q", text.trim());
      const page = await api.request<unknown>("GET", `/directory/users/search?${query.toString()}`);
      if (request !== latest.current) return;
      if (!validUserPage(page, 1)) throw new Error("not a page of accounts");
      setFound({ people: page.items.filter((person) => person.id !== who?.sub), more: page.totalItems > page.items.length });
    } catch (err) {
      if (request === latest.current) setFailure(refusalText(err, t));
    } finally {
      if (request === latest.current) setSearching(false);
    }
  }

  return (
    <>
      <FormField id="session-request-person-search" label={t("sessions.onBehalf.search")} description={t("sessions.onBehalf.searchHelp")}>
        <Input
          type="search"
          maxLength={128}
          value={text}
          onChange={(event) => setText(event.target.value)}
          // Enter looks the person up; it never sends the request.
          onKeyDown={(event) => { if (event.key === "Enter") { event.preventDefault(); void search(); } }}
        />
      </FormField>
      <Button type="button" className="self-center justify-self-start" disabled={searching} onClick={() => void search()}>{t(searching ? "sessions.onBehalf.searching" : "sessions.onBehalf.searchAction")}</Button>
      {failure ? <Alert tone="danger">{failure}</Alert> : null}
      <FormField
        id="session-request-beneficiary"
        label={t("sessions.onBehalf.person")}
        description={!found ? t("sessions.onBehalf.personHelp") : found.people.length === 0 ? t("sessions.onBehalf.nobody") : found.more ? t("sessions.onBehalf.more") : undefined}
        error={error}
        required
      >
        <Select value={value} disabled={!found?.people.length} onChange={(event) => onChange(event.target.value)}>
          <option value="">{t("sessions.onBehalf.choose")}</option>
          {found?.people.map((person) => <option key={person.id} value={person.id}>{person.displayName || person.username} ({person.username})</option>)}
        </Select>
      </FormField>
    </>
  );
}
