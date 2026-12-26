import { useState } from "react";
import { Badge, Button, Callout, Label, Select, Surface, Switch, Textarea } from "../design/ui";
import { Copy } from "../design/icons";
import { PageHeader } from "../components/PageHeader";

const MAX_CHARACTERS = 32768;

type DlpMode = "both" | "upload" | "download" | "off";

const DLP_MODE_LABEL: Record<DlpMode, string> = {
  both: "Bidirectionnel",
  upload: "Upload uniquement (vers la cible)",
  download: "Download uniquement (depuis la cible)",
  off: "Désactivé",
};

const OTHER_DLP_CONTROLS = [
  { id: "files", label: "Transferts de fichiers", state: "Refusé par politique", tone: "danger" as const },
  { id: "audio", label: "Audio", state: "Non pris en charge", tone: "neutral" as const },
  { id: "printers", label: "Imprimantes", state: "Refusé par politique", tone: "danger" as const },
  { id: "screenshot", label: "Capture d'écran", state: "Autorisée", tone: "ok" as const },
  { id: "drives", label: "Lecteurs / disques", state: "Non pris en charge", tone: "neutral" as const },
  { id: "usb", label: "USB", state: "Non pris en charge", tone: "neutral" as const },
];

const SIMULATED_HISTORY = [
  { id: "clip_01", direction: "depuis la cible", at: "21:41:12", size: "128 octets", fingerprint: "3f9a…c2e1" },
  { id: "clip_02", direction: "vers la cible", at: "21:42:40", size: "42 octets", fingerprint: "9b17…04ad" },
];

export function ClipboardScreen() {
  const [toTarget, setToTarget] = useState(true);
  const [fromTarget, setFromTarget] = useState(false);
  const [changed, setChanged] = useState(false);
  const [draft, setDraft] = useState("select count(*) from pg_stat_activity;");
  const [sendState, setSendState] = useState<"idle" | "simulated">("idle");
  const [copyState, setCopyState] = useState<"idle" | "copied">("idle");

  const tooLong = draft.length > MAX_CHARACTERS;

  function changePolicy(direction: "to" | "from", value: boolean) {
    if (direction === "to") setToTarget(value);
    else setFromTarget(value);
    setChanged(true);
    setSendState("idle");
    setCopyState("idle");
  }

  const dlpMode: DlpMode = toTarget && fromTarget ? "both" : toTarget ? "upload" : fromTarget ? "download" : "off";

  function changeMode(next: DlpMode) {
    setToTarget(next === "both" || next === "upload");
    setFromTarget(next === "both" || next === "download");
    setChanged(true);
    setSendState("idle");
    setCopyState("idle");
  }

  return (
    <div className="screen">
      <PageHeader
        eyebrow="Chapitre 05 · Sessions"
        title="Politiques du presse-papiers"
        subtitle="Texte RDP, par sens et par compte (ADR-0096) : coller vers la cible, copier depuis la cible — données simulées."
        hints={[
          "Politique refusée par défaut : chaque sens s'ouvre par un droit distinct (clipboard:to-target, clipboard:from-target).",
          "Chaque transfert est enregistré, chiffré avec la session, et audité avant d'être livré : un transfert non enregistré n'a pas lieu.",
        ]}
      />

      <Surface aria-label="Mode DLP de la session">
        <div className="filter-grid">
          <div className="field">
            <Label htmlFor="clipboard-dlp-mode">Mode DLP (presse-papiers)</Label>
            <Select
              id="clipboard-dlp-mode"
              value={dlpMode}
              onChange={(event) => changeMode(event.target.value as DlpMode)}
            >
              {(Object.keys(DLP_MODE_LABEL) as DlpMode[]).map((mode) => (
                <option key={mode} value={mode}>
                  {DLP_MODE_LABEL[mode]}
                </option>
              ))}
            </Select>
          </div>
          <div className="field">
            <p className="hint">
              Le mode effectif vient du serveur et du proxy ; il se règle par l'API des politiques, après confirmation
              et audit. Les deux droits ci-dessous détaillent le sens du flux.
            </p>
          </div>
        </div>
      </Surface>

      <Surface aria-label="Droits du presse-papiers">
        <div className="stack-sm">
          <div className="policy-row">
            <div className="policy-row__text">
              <label className="policy-row__title" htmlFor="clipboard-to-target">
                Coller vers la cible — <code>clipboard:to-target</code>
              </label>
              <p className="secondary small">
                Voie d'entrée : commande, script ou texte tapé ailleurs, envoyé dans la cible.
              </p>
            </div>
            <label className="switch-row">
              <Switch
                id="clipboard-to-target"
                checked={toTarget}
                onChange={(event) => changePolicy("to", event.target.checked)}
              />
              {toTarget ? "Ouvert (simulé)" : "Fermé (simulé)"}
            </label>
          </div>

          <div className="policy-row">
            <div className="policy-row__text">
              <label className="policy-row__title" htmlFor="clipboard-from-target">
                Copier depuis la cible — <code>clipboard:from-target</code>
              </label>
              <p className="secondary small">
                Voie de sortie : résultat ou donnée de la cible, affiché à l'opérateur qui choisit de copier.
              </p>
            </div>
            <label className="switch-row">
              <Switch
                id="clipboard-from-target"
                checked={fromTarget}
                onChange={(event) => changePolicy("from", event.target.checked)}
              />
              {fromTarget ? "Ouvert (simulé)" : "Fermé (simulé)"}
            </label>
          </div>

          {changed ? (
            <Callout tone="info">
              Modification locale (simulée) : la politique réelle se règle par l'API des politiques, après confirmation
              et audit. Rien n'est envoyé ici.
            </Callout>
          ) : null}
          {!toTarget && !fromTarget ? (
            <Callout tone="warning">
              Aucun sens ouvert : le canal <code>cliprdr</code> n'est pas annoncé pour la session, qui reste celle
              d'aujourd'hui.
            </Callout>
          ) : null}
        </div>
      </Surface>

      <Surface aria-label="Panneau presse-papiers de l'opérateur">
        <div className="surface__head">
          <h2 className="surface__title">Panneau presse-papiers de l'opérateur (simulé)</h2>
          <Badge tone="accent">2 / 10 transferts · quota simulé</Badge>
        </div>

        <div className="grid-2">
          <div className="stack-sm">
            <h3 className="surface__title" style={{ fontSize: "0.92rem" }}>
              Coller vers la cible
            </h3>
            {toTarget ? (
              <>
                <div className="field">
                  <Label htmlFor="clipboard-draft">Texte à envoyer (affiché avant l'envoi)</Label>
                  <Textarea
                    id="clipboard-draft"
                    value={draft}
                    onChange={(event) => {
                      setDraft(event.target.value);
                      setSendState("idle");
                    }}
                    aria-invalid={tooLong ? true : undefined}
                    aria-describedby="clipboard-counter"
                  />
                  <p id="clipboard-counter" className="hint" role="status">
                    {draft.length} / {MAX_CHARACTERS} caractères (32 768 caractères UTF-16 au plus, 64 Kio).
                  </p>
                </div>
                {tooLong ? (
                  <Callout tone="danger">
                    Refusé : au-delà de 64 Kio. Le transfert serait refusé, audité, et la session continuerait.
                  </Callout>
                ) : null}
                <div className="row">
                  <Button
                    variant="primary"
                    disabled={draft.length === 0 || tooLong}
                    onClick={() => setSendState("simulated")}
                  >
                    Envoyer vers la cible (simulé)
                  </Button>
                </div>
                {sendState === "simulated" ? (
                  <Callout tone="warning">
                    Envoi simulé — aucun texte n'a quitté le navigateur. Dans le produit, le texte n'est envoyé qu'après
                    accusé d'enregistrement et l'audit <code>session.clipboard</code> est émis avant la livraison.
                  </Callout>
                ) : null}
              </>
            ) : (
              <Callout tone="warning">
                Sens bloqué — motif : droit <code>clipboard:to-target</code> absent pour ce compte. Le canal n'est pas
                annoncé dans ce sens ; aucun bouton d'envoi n'est proposé.
              </Callout>
            )}
          </div>

          <div className="stack-sm">
            <h3 className="surface__title" style={{ fontSize: "0.92rem" }}>
              Copier depuis la cible
            </h3>
            {fromTarget ? (
              <>
                <p className="hint">
                  Texte proposé par la cible (affiché dans le panneau, jamais copié sans geste) :
                </p>
                <pre className="quote-box">47</pre>
                <div className="row">
                  <Button onClick={() => setCopyState("copied")}>
                    <Copy size={14} /> Copier dans mon presse-papiers (simulé)
                  </Button>
                </div>
                {copyState === "copied" ? (
                  <Callout tone="success">
                    Copie simulée — le navigateur n'a pas écrit de presse-papiers. Dans le produit, l'écriture suit le
                    geste de l'opérateur.
                  </Callout>
                ) : null}
              </>
            ) : (
              <Callout tone="warning">
                Sens bloqué — motif : droit <code>clipboard:from-target</code> absent pour ce compte. La cible ne peut
                pas proposer de texte à copier.
              </Callout>
            )}
          </div>
        </div>
      </Surface>

      <Surface aria-label="Autres contrôles DLP">
        <div className="stack-sm">
          <h2 className="surface__title">Autres contrôles DLP (simulés)</h2>
          <ul className="bullet-list">
            {OTHER_DLP_CONTROLS.map((control) => (
              <li key={control.id}>
                {control.label} — <Badge tone={control.tone}>{control.state}</Badge>
              </li>
            ))}
          </ul>
          <p className="hint">
            Chaque contrôle indique son état effectif ; une option refusée ou non prise en charge ne peut pas être
            réactivée côté client.
          </p>
        </div>
      </Surface>

      <Surface aria-label="Bornes et audit">
        <div className="stack-sm">
          <h2 className="surface__title">Bornes et audit</h2>
          <ul className="bullet-list">
            <li>
              Un seul format accepté : <code>CF_UNICODETEXT</code> ; les autres formats sont retirés avant l'opérateur.
            </li>
            <li>64 Kio au plus (32 768 caractères UTF-16) ; un transfert à la fois par sens.</li>
            <li>10 transferts par minute et par session — quota simulé : 2 / 10 utilisés.</li>
            <li>
              Audit : un événement <code>session.clipboard</code> par transfert (sens, taille, empreinte SHA-256) —
              jamais le texte ; le contenu vit dans l'enregistrement chiffré de la session.
            </li>
          </ul>

          <h3 className="surface__title" style={{ fontSize: "0.92rem", marginTop: "0.4rem" }}>
            Transferts enregistrés (simulé)
          </h3>
          <ul className="history-chips">
            {SIMULATED_HISTORY.map((entry) => (
              <li key={entry.id} className="history-chip">
                <Badge tone={entry.direction === "vers la cible" ? "info" : "warn"}>{entry.direction}</Badge>
                <span className="tabular muted">{entry.at}</span>
                <span>{entry.size}</span>
                <span className="mono muted">SHA-256 {entry.fingerprint}</span>
              </li>
            ))}
          </ul>
        </div>
      </Surface>
    </div>
  );
}
