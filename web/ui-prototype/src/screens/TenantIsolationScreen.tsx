import { useMemo, useState } from "react";
import { Badge, Button, Callout, Select, Surface } from "../design/ui";
import { PageHeader } from "../components/PageHeader";

type SurfaceKind = "REST" | "Search" | "Secrets" | "Replay" | "Workflow" | "Worker" | "Cache / storage";
type Action = "read" | "search" | "export" | "replay" | "approve" | "execute";
type Resource = { id: string; kind: string; owner: string; surface: SurfaceKind; action: Action };
type ContextState = "valid" | "missing" | "expired" | "invalid" | "revoked";
type MembershipState = "active" | "suspended" | "expired";

const resources: Resource[] = [
  { id: "session-7f2a", kind: "Session", owner: "tenant-alpha", surface: "REST", action: "read" },
  { id: "search-index-alpha", kind: "Search index", owner: "tenant-alpha", surface: "Search", action: "search" },
  { id: "vault-cred-19", kind: "Secret", owner: "tenant-alpha", surface: "Secrets", action: "export" },
  { id: "recording-03", kind: "Recording", owner: "tenant-alpha", surface: "Replay", action: "replay" },
  { id: "approval-42", kind: "Approval", owner: "tenant-alpha", surface: "Workflow", action: "approve" },
  { id: "job-tenant-alpha-9", kind: "Background job", owner: "tenant-alpha", surface: "Worker", action: "execute" },
  { id: "object-alpha-77", kind: "Stored object", owner: "tenant-alpha", surface: "Cache / storage", action: "read" },
  { id: "session-b31c", kind: "Session", owner: "tenant-bravo", surface: "REST", action: "read" },
];

const contextLabels: Record<ContextState, string> = {
  valid: "Valide", missing: "Absent", expired: "Expiré / obsolète", invalid: "Signature invalide", revoked: "Membership révoqué",
};

export function TenantIsolationScreen() {
  const [principalTenant, setPrincipalTenant] = useState("tenant-bravo");
  const [resourceId, setResourceId] = useState(resources[0].id);
  const [context, setContext] = useState<ContextState>("valid");
  const [membership, setMembership] = useState<MembershipState>("active");
  const [membershipRevision, setMembershipRevision] = useState("rev-12");
  const [requestRevision, setRequestRevision] = useState("rev-12");
  const [checked, setChecked] = useState(false);
  const [history, setHistory] = useState<Array<{ id: string; decision: "ALLOW" | "DENY"; reason: string }>>([]);

  const selected = resources.find((resource) => resource.id === resourceId) ?? resources[0];
  const evaluation = useMemo(() => {
    if (context !== "valid") return { allow: false, reason: context === "revoked" ? "Membership révoqué : le contexte ne peut plus autoriser la requête." : "Contexte absent, expiré ou non vérifiable : refus fail-closed." };
    if (membership !== "active") return { allow: false, reason: `Membership ${membership === "suspended" ? "suspendu" : "expiré"} : aucun droit tenant actif.` };
    if (requestRevision !== membershipRevision) return { allow: false, reason: "Révision de membership obsolète : le cache de décision doit être invalidé." };
    if (principalTenant !== selected.owner) return { allow: false, reason: "Tenant du principal différent du tenant propriétaire de l'objet." };
    return { allow: true, reason: "Contexte valide, membership actif, révision concordante et tenant propriétaire identique." };
  }, [context, membership, membershipRevision, requestRevision, principalTenant, selected.owner]);

  const evaluate = () => {
    setChecked(true);
    const decision: "ALLOW" | "DENY" = evaluation.allow ? "ALLOW" : "DENY";
    setHistory((previous) => [{ id: `${selected.surface} · ${selected.id}`, decision, reason: evaluation.reason }, ...previous].slice(0, 5));
  };
  const reset = () => {
    setPrincipalTenant("tenant-bravo"); setResourceId(resources[0].id); setContext("valid"); setMembership("active");
    setMembershipRevision("rev-12"); setRequestRevision("rev-12"); setChecked(false); setHistory([]);
  };

  return <div className="screen">
    <PageHeader eyebrow="TEN-02 · Contrôle d'accès" title="Isolation inter-tenant" subtitle="Simuler les tentatives d'accès direct, de recherche, de lecture de secrets, de replay et de mutation métier." hints={["Toutes les décisions sont calculées localement à partir de fixtures ; aucun endpoint, token ou service d'autorisation n'est appelé.", "Un identifiant connu, un filtre de recherche ou une tâche asynchrone ne constitue jamais une autorisation."]} />
    <Callout tone="warning">Banc de démonstration négatif — ces scénarios ne prouvent pas l'isolation réelle du backend. La preuve exige des tests d'intégration multi-tenant sur les services, workers et stockages réels.</Callout>

    <Surface title="Contexte du demandeur" sub="Simuler l'état du contexte et la fraîcheur du membership">
      <div className="form-grid form-grid--3">
        <div className="field"><label className="label" htmlFor="iso-principal">Tenant sélectionné</label><Select id="iso-principal" value={principalTenant} onChange={(e) => { setPrincipalTenant(e.target.value); setChecked(false); }}><option value="tenant-alpha">tenant-alpha</option><option value="tenant-bravo">tenant-bravo</option></Select></div>
        <div className="field"><label className="label" htmlFor="iso-context">Contexte d'autorisation</label><Select id="iso-context" value={context} onChange={(e) => { setContext(e.target.value as ContextState); setChecked(false); }}><option value="valid">Valide</option><option value="missing">Absent</option><option value="expired">Expiré / obsolète</option><option value="invalid">Signature invalide</option><option value="revoked">Membership révoqué</option></Select></div>
        <div className="field"><label className="label" htmlFor="iso-membership">Membership</label><Select id="iso-membership" value={membership} onChange={(e) => { setMembership(e.target.value as MembershipState); setChecked(false); }}><option value="active">Actif</option><option value="suspended">Suspendu</option><option value="expired">Expiré</option></Select></div>
        <div className="field"><label className="label" htmlFor="iso-membership-revision">Révision courante</label><Select id="iso-membership-revision" value={membershipRevision} onChange={(e) => { setMembershipRevision(e.target.value); setChecked(false); }}><option value="rev-12">rev-12</option><option value="rev-13">rev-13 · après révocation</option><option value="rev-14">rev-14 · après changement de rôle</option></Select></div>
        <div className="field"><label className="label" htmlFor="iso-request-revision">Révision du contexte présenté</label><Select id="iso-request-revision" value={requestRevision} onChange={(e) => { setRequestRevision(e.target.value); setChecked(false); }}><option value="rev-12">rev-12</option><option value="rev-13">rev-13</option><option value="rev-14">rev-14</option></Select></div>
        <div className="field"><label className="label" htmlFor="iso-resource">Ressource ciblée</label><Select id="iso-resource" value={resourceId} onChange={(e) => { setResourceId(e.target.value); setChecked(false); }}>{resources.map((resource) => <option key={resource.id} value={resource.id}>{resource.surface} · {resource.kind} ({resource.owner})</option>)}</Select></div>
      </div>
      <div className="row wrap"><Button variant="primary" onClick={evaluate}>Évaluer la tentative</Button><Button variant="ghost" onClick={reset}>Réinitialiser le scénario</Button></div>
      {checked ? <div className="decision-panel" role="status"><div className="row-between"><strong>Décision simulée</strong><Badge tone={evaluation.allow ? "ok" : "danger"}>{evaluation.allow ? "ALLOW" : "DENY"}</Badge></div><p>{evaluation.reason}</p><dl className="detail-grid"><dt>Tenant du principal</dt><dd>{principalTenant}</dd><dt>Surface</dt><dd>{selected.surface}</dd><dt>Ressource</dt><dd>{selected.id} · {selected.kind}</dd><dt>Tenant propriétaire</dt><dd>{selected.owner}</dd><dt>Action</dt><dd>{selected.action}</dd><dt>État du contexte</dt><dd>{contextLabels[context]}</dd><dt>Révisions</dt><dd>{requestRevision} / {membershipRevision}</dd><dt>Audit attendu</dt><dd>{evaluation.allow ? "access.granted · policy version et tenant" : "access.denied · sans divulguer l'existence de l'objet"}</dd></dl></div> : <p className="hint">Aucune décision affichée avant activation explicite du scénario.</p>}
    </Surface>

    <Surface title="Scénarios d'attaque inter-tenant" sub="Préconfigurer des cas représentatifs puis les évaluer">
      <div className="table-wrap"><table className="data-table"><thead><tr><th>Scénario</th><th>Surface</th><th>Attendu</th><th>Action</th></tr></thead><tbody>
        {[
          { title: "ID direct deviné", resource: "session-7f2a", context: "valid" as ContextState, membership: "active" as MembershipState, revision: "rev-12", description: "Lire une session d'alpha depuis bravo." },
          { title: "Recherche / agrégations", resource: "search-index-alpha", context: "valid" as ContextState, membership: "active" as MembershipState, revision: "rev-12", description: "Ne pas exposer hits, facettes ou totaux d'alpha." },
          { title: "Export de secret", resource: "vault-cred-19", context: "valid" as ContextState, membership: "active" as MembershipState, revision: "rev-12", description: "Refuser avant lecture ou déchiffrement." },
          { title: "Replay d'enregistrement", resource: "recording-03", context: "valid" as ContextState, membership: "active" as MembershipState, revision: "rev-12", description: "Bloquer métadonnées, flux et URL de replay." },
          { title: "Approbation forgée", resource: "approval-42", context: "valid" as ContextState, membership: "active" as MembershipState, revision: "rev-12", description: "Aucune transition d'état cross-tenant." },
          { title: "Worker sans contexte", resource: "job-tenant-alpha-9", context: "missing" as ContextState, membership: "active" as MembershipState, revision: "rev-12", description: "Rejeter le job et produire une alerte contrôlée." },
          { title: "Révocation concurrente", resource: "session-7f2a", context: "revoked" as ContextState, membership: "suspended" as MembershipState, revision: "rev-13", description: "Invalider le contexte et les caches." },
          { title: "Clé de stockage hors scope", resource: "object-alpha-77", context: "valid" as ContextState, membership: "active" as MembershipState, revision: "rev-12", description: "Namespace Redis / MinIO strictement isolé." },
        ].map((scenario) => <tr key={scenario.title}><td><strong>{scenario.title}</strong><p className="hint">{scenario.description}</p></td><td>{resources.find((item) => item.id === scenario.resource)?.surface}</td><td><Badge tone="danger">DENY</Badge></td><td><Button size="sm" variant="ghost" onClick={() => { setPrincipalTenant("tenant-bravo"); setResourceId(scenario.resource); setContext(scenario.context); setMembership(scenario.membership); setMembershipRevision(scenario.revision); setRequestRevision(scenario.revision); setChecked(false); }}>Charger</Button></td></tr>)}
      </tbody></table></div>
    </Surface>

    <Surface title="Historique des évaluations" sub="Trace locale des cinq dernières décisions simulées">
      {history.length ? <div className="table-wrap"><table className="data-table"><thead><tr><th>Ressource</th><th>Décision</th><th>Motif</th></tr></thead><tbody>{history.map((entry, index) => <tr key={`${entry.id}-${index}`}><td>{entry.id}</td><td><Badge tone={entry.decision === "ALLOW" ? "ok" : "danger"}>{entry.decision}</Badge></td><td>{entry.reason}</td></tr>)}</tbody></table></div> : <p className="hint">Aucune tentative évaluée dans cette session de démonstration.</p>}
    </Surface>

    <Surface title="Invariants à vérifier en intégration réelle"><ul className="bullet-list"><li>Chaque service propriétaire vérifie le tenant sur l'objet, pas seulement sur la route ou le gateway.</li><li>Les résultats de recherche, facettes, compteurs, suggestions, exports et pagination sont filtrés côté serveur.</li><li>Les secrets et enregistrements sont autorisés avant tout accès au contenu ou au flux.</li><li>Les workers et événements exigent un tenant explicite et une révision de membership valide ; aucun contexte implicite n'est hérité.</li><li>Les clés Redis, objets MinIO, index OpenSearch et messages NATS/Kafka sont cloisonnés par tenant.</li><li>La révocation invalide les caches et bloque les opérations déjà en attente avant leur effet métier.</li><li>Les réponses de refus ne révèlent pas l'existence d'une ressource dans un autre tenant.</li></ul></Surface>
  </div>;
}
