import { useMemo, useState } from "react";
import { Badge, Button, Callout, EmptyState, Input, Label, Modal, Select, Surface, TabList } from "../design/ui";
import { PageHeader } from "../components/PageHeader";
import {
  TARGETS,
  TARGET_FAMILY_TABS,
  TARGET_KIND_LABEL,
  TARGET_STATE_LABEL,
  TARGET_STATE_TONE,
  type InventoryTarget,
  type TargetState,
} from "../fixtures/governance";

type Notice = { tone: "success" | "warning" | "info"; text: string };
type LaunchMode = "admin" | "assisted" | "breakglass";

const LAUNCH_MODE_LABEL: Record<LaunchMode, string> = {
  admin: "Session administrative / maintenance",
  assisted: "Session assistée / délégation",
  breakglass: "Procédure d'urgence (Break-Glass)",
};

export function InventoryScreen() {
  const [family, setFamily] = useState("all");
  const [text, setText] = useState("");
  const [states, setStates] = useState<Record<string, TargetState>>({});
  const [notice, setNotice] = useState<Notice | null>(null);
  const [launchTarget, setLaunchTarget] = useState<InventoryTarget | null>(null);
  const [launchMode, setLaunchMode] = useState<LaunchMode>("admin");
  const [protocol, setProtocol] = useState("rdp");
  const [executionIdentity, setExecutionIdentity] = useState("ephemeral_admin");
  const [justification, setJustification] = useState("");
  const [duration, setDuration] = useState("60");
  const [launched, setLaunched] = useState<string[]>([]);

  const stateOf = (target: InventoryTarget): TargetState => states[target.id] ?? target.state;

  const filtered = useMemo(() => {
    const needle = text.trim().toLowerCase();
    return TARGETS.filter((target) => {
      if (family !== "all" && target.family !== family) return false;
      if (needle && !`${target.name} ${target.endpoint} ${target.tags.join(" ")}`.toLowerCase().includes(needle)) {
        return false;
      }
      return true;
    });
  }, [family, text]);

  function testTarget(target: InventoryTarget) {
    setNotice({
      tone: "info",
      text: `Test de connectivité (simulé) — ${target.name} répond selon l'état ${TARGET_STATE_LABEL[stateOf(target)]}.`,
    });
  }

  function toggleMaintenance(target: InventoryTarget) {
    const current = stateOf(target);
    const next: TargetState = current === "maintenance" ? "online" : "maintenance";
    setStates((items) => ({ ...items, [target.id]: next }));
    setNotice({
      tone: next === "maintenance" ? "warning" : "success",
      text:
        next === "maintenance"
          ? `Maintenance (simulée) — ${target.name} n'accepte plus de nouvelles connexions ; les sessions en cours sont drainées.`
          : `Retour au service (simulé) — ${target.name} accepte de nouveau les connexions.`,
    });
  }

  function openLaunch(target: InventoryTarget) {
    setLaunchTarget(target);
    setLaunchMode("admin");
    setProtocol(target.kind === "gateway" ? "rdp" : target.kind === "db" ? "db" : target.kind === "k8s" ? "k8s" : "rdp");
    setExecutionIdentity("ephemeral_admin");
    setJustification("");
    setDuration("60");
  }

  function submitLaunch() {
    if (!launchTarget) return;
    const reference = justification.trim() || "non renseigné";
    setLaunched((items) => [...items, launchTarget.id]);
    setNotice({
      tone: launchMode === "breakglass" ? "warning" : "success",
      text: `${LAUNCH_MODE_LABEL[launchMode]} (simulée) — ${launchTarget.name} · motif « ${reference} », durée ${duration} min. La session apparaîtrait dans Sessions actives avec le badge ${launchMode === "breakglass" ? "Break-Glass" : "Admin-Initiated"}.`,
    });
    setLaunchTarget(null);
  }

  const launchAllowed = (target: InventoryTarget) => {
    const state = stateOf(target);
    return state === "online" || state === "degraded";
  };

  return (
    <div className="screen">
      <PageHeader
        eyebrow="Chapitre 11 · Pilotage"
        title="Inventaire des cibles & passerelles"
        subtitle="Cibles d'accès et points de passage par famille — données simulées."
        hints={[
          "Les états et tags des cibles sont mesurés côté serveur (ADR-0211) ; ici tout est simulé.",
          "Une session admin exige un motif, une identité d'exécution et un Step-Up MFA si la cible est sensible.",
        ]}
      />

      {notice ? (
        <Callout tone={notice.tone} role="status">
          {notice.text}
        </Callout>
      ) : null}

      <Surface>
        <div className="stack-sm">
          <TabList label="Familles de cibles" items={TARGET_FAMILY_TABS} value={family} onChange={setFamily} />
          <div className="filter-grid">
            <div className="field">
              <Label htmlFor="inventory-search">Rechercher</Label>
              <Input
                id="inventory-search"
                placeholder="Nom, endpoint, tag…"
                value={text}
                onChange={(event) => setText(event.target.value)}
              />
            </div>
          </div>
        </div>
      </Surface>

      {filtered.length === 0 ? (
        <EmptyState>
          <p>Aucune cible ne correspond à ce filtre.</p>
          <Button
            onClick={() => {
              setFamily("all");
              setText("");
            }}
          >
            Réinitialiser les filtres
          </Button>
        </EmptyState>
      ) : (
        <Surface className="surface--flush">
          <div className="table-wrap">
            <table className="table table--wide">
              <thead>
                <tr>
                  <th>Nom / identifiant</th>
                  <th>Type</th>
                  <th>Environnement &amp; tags</th>
                  <th>Endpoint / adresse</th>
                  <th>État</th>
                  <th>Charge / sessions</th>
                  <th>Actions</th>
                </tr>
              </thead>
              <tbody>
                {filtered.map((target) => {
                  const state = stateOf(target);
                  const allowed = launchAllowed(target);
                  return (
                    <tr key={target.id}>
                      <td>
                        <span className="table__primary mono">{target.name}</span>
                        <span className="table__secondary">
                          {target.version ? `v${target.version} · ` : ""}
                          vu {target.lastSeen}
                          {launched.includes(target.id) ? " · session admin ouverte (simulée)" : ""}
                        </span>
                      </td>
                      <td>{TARGET_KIND_LABEL[target.kind]}</td>
                      <td>
                        <span className="table__primary">{target.environment}</span>
                        <span className="table__secondary">{target.tags.join(" · ")}</span>
                      </td>
                      <td className="mono" style={{ fontSize: "0.78rem" }}>
                        {target.endpoint}
                      </td>
                      <td>
                        <Badge tone={TARGET_STATE_TONE[state]} dot>
                          {TARGET_STATE_LABEL[state]}
                        </Badge>
                      </td>
                      <td className="tabular">
                        {target.load !== undefined && target.maxSessions !== undefined
                          ? `${target.load} / ${target.maxSessions}`
                          : "—"}
                      </td>
                      <td>
                        <div className="row" style={{ flexWrap: "wrap", gap: "0.3rem" }}>
                          <Button size="sm" onClick={() => testTarget(target)}>
                            Tester
                          </Button>
                          <Button
                            size="sm"
                            variant="primary"
                            disabled={!allowed}
                            title={allowed ? undefined : "Cible indisponible pour une nouvelle session"}
                            onClick={() => openLaunch(target)}
                          >
                            Session admin
                          </Button>
                          <Button size="sm" variant="subtle" onClick={() => toggleMaintenance(target)}>
                            {state === "maintenance" ? "Remettre en service" : "Maintenance"}
                          </Button>
                        </div>
                      </td>
                    </tr>
                  );
                })}
              </tbody>
            </table>
          </div>
        </Surface>
      )}

      <Modal
        open={launchTarget !== null}
        onClose={() => setLaunchTarget(null)}
        title="Ouvrir une session admin"
        description={
          launchTarget ? (
            <>
              Cible <span className="mono">{launchTarget.name}</span> —{" "}
              {TARGET_STATE_LABEL[stateOf(launchTarget)]}. Toute session est tracée et corrélée.
            </>
          ) : undefined
        }
        footer={
          <>
            <Button onClick={() => setLaunchTarget(null)}>Annuler</Button>
            <Button variant="primary" onClick={submitLaunch}>
              Lancer la session (simulé)
            </Button>
          </>
        }
      >
        <div className="form-grid">
          <fieldset className="field" style={{ border: 0, padding: 0, margin: 0 }}>
            <legend className="label" style={{ marginBottom: "0.35rem" }}>
              Mode d'ouverture
            </legend>
            <div className="stack-sm">
              {(["admin", "assisted", "breakglass"] as LaunchMode[]).map((mode) => (
                <label key={mode} className="radio-card">
                  <input
                    type="radio"
                    name="launch-mode"
                    checked={launchMode === mode}
                    onChange={() => setLaunchMode(mode)}
                  />
                  <span>
                    <strong>{LAUNCH_MODE_LABEL[mode]}</strong>
                    <span className="hint" style={{ display: "block" }}>
                      {mode === "admin"
                        ? "Connexion directe pour patcher, diagnostiquer ou administrer."
                        : mode === "assisted"
                          ? "Session rattachée à un incident, identité éphémère à courte durée."
                          : "Double validation, Step-Up FIDO2, enregistrement forcé et alerte immédiate."}
                    </span>
                  </span>
                </label>
              ))}
            </div>
          </fieldset>

          <div className="form-grid form-grid--2">
            <div className="field">
              <Label htmlFor="launch-protocol">Protocole / transport</Label>
              <Select id="launch-protocol" value={protocol} onChange={(event) => setProtocol(event.target.value)}>
                <option value="rdp">RDP H.264-AVC444</option>
                <option value="ssh">SSH / Jump</option>
                <option value="db">Base de données</option>
                <option value="k8s">KubeAPI</option>
              </Select>
            </div>
            <div className="field">
              <Label htmlFor="launch-identity">Identité d'exécution</Label>
              <Select
                id="launch-identity"
                value={executionIdentity}
                onChange={(event) => setExecutionIdentity(event.target.value)}
              >
                <option value="standard">standard</option>
                <option value="ephemeral_admin">ephemeral_admin (certificat court)</option>
              </Select>
            </div>
            <div className="field">
              <Label htmlFor="launch-duration">Durée maximale</Label>
              <Select id="launch-duration" value={duration} onChange={(event) => setDuration(event.target.value)}>
                <option value="30">30 min</option>
                <option value="60">60 min</option>
                <option value="120">120 min</option>
              </Select>
            </div>
            <div className="field">
              <Label htmlFor="launch-justification">Motif obligatoire</Label>
              <Input
                id="launch-justification"
                placeholder="INC-4092 — diagnostic…"
                value={justification}
                onChange={(event) => setJustification(event.target.value)}
              />
            </div>
          </div>

          <Callout tone={launchMode === "breakglass" ? "warning" : "info"}>
            {launchMode === "breakglass"
              ? "Break-Glass : double validation requise, Step-Up FIDO2, enregistrement forcé et alerte dans le flux de sécurité."
              : "Un Step-Up MFA (FIDO2 / WebAuthn) est demandé par le serveur si la cible est marquée sensible (prod, base de données, bastion)."}
          </Callout>
        </div>
      </Modal>
    </div>
  );
}
