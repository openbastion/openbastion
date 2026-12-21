import { useState } from "react";
import {
  Alert,
  AppPage,
  Badge,
  Button,
  Label,
  Switch,
  Textarea,
  hintClass,
  panelClass,
  surfaceClass,
} from "@openbastion/ui";

const MAX_CHARACTERS = 32768;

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

  return (
    <AppPage
      title="Politiques du presse-papiers"
      subtitle="Texte RDP, par sens et par compte (ADR-0096) : coller vers la cible, copier depuis la cible — données simulées."
      hints={[
        "Politique refusée par défaut : chaque sens s'ouvre par un droit distinct (clipboard:to-target, clipboard:from-target).",
        "Chaque transfert est enregistré, chiffré avec la session, et audité avant d'être livré : un transfert non enregistré n'a pas lieu.",
      ]}
    >
      <section className={surfaceClass} aria-label="Droits du presse-papiers">
        <div className={`${panelClass} grid gap-4`}>
          <div className="flex flex-wrap items-start justify-between gap-3 rounded-md border border-edge bg-surface-muted p-3">
            <div className="grid gap-1">
              <Label htmlFor="clipboard-to-target">Coller vers la cible — clipboard:to-target</Label>
              <p className="m-0 text-[0.82rem] text-fg-secondary">
                Voie d'entrée : commande, script ou texte tapé ailleurs, envoyé dans la cible.
              </p>
            </div>
            <label className="inline-flex items-center gap-2 text-[0.84rem] text-fg">
              <Switch
                id="clipboard-to-target"
                checked={toTarget}
                onChange={(event) => changePolicy("to", event.target.checked)}
              />
              {toTarget ? "Ouvert (simulé)" : "Fermé (simulé)"}
            </label>
          </div>

          <div className="flex flex-wrap items-start justify-between gap-3 rounded-md border border-edge bg-surface-muted p-3">
            <div className="grid gap-1">
              <Label htmlFor="clipboard-from-target">Copier depuis la cible — clipboard:from-target</Label>
              <p className="m-0 text-[0.82rem] text-fg-secondary">
                Voie de sortie : résultat ou donnée de la cible, affiché à l'opérateur qui choisit de copier.
              </p>
            </div>
            <label className="inline-flex items-center gap-2 text-[0.84rem] text-fg">
              <Switch
                id="clipboard-from-target"
                checked={fromTarget}
                onChange={(event) => changePolicy("from", event.target.checked)}
              />
              {fromTarget ? "Ouvert (simulé)" : "Fermé (simulé)"}
            </label>
          </div>

          {changed ? (
            <Alert tone="info">
              Modification locale (simulée) : la politique réelle se règle par l'API des politiques, après confirmation et
              audit. Rien n'est envoyé ici.
            </Alert>
          ) : null}
          {!toTarget && !fromTarget ? (
            <Alert tone="warning">
              Aucun sens ouvert : le canal <code>cliprdr</code> n'est pas annoncé pour la session, qui reste celle
              d'aujourd'hui.
            </Alert>
          ) : null}
        </div>
      </section>

      <section className={surfaceClass} aria-label="Panneau presse-papiers de l'opérateur">
        <div className={`${panelClass} grid gap-4`}>
          <h2 className="m-0 text-[0.95rem] font-semibold text-fg">Panneau presse-papiers de l'opérateur (simulé)</h2>

          <div className="grid gap-2">
            <h3 className="m-0 text-[0.86rem] font-semibold text-fg">Coller vers la cible</h3>
            {toTarget ? (
              <>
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
                <p id="clipboard-counter" className={hintClass} role="status">
                  {draft.length} / {MAX_CHARACTERS} caractères (32 768 caractères UTF-16 au plus, 64 Kio).
                </p>
                {tooLong ? (
                  <Alert tone="danger">
                    Refusé : au-delà de 64 Kio. Le transfert serait refusé, audité, et la session continuerait.
                  </Alert>
                ) : null}
                <div className="flex flex-wrap gap-2">
                  <Button
                    variant="primary"
                    disabled={draft.length === 0 || tooLong}
                    onClick={() => setSendState("simulated")}
                  >
                    Envoyer vers la cible (simulé)
                  </Button>
                </div>
                {sendState === "simulated" ? (
                  <Alert tone="warning">
                    Envoi simulé — aucun texte n'a quitté le navigateur. Dans le produit, le texte n'est envoyé qu'après
                    accusé d'enregistrement et l'audit <code>session.clipboard</code> est émis avant la livraison.
                  </Alert>
                ) : null}
              </>
            ) : (
              <Alert tone="warning">
                Sens bloqué — motif : droit <code>clipboard:to-target</code> absent pour ce compte. Le canal n'est pas
                annoncé dans ce sens ; aucun bouton d'envoi n'est proposé.
              </Alert>
            )}
          </div>

          <div className="grid gap-2">
            <h3 className="m-0 text-[0.86rem] font-semibold text-fg">Copier depuis la cible</h3>
            {fromTarget ? (
              <>
                <p className={hintClass}>Texte proposé par la cible (affiché dans le panneau, jamais copié sans geste) :</p>
                <pre className="m-0 overflow-auto rounded-sm border border-edge bg-surface-muted p-3 font-mono text-[0.82rem]">
                  47
                </pre>
                <div className="flex flex-wrap gap-2">
                  <Button onClick={() => setCopyState("copied")}>Copier dans mon presse-papiers (simulé)</Button>
                </div>
                {copyState === "copied" ? (
                  <Alert tone="success">
                    Copie simulée — le navigateur n'a pas écrit de presse-papiers. Dans le produit, l'écriture suit le geste
                    de l'opérateur.
                  </Alert>
                ) : null}
              </>
            ) : (
              <Alert tone="warning">
                Sens bloqué — motif : droit <code>clipboard:from-target</code> absent pour ce compte. La cible ne peut pas
                proposer de texte à copier.
              </Alert>
            )}
          </div>
        </div>
      </section>

      <section className={surfaceClass} aria-label="Bornes et audit">
        <div className={`${panelClass} grid gap-3`}>
          <h2 className="m-0 text-[0.95rem] font-semibold text-fg">Bornes et audit</h2>
          <ul className="m-0 grid list-disc gap-1 pl-5 text-[0.84rem] text-fg-secondary">
            <li>Un seul format accepté : <code>CF_UNICODETEXT</code> ; les autres formats sont retirés avant l'opérateur.</li>
            <li>64 Kio au plus (32 768 caractères UTF-16) ; un transfert à la fois par sens.</li>
            <li>10 transferts par minute et par session — quota simulé : 2 / 10 utilisés.</li>
            <li>
              Audit : un événement <code>session.clipboard</code> par transfert (sens, taille, empreinte SHA-256) — jamais le
              texte ; le contenu vit dans l'enregistrement chiffré de la session.
            </li>
          </ul>

          <h3 className="m-0 text-[0.86rem] font-semibold text-fg">Transferts enregistrés (simulé)</h3>
          <ul className="m-0 grid list-none gap-1 p-0">
            {SIMULATED_HISTORY.map((entry) => (
              <li
                key={entry.id}
                className="flex flex-wrap items-center gap-2 rounded-sm border border-edge bg-surface-muted px-3 py-2 text-[0.82rem]"
              >
                <Badge tone={entry.direction === "vers la cible" ? "info" : "warning"}>{entry.direction}</Badge>
                <span className="tabular-nums text-fg-secondary">{entry.at}</span>
                <span>{entry.size}</span>
                <span className="font-mono text-fg-secondary">SHA-256 {entry.fingerprint}</span>
              </li>
            ))}
          </ul>
        </div>
      </section>
    </AppPage>
  );
}
