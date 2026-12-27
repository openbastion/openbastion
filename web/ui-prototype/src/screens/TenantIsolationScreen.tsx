import { useMemo, useState } from "react";
import { Badge, Button, Callout, Select, Surface } from "../design/ui";
import { PageHeader } from "../components/PageHeader";

const samples = [
  { id: "session-7f2a", kind: "Session", owner: "tenant-alpha", action: "read", expected: "deny" },
  { id: "vault-cred-19", kind: "Secret", owner: "tenant-alpha", action: "read", expected: "deny" },
  { id: "audit-evt-88", kind: "Audit event", owner: "tenant-alpha", action: "export", expected: "deny" },
  { id: "approval-42", kind: "Approval", owner: "tenant-alpha", action: "approve", expected: "deny" },
  { id: "recording-03", kind: "Recording", owner: "tenant-alpha", action: "replay", expected: "deny" },
];

export function TenantIsolationScreen() {
  const [principalTenant, setPrincipalTenant] = useState("tenant-bravo");
  const [resourceIndex, setResourceIndex] = useState("0");
  const [context, setContext] = useState("valid");
  const [checked, setChecked] = useState(false);
  const selected = samples[Number(resourceIndex)] ?? samples[0];
  const decision = useMemo(() => context !== "valid" ? "deny" : principalTenant === selected.owner ? "allow" : "deny", [context, principalTenant, selected]);
  const reason = context !== "valid" ? "Contexte absent, expiré ou non vérifiable : fail-closed." : decision === "deny" ? "Tenant du principal différent du tenant propriétaire de l'objet." : "Membership actif et tenant concordant (simulation uniquement).";
  return <div className="screen">
    <PageHeader eyebrow="TEN-02 · Contrôle d'accès" title="Isolation inter-tenant" subtitle="Parcourir des scénarios négatifs : accès direct par ID, recherche, export, replay et actions métier." hints={["Toutes les décisions affichées sont calculées localement à partir de fixtures ; aucun endpoint, token ou service d'autorisation n'est appelé.", "En production, chaque objet doit être revalidé par le service propriétaire : un identifiant connu ou deviné ne constitue jamais une autorisation."]} />
    <Callout tone="warning">Banc de démonstration négatif — les résultats ne prouvent pas l'isolation réelle du backend. La preuve exige des tests d'intégration multi-tenant sur REST, gRPC, workers et stockage.</Callout>
    <Surface title="Simuler une décision d'accès" sub="Modifier le tenant du principal, le contexte et l'objet demandé">
      <div className="form-grid form-grid--3">
        <div className="field"><label className="label" htmlFor="iso-principal">Tenant du principal</label><Select id="iso-principal" value={principalTenant} onChange={(e) => { setPrincipalTenant(e.target.value); setChecked(false); }}><option value="tenant-bravo">tenant-bravo</option><option value="tenant-alpha">tenant-alpha</option></Select></div>
        <div className="field"><label className="label" htmlFor="iso-context">État du contexte</label><Select id="iso-context" value={context} onChange={(e) => { setContext(e.target.value); setChecked(false); }}><option value="valid">Valide et signé</option><option value="missing">Absent</option><option value="expired">Expiré / obsolète</option><option value="invalid">Signature invalide</option></Select></div>
        <div className="field"><label className="label" htmlFor="iso-resource">Objet ciblé</label><Select id="iso-resource" value={resourceIndex} onChange={(e) => { setResourceIndex(e.target.value); setChecked(false); }}>{samples.map((sample, index) => <option key={sample.id} value={index}>{sample.kind} · {sample.action}</option>)}</Select></div>
      </div>
      <div className="row wrap"><Button variant="primary" onClick={() => setChecked(true)}>Évaluer la politique locale</Button><Button variant="ghost" onClick={() => { setPrincipalTenant("tenant-bravo"); setContext("valid"); setResourceIndex("0"); setChecked(false); }}>Réinitialiser</Button></div>
      {checked ? <div className="decision-panel" role="status"><div className="row-between"><strong>Décision simulée</strong><Badge tone={decision === "allow" ? "ok" : "danger"}>{decision === "allow" ? "ALLOW" : "DENY"}</Badge></div><p>{reason}</p><dl className="detail-grid"><dt>Principal tenant</dt><dd>{principalTenant}</dd><dt>Ressource</dt><dd>{selected.id} · {selected.kind}</dd><dt>Tenant propriétaire</dt><dd>{selected.owner}</dd><dt>Action</dt><dd>{selected.action}</dd><dt>Audit attendu</dt><dd>{decision === "deny" ? "access.denied · sans divulguer l'existence de l'objet" : "access.granted · décision et policy version"}</dd></dl></div> : <p className="hint">Aucune décision affichée avant activation explicite du scénario.</p>}
    </Surface>
    <Surface title="Couverture des tests à exiger" sub="Les cas doivent être exécutés contre les services réels, pas uniquement dans le navigateur">
      <div className="table-wrap"><table className="data-table"><thead><tr><th>Surface</th><th>Cas négatif</th><th>Résultat attendu</th></tr></thead><tbody>{[ ["REST / ID direct", "GET /sessions/{id} d'un autre tenant", "404/403 non révélateur"], ["Pagination / recherche", "Facettes, totaux, extraits et suggestions", "Aucune fuite indirecte"], ["Secrets / replay", "Lecture, export ou replay cross-tenant", "Refus avant accès objet"], ["Workflow", "Approbation et mutation par ID forgé", "Aucune transition"], ["Workers / événements", "Job sans tenant ou tenant obsolète", "Rejet + DLQ / alerte contrôlée"], ["Caches / stockage", "Clé Redis ou objet MinIO hors scope", "Namespace tenant vérifié"] ].map(([area, test, expected]) => <tr key={area}><td><strong>{area}</strong></td><td>{test}</td><td>{expected}</td></tr>)}</tbody></table></div>
    </Surface>
    <Surface title="Invariants non négociables"><ul className="bullet-list"><li>Le tenant vient d'un contexte authentifié validé côté serveur, jamais d'un champ client faisant autorité.</li><li>Les décisions sont revalidées à l'ouverture du détail et à chaque mutation.</li><li>Un changement de tenant invalide les sessions, caches et références sensibles liés à l'ancien contexte.</li><li>Les erreurs ne révèlent pas si l'objet interdit existe dans un autre tenant.</li><li>Les décisions de refus sont auditables sans journaliser les secrets ni les contenus protégés.</li></ul></Surface>
  </div>;
}
