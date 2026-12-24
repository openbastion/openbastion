import { useState } from "react";
import { Badge, Button, Callout, Label, Modal, Select, Surface, Switch } from "../design/ui";
import { PageHeader } from "../components/PageHeader";
import {
  PORTAL_MFA_KEYS,
  PORTAL_PROFILE,
  PORTAL_RDP_PREFERENCES,
} from "../fixtures/portal";

type Availability = "Disponible" | "En astreinte" | "Occupé";
type DeviceKind = "security-key" | "passkey" | "backup";

const DEVICE_LABEL: Record<DeviceKind, string> = {
  "security-key": "Clé matérielle USB / NFC / BLE",
  passkey: "Passkey / authentificateur de plateforme",
  backup: "Clé de secours dédiée",
};

const STEPS = [
  "Dispositif & portée",
  "Défi cryptographique",
  "Cérémonie native",
  "Confirmation",
];

export function ProfileScreen() {
  const [availability, setAvailability] = useState<Availability>("Disponible");
  const [notice, setNotice] = useState<string | null>(null);
  const [logoutOpen, setLogoutOpen] = useState(false);
  const [prefs, setPrefs] = useState(PORTAL_RDP_PREFERENCES);
  const [keys, setKeys] = useState(PORTAL_MFA_KEYS);

  const [step, setStep] = useState(0);
  const [device, setDevice] = useState<DeviceKind>("security-key");
  const [userVerification, setUserVerification] = useState("preferred");
  const [residentKey, setResidentKey] = useState("preferred");
  const [attestation, setAttestation] = useState("none");
  const [scopes, setScopes] = useState<string[]>(["Connexion Portail", "Step-Up Élévation"]);
  const [keyName, setKeyName] = useState("YubiKey 5 NFC — secours");
  const [added, setAdded] = useState<string | null>(null);

  function toggleScope(scope: string) {
    setScopes((items) => (items.includes(scope) ? items.filter((item) => item !== scope) : [...items, scope]));
  }

  function finishWebAuthn() {
    const id = `key-0${keys.length + 1}`;
    setKeys((items) => [
      ...items,
      { id, name: keyName.trim() || "Nouvelle clé", scope: scopes.join(" · ") || "Connexion Portail", addedAt: "2026-12-23", lastUsed: "Jamais" },
    ]);
    setAdded(keyName.trim() || "Nouvelle clé");
    setStep(0);
    setKeyName("");
  }

  return (
    <div className="screen">
      <PageHeader
        eyebrow="Chapitre 16 · Compte"
        title="Profil & WebAuthn"
        subtitle="Identité, préférences, clés MFA et assistant d'enrôlement WebAuthn — données simulées."
        hints={[
          "Le statut de disponibilité, les préférences et les clés ne confèrent aucun droit supplémentaire.",
          "L'assistant WebAuthn ne fabrique ni challenge ni résultat positif : la cérémonie réelle passe par le serveur.",
        ]}
      />

      {notice ? (
        <Callout tone="success" role="status">
          {notice}
        </Callout>
      ) : null}

      <div className="grid-2">
        <Surface title="Mon profil" sub="Résumé d'identité et statut de disponibilité.">
          <dl className="detail-list">
            <dt>Identité</dt>
            <dd>
              {PORTAL_PROFILE.name} <span className="muted">({PORTAL_PROFILE.handle})</span>
            </dd>
            <dt>Rôle RBAC</dt>
            <dd>
              <Badge tone="accent">{PORTAL_PROFILE.role}</Badge>
            </dd>
            <dt>E-mail</dt>
            <dd>{PORTAL_PROFILE.email}</dd>
            <dt>MFA</dt>
            <dd>
              <Badge tone="ok" dot>
                {PORTAL_PROFILE.mfa}
              </Badge>
            </dd>
            <dt>Tenant actif</dt>
            <dd className="mono">{PORTAL_PROFILE.tenant}</dd>
            <dt>IP source</dt>
            <dd className="mono">{PORTAL_PROFILE.sourceIp}</dd>
          </dl>
          <div className="row-between" style={{ marginTop: "0.9rem", flexWrap: "wrap", gap: "0.6rem" }}>
            <div className="field" style={{ minWidth: "12rem" }}>
              <Label htmlFor="profile-availability">Disponibilité</Label>
              <Select
                id="profile-availability"
                value={availability}
                onChange={(event) => {
                  setAvailability(event.target.value as Availability);
                  setNotice(`Disponibilité mise à jour (simulée) : ${event.target.value}.`);
                }}
              >
                <option value="Disponible">Disponible</option>
                <option value="En astreinte">En astreinte</option>
                <option value="Occupé">Occupé</option>
              </Select>
            </div>
            <Button variant="danger" onClick={() => setLogoutOpen(true)}>
              Déconnexion SSO
            </Button>
          </div>
        </Surface>

        <Surface title="Apparence & interface" sub="Thème, densité et langue.">
          <ul className="bullet-list">
            <li>
              <span>
                <strong>Thème et densité</strong> — bascule dans la barre supérieure (Clair / Sombre, Confortable / Compacte).
              </span>
            </li>
            <li>
              <span>
                <strong>Langue</strong> — Français (catalogues FR et EN complets dans le produit).
              </span>
            </li>
            <li>
              <span>
                <strong>HUD télémétrique</strong> — RTT et FPS affichés quand la mesure est fournie, sinon « Indisponible ».
              </span>
            </li>
          </ul>
          <Callout tone="info">
            La charte graphique (palette et polices) s'applique aux deux thèmes ; le thème clair est le défaut
            de l'Admin UI, le thème système celui du portail.
          </Callout>
        </Surface>
      </div>

      <Surface
        title="Session RDP par défaut"
        sub="Résolution, codec, DPI et redirections de périphériques — synchronisés avec le HUD."
        actions={
          <Button
            variant="primary"
            size="sm"
            onClick={() => setNotice("Préférences RDP enregistrées (simulé) — elles s'appliqueraient à la prochaine session.")}
          >
            Enregistrer (simulé)
          </Button>
        }
      >
        <div className="form-grid form-grid--3">
          <div className="field">
            <Label htmlFor="rdp-resolution">Résolution</Label>
            <Select
              id="rdp-resolution"
              value={prefs.resolution}
              onChange={(event) => setPrefs({ ...prefs, resolution: event.target.value })}
            >
              <option value="1920 × 1080">1920 × 1080</option>
              <option value="2560 × 1440">2560 × 1440</option>
              <option value="Ajuster à la fenêtre">Ajuster à la fenêtre</option>
            </Select>
          </div>
          <div className="field">
            <Label htmlFor="rdp-codec">Codec</Label>
            <Select
              id="rdp-codec"
              value={prefs.codec}
              onChange={(event) => setPrefs({ ...prefs, codec: event.target.value })}
            >
              <option value="H.264 / AVC444">H.264 / AVC444</option>
              <option value="RemoteFX">RemoteFX</option>
              <option value="Auto">Auto</option>
            </Select>
          </div>
          <div className="field">
            <Label htmlFor="rdp-dpi">DPI</Label>
            <Select id="rdp-dpi" value={prefs.dpi} onChange={(event) => setPrefs({ ...prefs, dpi: event.target.value })}>
              <option value="Auto">Auto</option>
              <option value="100 %">100 %</option>
              <option value="125 %">125 %</option>
              <option value="150 %">150 %</option>
            </Select>
          </div>
        </div>
        <div className="form-grid form-grid--2" style={{ marginTop: "0.8rem" }}>
          <label className="switch-row">
            <Switch
              type="checkbox"
              checked={prefs.audio}
              onChange={(event) => setPrefs({ ...prefs, audio: event.target.checked })}
            />
            Audio
          </label>
          <label className="switch-row">
            <Switch
              type="checkbox"
              checked={prefs.drives}
              onChange={(event) => setPrefs({ ...prefs, drives: event.target.checked })}
            />
            Disques SFTP
          </label>
          <label className="switch-row">
            <Switch
              type="checkbox"
              checked={prefs.printers}
              onChange={(event) => setPrefs({ ...prefs, printers: event.target.checked })}
            />
            Imprimantes
          </label>
          <label className="switch-row">
            <Switch
              type="checkbox"
              checked={prefs.smartcard}
              onChange={(event) => setPrefs({ ...prefs, smartcard: event.target.checked })}
            />
            SmartCard
          </label>
        </div>
        <p className="hint">
          Presse-papiers : {prefs.clipboard} — le mode effectif reste décidé par la politique serveur et
          visible dans le HUD.
        </p>
      </Surface>

      <Surface title="Sécurité & clés MFA" sub="Clés FIDO2 / Passkeys enregistrées." className="surface--flush">
        <div className="table-wrap">
          <table className="table">
            <thead>
              <tr>
                <th>Nom</th>
                <th>Portée</th>
                <th>Ajoutée le</th>
                <th>Dernière utilisation</th>
              </tr>
            </thead>
            <tbody>
              {keys.map((key) => (
                <tr key={key.id}>
                  <td>
                    <span className="table__primary">{key.name}</span>
                    <span className="table__secondary mono">{key.id}</span>
                  </td>
                  <td>{key.scope}</td>
                  <td className="mono" style={{ fontSize: "0.76rem" }}>
                    {key.addedAt}
                  </td>
                  <td>{key.lastUsed}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      </Surface>

      <Surface
        title="Assistant d'enrôlement WebAuthn"
        sub="Parcours en quatre étapes — simulé, aucun facteur réel n'est vérifié."
      >
        <ol className="step-list" aria-label="Étapes de l'enrôlement WebAuthn">
          {STEPS.map((label, index) => (
            <li key={label} className="step-item" aria-current={index === step ? "step" : undefined}>
              <span className="step-item__num tabular">{String(index + 1).padStart(2, "0")}</span>
              <span>{label}</span>
            </li>
          ))}
        </ol>

        {added ? (
          <Callout tone="success" role="status">
            Clé « {added} » ajoutée à la liste (simulé) — dans le produit, le serveur vérifie l'attestation
            avant d'enregistrer la clé.
          </Callout>
        ) : null}

        {step === 0 ? (
          <div className="form-grid">
            <fieldset className="field" style={{ border: 0, padding: 0, margin: 0 }}>
              <legend className="label" style={{ marginBottom: "0.35rem" }}>
                Dispositif
              </legend>
              <div className="stack-sm">
                {(Object.keys(DEVICE_LABEL) as DeviceKind[]).map((kind) => (
                  <label key={kind} className="radio-card">
                    <input
                      type="radio"
                      name="webauthn-device"
                      checked={device === kind}
                      onChange={() => setDevice(kind)}
                    />
                    <span>
                      <strong>{DEVICE_LABEL[kind]}</strong>
                    </span>
                  </label>
                ))}
              </div>
            </fieldset>

            <div className="form-grid form-grid--3">
              <div className="field">
                <Label htmlFor="wa-uv">userVerification</Label>
                <Select id="wa-uv" value={userVerification} onChange={(event) => setUserVerification(event.target.value)}>
                  <option value="preferred">preferred</option>
                  <option value="required">required</option>
                  <option value="discouraged">discouraged</option>
                </Select>
              </div>
              <div className="field">
                <Label htmlFor="wa-rk">residentKey</Label>
                <Select id="wa-rk" value={residentKey} onChange={(event) => setResidentKey(event.target.value)}>
                  <option value="preferred">preferred</option>
                  <option value="required">required</option>
                  <option value="discouraged">discouraged</option>
                </Select>
              </div>
              <div className="field">
                <Label htmlFor="wa-att">attestation</Label>
                <Select id="wa-att" value={attestation} onChange={(event) => setAttestation(event.target.value)}>
                  <option value="none">none</option>
                  <option value="indirect">indirect</option>
                  <option value="direct">direct</option>
                  <option value="enterprise">enterprise</option>
                </Select>
              </div>
            </div>

            <div className="field">
              <span className="label">Portée</span>
              <div className="row" style={{ flexWrap: "wrap", gap: "0.8rem" }}>
                {["Connexion Portail", "Session RDP", "Step-Up Élévation"].map((scope) => (
                  <label key={scope} className="switch-row">
                    <Switch
                      type="checkbox"
                      checked={scopes.includes(scope)}
                      onChange={() => toggleScope(scope)}
                    />
                    {scope}
                  </label>
                ))}
              </div>
            </div>

            <div className="field">
              <Label htmlFor="wa-name">Nom de la clé</Label>
              <input
                id="wa-name"
                className="input"
                value={keyName}
                onChange={(event) => setKeyName(event.target.value)}
                placeholder="Ex. YubiKey 5 NFC"
              />
            </div>
          </div>
        ) : null}

        {step === 1 ? (
          <div className="form-grid">
            <dl className="detail-list">
              <dt>rp.id</dt>
              <dd className="mono">bastion.corp.example</dd>
              <dt>Origine attendue</dt>
              <dd className="mono">https://bastion.corp.example</dd>
              <dt>Expiration du défi</dt>
              <dd className="tabular">120 s</dd>
              <dt>Dispositif choisi</dt>
              <dd>{DEVICE_LABEL[device]}</dd>
              <dt>Portée</dt>
              <dd>{scopes.length ? scopes.join(" · ") : "Aucune portée sélectionnée"}</dd>
            </dl>
            <Callout tone="info">
              Le challenge à usage unique vient du serveur ; la cérémonie native du navigateur s'ouvrirait
              ensuite. Ici, aucune cérémonie réelle n'est lancée.
            </Callout>
          </div>
        ) : null}

        {step === 2 ? (
          <div className="form-grid">
            <Callout tone="info">
              Cérémonie native (simulée) — touchez la clé ou validez avec votre authentificateur de plateforme.
            </Callout>
            <div className="row">
              <Button variant="primary" onClick={() => setStep(3)}>
                Simuler la validation de la clé
              </Button>
              <Button onClick={() => setStep(1)}>Recommencer le défi</Button>
            </div>
          </div>
        ) : null}

        {step === 3 ? (
          <div className="form-grid">
            <Callout tone="success">
              Attestation reçue (simulée) — la clé serait vérifiée par le serveur puis enregistrée pour
              l'identité {PORTAL_PROFILE.handle}.
            </Callout>
            <div className="row">
              <Button variant="primary" onClick={finishWebAuthn}>
                Ajouter la clé à la liste (simulé)
              </Button>
              <Button onClick={() => setStep(0)}>Revenir à l'étape 1</Button>
            </div>
          </div>
        ) : null}

        <div className="row-between" style={{ marginTop: "0.9rem" }}>
          <Button size="sm" disabled={step === 0} onClick={() => setStep((value) => Math.max(0, value - 1))}>
            Précédent
          </Button>
          {step < 2 ? (
            <Button size="sm" variant="primary" onClick={() => setStep((value) => Math.min(3, value + 1))}>
              Suivant
            </Button>
          ) : null}
        </div>
      </Surface>

      <Modal
        open={logoutOpen}
        onClose={() => setLogoutOpen(false)}
        title="Se déconnecter du SSO ?"
        description="La session de navigation sera fermée. Les sessions distantes en cours ne sont pas terminées par cette action."
        footer={
          <>
            <Button onClick={() => setLogoutOpen(false)}>Annuler</Button>
            <Button
              variant="danger"
              onClick={() => {
                setLogoutOpen(false);
                setNotice("Déconnexion SSO (simulée) — aucune session réelle n'a été fermée.");
              }}
            >
              Se déconnecter (simulé)
            </Button>
          </>
        }
      >
        <p className="hint">
          Confirmez la déconnexion. Dans le produit, l'action passe par le serveur d'authentification et est
          tracée à l'audit.
        </p>
      </Modal>
    </div>
  );
}
