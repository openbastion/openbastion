import { useEffect, useMemo, useState, type ReactNode } from "react";
import { Link, NavLink, Navigate, Route, Routes, useLocation, useNavigate } from "react-router";
import {
  AppBrandMark, AppHeader, AppShell, AppSidebar, Dialog, DialogContent, DialogDescription,
  DialogTitle, Button,
} from "../../../packages/ui/index";
import {
  Dashboard, Infrastructure, Users, Approval, Session, Audit, SystemHealth, Settings,
  Gateway, IdentityProvider, Policies, Reporting, Search, Plus, ArrowRight, Shield,
  Database, Kubernetes, Terminal, Activity, Clock, Lock, Cloud, Network, Integrations,
  Notifications, Risk, FileTransfer,
} from "../../../packages/icons/index.tsx";
import { activity, metrics, requests, resources, sessions } from "../../../packages/fixtures/index";
import { SessionActivePrototype } from "./SessionActivePrototype";
import { SessionWorkbenchPrototype } from "./SessionWorkbenchPrototype";
import { SecurityAuditPrototype } from "./SecurityAuditPrototype";
import { PlatformOperationsPrototype } from "./PlatformOperationsPrototype";
import { InfrastructurePrototype } from "./InfrastructurePrototype";
import { ServiceAccountsPrototype } from "./ServiceAccountsPrototype";
import { GovernancePrototype } from "./GovernancePrototype";
import { AccessReviewsPrototype } from "./AccessReviewsPrototype";
import { IdentityLifecyclePrototype } from "./IdentityLifecyclePrototype";
import { SessionEvidencePrototype } from "./SessionEvidencePrototype";
import { AccessPolicyPrototype } from "./AccessPolicyPrototype";
import { AccessRequestsPrototype } from "./AccessRequestsPrototype";
import { DiagnosticsPrototype } from "./DiagnosticsPrototype";
import { AdminOverviewPrototype } from "./AdminOverviewPrototype";
import { AccessModelPrototype } from "./AccessModelPrototype";
import { SessionPolicyPrototype } from "./SessionPolicyPrototype";
import { SessionRecordsPrototype } from "./SessionRecordsPrototype";
import { SessionOperationsPrototype } from "./SessionOperationsPrototype";
import { TenantAdministrationPrototype } from "./TenantAdministrationPrototype";
import type { DemoResource } from "../../../packages/types/index";

const navGroups = [
  { label: "Workspace", items: [{ path: "/overview", label: "Vue d'ensemble", icon: Dashboard }] },
  { label: "Infrastructure", items: [
    { path: "/infrastructure/assets", label: "Assets", icon: Infrastructure },
    { path: "/infrastructure/groups", label: "Asset groups", icon: Network },
    { path: "/infrastructure/gateways", label: "Gateways", icon: Gateway },
    { path: "/infrastructure/connectors", label: "Connectors", icon: Integrations },
    { path: "/infrastructure/networks", label: "Networks", icon: Network },
    { path: "/infrastructure/environments", label: "Environments", icon: Cloud },
    { path: "/infrastructure/protocols", label: "Protocols", icon: Terminal },
  ] },
  { label: "Identity & access", items: [
    { path: "/identity/users", label: "Users", icon: Users },
    { path: "/identity/groups", label: "Groups", icon: Users },
    { path: "/identity/roles", label: "Roles & permissions", icon: Lock },
    { path: "/identity/providers", label: "Identity providers", icon: IdentityProvider },
    { path: "/identity/policies", label: "Access policies", icon: Policies },
    { path: "/identity/service-accounts", label: "Service accounts", icon: Shield },
  ] },
  { label: "Access governance", items: [
    { path: "/governance/requests", label: "Access requests", icon: Approval },
    { path: "/governance/workflows", label: "Approval workflows", icon: Activity },
    { path: "/governance/reviews", label: "Access reviews", icon: Clock },
    { path: "/governance/emergency", label: "Emergency access", icon: Risk },
  ] },
  { label: "Sessions", items: [
    { path: "/sessions/active", label: "Active sessions", icon: Session },
    { path: "/sessions/workbench", label: "Session Workbench", icon: Terminal },
    { path: "/sessions/mine", label: "My sessions", icon: Users },
    { path: "/sessions/history", label: "Session history", icon: Clock },
    { path: "/sessions/alerts", label: "Session alerts", icon: Notifications },
    { path: "/sessions/reviews", label: "Session reviews", icon: Approval },
    { path: "/sessions/commands", label: "Command search", icon: Terminal },
    { path: "/sessions/recordings", label: "Recordings & replay", icon: FileTransfer },
    { path: "/sessions/policies", label: "Session policies", icon: Shield },
  ] },
  { label: "Security & audit", items: [
    { path: "/security/audit", label: "Audit explorer", icon: Audit },
    { path: "/security/auth-events", label: "Authentication events", icon: Lock },
    { path: "/security/commands", label: "Command history", icon: Terminal },
    { path: "/security/alerts", label: "Security alerts", icon: Notifications },
    { path: "/security/reports", label: "Compliance reports", icon: Reporting },
  ] },
  { label: "Platform operations", items: [
    { path: "/operations/health", label: "System health", icon: SystemHealth },
    { path: "/operations/tenants", label: "Tenant administration", icon: Infrastructure },
    { path: "/operations/ha", label: "High availability & DR", icon: Cloud },
    { path: "/operations/diagnostics", label: "Diagnostics", icon: Search },
    { path: "/operations/integrations", label: "Integrations", icon: Integrations },
    { path: "/operations/settings", label: "Platform settings", icon: Settings },
  ] },
];

const sectionPrefixes: Record<string, string> = {
  "Infrastructure": "/infrastructure/",
  "Identity & access": "/identity/",
  "Access governance": "/governance/",
  "Sessions": "/sessions/",
  "Security & audit": "/security/",
  "Platform operations": "/operations/",
};

const descriptions: Record<string, string> = {
  "/infrastructure/groups": "Organisez les ressources par équipe, criticité et périmètre opérationnel.",
  "/infrastructure/gateways": "Supervisez les points d'entrée et leurs capacités de proxy.",
  "/infrastructure/connectors": "Suivez les annuaires, fournisseurs d'identité et connecteurs externes.",
  "/infrastructure/networks": "Visualisez les segments réseau, zones de confiance et routes autorisées.",
  "/infrastructure/environments": "Comparez les périmètres Production, Staging et Development.",
  "/infrastructure/protocols": "Contrôlez les protocoles publiés et les politiques associées.",
  "/identity/users": "Identités, appartenance aux groupes, état du compte et activité récente.",
  "/identity/groups": "Groupes, sources de provisioning et périmètres d'accès.",
  "/identity/roles": "Rôles, permissions et séparation des responsabilités.",
  "/identity/providers": "OIDC, SAML, LDAP et synchronisation des identités.",
  "/identity/policies": "Comprenez qui peut accéder à quoi, pourquoi et jusqu'à quand.",
  "/identity/service-accounts": "Comptes non humains, propriétaires et rotation des secrets.",
  "/governance/requests": "Demandes d'accès temporaires, justification, risque et approbateurs.",
  "/governance/workflows": "Chaînes d'approbation, règles de quorum et délais de décision.",
  "/governance/reviews": "Revues périodiques des droits et attestations des propriétaires.",
  "/governance/emergency": "Accès d'urgence à portée limitée et revue obligatoire après usage.",
  "/sessions/active": "Sessions en cours, identité, cible, protocole, risque et état d'enregistrement.",
  "/sessions/mine": "Vos sessions privilégiées récentes, le contexte d'accès et leur cycle de vie.",
  "/sessions/history": "Historique des connexions et contexte d'exécution.",
  "/sessions/alerts": "Signaux de risque détectés pendant les sessions privilégiées.",
  "/sessions/reviews": "Revues post-session, attestations et contrôles de conformité.",
  "/sessions/commands": "Recherche des commandes et actions observées dans les sessions enregistrées.",
  "/sessions/recordings": "Enregistrements, recherche d'événements et relecture contrôlée.",
  "/sessions/policies": "Règles de durée, clipboard, transfert, impression et enregistrement.",
  "/security/audit": "Recherche corrélée des actions privilégiées et événements de sécurité.",
  "/security/auth-events": "Connexions, MFA, échecs et changements de contexte d'identité.",
  "/security/commands": "Commandes sensibles, revues et décisions de politique.",
  "/security/alerts": "Signaux de risque, anomalies et investigations ouvertes.",
  "/security/reports": "Rapports de conformité et preuves exportables.",
  "/operations/health": "Disponibilité des services, connecteurs, gateways et dépendances.",
  "/operations/diagnostics": "Localisez la cause d'une connexion échouée sans exposer de credential.",
  "/operations/integrations": "Webhooks, SIEM, ITSM et services externes.",
  "/operations/settings": "Paramètres de plateforme, sessions, notifications et API tokens.",
};

function DemoBanner() {
  return <div className="demo-banner" role="status"><span aria-hidden="true">●</span><strong>MODE DÉMONSTRATION</strong><span>Fixtures locales · aucune action ne touche à une infrastructure réelle.</span></div>;
}

function AdminShell({ children }: { children: ReactNode }) {
  const location = useLocation();
  const navigate = useNavigate();
  const [mobileOpen, setMobileOpen] = useState(false);
  const [paletteOpen, setPaletteOpen] = useState(false);
  const [search, setSearch] = useState("");
  const [theme, setTheme] = useState(document.documentElement.dataset.theme ?? "light");
  const current = navGroups.flatMap((group) => group.items).find((item) => item.path === location.pathname);
  const title = location.pathname === "/overview" ? "Vue d'ensemble" : current?.label ?? "Admin UI";
  const searchResults = navGroups.flatMap((group) => group.items).filter((item) => `${item.label} ${groupName(item.path)}`.toLowerCase().includes(search.toLowerCase()));
  useEffect(function () {
    function onKeyDown(event: KeyboardEvent) {
      if ((event.metaKey || event.ctrlKey) && event.key.toLowerCase() === "k") { event.preventDefault(); setPaletteOpen(true); }
      if (event.key === "Escape") setPaletteOpen(false);
    }
    window.addEventListener("keydown", onKeyDown);
    return function () { window.removeEventListener("keydown", onKeyDown); };
  }, []);
  function toggleTheme() {
    const next = theme === "dark" ? "light" : "dark";
    setTheme(next); document.documentElement.dataset.theme = next; localStorage.setItem("ob-prototype-theme", next);
  }
  return <AppShell
    mainId="main-content"
    mobileOpen={mobileOpen}
    onMobileClose={() => setMobileOpen(false)}
    skipLink={<a href="#main-content" className="fixed left-3 top-2 z-[100] -translate-y-20 rounded-md bg-accent px-3 py-2 text-sm text-on-accent focus:translate-y-0">Passer au contenu</a>}
    sidebar={<AppSidebar
      id="admin-sidebar"
      label="Navigation d'administration"
      mobileOpen={mobileOpen}
      className="bg-surface text-fg [border-right:1px_solid_var(--ob-color-border-subtle)]"
      brand={<div className="brand-lockup"><AppBrandMark className="brand-mark"/><div><strong>OpenBastion</strong><small>Control plane</small></div></div>}
      footer={<div className="admin-sidebar-footer"><div className="flex items-center gap-2"><span className="status-dot"/> <span>Platform nominale</span></div><div className="mt-2">v0.3 · UI Lab</div></div>}
    >
      <nav className="admin-sidebar-nav" aria-label="Modules de la console">
        {navGroups.map((group) => { const item = group.items[0]; const Icon = item.icon; const active = group.label === "Workspace" ? location.pathname === item.path : location.pathname.startsWith(sectionPrefixes[group.label] ?? "__none__"); return <section className="admin-nav-group" key={group.label}><Link to={item.path} onClick={() => setMobileOpen(false)} aria-current={active ? "location" : undefined} className={active ? "admin-nav-link is-active" : "admin-nav-link"}><Icon size={17}/><span>{group.label === "Workspace" ? item.label : group.label}</span></Link></section>; })}
      </nav>
    </AppSidebar>}
    header={<AppHeader
      breadcrumbs={<div className="flex min-w-0 items-center gap-2 text-xs text-fg-secondary"><span>Console</span><span className="text-fg-secondary">/</span><span className="truncate font-semibold text-fg">{title}</span></div>}
      search={<button type="button" className="admin-header-search" onClick={() => setPaletteOpen(true)}><Search size={16}/><span className="flex-1 text-left">Rechercher dans OpenBastion…</span><kbd className="rounded border border-edge bg-surface px-1.5 py-0.5 text-[.62rem]">⌘ K</kbd></button>}
      actions={<div className="admin-header-actions"><span className="demo-pill">● DEMO</span><button type="button" className="icon-button" aria-label="Changer de thème" onClick={toggleTheme}>{theme === "dark" ? "☼" : "◐"}</button><button type="button" className="icon-button" aria-label="Notifications" title="Open security alerts" onClick={() => navigate("/security/alerts")}><Notifications size={16}/></button><span className="user-avatar" aria-label="Administrateur de démonstration">AD</span><button type="button" className="icon-button md:hidden" aria-label="Ouvrir la navigation" aria-expanded={mobileOpen} onClick={() => setMobileOpen(true)}>☰</button></div>}
    />}
    banner={<DemoBanner />}
  >
    {(() => { const group = navGroups.find((candidate) => candidate.items.some((item) => location.pathname.startsWith(sectionPrefixes[candidate.label] ?? "__none__"))); return group ? <nav aria-label={`Onglets ${group.label}`} className="sticky top-0 z-20 -mx-4 mb-5 flex gap-1 overflow-x-auto border-b border-edge bg-surface px-4 py-2 sm:-mx-6 sm:px-6">{group.items.map((item) => <NavLink key={item.path} to={item.path} end className={({ isActive }) => `whitespace-nowrap rounded-md px-3 py-2 text-xs font-semibold no-underline transition-colors ${isActive ? "bg-accent-subtle text-accent" : "text-fg-secondary hover:bg-surface-muted hover:text-fg"}`}><span>{item.label}</span></NavLink>)}</nav> : null; })()}
    {children}
    <Dialog open={paletteOpen} onOpenChange={setPaletteOpen}>
      <DialogContent className="max-w-xl">
        <DialogTitle>Recherche globale</DialogTitle>
        <DialogDescription>Accédez rapidement à un module de la console.</DialogDescription>
        <label className="mt-3 block"><span className="field-label">Rechercher un module</span><input autoFocus className="field-control" value={search} onChange={(event) => setSearch(event.target.value)} placeholder="Users, sessions, audit…" /></label>
        <div className="mt-3 max-h-72 overflow-auto">{searchResults.map((item) => <Link key={item.path} to={item.path} onClick={() => setPaletteOpen(false)} className="flex items-center justify-between border-b border-edge px-2 py-3 text-sm no-underline hover:bg-surface-muted"><span className="text-fg">{item.label}</span><ArrowRight size={15}/></Link>)}{searchResults.length === 0 ? <p className="empty-state">Aucun module trouvé.</p> : null}</div>
      </DialogContent>
    </Dialog>
  </AppShell>;
}

function groupName(path: string) { return path.split("/")[1] ?? ""; }

function PageHeading({ title, description, actions }: { title: string; description: string; actions?: ReactNode }) {
  return <div className="page-head"><div><h1>{title}</h1><p>{description}</p></div>{actions ? <div className="page-actions">{actions}</div> : null}</div>;
}

function OverviewPage() {
  const navigate = useNavigate();
  const [period, setPeriod] = useState("7 jours");
  const [refreshed, setRefreshed] = useState("à l'instant");
  const chartData: Record<string, number[][]> = { "24 heures": [[42,28],[65,39],[50,35],[76,52],[60,42],[90,61],[72,48]], "7 jours": [[46,30],[64,40],[55,38],[80,52],[70,48],[92,60],[76,54]], "30 jours": [[58,41],[72,48],[66,44],[84,60],[76,52],[96,67],[82,58]] };
  return <div className="page-wrap">
    <PageHeading title="Vue d'ensemble" description="La posture opérationnelle de vos accès privilégiés, en un seul endroit." actions={<><select className="field-control !w-auto" aria-label="Période" value={period} onChange={(event) => setPeriod(event.target.value)}><option>24 heures</option><option>7 jours</option><option>30 jours</option></select><Button variant="secondary" onClick={() => setRefreshed("à l'instant")}>↻ Actualiser</Button><Button onClick={() => navigate("/infrastructure/assets")}> <Plus size={15}/> Ajouter un asset</Button></>}/>
    <div className="mb-3 flex items-center justify-between text-[.68rem] text-fg-secondary"><span>Vue consolidée · données de démonstration</span><span>Dernière actualisation : {refreshed}</span></div>
    <div className="metric-grid">{metrics.map((metric, index) => <section className="metric-card" key={metric.label}><div className="metric-top"><span>{metric.label}</span><span className="text-accent">{[<Session size={17}/>,<Approval size={17}/>,<Infrastructure size={17}/>,<Risk size={17}/>][index]}</span></div><div className="metric-value">{metric.value}</div><div className="metric-foot"><span className="metric-delta">{metric.change}</span><span>{metric.note}</span></div></section>)}</div>
    <div className="dashboard-grid">
      <section className="surface"><div className="surface-head"><div><h2>Activité des sessions</h2><p>Connexions démarrées et terminées · {period}</p></div><div className="chart-legend"><span><i className="legend-dot"/>Démarrées</span><span><i className="legend-dot" style={{background:"#9dbbe7"}}/>Terminées</span></div></div><div className="chart-area" role="group" aria-label="Activité des sessions ; sélectionner une période ouvre les sessions actives">{chartData[period].map(([started, ended], index) => <button type="button" className="chart-column" key={index} aria-label={`Voir les sessions du ${["lundi","mardi","mercredi","jeudi","vendredi","samedi","dimanche"][index]}`} onClick={() => navigate("/sessions/active")}><i aria-hidden="true" className="chart-bar primary" style={{height:`${started}%`}}/><i aria-hidden="true" className="chart-bar" style={{height:`${ended}%`}}/></button>)}</div><div className="chart-labels"><span>Lun</span><span>Mar</span><span>Mer</span><span>Jeu</span><span>Ven</span><span>Sam</span><span>Dim</span></div></section>
      <section className="surface"><div className="surface-head"><div><h2>Activité récente</h2><p>Événements de la plateforme</p></div><Link className="text-xs font-semibold text-accent no-underline" to="/security/audit">Tout voir →</Link></div><div className="activity-list">{activity.map((item) => <div className="activity-item" key={item.time}><span className="activity-time">{item.time}</span><div><div className="activity-title"><i className={`status-dot ${item.tone === "info" ? "neutral" : ""}`}/>{item.title}</div><div className="activity-detail">{item.detail}</div></div></div>)}</div></section>
    </div>
    <div className="dashboard-grid">
      <section className="surface"><div className="surface-head"><div><h2>Demandes nécessitant une décision</h2><p>Les demandes en attente de revue</p></div><Link className="text-xs font-semibold text-accent no-underline" to="/governance/requests">Ouvrir la file →</Link></div><div className="overflow-x-auto" tabIndex={0} role="region" aria-label="Tableau de données défilant"><table className="data-table"><thead><tr><th>Demande</th><th>Ressource</th><th>Durée</th><th>Statut</th><th/></tr></thead><tbody>{requests.filter((request) => request.status === "pending").map((request) => <tr key={request.id}><td><span className="table-primary">{request.id}</span><div className="table-sub">{request.requestedAt}</div></td><td><span className="table-primary">{request.resourceName}</span><div className="table-sub">{request.justification}</div></td><td>{request.duration}</td><td><span className="state-badge warning">En attente</span></td><td><Link to="/governance/requests" className="text-xs font-semibold text-accent no-underline">Examiner →</Link></td></tr>)}</tbody></table></div></section>
      <section className="surface"><div className="surface-head"><div><h2>Santé des connecteurs</h2><p>Disponibilité des dépendances critiques</p></div><Link to="/operations/health" className="text-xs font-semibold text-accent no-underline">Diagnostics →</Link></div><div className="activity-list">{[{name:"Active Directory EU",detail:"1 248 identités synchronisées",status:"healthy"},{name:"Entra ID",detail:"Dernière synchro · il y a 4 min",status:"healthy"},{name:"Gateway eu-west-1",detail:"Latence médiane · 42 ms",status:"healthy"},{name:"OpenSearch audit",detail:"Retard d'indexation · 2 min",status:"warning"}].map((item) => <div className="activity-item" key={item.name}><span className={`status-dot ${item.status === "warning" ? "warning" : ""}`}/><div><div className="activity-title">{item.name}</div><div className="activity-detail">{item.detail}</div></div><span className={`state-badge ${item.status === "warning" ? "warning" : ""}`}>{item.status === "warning" ? "Dégradé" : "Opérationnel"}</span></div>)}</div></section>
    </div>
  </div>;
}

function AssetsPage() {
  const [filter, setFilter] = useState("");
  const [environment, setEnvironment] = useState("Tous");
  const [items, setItems] = useState<DemoResource[]>(resources);
  const [open, setOpen] = useState(false);
  const [name, setName] = useState("");
  const [host, setHost] = useState("");
  const [protocol, setProtocol] = useState("ssh");
  const [notice, setNotice] = useState("");
  const visible = useMemo(() => items.filter((item) => `${item.name} ${item.host} ${item.group} ${item.tags.join(" ")}`.toLowerCase().includes(filter.toLowerCase()) && (environment === "Tous" || item.environment === environment)), [items, filter, environment]);
  function createAsset(event: React.FormEvent<HTMLFormElement>) {
    event.preventDefault();
    const next: DemoResource = { id: `ast-demo-${items.length + 1}`, name, description: "Ressource ajoutée dans la démonstration", protocol: protocol as DemoResource["protocol"], environment: "Development", host, group: "Nouveau groupe", health: "healthy", lastAccess: "Jamais", favorite: false, tags: ["demo"] };
    setItems((current) => [next, ...current]); setNotice(`${name} a été ajouté aux fixtures locales.`); setName(""); setHost(""); setOpen(false);
  }
  return <div className="page-wrap"><PageHeading title="Assets" description="Inventaire des ressources protégées et de leurs chemins d'accès." actions={<><Button variant="secondary" onClick={() => setNotice("Export de démonstration préparé localement.")}>Exporter</Button><Button onClick={() => setOpen(true)}><Plus size={15}/> Ajouter une ressource</Button></>}/>{notice ? <p className="mb-3 text-xs text-success" role="status">{notice}</p> : null}<section className="surface"><div className="filter-row"><input className="field-control !w-72" value={filter} onChange={(event) => setFilter(event.target.value)} placeholder="Rechercher un asset, host, tag…" aria-label="Rechercher un asset"/><select className="field-control !w-44" value={environment} onChange={(event) => setEnvironment(event.target.value)} aria-label="Filtrer par environnement"><option>Tous</option><option>Production</option><option>Staging</option><option>Development</option></select><span className="ml-auto text-xs text-fg-secondary">{visible.length} ressources</span></div><div className="overflow-x-auto" tabIndex={0} role="region" aria-label="Tableau de données défilant"><table className="data-table"><thead><tr><th>Ressource</th><th>Protocole</th><th>Environnement</th><th>Gateway / groupe</th><th>Santé</th><th>Dernier accès</th><th/></tr></thead><tbody>{visible.map((asset) => <tr key={asset.id}><td><span className="table-primary">{asset.name}</span><div className="table-sub">{asset.host}</div></td><td><span className="protocol-chip">{asset.protocol.toUpperCase()}</span></td><td>{asset.environment}</td><td>{asset.group}</td><td><span className={`state-badge ${asset.health === "offline" ? "danger" : asset.health === "degraded" ? "warning" : ""}`}><i className={`status-dot ${asset.health === "offline" ? "danger" : asset.health === "degraded" ? "warning" : ""}`}/>{asset.health === "healthy" ? "Opérationnel" : asset.health === "degraded" ? "Dégradé" : "Hors ligne"}</span></td><td>{asset.lastAccess}</td><td><button className="text-xs font-semibold text-accent" onClick={() => setNotice(`Fiche ${asset.name} ouverte en mode démonstration.`)}>Détails →</button></td></tr>)}</tbody></table>{visible.length === 0 ? <p className="empty-state">Aucune ressource ne correspond à ces filtres.</p> : null}</div></section>
    <Dialog open={open} onOpenChange={setOpen}><DialogContent className="max-w-lg"><DialogTitle>Ajouter une ressource</DialogTitle><DialogDescription>Créer un asset de démonstration. Aucune cible réelle ne sera contactée.</DialogDescription><form className="field-group mt-4" onSubmit={createAsset}><label><span className="field-label">Nom de la ressource *</span><input required className="field-control" value={name} onChange={(event) => setName(event.target.value)} placeholder="ex. app-prod-03"/></label><label><span className="field-label">Adresse / hostname *</span><input required className="field-control" value={host} onChange={(event) => setHost(event.target.value)} placeholder="10.24.0.10"/></label><label><span className="field-label">Protocole</span><select className="field-control" value={protocol} onChange={(event) => setProtocol(event.target.value)}><option value="ssh">SSH</option><option value="rdp">RDP</option><option value="vnc">VNC</option><option value="postgresql">PostgreSQL</option><option value="kubernetes">Kubernetes</option></select></label><div className="modal-actions"><Button type="button" variant="secondary" onClick={() => setOpen(false)}>Annuler</Button><Button type="submit">Ajouter à la démo</Button></div></form></DialogContent></Dialog>
  </div>;
}


function GovernanceRequestsPage() {
  const [items, setItems] = useState(requests);
  const [selected, setSelected] = useState<(typeof requests)[number] | null>(null);
  const [reason, setReason] = useState("");
  const [notice, setNotice] = useState("");
  function decide(status: "approved" | "rejected") {
    if (!selected || (status === "rejected" && reason.trim().length < 8)) return;
    setItems((current) => current.map((item) => item.id === selected.id ? { ...item, status } : item));
    setNotice(`${selected.id} : décision ${status === "approved" ? "approuvée" : "refusée"} enregistrée dans les fixtures locales.`);
    setSelected(null); setReason("");
  }
  return <div className="page-wrap"><PageHeading title="Access requests" description="Examinez la justification, la portée, le risque et la durée avant de prendre une décision." actions={<Button variant="secondary" onClick={() => setNotice("File actualisée à partir des fixtures locales.")}>↻ Actualiser</Button>}/>{notice ? <p className="mb-3 text-xs text-success" role="status">{notice}</p> : null}<section className="surface"><div className="surface-head"><div><h2>File de validation</h2><p>{items.filter((item) => item.status === "pending").length} demandes en attente</p></div><span className="state-badge warning">Revue requise</span></div><div className="overflow-x-auto" tabIndex={0} role="region" aria-label="Tableau de données défilant"><table className="data-table"><thead><tr><th>Demandeur</th><th>Ressource</th><th>Justification</th><th>Durée</th><th>Statut</th><th/></tr></thead><tbody>{items.map((item, index) => <tr key={item.id}><td><span className="table-primary">{["j.bernard","s.dubois","a.martin"][index % 3]}</span><div className="table-sub">{item.id}</div></td><td><span className="table-primary">{item.resourceName}</span><div className="table-sub">{item.protocol.toUpperCase()}</div></td><td>{item.justification}</td><td>{item.duration}</td><td><span className={`state-badge ${item.status === "pending" ? "warning" : item.status === "rejected" ? "danger" : ""}`}>{item.status === "pending" ? "En attente" : item.status === "approved" ? "Approuvée" : "Refusée"}</span></td><td><Button variant="secondary" className="btn-sm" onClick={() => setSelected(item)}>{item.status === "pending" ? "Examiner" : "Détails"}</Button></td></tr>)}</tbody></table></div></section><Dialog open={Boolean(selected)} onOpenChange={(open) => { if (!open) setSelected(null); }}><DialogContent className="max-w-lg"><DialogTitle>Examiner la demande</DialogTitle><DialogDescription>La décision et sa justification doivent être attribuées à un approbateur.</DialogDescription>{selected ? <div className="mt-4"><div className="rounded-lg border border-edge bg-surface-muted p-3"><div className="text-sm font-semibold">{selected.resourceName}</div><div className="mt-1 text-xs text-fg-secondary">{selected.id} · {selected.protocol.toUpperCase()} · {selected.duration}</div><p className="mt-3 text-xs leading-5 text-fg-secondary">{selected.justification}</p></div><label className="mt-4 block"><span className="field-label">Motif de décision / rejet</span><textarea className="field-control min-h-20" value={reason} onChange={(event) => setReason(event.target.value)} placeholder="Contexte de la décision…"/></label><div className="modal-actions"><Button variant="secondary" onClick={() => setSelected(null)}>Fermer</Button><Button variant="danger" disabled={selected.status !== "pending" || reason.trim().length < 8} onClick={() => decide("rejected")}>Refuser</Button><Button disabled={selected.status !== "pending"} onClick={() => decide("approved")}>Approuver temporairement</Button></div></div> : null}</DialogContent></Dialog></div>;
}

function UsersPage() {
  const [users, setUsers] = useState([{ name: "Alex Martin", email: "alex.martin@example.test", role: "Security Operator", status: "Actif" }, { name: "Sarah Dubois", email: "sarah.dubois@example.test", role: "Tenant Admin", status: "Actif" }, { name: "Julien Bernard", email: "julien.bernard@example.test", role: "Database Operator", status: "Invitation en attente" }]);
  const [open, setOpen] = useState(false); const [name, setName] = useState(""); const [email, setEmail] = useState(""); const [role, setRole] = useState("Security Operator"); const [notice, setNotice] = useState("");
  function addUser(event: React.FormEvent<HTMLFormElement>) { event.preventDefault(); setUsers((current) => [{ name, email, role, status: "Invitation en attente" }, ...current]); setNotice(`Invitation locale préparée pour ${email}.`); setOpen(false); setName(""); setEmail(""); }
  return <div className="page-wrap"><PageHeading title="Users" description="Identités, appartenance aux groupes, rôles effectifs et cycle de vie des comptes." actions={<Button onClick={() => setOpen(true)}><Plus size={15}/> Inviter un utilisateur</Button>}/>{notice ? <p className="mb-3 text-xs text-success" role="status">{notice}</p> : null}<section className="surface"><div className="surface-head"><div><h2>Annuaire des utilisateurs</h2><p>{users.length} identités de démonstration</p></div><span className="state-badge">Provisioning simulé</span></div><div className="overflow-x-auto" tabIndex={0} role="region" aria-label="Tableau de données défilant"><table className="data-table"><thead><tr><th>Utilisateur</th><th>Rôle</th><th>Statut</th><th>Dernière activité</th><th/></tr></thead><tbody>{users.map((user) => <tr key={user.email}><td><span className="table-primary">{user.name}</span><div className="table-sub">{user.email}</div></td><td>{user.role}</td><td><span className={`state-badge ${user.status.startsWith("Invitation") ? "warning" : ""}`}>{user.status}</span></td><td>Il y a 18 min</td><td><button className="text-xs font-semibold text-accent" onClick={() => setNotice(`Fiche de ${user.name} ouverte en mode démo.`)}>Voir →</button></td></tr>)}</tbody></table></div></section><Dialog open={open} onOpenChange={setOpen}><DialogContent className="max-w-lg"><DialogTitle>Inviter un utilisateur</DialogTitle><DialogDescription>Créer une invitation locale pour valider le parcours IAM.</DialogDescription><form className="field-group mt-4" onSubmit={addUser}><label><span className="field-label">Nom complet *</span><input className="field-control" required value={name} onChange={(event) => setName(event.target.value)} /></label><label><span className="field-label">Adresse e-mail *</span><input className="field-control" type="email" required value={email} onChange={(event) => setEmail(event.target.value)} /></label><label><span className="field-label">Rôle initial</span><select className="field-control" value={role} onChange={(event) => setRole(event.target.value)}><option>Security Operator</option><option>Tenant Admin</option><option>Database Operator</option><option>Auditor</option></select></label><div className="modal-actions"><Button type="button" variant="secondary" onClick={() => setOpen(false)}>Annuler</Button><Button type="submit">Créer l'invitation</Button></div></form></DialogContent></Dialog></div>;
}

function ConnectorsPage() {
  const [connectors, setConnectors] = useState([{ id:"con-01", name:"Active Directory EU", provider:"LDAP / AD", endpoint:"ldaps://ad-eu.internal", status:"healthy", synced:"Il y a 4 min" }, { id:"con-02", name:"Microsoft Entra ID", provider:"OIDC / SCIM", endpoint:"login.microsoftonline.com", status:"healthy", synced:"Il y a 8 min" }, { id:"con-03", name:"ServiceNow ITSM", provider:"REST API", endpoint:"itsm.internal/api", status:"degraded", synced:"Il y a 27 min" }]);
  const [notice, setNotice] = useState(""); const [open, setOpen] = useState(false); const [name, setName] = useState(""); const [endpoint, setEndpoint] = useState(""); const [provider, setProvider] = useState("OIDC");
  function addConnector(event: React.FormEvent<HTMLFormElement>) { event.preventDefault(); setConnectors((current) => [{ id:`con-${current.length+1}`, name, provider, endpoint, status:"degraded", synced:"Jamais" }, ...current]); setNotice(`${name} ajouté comme connecteur non testé.`); setOpen(false); setName(""); setEndpoint(""); }
  function testConnector(id: string) { setNotice(`Test de ${id} simulé : aucun réseau n'a été contacté.`); }
  return <div className="page-wrap"><PageHeading title="Connectors" description="Configurez les annuaires et intégrations ; vérifiez leur état sans exposer leurs secrets." actions={<Button onClick={() => setOpen(true)}><Plus size={15}/> Ajouter un connecteur</Button>}/>{notice ? <p className="mb-3 text-xs text-success" role="status">{notice}</p> : null}<section className="surface"><div className="overflow-x-auto" tabIndex={0} role="region" aria-label="Tableau de données défilant"><table className="data-table"><thead><tr><th>Connecteur</th><th>Type</th><th>Endpoint</th><th>Santé</th><th>Dernière synchro</th><th/></tr></thead><tbody>{connectors.map((connector) => <tr key={connector.id}><td><span className="table-primary">{connector.name}</span><div className="table-sub">{connector.id}</div></td><td>{connector.provider}</td><td className="font-mono text-xs">{connector.endpoint}</td><td><span className={`state-badge ${connector.status === "degraded" ? "warning" : ""}`}>{connector.status === "healthy" ? "Opérationnel" : "Dégradé"}</span></td><td>{connector.synced}</td><td><Button variant="secondary" className="btn-sm" onClick={() => testConnector(connector.id)}>Tester</Button></td></tr>)}</tbody></table></div></section><Dialog open={open} onOpenChange={setOpen}><DialogContent className="max-w-lg"><DialogTitle>Configurer un connecteur</DialogTitle><DialogDescription>Les credentials restent masqués et ne sont pas envoyés dans ce prototype.</DialogDescription><form className="field-group mt-4" onSubmit={addConnector}><label><span className="field-label">Nom *</span><input required className="field-control" value={name} onChange={(event) => setName(event.target.value)} /></label><label><span className="field-label">Type</span><select className="field-control" value={provider} onChange={(event) => setProvider(event.target.value)}><option>OIDC</option><option>SAML</option><option>LDAP / AD</option><option>SCIM</option><option>REST API</option></select></label><label><span className="field-label">Endpoint *</span><input required className="field-control" value={endpoint} onChange={(event) => setEndpoint(event.target.value)} placeholder="https://idp.example.test" /></label><div className="modal-actions"><Button type="button" variant="secondary" onClick={() => setOpen(false)}>Annuler</Button><Button type="submit">Enregistrer le connecteur</Button></div></form></DialogContent></Dialog></div>;
}

function IdentityProviderPage() {
  const [notice, setNotice] = useState(""); const [open, setOpen] = useState(false); const [provider, setProvider] = useState("OpenID Connect"); const [issuer, setIssuer] = useState(""); const [name, setName] = useState("");
  function addProvider(event: React.FormEvent<HTMLFormElement>) { event.preventDefault(); setNotice(`${name} configuré en brouillon local (${provider}). Le test de fédération n'a pas été exécuté.`); setOpen(false); setName(""); setIssuer(""); }
  return <div className="page-wrap"><PageHeading title="Identity providers" description="Fédération OIDC/SAML et sources d'identité ; la configuration reste en brouillon jusqu'au test." actions={<Button onClick={() => setOpen(true)}><Plus size={15}/> Ajouter un IdP</Button>}/>{notice ? <p className="mb-3 text-xs text-success" role="status">{notice}</p> : null}<div className="module-grid">{[{name:"Keycloak Workforce",type:"OpenID Connect",status:"Actif",meta:"Issuer vérifié · claims mappés"},{name:"Active Directory EU",type:"LDAP / Kerberos",status:"Actif",meta:"Synchronisation toutes les 15 min"},{name:"Entra ID",type:"OIDC / SCIM",status:"Actif",meta:"Provisioning SCIM"}].map((item) => <article className="module-card" key={item.name}><span className="state-badge">{item.status}</span><h3>{item.name}</h3><p>{item.type} · {item.meta}</p><div className="module-card-foot"><span>Voir configuration</span><ArrowRight size={14}/></div></article>)}</div><Dialog open={open} onOpenChange={setOpen}><DialogContent className="max-w-lg"><DialogTitle>Ajouter un Identity Provider</DialogTitle><DialogDescription>Définissez l'émetteur et le protocole ; les secrets/certificats restent masqués.</DialogDescription><form className="field-group mt-4" onSubmit={addProvider}><label><span className="field-label">Nom *</span><input required className="field-control" value={name} onChange={(event) => setName(event.target.value)} /></label><label><span className="field-label">Protocole</span><select className="field-control" value={provider} onChange={(event) => setProvider(event.target.value)}><option>OpenID Connect</option><option>SAML 2.0</option><option>LDAP</option><option>Active Directory</option></select></label><label><span className="field-label">Issuer / metadata URL *</span><input required type="url" className="field-control" value={issuer} onChange={(event) => setIssuer(event.target.value)} placeholder="https://idp.example.test/.well-known/openid-configuration" /></label><div className="modal-actions"><Button type="button" variant="secondary" onClick={() => setOpen(false)}>Annuler</Button><Button type="submit">Enregistrer en brouillon</Button></div></form></DialogContent></Dialog></div>;
}

function PolicySimulatorPage() {
  const [principal, setPrincipal] = useState("Tenant Admin"); const [resource, setResource] = useState("Production database"); const [action, setAction] = useState("read"); const [evaluated, setEvaluated] = useState(false);
  const allowed = principal === "Security Operator" && action === "read" || principal === "Global Admin" && resource === "Platform configuration";
  return <div className="page-wrap"><PageHeading title="Access policies" description="Comprenez qui peut accéder à quoi, pourquoi, et quelle règle produit la décision."/><div className="grid gap-4 lg:grid-cols-[minmax(0,1.1fr)_minmax(18rem,.9fr)]"><section className="surface"><div className="surface-head"><div><h2>Policy simulator</h2><p>Évaluation locale, sans appel au moteur d'autorisation.</p></div><span className="state-badge neutral">Simulation</span></div><div className="field-group"><label><span className="field-label">Principal</span><select className="field-control" value={principal} onChange={(event) => { setPrincipal(event.target.value); setEvaluated(false); }}><option>Tenant Admin</option><option>Security Operator</option><option>Global Admin</option><option>External Contractor</option></select></label><label><span className="field-label">Ressource</span><select className="field-control" value={resource} onChange={(event) => { setResource(event.target.value); setEvaluated(false); }}><option>Production database</option><option>Platform configuration</option><option>Staging server</option></select></label><label><span className="field-label">Action</span><select className="field-control" value={action} onChange={(event) => { setAction(event.target.value); setEvaluated(false); }}><option value="read">Read</option><option value="operate">Operate</option><option value="manage">Manage</option><option value="approve">Approve</option></select></label><Button onClick={() => setEvaluated(true)}>Évaluer la décision</Button></div></section><section className="surface"><div className="surface-head"><div><h2>Résultat explicable</h2><p>Le backend reste l'autorité en production.</p></div></div>{evaluated ? <><div className={`rounded-lg border p-4 ${allowed ? "border-success/30 bg-success-subtle" : "border-danger/30 bg-danger-subtle"}`}><div className="text-xs font-bold uppercase tracking-widest">{allowed ? "ALLOW · simulé" : "DENY · simulé"}</div><p className="mt-2 text-sm font-semibold">{allowed ? "Une règle de démonstration correspond." : "Aucune règle de démonstration ne permet cette action."}</p><p className="mt-2 text-xs leading-5">{principal} → {action} → {resource}</p></div><div className="mt-4 space-y-2 text-xs"><p><strong>Contexte évalué</strong> : rôle, ressource, action demandée.</p><p><strong>Règle candidate</strong> : {allowed ? "policy-demo-allow-01" : "default-deny"}</p><p><strong>Limite</strong> : aucune capability ou permission réelle n'est modifiée.</p></div></> : <p className="empty-state">Choisissez un principal, une ressource et une action pour afficher l'explication.</p>}</section></div></div>;
}


function AuditExplorerPage() {
  const [filter, setFilter] = useState(""); const [selected, setSelected] = useState<(typeof activity)[number] | null>(null);
  const events = activity.filter((event) => `${event.title} ${event.detail} ${event.time}`.toLowerCase().includes(filter.toLowerCase()));
  return <div className="page-wrap"><PageHeading title="Audit explorer" description="Recherchez et corrélez les actions privilégiées ; chaque résultat doit pointer vers sa preuve source." actions={<Button variant="secondary" onClick={() => setFilter("")}>Réinitialiser</Button>}/><section className="surface"><div className="filter-row"><input className="field-control !w-80" aria-label="Recherche audit" placeholder="Acteur, cible, événement, heure…" value={filter} onChange={(event) => setFilter(event.target.value)}/><span className="ml-auto text-xs text-fg-secondary">{events.length} événements</span></div><div className="overflow-x-auto" tabIndex={0} role="region" aria-label="Tableau de données défilant"><table className="data-table"><thead><tr><th>Horodatage</th><th>Événement</th><th>Contexte</th><th>Résultat</th><th/></tr></thead><tbody>{events.map((event) => <tr key={event.time}><td className="font-mono text-xs">2026-12-27T{event.time}Z</td><td><span className="table-primary">{event.title}</span></td><td>{event.detail}</td><td><span className="state-badge">Signé · démo</span></td><td><button className="text-xs font-semibold text-accent" onClick={() => setSelected(event)}>Inspecter →</button></td></tr>)}</tbody></table>{events.length === 0 ? <p className="empty-state">Aucun événement ne correspond à la recherche.</p> : null}</div></section><Dialog open={Boolean(selected)} onOpenChange={(open) => { if (!open) setSelected(null); }}><DialogContent><DialogTitle>Détail de l'événement</DialogTitle><DialogDescription>Enregistrement local de démonstration.</DialogDescription>{selected ? <pre className="mt-4 overflow-auto rounded-lg bg-surface-muted p-3 text-xs leading-5">{JSON.stringify(selected, null, 2)}</pre> : null}</DialogContent></Dialog></div>;
}

function DiagnosticsPage() {
  const [id, setId] = useState("ses-8F2A91"); const [searched, setSearched] = useState(false); const session = sessions.find((item) => item.id === id.trim());
  return <div className="page-wrap"><PageHeading title="Connection diagnostics" description="Remontez la chaîne AuthN → Policy → Gateway → Proxy → Target à partir d'un identifiant de session."/><div className="grid gap-4 lg:grid-cols-[minmax(0,.8fr)_minmax(0,1.2fr)]"><section className="surface"><h2 className="text-sm font-semibold">Rechercher une connexion</h2><label className="mt-4 block"><span className="field-label">Session / correlation ID</span><input className="field-control font-mono" value={id} onChange={(event) => { setId(event.target.value); setSearched(false); }}/></label><Button className="mt-3" onClick={() => setSearched(true)}>Diagnostiquer</Button><p className="mt-3 text-[.68rem] leading-5 text-fg-secondary">Recherche locale sur fixtures ; aucune gateway ni cible n'est contactée.</p></section><section className="surface"><h2 className="text-sm font-semibold">Timeline de diagnostic</h2>{searched ? session ? <div className="activity-list mt-3">{[{time:"14:32:01",title:"Authentication",detail:"Identité a.martin reconnue"},{time:"14:32:02",title:"Authorization",detail:"Policy production-ssh · ALLOW (fixture)"},{time:"14:32:04",title:"Gateway",detail:"eu-west-1 · disponible"},{time:"14:32:07",title:"Proxy / target",detail:`Connexion à ${session.resourceName} simulée`}].map((event) => <div className="activity-item" key={event.title}><span className="activity-time">{event.time}</span><div><div className="activity-title"><i className="status-dot"/>{event.title}</div><div className="activity-detail">{event.detail}</div></div></div>)}</div> : <p className="empty-state">Identifiant inconnu dans les fixtures. L'existence d'une session réelle ne peut pas être déduite.</p> : <p className="empty-state">Saisissez un identifiant puis lancez le diagnostic.</p>}</section></div></div>;
}

function NotFoundPage() {
  return <div className="page-wrap"><PageHeading title="Page introuvable" description="Cette page n'existe pas ou a été déplacée." actions={<Link to="/overview" className="text-xs font-semibold text-accent no-underline">Retour à la vue d'ensemble →</Link>}/><section className="surface empty-state"><h2 className="text-sm font-semibold">Aucun contenu à afficher</h2><p className="mt-2">Vérifiez l'adresse ou revenez à la console.</p></section></div>;
}

export default function App() {
  return <AdminShell><Routes><Route path="/" element={<Navigate to="/overview" replace/>}/><Route path="/overview" element={<AdminOverviewPrototype/>}/><Route path="/infrastructure/assets" element={<AssetsPage/>}/>{["/infrastructure/groups", "/infrastructure/gateways", "/infrastructure/networks", "/infrastructure/environments", "/infrastructure/protocols"].map((path) => <Route key={path} path={path} element={<InfrastructurePrototype path={path}/>}/>)}<Route path="/infrastructure/connectors" element={<ConnectorsPage/>}/><Route path="/identity/users" element={<IdentityLifecyclePrototype path="/identity/users"/>}/><Route path="/identity/service-accounts" element={<ServiceAccountsPrototype/>}/><Route path="/identity/providers" element={<IdentityLifecyclePrototype path="/identity/providers"/>}/><Route path="/identity/policies" element={<AccessPolicyPrototype/>}/><Route path="/identity/groups" element={<AccessModelPrototype path="/identity/groups"/>}/><Route path="/identity/roles" element={<AccessModelPrototype path="/identity/roles"/>}/><Route path="/governance/requests" element={<AccessRequestsPrototype/>}/><Route path="/governance/workflows" element={<GovernancePrototype path="/governance/workflows"/>}/><Route path="/governance/reviews" element={<AccessReviewsPrototype/>}/><Route path="/governance/emergency" element={<GovernancePrototype path="/governance/emergency"/>}/><Route path="/sessions/recordings" element={<SessionEvidencePrototype/>}/><Route path="/sessions/active" element={<SessionActivePrototype/>}/><Route path="/sessions/mine" element={<SessionRecordsPrototype path="/sessions/mine"/>}/><Route path="/sessions/history" element={<SessionRecordsPrototype path="/sessions/history"/>}/><Route path="/sessions/workbench" element={<SessionWorkbenchPrototype/>}/><Route path="/sessions/policies" element={<SessionPolicyPrototype/>}/>{["/sessions/alerts", "/sessions/reviews", "/sessions/commands"].map((path) => <Route key={path} path={path} element={<SessionOperationsPrototype path={path}/>}/>)}{["/security/audit", "/security/auth-events", "/security/commands", "/security/alerts", "/security/reports"].map((path) => <Route key={path} path={path} element={<SecurityAuditPrototype path={path}/>}/>)}{["/operations/health", "/operations/integrations", "/operations/settings"].map((path) => <Route key={path} path={path} element={<PlatformOperationsPrototype path={path}/>}/>)}{["/operations/tenants", "/operations/ha"].map((path) => <Route key={path} path={path} element={<TenantAdministrationPrototype path={path}/>}/>)}<Route path="/operations/diagnostics" element={<DiagnosticsPrototype/>}/><Route path="*" element={<NotFoundPage/>}/></Routes></AdminShell>;
}
