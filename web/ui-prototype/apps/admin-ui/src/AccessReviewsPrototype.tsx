import { useMemo, useState } from "react";
import { Button, Dialog, DialogContent, DialogDescription, DialogTitle } from "../../../packages/ui/index";
import { ClipboardCheck, Download, ShieldCheck } from "lucide-react";

type Review = { id: string; principal: string; resource: string; access: string; owner: string; risk: string; due: string; decision: string; lastUsed: string };
const seed: Review[] = [
  { id: "AR-2026-Q4-014", principal: "j.bernard", resource: "postgres-primary", access: "Database Operator", owner: "Data Platform", risk: "Critical", due: "31 déc. 2026", decision: "Pending", lastUsed: "Il y a 2 jours" },
  { id: "AR-2026-Q4-015", principal: "s.dubois", resource: "win-finance-02", access: "Finance Admin", owner: "Finance", risk: "High", due: "31 déc. 2026", decision: "Pending", lastUsed: "Il y a 4 h" },
  { id: "AR-2026-Q4-016", principal: "a.martin", resource: "api-prod-01", access: "SSH Operator", owner: "Core Platform", risk: "Medium", due: "02 janv. 2027", decision: "Confirmed", lastUsed: "Il y a 18 min" },
  { id: "AR-2026-Q4-017", principal: "m.rousseau", resource: "k8s-prod-eu1", access: "Cluster Admin", owner: "Platform", risk: "Critical", due: "31 déc. 2026", decision: "Pending", lastUsed: "Il y a 1 jour" },
  { id: "AR-2026-Q4-018", principal: "svc-backup", resource: "vault/prod/backup", access: "Secret Reader", owner: "Platform", risk: "High", due: "05 janv. 2027", decision: "Revocation requested", lastUsed: "Il y a 30 jours" },
];
const riskClass = (risk: string) => risk === "Critical" ? "danger" : risk === "High" ? "warning" : "";
export function AccessReviewsPrototype() {
  const [items, setItems] = useState(seed);
  const [query, setQuery] = useState("");
  const [risk, setRisk] = useState("All");
  const [selected, setSelected] = useState<Review | null>(null);
  const [reason, setReason] = useState("");
  const [notice, setNotice] = useState("");
  const pending = items.filter(item => item.decision === "Pending").length;
  const completed = items.length - pending;
  const visible = useMemo(() => items.filter(item => (risk === "All" || item.risk === risk) && `${item.id} ${item.principal} ${item.resource} ${item.access} ${item.owner}`.toLowerCase().includes(query.toLowerCase())), [items, risk, query]);
  function confirm(item: Review) {
    setItems(current => current.map(value => value.id === item.id ? { ...value, decision: "Confirmed" } : value));
    setNotice(`${item.id} : accès attesté dans la revue locale. Aucune permission réelle n'a été modifiée.`);
    setSelected(null);
  }
  function requestRevocation() {
    if (!selected || reason.trim().length < 8) return;
    setItems(current => current.map(value => value.id === selected.id ? { ...value, decision: "Revocation requested" } : value));
    setNotice(`${selected.id} : révocation demandée avec justification. Le retrait effectif reste à exécuter par l'Authorization Service.`);
    setSelected(null); setReason("");
  }
  return <div className="page-wrap">
    <header className="mb-4 flex flex-wrap items-start justify-between gap-3"><div><p className="text-xs font-semibold uppercase tracking-wider text-fg-secondary">Access governance</p><h1 className="mt-1 text-2xl font-semibold tracking-tight">Access reviews</h1><p className="mt-1 text-sm text-fg-secondary">Attestation périodique des privilèges, justification des exceptions et demandes de révocation.</p></div><Button variant="secondary" onClick={() => setNotice("Synthèse de campagne préparée localement. Aucun rapport de conformité réel n'est généré.")}><Download size={15}/>Exporter la campagne</Button></header>
    <span className="state-badge warning">Campagne de démonstration · Q4 2026</span>
    {notice ? <p role="status" className="my-3 rounded-lg border border-edge bg-surface-muted p-3 text-sm">{notice}</p> : null}
    <div className="metric-grid mt-4"><section className="metric-card"><div className="metric-top">Droits à examiner</div><div className="metric-value">{pending}</div><div className="metric-foot">Décisions restantes</div></section><section className="metric-card"><div className="metric-top">Décisions traitées</div><div className="metric-value">{completed}/{items.length}</div><div className="metric-foot">Confirmées ou transmises</div></section><section className="metric-card"><div className="metric-top">Critiques en attente</div><div className="metric-value">{items.filter(item => item.risk === "Critical" && item.decision === "Pending").length}</div><div className="metric-foot">Priorité de revue</div></section><section className="metric-card"><div className="metric-top">Échéance</div><div className="metric-value">31 déc.</div><div className="metric-foot">Fin de campagne cible</div></section></div>
    <section className="surface mt-4"><div className="surface-head"><div><h2>Quarterly access certification</h2><p>{visible.length} droits visibles · propriétaire, usage et criticité</p></div><ClipboardCheck size={18}/></div><div className="grid gap-3 md:grid-cols-[minmax(0,1fr)_180px]"><label><span className="field-label">Recherche</span><input className="field-control" aria-label="Rechercher un droit à revoir" value={query} onChange={e => setQuery(e.target.value)} placeholder="Utilisateur, ressource, rôle, campagne…"/></label><label><span className="field-label">Risque</span><select className="field-control" aria-label="Filtrer par risque de revue" value={risk} onChange={e => setRisk(e.target.value)}><option>All</option>{["Critical","High","Medium","Low"].map(value => <option key={value}>{value}</option>)}</select></label></div><div className="mt-4 overflow-x-auto" tabIndex={0} role="region" aria-label="Tableau de données défilant"><table className="data-table"><thead><tr><th>Principal / ressource</th><th>Accès</th><th>Owner</th><th>Dernière utilisation</th><th>Risque</th><th>Échéance</th><th>Décision</th><th/></tr></thead><tbody>{visible.map(item => <tr key={item.id}><td><span className="table-primary">{item.principal}</span><div className="table-sub">{item.resource} · {item.id}</div></td><td>{item.access}</td><td>{item.owner}</td><td>{item.lastUsed}</td><td><span className={`state-badge ${riskClass(item.risk)}`}>{item.risk}</span></td><td>{item.due}</td><td><span className="state-badge">{item.decision}</span></td><td><button className="text-xs font-semibold text-accent" onClick={() => { setSelected(item); setReason(""); }}>Examiner</button></td></tr>)}</tbody></table>{visible.length === 0 ? <p className="empty-state">Aucun droit ne correspond aux filtres.</p> : null}</div></section>
    <section className="surface mt-4"><div className="surface-head"><div><h2>Certification controls</h2><p>Traçabilité des décisions et séparation des responsabilités</p></div><ShieldCheck size={18}/></div><div className="grid gap-2 sm:grid-cols-2">{["Le propriétaire du droit confirme la nécessité", "Les droits inutilisés sont signalés", "Les accès critiques exigent une justification", "Les demandes de retrait sont suivies jusqu'à exécution", "Les décisions sont horodatées et attribuées", "Les exceptions expirent automatiquement"].map(item => <div key={item} className="rounded-lg border border-edge p-3 text-xs"><span className="mr-2 text-success">●</span>{item}</div>)}</div></section>
    <Dialog open={Boolean(selected)} onOpenChange={open => { if (!open) setSelected(null); }}><DialogContent className="max-w-xl"><DialogTitle>Examiner le droit · {selected?.id}</DialogTitle><DialogDescription>Attestez la nécessité de l'accès ou demandez sa révocation avec justification.</DialogDescription>{selected ? <div className="mt-4"><dl className="grid gap-3 sm:grid-cols-2">{[["Principal",selected.principal],["Ressource",selected.resource],["Accès",selected.access],["Propriétaire",selected.owner],["Risque",selected.risk],["Dernière utilisation",selected.lastUsed],["Échéance",selected.due],["Décision actuelle",selected.decision]].map(([label,value]) => <div key={label}><dt className="field-label">{label}</dt><dd className="text-sm">{value}</dd></div>)}</dl><label className="mt-4 block"><span className="field-label">Justification de révocation (si nécessaire)</span><textarea className="field-control min-h-20" value={reason} onChange={e => setReason(e.target.value)} placeholder="Motif de retrait, transfert de responsabilité, changement de poste…"/></label><div className="modal-actions"><Button variant="secondary" onClick={() => setSelected(null)}>Fermer</Button><Button variant="danger" disabled={reason.trim().length < 8} onClick={requestRevocation}>Demander la révocation</Button><Button onClick={() => confirm(selected)} disabled={selected.decision !== "Pending"}>Confirmer le droit</Button></div></div> : null}</DialogContent></Dialog>
    <p className="mt-4 text-xs text-fg-secondary">Décisions locales uniquement · aucune permission réelle n'est confirmée ou révoquée par ce prototype.</p>
  </div>;
}
