import { useMemo, useState } from "react";
import { Button } from "../../../packages/ui/index";
import { BookOpenCheck, Fingerprint, Network, ShieldAlert } from "lucide-react";

type Decision = { result: "ALLOW" | "DENY"; policy: string; reason: string; obligations: string[]; trace: { step: string; result: string; detail: string }[] };
const policyCards = [
  { id: "pol-prod-db", name: "Production database · strict", scope: "Production databases", effect: "Conditional allow", conditions: "Security Operator · read · MFA · corporate network · low/medium risk" },
  { id: "pol-platform", name: "Platform configuration · admin", scope: "Platform configuration", effect: "Conditional allow", conditions: "Global Admin · manage · MFA · ticket · business hours" },
  { id: "pol-staging", name: "Staging self-service", scope: "Staging servers", effect: "Conditional allow", conditions: "Requester · read/operate · corporate or VPN · low risk" },
  { id: "pol-default", name: "Default deny", scope: "All unmatched requests", effect: "Deny", conditions: "No explicit matching allow policy" },
];
export function AccessPolicyPrototype() {
  const [principal, setPrincipal] = useState("Security Operator");
  const [resource, setResource] = useState("Production database");
  const [action, setAction] = useState("read");
  const [environment, setEnvironment] = useState("Production");
  const [network, setNetwork] = useState("Corporate");
  const [risk, setRisk] = useState("Low");
  const [mfa, setMfa] = useState(true);
  const [ticket, setTicket] = useState(true);
  const [businessHours, setBusinessHours] = useState(true);
  const [decision, setDecision] = useState<Decision | null>(null);
  const [notice, setNotice] = useState("");
  const inputSummary = useMemo(() => ({ principal, resource, action, environment, network, risk, mfa, ticket, businessHours }), [principal, resource, action, environment, network, risk, mfa, ticket, businessHours]);
  function evaluate() {
    let result: Decision["result"] = "DENY";
    let policy = "pol-default";
    let reason = "Aucune règle explicite ne correspond à la demande ; refus par défaut.";
    const obligations: string[] = [];
    const trace: Decision["trace"] = [
      { step: "Subject", result: "MATCHED", detail: `Principal identifié : ${principal}.` },
      { step: "Resource", result: "MATCHED", detail: `${resource} · environnement ${environment}.` },
      { step: "Action", result: "CHECKED", detail: `Action demandée : ${action}.` },
      { step: "Context", result: "EVALUATED", detail: `Réseau ${network} · risque ${risk} · MFA ${mfa ? "validé" : "absent"}.` },
    ];
    if (principal === "Security Operator" && resource === "Production database" && environment === "Production" && action === "read" && mfa && network === "Corporate" && risk !== "Critical") {
      result = "ALLOW"; policy = "pol-prod-db"; reason = "Rôle, ressource et contexte conformes à la politique database strict."; obligations.push("MFA step-up validé", "Session enregistrée", "Durée maximale 30 minutes", "Commandes SQL indexées");
    } else if (principal === "Global Admin" && resource === "Platform configuration" && action === "manage" && mfa && ticket && businessHours && risk === "Low") {
      result = "ALLOW"; policy = "pol-platform"; reason = "Privilège administratif accordé sous MFA, ticket et fenêtre horaire autorisée."; obligations.push("Double validation N+1", "Ticket ITSM lié", "Session enregistrée", "Revue post-action");
    } else if (principal === "Requester" && resource === "Staging server" && environment === "Staging" && ["read", "operate"].includes(action) && mfa && ["Corporate", "VPN"].includes(network) && risk === "Low") {
      result = "ALLOW"; policy = "pol-staging"; reason = "Accès staging limité autorisé par le rôle et le contexte."; obligations.push("Durée maximale 60 minutes", "Enregistrement de session");
    }
    if (result === "DENY") {
      if (!mfa) reason = "MFA obligatoire manquante.";
      else if (risk === "Critical") reason = "Score de risque critique : accès bloqué.";
      else if (principal === "External Contractor" && environment === "Production") reason = "Les prestataires externes ne disposent pas d'accès direct à la production.";
      else if (resource === "Production database" && network !== "Corporate") reason = "La base de production exige un réseau Corporate.";
      else if (resource === "Platform configuration" && !ticket) reason = "Un ticket ITSM est obligatoire pour administrer la plateforme.";
      else if (resource === "Platform configuration" && !businessHours) reason = "La fenêtre horaire d'administration est fermée.";
    }
    trace.push({ step: "Policy evaluation", result, detail: reason });
    trace.push({ step: "Obligations", result: result === "ALLOW" ? "ATTACHED" : "NOT_APPLICABLE", detail: result === "ALLOW" ? obligations.join(" · ") : "Aucune capability n'est créée." });
    setDecision({ result, policy, reason, obligations, trace });
  }
  return <div className="page-wrap">
    <header className="mb-4"><div className="flex flex-wrap items-start justify-between gap-3"><div><p className="text-xs font-semibold uppercase tracking-wider text-fg-secondary">Identity &amp; access</p><h1 className="mt-1 text-2xl font-semibold tracking-tight">Access policy simulator</h1><p className="mt-1 max-w-3xl text-sm text-fg-secondary">Évaluation explicable RBAC / ABAC : sujet, ressource, action, environnement et contexte de risque.</p></div><span className="state-badge warning">Policy lab · démo</span></div></header>
    {notice ? <p role="status" className="mb-3 text-xs text-success">{notice}</p> : null}
    <div className="grid gap-4 xl:grid-cols-[minmax(0,1fr)_minmax(320px,.9fr)]"><section className="surface"><div className="surface-head"><div><h2>Request context</h2><p>Modifiez les attributs pour simuler une décision.</p></div><Fingerprint size={18}/></div><div className="grid gap-3 sm:grid-cols-2"><label><span className="field-label">Principal / rôle</span><select className="field-control" aria-label="Principal / rôle" value={principal} onChange={e => setPrincipal(e.target.value)}>{["Security Operator","Global Admin","Requester","External Contractor"].map(v => <option key={v}>{v}</option>)}</select></label><label><span className="field-label">Ressource</span><select className="field-control" aria-label="Ressource policy" value={resource} onChange={e => setResource(e.target.value)}>{["Production database","Platform configuration","Staging server"].map(v => <option key={v}>{v}</option>)}</select></label><label><span className="field-label">Action</span><select className="field-control" aria-label="Action policy" value={action} onChange={e => setAction(e.target.value)}>{["read","operate","manage","approve","delete"].map(v => <option key={v}>{v}</option>)}</select></label><label><span className="field-label">Environnement</span><select className="field-control" aria-label="Environnement policy" value={environment} onChange={e => setEnvironment(e.target.value)}>{["Production","Staging","Development"].map(v => <option key={v}>{v}</option>)}</select></label><label><span className="field-label">Zone réseau</span><select className="field-control" aria-label="Zone réseau policy" value={network} onChange={e => setNetwork(e.target.value)}>{["Corporate","VPN","Public","Unknown"].map(v => <option key={v}>{v}</option>)}</select></label><label><span className="field-label">Score de risque</span><select className="field-control" aria-label="Score de risque policy" value={risk} onChange={e => setRisk(e.target.value)}>{["Low","Medium","High","Critical"].map(v => <option key={v}>{v}</option>)}</select></label></div><div className="mt-4 grid gap-2 sm:grid-cols-3"><label className="flex items-center justify-between gap-2 rounded-lg border border-edge p-3 text-xs"><span>MFA validé</span><input type="checkbox" checked={mfa} onChange={e => setMfa(e.target.checked)}/></label><label className="flex items-center justify-between gap-2 rounded-lg border border-edge p-3 text-xs"><span>Ticket ITSM</span><input type="checkbox" checked={ticket} onChange={e => setTicket(e.target.checked)}/></label><label className="flex items-center justify-between gap-2 rounded-lg border border-edge p-3 text-xs"><span>Heures ouvrées</span><input type="checkbox" checked={businessHours} onChange={e => setBusinessHours(e.target.checked)}/></label></div><Button className="mt-4 w-full" onClick={evaluate}>Évaluer la décision</Button><p className="mt-3 text-xs text-fg-secondary">Attributs de contexte synthétiques ; aucune donnée d'identité réelle n'est interrogée.</p></section>
    <section className="surface"><div className="surface-head"><div><h2>Decision explanation</h2><p>Trace de l'évaluation locale</p></div><ShieldAlert size={18}/></div>{decision ? <><div className={`rounded-lg border p-4 ${decision.result === "ALLOW" ? "border-success/30 bg-success-subtle" : "border-danger/30 bg-danger-subtle"}`}><div className="flex items-center justify-between gap-3"><strong className="text-lg tracking-widest">{decision.result}</strong><span className="font-mono text-xs">{decision.policy}</span></div><p className="mt-2 text-sm">{decision.reason}</p></div><div className="mt-4"><h3 className="text-xs font-semibold">Evaluation trace</h3><div className="activity-list mt-2">{decision.trace.map((item,index) => <div className="activity-item" key={item.step}><span className="activity-time">{String(index+1).padStart(2,"0")}</span><div><div className="activity-title">{item.step}</div><div className="activity-detail">{item.detail}</div></div><span className="state-badge">{item.result}</span></div>)}</div></div><div className="mt-4"><h3 className="text-xs font-semibold">Obligations / capabilities</h3>{decision.obligations.length ? <ul className="mt-2 space-y-2">{decision.obligations.map(item => <li className="rounded-lg border border-edge p-2 text-xs" key={item}>✓ {item}</li>)}</ul> : <p className="mt-2 text-xs text-fg-secondary">Aucune capability accordée.</p>}</div></> : <p className="empty-state">Choisissez un contexte puis lancez l'évaluation pour obtenir une décision explicable.</p>}<div className="mt-4 rounded-lg border border-warning/30 bg-warning-subtle p-3 text-xs text-warning">Ce simulateur ne remplace pas l'Authorization Service. Aucune permission, session ou capability réelle n'est créée.</div></section></div>
    <section className="surface mt-4"><div className="surface-head"><div><h2>Policy catalog</h2><p>Règles de référence utilisées par le simulateur</p></div><BookOpenCheck size={18}/></div><div className="grid gap-3 md:grid-cols-2">{policyCards.map(policy => <article className="rounded-lg border border-edge p-3" key={policy.id}><div className="flex items-center justify-between gap-2"><h3 className="text-sm font-semibold">{policy.name}</h3><span className="state-badge">{policy.effect}</span></div><p className="mt-1 text-xs text-fg-secondary">{policy.scope}</p><p className="mt-3 text-xs leading-5">{policy.conditions}</p></article>)}</div></section>
    <p className="mt-4 flex items-center gap-2 text-xs text-fg-secondary"><Network size={14}/>Policy fixtures déterministes · aucun moteur RBAC/ABAC, PDP ou PEP réel n'est contacté.</p>
  </div>;
}
