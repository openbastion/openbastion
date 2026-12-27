import { useMemo, useState } from "react";
import { Badge, Button, Callout, Select, Surface } from "../design/ui";
import { PageHeader } from "../components/PageHeader";

type MembershipState = "active" | "suspended" | "expired" | "missing";
type TenantRole = "tenant-admin" | "operator" | "auditor" | "requester" | "approver";
type Action = "read" | "operate" | "manage" | "approve";
type ResourceScope = "tenant" | "platform";

const roles = [
  { role: "Global Admin", scope: "Plateforme", permissions: "Gouvernance globale, configuration et support contrôlé", boundary: "Aucun accès implicite aux secrets ou sessions d'un tenant" },
  { role: "Tenant Admin", scope: "Un tenant", permissions: "Membres, ressources, politiques et délégations du tenant", boundary: "Ne peut ni lire ni administrer un tenant voisin" },
  { role: "Operator", scope: "Tenant + capacités", permissions: "Opérations privilégiées explicitement déléguées", boundary: "Accès limité à la ressource et à la durée autorisées" },
  { role: "Auditor", scope: "Périmètre attribué", permissions: "Consultation des preuves et journaux autorisés", boundary: "Lecture seule, exports soumis aux mêmes scopes" },
  { role: "Requester / Approver", scope: "Membership", permissions: "Demandes propres et décisions confiées", boundary: "Séparation des tâches et anti-auto-approbation" },
];

const roleLabels: Record<TenantRole, string> = {
  "tenant-admin": "Tenant Admin",
  operator: "Operator",
  auditor: "Auditor",
  requester: "Requester",
  approver: "Approver",
};

export function TenantModelScreen() {
  const [principal, setPrincipal] = useState("member");
  const [tenant, setTenant] = useState("tenant-alpha");
  const [membership, setMembership] = useState<MembershipState>("active");
  const [role, setRole] = useState<TenantRole>("operator");
  const [resourceTenant, setResourceTenant] = useState("tenant-alpha");
  const [resourceScope, setResourceScope] = useState<ResourceScope>("tenant");
  const [action, setAction] = useState<Action>("operate");
  const [evaluated, setEvaluated] = useState(false);

  const decision = useMemo(() => {
    if (resourceScope === "platform") return principal === "global-admin" && action === "manage" ? "allow" : "deny";
    if (principal === "global-admin") return "deny";
    if (membership !== "active" || tenant !== resourceTenant) return "deny";
    const allowed: Record<TenantRole, Action[]> = {
      "tenant-admin": ["read", "operate", "manage", "approve"],
      operator: ["read", "operate"],
      auditor: ["read"],
      requester: ["read"],
      approver: ["read", "approve"],
    };
    return allowed[role].includes(action) ? "allow" : "deny";
  }, [action, membership, principal, resourceScope, resourceTenant, role, tenant]);

  const reason = useMemo(() => {
    if (resourceScope === "platform") return decision === "allow" ? "Rôle plateforme et action compatibles." : "Une ressource plateforme exige une capacité plateforme explicite.";
    if (principal === "global-admin") return "Le rôle Global Admin ne confère aucun accès implicite aux données d'un tenant.";
    if (membership !== "active") return `Membership ${membership === "missing" ? "absent" : membership === "expired" ? "expiré" : "suspendu"} : refus par défaut.`;
    if (tenant !== resourceTenant) return "Le tenant sélectionné ne correspond pas au tenant propriétaire de la ressource.";
    return decision === "allow" ? `Membership actif et capacité ${roleLabels[role]} compatible avec l'action.` : `Le rôle ${roleLabels[role]} ne possède pas la capacité ${action}.`;
  }, [action, decision, membership, principal, resourceScope, resourceTenant, role, tenant]);

  function resetSimulation() {
    setPrincipal("member");
    setTenant("tenant-alpha");
    setMembership("active");
    setRole("operator");
    setResourceTenant("tenant-alpha");
    setResourceScope("tenant");
    setAction("operate");
    setEvaluated(false);
  }

  return <div className="screen">
    <PageHeader eyebrow="TEN-01 · Gouvernance" title="Modèle Multi-Tenant" subtitle="Explorer les frontières de responsabilité et simuler une décision de contexte tenant." hints={["Le sélecteur ci-dessous est un simulateur de conception, pas un sélecteur de tenant livré en production.", "Aucune identité, membership, permission ou donnée backend n'est créée ou modifiée : toutes les décisions sont calculées localement à partir de règles de démonstration."]} />
    <Callout tone="warning"><strong>Prototype de conception uniquement.</strong> Le modèle et les décisions affichées ne constituent ni un contrat backend ni une preuve d'isolation effective.</Callout>
    <div className="grid-2">
      <Surface title="Objets de gouvernance" sub="Relations logiques proposées, sans schéma de base figé">
        <div className="tenant-flow">
          <div className="tenant-node"><strong>Platform</strong><span>Politiques globales · services système</span></div>
          <div className="tenant-connector">1 → N</div>
          <div className="tenant-node tenant-node--primary"><strong>Tenant / Organisation</strong><span>Frontière d'isolation et de responsabilité</span></div>
          <div className="tenant-connector">1 → N</div>
          <div className="tenant-node"><strong>Resources · Policies · Workflows</strong><span>Objets rattachés au tenant</span></div>
          <div className="tenant-connector">N ↔ N</div>
          <div className="tenant-node"><strong>Principal ↔ Membership</strong><span>Rôle, statut, validité, attributs et provenance</span></div>
        </div>
      </Surface>
      <Surface title="Cycle de vie du contexte" sub="Contrôles attendus à chaque frontière">
        <ol className="tenant-steps">
          <li><strong>Authentifier</strong><span>Établir le principal et la provenance des claims.</span></li>
          <li><strong>Résoudre le membership</strong><span>Vérifier tenant actif, statut, validité et révocation.</span></li>
          <li><strong>Autoriser</strong><span>Évaluer RBAC + ABAC sur action, ressource et contexte.</span></li>
          <li><strong>Propager</strong><span>Contexte attesté dans REST, gRPC, événements et jobs.</span></li>
          <li><strong>Auditer</strong><span>Tracer principal, tenant, décision, policy version et correlation ID.</span></li>
        </ol>
        <Callout tone="danger">Contexte absent, membership expiré, claim obsolète ou signature invalide : refus par défaut. Aucun fallback vers un tenant par défaut.</Callout>
      </Surface>
    </div>
    <Surface title="Simulateur de contexte et d'autorisation" sub="Tester les frontières entre rôle, membership, tenant propriétaire et action demandée">
      <div className="form-grid form-grid--3">
        <div className="field"><label className="label" htmlFor="model-principal">Type de principal</label><Select id="model-principal" value={principal} onChange={(event) => { setPrincipal(event.target.value); setEvaluated(false); }}><option value="member">Membre tenant</option><option value="global-admin">Global Admin</option></Select></div>
        <div className="field"><label className="label" htmlFor="model-tenant">Tenant du contexte</label><Select id="model-tenant" value={tenant} onChange={(event) => { setTenant(event.target.value); setEvaluated(false); }}><option value="tenant-alpha">tenant-alpha</option><option value="tenant-bravo">tenant-bravo</option></Select></div>
        <div className="field"><label className="label" htmlFor="model-membership">État du membership</label><Select id="model-membership" value={membership} onChange={(event) => { setMembership(event.target.value as MembershipState); setEvaluated(false); }}><option value="active">Actif</option><option value="suspended">Suspendu</option><option value="expired">Expiré</option><option value="missing">Absent</option></Select></div>
        <div className="field"><label className="label" htmlFor="model-role">Rôle tenant</label><Select id="model-role" value={role} disabled={principal === "global-admin"} onChange={(event) => { setRole(event.target.value as TenantRole); setEvaluated(false); }}>{Object.entries(roleLabels).map(([value, label]) => <option key={value} value={value}>{label}</option>)}</Select></div>
        <div className="field"><label className="label" htmlFor="model-resource-scope">Périmètre de la ressource</label><Select id="model-resource-scope" value={resourceScope} onChange={(event) => { setResourceScope(event.target.value as ResourceScope); setEvaluated(false); }}><option value="tenant">Ressource tenant</option><option value="platform">Ressource plateforme</option></Select></div>
        <div className="field"><label className="label" htmlFor="model-resource-tenant">Tenant propriétaire</label><Select id="model-resource-tenant" value={resourceTenant} disabled={resourceScope === "platform"} onChange={(event) => { setResourceTenant(event.target.value); setEvaluated(false); }}><option value="tenant-alpha">tenant-alpha</option><option value="tenant-bravo">tenant-bravo</option></Select></div>
        <div className="field"><label className="label" htmlFor="model-action">Action demandée</label><Select id="model-action" value={action} onChange={(event) => { setAction(event.target.value as Action); setEvaluated(false); }}><option value="read">Lire</option><option value="operate">Opérer</option><option value="manage">Administrer</option><option value="approve">Approuver</option></Select></div>
      </div>
      <div className="row wrap"><Button variant="primary" onClick={() => setEvaluated(true)}>Évaluer le contexte</Button><Button variant="ghost" onClick={resetSimulation}>Réinitialiser</Button></div>
      {evaluated ? <div className="decision-panel" role="status" aria-live="polite"><div className="row-between"><strong>Décision locale simulée</strong><Badge tone={decision === "allow" ? "ok" : "danger"}>{decision.toUpperCase()}</Badge></div><p>{reason}</p><dl className="detail-grid"><dt>Principal</dt><dd>{principal === "global-admin" ? "Global Admin" : "Membre tenant"}</dd><dt>Contexte tenant</dt><dd>{principal === "global-admin" ? "Aucun membership tenant" : `${tenant} · ${membership}`}</dd><dt>Rôle</dt><dd>{principal === "global-admin" ? "Global Admin" : roleLabels[role]}</dd><dt>Ressource</dt><dd>{resourceScope === "platform" ? "Plateforme" : resourceTenant}</dd><dt>Action</dt><dd>{action}</dd><dt>Audit attendu</dt><dd>{decision === "allow" ? "access.granted · policy version · correlation ID" : "access.denied · sans divulgation de l'objet"}</dd></dl></div> : <p className="hint">Configurez un scénario puis évaluez-le. Aucun résultat n'est présumé avant activation.</p>}
    </Surface>
    <Surface title="Matrice des rôles" sub="Capacités indicatives utilisées pour expliquer le modèle">
      <div className="table-wrap"><table className="data-table"><thead><tr><th>Rôle</th><th>Périmètre</th><th>Capacités</th><th>Limite de sécurité</th></tr></thead><tbody>{roles.map((item) => <tr key={item.role}><td><strong>{item.role}</strong></td><td>{item.scope}</td><td>{item.permissions}</td><td>{item.boundary}</td></tr>)}</tbody></table></div>
      <div className="row wrap"><Badge tone="info">RBAC + ABAC</Badge><Badge tone="neutral">Membership révocable</Badge><Badge tone="neutral">Service principals</Badge><Badge tone="warn">Simulation locale</Badge></div>
    </Surface>
    <Surface title="Invariants de conception"><ul className="bullet-list"><li>Le Global Admin administre la plateforme, sans accès implicite aux secrets, sessions ou enregistrements des tenants.</li><li>Un membership absent, suspendu ou expiré ne donne aucun droit tenant.</li><li>Le tenant du contexte doit correspondre au tenant propriétaire de la ressource.</li><li>Les rôles plateforme et tenant restent deux périmètres distincts, sans héritage implicite.</li><li>Les décisions de refus sont auditables sans journaliser les secrets ni les contenus protégés.</li></ul></Surface>
  </div>;
}
