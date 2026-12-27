import { Badge, Callout, Surface } from "../design/ui";
import { PageHeader } from "../components/PageHeader";

const roles = [
  { role: "Global Admin", scope: "Plateforme", permissions: "Gouvernance globale, configuration et support contrôlé", boundary: "Aucun accès implicite aux secrets ou sessions d'un tenant" },
  { role: "Tenant Admin", scope: "Un tenant", permissions: "Membres, ressources, politiques et délégations du tenant", boundary: "Ne peut ni lire ni administrer un tenant voisin" },
  { role: "Operator", scope: "Tenant + capacités", permissions: "Opérations privilégiées explicitement déléguées", boundary: "Accès limité à la ressource et à la durée autorisées" },
  { role: "Auditor", scope: "Périmètre attribué", permissions: "Consultation des preuves et journaux autorisés", boundary: "Lecture seule, exports soumis aux mêmes scopes" },
  { role: "Requester / Approver", scope: "Membership", permissions: "Demandes propres et décisions confiées", boundary: "Séparation des tâches et anti-auto-approbation" },
];

export function TenantModelScreen() {
  return <div className="screen">
    <PageHeader eyebrow="TEN-01 · Gouvernance" title="Modèle Multi-Tenant" subtitle="Poser les frontières de responsabilité avant d'exposer un changement de contexte dans l'interface." hints={["Cette vue documente le modèle cible : elle ne crée aucun tenant, ne change aucun rôle et n'ajoute aucun sélecteur de tenant.", "Le contexte doit provenir d'une identité authentifiée et d'un membership actif, être vérifié par la Gateway puis propagé sur les appels internes mTLS/gRPC."]} />
    <Callout tone="warning"><strong>Décision d'architecture requise.</strong> Le contrat tenant / membership / authorization context doit être accepté et versionné avant toute implémentation backend ou UI de changement de tenant.</Callout>
    <div className="grid-2">
      <Surface title="Objets de gouvernance" sub="Relations logiques proposées, sans schéma de base figé">
        <div className="tenant-flow">
          <div className="tenant-node"><strong>Platform</strong><span>Politiques globales · services système</span></div>
          <div className="tenant-connector">1 → N</div>
          <div className="tenant-node tenant-node--primary"><strong>Tenant / Organisation</strong><span>Frontière d'isolation et de facturation</span></div>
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
          <li><strong>Propager</strong><span>Contexte signé / attesté dans REST, gRPC, événements et jobs.</span></li>
          <li><strong>Auditer</strong><span>Tracer principal, tenant, décision, policy version et correlation ID.</span></li>
        </ol>
        <Callout tone="danger">Contexte absent, membership expiré, claim obsolète ou signature invalide : refus par défaut. Aucun fallback vers un tenant par défaut.</Callout>
      </Surface>
    </div>
    <Surface title="Matrice des rôles" sub="Périmètres indicatifs à formaliser dans l'ADR et les contrats d'autorisation">
      <div className="table-wrap"><table className="data-table"><thead><tr><th>Rôle</th><th>Périmètre</th><th>Capacités</th><th>Limite de sécurité</th></tr></thead><tbody>{roles.map((item) => <tr key={item.role}><td><strong>{item.role}</strong></td><td>{item.scope}</td><td>{item.permissions}</td><td>{item.boundary}</td></tr>)}</tbody></table></div>
      <div className="row wrap"><Badge tone="info">RBAC + ABAC</Badge><Badge tone="neutral">Membership révocable</Badge><Badge tone="neutral">Service principals</Badge><Badge tone="warn">ADR à accepter</Badge></div>
    </Surface>
    <Surface title="Décisions à figer dans TEN-01">
      <ul className="bullet-list"><li>Compatibilité mono-tenant et migration progressive des données existantes.</li><li>Ressources globales vs tenant-scoped et règles d'héritage explicites.</li><li>Changement de contexte multi-tenant : réauthentification / step-up selon risque, invalidation des caches et sessions.</li><li>Jobs système : identité de service dédiée, tenant explicite, jamais d'usurpation d'un utilisateur.</li><li>Propagation et validation du contexte sur PostgreSQL, Redis, OpenSearch, MinIO, NATS/Kafka et gRPC.</li></ul>
    </Surface>
  </div>;
}
