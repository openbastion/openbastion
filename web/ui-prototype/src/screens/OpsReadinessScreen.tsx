import { useMemo, useState } from "react";
import { Badge, Button, Callout, Surface } from "../design/ui";
import { PageHeader } from "../components/PageHeader";

const checks = [
  { id: "flags", title: "Flags cohérents", detail: "SESSION_TAKEOVER_ENABLED cohérent entre Broker, proxy, Admin UI et User Portal ; désactivé par défaut." },
  { id: "redis", title: "Stockage Shadow HA", detail: "WEB_SHADOW_ATTACH_STORE=redis, Redis HA, TLS, ACL, secrets et clés dédiées ; aucun fallback mémoire en production." },
  { id: "consent", title: "Consentement et notification persistante", detail: "Consentement explicite, identité du demandeur et opérateur, bannière persistante visible côté utilisateur." },
  { id: "input", title: "Canal d'entrée RDP/VNC", detail: "Shared/exclusive validés sur processus réels ; Shadow ne transmet aucune entrée à la cible." },
  { id: "attribution", title: "Attribution et enregistrement", detail: "Chaque entrée, commande et segment d'enregistrement est attribué aux identités réelles." },
  { id: "replay", title: "Replay et audit", detail: "Replay corrélé, événements signés, consultations et décisions d'autorisation audités." },
  { id: "restore", title: "Restitution E2E", detail: "Expiration, révocation, perte proxy et bascule multi-réplicas rendent le contrôle au titulaire." },
  { id: "failclosed", title: "Pannes fail-closed", detail: "Audit, Recorder ou Redis indisponible : aucune activation/entrée sans preuve, restitution sûre." },
  { id: "drill", title: "Tests réels et alerting", detail: "Scénarios RDP et VNC réels, métriques, alertes, rotation de clés et procédure d'arrêt d'urgence." },
];

export function OpsReadinessScreen() {
  const [verified, setVerified] = useState<string[]>([]);
  const [scenario, setScenario] = useState("normal");
  const [evaluated, setEvaluated] = useState(false);
  const allReady = verified.length === checks.length;
  const scenarioResult = useMemo(() => scenario === "normal" ? "Le parcours nominal doit rester soumis au consentement et à l'audit." : "La capacité dépendante doit être refusée, l'action arrêtée et la restitution vérifiée." , [scenario]);
  return <div className="screen">
    <PageHeader eyebrow="OPS-01 · Mise en service" title="Shadow / Takeover — readiness" subtitle="Dossier de préparation opérationnelle ADR-0205 / ADR-0206 : prérequis, pannes, restitution et preuves." hints={["Les cases cochées sont des validations de démonstration locales, pas des preuves d'exécution ou des attestations d'environnement.", "Aucun flag n'est activé ici. Les modes Shared et Exclusive restent désactivés dans tous les parcours de cette maquette."]} />
    <Callout tone="danger"><strong>Takeover non autorisé.</strong> Le statut ne peut pas passer à « prêt production » dans ce prototype. Seuls des rapports reproductibles issus de tests RDP/VNC réels et signés peuvent lever le blocage.</Callout>
    <div className="grid-2">
      <Surface title="État de préparation" sub="Checklist de revue, sans effet sur la configuration">
        <div className="row-between"><strong>{verified.length} / {checks.length} prérequis marqués vérifiés</strong><Badge tone={allReady ? "warn" : "danger"}>{allReady ? "Revue locale complète · preuve requise" : "Bloqué"}</Badge></div>
        <div className="readiness-bar"><span style={{ width: `${(verified.length / checks.length) * 100}%` }} /></div>
        <ul className="readiness-list">{checks.map((check) => <li key={check.id}><label className="readiness-item"><input type="checkbox" checked={verified.includes(check.id)} onChange={(e) => setVerified((current) => e.target.checked ? [...current, check.id] : current.filter((id) => id !== check.id))} /><span><strong>{check.title}</strong><small>{check.detail}</small></span><Badge tone={verified.includes(check.id) ? "info" : "neutral"}>{verified.includes(check.id) ? "Revu" : "À vérifier"}</Badge></label></li>)}</ul>
        <Button variant="ghost" onClick={() => setVerified([])}>Effacer la revue locale</Button>
      </Surface>
      <Surface title="Exercice de défaillance" sub="Décrire le comportement attendu avant l'essai réel">
        <div className="field"><label className="label" htmlFor="ops-scenario">Incident simulé</label><select className="select" id="ops-scenario" value={scenario} onChange={(e) => { setScenario(e.target.value); setEvaluated(false); }}><option value="normal">Parcours nominal</option><option value="audit">Audit indisponible</option><option value="recorder">Recorder indisponible</option><option value="redis">Redis / store Shadow indisponible</option><option value="proxy">Proxy perdu ou redémarré</option><option value="expiry">Expiration / révocation</option><option value="replica">Bascule vers une autre réplique</option></select></div>
        <Button variant="primary" onClick={() => setEvaluated(true)}>Afficher l'attendu</Button>
        {evaluated ? <Callout tone={scenario === "normal" ? "info" : "warning"}>{scenarioResult}<ul className="bullet-list"><li>Refuser toute nouvelle entrée ou action dépendante non sécurisée.</li><li>Conserver l'événement de panne et le correlation ID si Audit est disponible.</li><li>Déclencher la restitution au titulaire et vérifier l'état effectif côté proxy.</li><li>Ne jamais conclure à un succès sans accusé du composant responsable.</li></ul></Callout> : <p className="hint">Sélectionnez un scénario puis affichez les critères attendus.</p>}
      </Surface>
    </div>
    <Surface title="Matrice de preuves obligatoire" sub="À joindre au dossier de mise en service depuis les environnements d'intégration / préproduction">
      <div className="table-wrap"><table className="data-table"><thead><tr><th>Preuve</th><th>Source attendue</th><th>Critère d'acceptation</th></tr></thead><tbody>{[["RDP réel", "Windows RDP + proxy Go + Broker", "Consentement, entrée attribuée, replay et restitution"], ["VNC réel", "Serveur VNC + navigateur + proxy", "Même couverture que RDP, sans canal input en Shadow"], ["Panne Audit / Recorder", "Injection de panne contrôlée", "Fail-closed, alerte, aucune action non tracée"], ["Redis / HA", "Redis TLS/ACL + plusieurs réplicas", "Attachement stable, reprise sans fallback mémoire"], ["Expiration / révocation", "Horloge contrôlée + révocation", "Fin effective et restitution confirmée"], ["Intégrité", "Audit signé + artefacts de replay", "Chaîne vérifiable et attribution complète"]].map(([name, source, acceptance]) => <tr key={name}><td><strong>{name}</strong></td><td>{source}</td><td>{acceptance}</td></tr>)}</tbody></table></div>
    </Surface>
    <Surface title="Garde-fous de publication"><ul className="bullet-list"><li>Conserver les flags désactivés par défaut et vérifier leur cohérence sur toutes les répliques.</li><li>Une configuration partielle ou une dépendance critique indisponible interdit l'activation.</li><li>Prévoir métriques et alertes pour consentement, attachement Shadow, input, recording, restitution et révocation.</li><li>Documenter la désactivation d'urgence, la rotation des clés et la conservation des preuves.</li></ul><Callout tone="warning">Même avec toutes les cases cochées, cette maquette ne constitue pas un feu vert de production.</Callout></Surface>
  </div>;
}
