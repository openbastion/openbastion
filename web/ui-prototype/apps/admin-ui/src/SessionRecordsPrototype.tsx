import { useEffect, useMemo, useState } from "react";
import { useNavigate } from "react-router";
import { Button } from "../../../packages/ui/index";
import { Clock3, FileVideo, MonitorPlay, Search } from "lucide-react";

type SessionRecord = { id: string; user: string; target: string; protocol: string; started: string; duration: string; status: string; risk: string; recording: string; commands: number; source: string };
const mySeed: SessionRecord[] = [
  { id: "ses-ME-041", user: "demo.user", target: "api-prod-01", protocol: "SSH", started: "09:42 UTC", duration: "18 min", status: "Active", risk: "Low", recording: "Recording", commands: 14, source: "gw-eu-01" },
  { id: "ses-ME-039", user: "demo.user", target: "win-finance-02", protocol: "RDP", started: "08:15 UTC", duration: "42 min", status: "Idle", risk: "Medium", recording: "Recording", commands: 0, source: "gw-eu-02" },
  { id: "ses-ME-032", user: "demo.user", target: "k8s-staging-eu1", protocol: "Kubernetes", started: "Hier · 16:20", duration: "31 min", status: "Ended", risk: "Low", recording: "Available", commands: 28, source: "gw-eu-01" },
];
const historySeed: SessionRecord[] = [
  { id: "ses-8F2A91", user: "a.martin", target: "api-prod-01", protocol: "SSH", started: "28 déc. · 09:42", duration: "18 min", status: "Ended", risk: "Low", recording: "Available", commands: 14, source: "gw-eu-01" },
  { id: "ses-8F2A87", user: "s.dubois", target: "win-finance-02", protocol: "RDP", started: "28 déc. · 09:18", duration: "31 min", status: "Ended", risk: "High", recording: "Available", commands: 8, source: "gw-eu-02" },
  { id: "ses-8F2A54", user: "m.rousseau", target: "k8s-prod-eu1", protocol: "Kubernetes", started: "28 déc. · 08:42", duration: "46 min", status: "Ended", risk: "Critical", recording: "Available", commands: 19, source: "gw-eu-02" },
  { id: "ses-8F2A61", user: "j.bernard", target: "postgres-primary", protocol: "PostgreSQL", started: "27 déc. · 13:56", duration: "12 min", status: "Ended", risk: "Low", recording: "Available", commands: 6, source: "gw-eu-01" },
];
const riskClass = (v: string) => v === "Critical" ? "danger" : v === "High" ? "warning" : "";
export function SessionRecordsPrototype({ path }: { path: string }) {
  const isMine = path === "/sessions/mine";
  const navigate = useNavigate();
  const [items, setItems] = useState(isMine ? mySeed : historySeed);
  useEffect(() => { setItems(isMine ? mySeed : historySeed); setQuery(""); setStatus("All"); setProtocol("All"); setSelected(null); }, [isMine]);
  const [query, setQuery] = useState("");
  const [status, setStatus] = useState("All");
  const [protocol, setProtocol] = useState("All");
  const [selected, setSelected] = useState<SessionRecord | null>(null);
  const [notice, setNotice] = useState("");
  const title = isMine ? "My sessions" : "Session history";
  const visible = useMemo(() => items.filter(item => (status === "All" || item.status === status) && (protocol === "All" || item.protocol === protocol) && `${item.id} ${item.user} ${item.target} ${item.source}`.toLowerCase().includes(query.toLowerCase())), [items,status,protocol,query]);
  function updateSession(item: SessionRecord, next: string) {
    setItems(current => current.map(value => value.id === item.id ? {...value,status:next}:value));
    setNotice(`${item.id} : état ${next.toLowerCase()} appliqué dans la démonstration. Aucune session réelle n'a été modifiée.`);
    setSelected(null);
  }
  return <div className="page-wrap">
    <header className="mb-4"><div className="flex flex-wrap items-start justify-between gap-3"><div><p className="text-xs font-semibold uppercase tracking-wider text-fg-secondary">Sessions</p><h1 className="mt-1 text-2xl font-semibold tracking-tight">{title}</h1><p className="mt-1 max-w-3xl text-sm text-fg-secondary">{isMine ? "Vos sessions actives, inactives et terminées, avec contrôle du cycle de vie." : "Historique consolidé des connexions privilégiées et accès aux preuves associées."}</p></div><span className="state-badge warning">Données de démonstration</span></div></header>
    {notice ? <p role="status" className="mb-3 rounded-lg border border-edge bg-surface-muted p-3 text-sm">{notice}</p> : null}
    <div className="metric-grid"><section className="metric-card"><div className="metric-top">{isMine ? "Mes sessions" : "Sessions historisées"}</div><div className="metric-value">{items.length}</div><div className="metric-foot">Périmètre local</div></section><section className="metric-card"><div className="metric-top">Actives</div><div className="metric-value">{items.filter(i=>i.status==="Active").length}</div><div className="metric-foot">Connexions en cours</div></section><section className="metric-card"><div className="metric-top">Enregistrements</div><div className="metric-value">{items.filter(i=>i.recording==="Available"||i.recording==="Recording").length}</div><div className="metric-foot">Preuves disponibles ou en cours</div></section></div>
    <section className="surface mt-4"><div className="surface-head"><div><h2>{isMine ? "Personal session inventory" : "Historical session inventory"}</h2><p>{visible.length} sessions visibles · recherche par utilisateur, cible, ID ou gateway</p></div><MonitorPlay size={18}/></div><div className="grid gap-3 md:grid-cols-[minmax(0,1fr)_160px_180px]"><label><span className="field-label">Recherche</span><div className="relative"><Search className="absolute left-3 top-3 text-fg-secondary" size={16}/><input className="field-control pl-9" aria-label="Rechercher une session" value={query} onChange={e=>setQuery(e.target.value)} placeholder="Session, utilisateur, cible, gateway…"/></div></label><label><span className="field-label">État</span><select className="field-control" aria-label="État session" value={status} onChange={e=>setStatus(e.target.value)}><option>All</option>{["Active","Idle","Ended"].map(v=><option key={v}>{v}</option>)}</select></label><label><span className="field-label">Protocole</span><select className="field-control" aria-label="Protocole session filtre" value={protocol} onChange={e=>setProtocol(e.target.value)}><option>All</option>{["SSH","RDP","Kubernetes","PostgreSQL"].map(v=><option key={v}>{v}</option>)}</select></label></div><div className="mt-4 overflow-x-auto" tabIndex={0} role="region" aria-label="Tableau de données défilant"><table className="data-table"><thead><tr><th>Session / utilisateur</th><th>Cible / protocole</th><th>Démarrage</th><th>Durée</th><th>Commandes</th><th>Risque</th><th>État</th><th>Recording</th><th/></tr></thead><tbody>{visible.map(item=><tr key={item.id}><td><span className="table-primary font-mono">{item.id}</span><div className="table-sub">{item.user} · {item.source}</div></td><td>{item.target}<div className="table-sub">{item.protocol}</div></td><td>{item.started}</td><td>{item.duration}</td><td>{item.commands}</td><td><span className={`state-badge ${riskClass(item.risk)}`}>{item.risk}</span></td><td><span className="state-badge">{item.status}</span></td><td>{item.recording}</td><td><button className="text-xs font-semibold text-accent" onClick={()=>setSelected(item)}>Inspecter</button></td></tr>)}</tbody></table>{visible.length===0?<p className="empty-state">Aucune session correspondante.</p>:null}</div></section>
    {selected ? <section className="surface mt-4" aria-label="Session details"><div className="surface-head"><div><h2>Session inspection · {selected.id}</h2><p>{selected.user} → {selected.target} · {selected.protocol}</p></div><Button variant="secondary" onClick={()=>setSelected(null)}>Fermer</Button></div><dl className="grid gap-3 sm:grid-cols-3">{[["Gateway",selected.source],["Durée",selected.duration],["État",selected.status],["Risque",selected.risk],["Commandes indexées",String(selected.commands)],["Enregistrement",selected.recording]].map(([label,value])=><div key={label}><dt className="field-label">{label}</dt><dd className="text-sm">{value}</dd></div>)}</dl><div className="mt-4 flex flex-wrap gap-2"><Button variant="secondary" onClick={()=>navigate("/sessions/recordings")}><FileVideo size={14}/>Ouvrir les enregistrements</Button>{isMine && selected.status!=="Ended" ? <><Button onClick={()=>updateSession(selected,"Active")} disabled={selected.status==="Active"}>Reprendre</Button><Button variant="danger" onClick={()=>updateSession(selected,"Ended")}>Terminer</Button></> : null}</div><p className="mt-3 text-xs text-fg-secondary">Inspection issue des fixtures locales. Les commandes et preuves réelles doivent être consultées via les services d'audit et d'enregistrement.</p></section> : null}
    <p className="mt-4 flex items-center gap-2 text-xs text-fg-secondary"><Clock3 size={14}/>Horodatages illustratifs · aucune session réelle n'est reprise, terminée ou consultée.</p>
  </div>;
}
