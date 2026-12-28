import { useEffect, useMemo, useState } from "react";
import { Button } from "../../../packages/ui/index";
import { KeyRound, Users, ShieldCheck } from "lucide-react";

type Group = { id: string; name: string; owner: string; members: string[]; roles: string[]; scope: string; risk: string };
type Role = { id: string; name: string; description: string; level: string; permissions: string[]; groups: string[]; users: number };
const groupSeed: Group[] = [
  { id: "grp-platform", name: "Platform Engineering", owner: "m.rousseau", members: ["a.martin","m.rousseau","c.leroy"], roles: ["Security Operator","Infrastructure Operator"], scope: "Production + Staging", risk: "High" },
  { id: "grp-security", name: "Security Operations", owner: "s.dubois", members: ["s.dubois","j.bernard"], roles: ["Auditor","Security Operator"], scope: "All tenants · read", risk: "High" },
  { id: "grp-data", name: "Data Platform", owner: "j.bernard", members: ["j.bernard","p.durand"], roles: ["Database Operator"], scope: "Production databases", risk: "Critical" },
  { id: "grp-finance", name: "Finance Operations", owner: "s.dubois", members: ["s.dubois","l.petit","e.morel"], roles: ["Requester","Finance Admin"], scope: "Finance tenant", risk: "Critical" },
];
const roleSeed: Role[] = [
  { id: "role-requester", name: "Requester", description: "Demande des accès temporaires et consulte ses propres sessions.", level: "Standard", permissions: ["requests:create","requests:read:own","sessions:read:own"], groups: ["Finance Operations","Engineering"], users: 84 },
  { id: "role-auditor", name: "Auditor", description: "Consulte les preuves d'audit et les enregistrements autorisés.", level: "Elevated", permissions: ["audit:read","recordings:read","reports:read"], groups: ["Security Operations"], users: 6 },
  { id: "role-security", name: "Security Operator", description: "Supervise les sessions et traite les alertes de sécurité.", level: "Privileged", permissions: ["sessions:read:any","sessions:terminate","alerts:manage","audit:read"], groups: ["Platform Engineering","Security Operations"], users: 12 },
  { id: "role-global", name: "Global Admin", description: "Administre la plateforme et les périmètres tenant.", level: "Critical", permissions: ["tenants:manage","policies:manage","identity:manage","settings:manage"], groups: ["Platform Engineering"], users: 2 },
];
const permissions = ["requests:create","requests:read:own","sessions:read:own","sessions:read:any","sessions:terminate","recordings:read","audit:read","alerts:manage","policies:manage","identity:manage","tenants:manage","settings:manage"];
const riskClass = (value: string) => value === "Critical" ? "danger" : value === "High" || value === "Privileged" ? "warning" : "";
export function AccessModelPrototype({ path }: { path: string }) {
  const isRoles = path === "/identity/roles";
  const [groups, setGroups] = useState(groupSeed);
  const [roles, setRoles] = useState(roleSeed);
  const [selectedGroup, setSelectedGroup] = useState(groupSeed[0].id);
  const [selectedRole, setSelectedRole] = useState(roleSeed[2].id);
  const [query, setQuery] = useState("");
  const [notice, setNotice] = useState("");
  useEffect(() => { setQuery(""); setNotice(""); setSelectedGroup(groupSeed[0].id); setSelectedRole(roleSeed[2].id); }, [isRoles]);
  const group = groups.find(item => item.id === selectedGroup) ?? groups[0];
  const role = roles.find(item => item.id === selectedRole) ?? roles[0];
  const visibleGroups = useMemo(() => groups.filter(item => `${item.name} ${item.owner} ${item.roles.join(" ")}`.toLowerCase().includes(query.toLowerCase())), [groups, query]);
  const visibleRoles = useMemo(() => roles.filter(item => `${item.name} ${item.description} ${item.permissions.join(" ")}`.toLowerCase().includes(query.toLowerCase())), [roles, query]);
  function togglePermission(permission: string) {
    setRoles(current => current.map(item => item.id === role.id ? { ...item, permissions: item.permissions.includes(permission) ? item.permissions.filter(value => value !== permission) : [...item.permissions,permission] } : item));
    setNotice(`${permission} : permission modifiée dans le brouillon local de ${role.name}.`);
  }
  function toggleMember(member: string) {
    setGroups(current => current.map(item => item.id === group.id ? { ...item, members: item.members.includes(member) ? item.members.filter(value => value !== member) : [...item.members,member] } : item));
    setNotice(`${member} : appartenance au groupe modifiée localement.`);
  }
  return <div className="page-wrap">
    <header className="mb-4"><div className="flex flex-wrap items-start justify-between gap-3"><div><p className="text-xs font-semibold uppercase tracking-wider text-fg-secondary">Identity &amp; access</p><h1 className="mt-1 text-2xl font-semibold tracking-tight">{isRoles ? "Roles & permissions" : "Groups & memberships"}</h1><p className="mt-1 max-w-3xl text-sm text-fg-secondary">{isRoles ? "Modèle RBAC, permissions granulaires et séparation des privilèges." : "Groupes d'identités, propriétaires, membres et périmètres d'accès."}</p></div><span className="state-badge warning">IAM model lab · démo</span></div></header>
    {notice ? <p role="status" className="mb-3 rounded-lg border border-edge bg-surface-muted p-3 text-sm">{notice}</p> : null}
    <div className="grid gap-4 xl:grid-cols-[minmax(280px,.8fr)_minmax(0,1.2fr)]"><section className="surface"><div className="surface-head"><div><h2>{isRoles ? "Role catalog" : "Group directory"}</h2><p>{isRoles ? roles.length+" rôles déclarés" : groups.length+" groupes déclarés"}</p></div>{isRoles ? <KeyRound size={18}/> : <Users size={18}/>}</div><label className="mb-3 block"><span className="field-label">Recherche</span><input className="field-control" aria-label="Rechercher dans le modèle IAM" value={query} onChange={e => setQuery(e.target.value)} placeholder="Nom, permission, owner…"/></label><div className="grid gap-2">{(isRoles ? visibleRoles : visibleGroups).map((item:any) => <button key={item.id} type="button" aria-pressed={isRoles ? selectedRole === item.id : selectedGroup === item.id} onClick={() => isRoles ? setSelectedRole(item.id) : setSelectedGroup(item.id)} className={`rounded-lg border p-3 text-left ${(isRoles ? selectedRole === item.id : selectedGroup === item.id) ? "border-accent bg-accent-subtle" : "border-edge bg-surface"}`}><div className="flex items-center justify-between gap-2"><strong className="text-sm">{item.name}</strong><span className={`state-badge ${riskClass(isRoles ? item.level : item.risk)}`}>{isRoles ? item.level : item.risk}</span></div><p className="mt-1 text-xs text-fg-secondary">{isRoles ? item.description : item.scope}</p><p className="mt-2 text-[.68rem] text-fg-secondary">{isRoles ? item.users+" utilisateurs · "+item.permissions.length+" permissions" : item.members.length+" membres · owner "+item.owner}</p></button>)}</div></section>
      {isRoles ? <section className="surface"><div className="surface-head"><div><h2>Permission matrix</h2><p>Role · {role.name} · {role.level}</p></div><ShieldCheck size={18}/></div><h3 className="text-base font-semibold">{role.name}</h3><p className="mt-1 text-sm text-fg-secondary">{role.description}</p><div className="mt-3 flex flex-wrap gap-2">{role.groups.map(item => <span className="protocol-chip" key={item}>{item}</span>)}</div><div className="mt-4"><div className="flex items-center justify-between"><h4 className="field-label">Permissions</h4><span className="text-xs text-fg-secondary">{role.permissions.length} accordées</span></div><div className="mt-2 grid gap-2 sm:grid-cols-2">{permissions.map(permission => <label key={permission} className="flex items-center justify-between gap-2 rounded-lg border border-edge p-3 text-xs"><span className="font-mono">{permission}</span><input type="checkbox" checked={role.permissions.includes(permission)} onChange={() => togglePermission(permission)} aria-label={permission}/></label>)}</div></div><div className="mt-4 rounded-lg border border-warning/30 bg-warning-subtle p-3 text-xs text-warning">Toute permission critique doit être approuvée, testée et auditée. Les changements affichés restent un brouillon local.</div></section> :
      <section className="surface"><div className="surface-head"><div><h2>Group membership</h2><p>{group.name} · {group.scope}</p></div><Users size={18}/></div><h3 className="text-base font-semibold">{group.name}</h3><dl className="mt-3 grid grid-cols-2 gap-3"><div><dt className="field-label">Owner</dt><dd className="text-sm">{group.owner}</dd></div><div><dt className="field-label">Risque</dt><dd><span className={`state-badge ${riskClass(group.risk)}`}>{group.risk}</span></dd></div><div className="col-span-2"><dt className="field-label">Rôles attribués</dt><dd className="mt-1 flex flex-wrap gap-2">{group.roles.map(item => <span className="protocol-chip" key={item}>{item}</span>)}</dd></div></dl><div className="mt-4"><h4 className="field-label">Membres du groupe</h4><div className="mt-2 space-y-2">{["a.martin","m.rousseau","s.dubois","j.bernard","p.durand","l.petit","e.morel"].map(member => <label key={member} className="flex items-center justify-between gap-2 rounded-lg border border-edge p-3 text-xs"><span>{member}</span><input type="checkbox" checked={group.members.includes(member)} onChange={() => toggleMember(member)} aria-label={`Membre ${member}`}/></label>)}</div></div><p className="mt-4 text-xs text-fg-secondary">La modification réelle d'un groupe doit déclencher provisioning, recalcul des accès, révocation des sessions concernées et audit.</p></section>}</div>
    <p className="mt-4 text-xs text-fg-secondary">Modèle RBAC de démonstration · aucune appartenance ni permission réelle n'est modifiée.</p>
  </div>;
}
