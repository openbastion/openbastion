import { useState } from "react";
import { Badge, Button, Callout, Label, Select, Surface } from "../design/ui";
import { PageHeader } from "../components/PageHeader";
import {
  POLICY_ACTIONS,
  POLICY_BLOCKS,
  POLICY_RULES,
  POLICY_SUBJECTS,
  POLICY_TARGETS,
  simulatePolicy,
} from "../fixtures/governance";

export function PoliciesScreen() {
  const [subject, setSubject] = useState(POLICY_SUBJECTS[0].id);
  const [target, setTarget] = useState(POLICY_TARGETS[0].id);
  const [action, setAction] = useState(POLICY_ACTIONS[0].id);
  const [result, setResult] = useState<ReturnType<typeof simulatePolicy> | null>(null);

  return (
    <div className="screen">
      <PageHeader
        eyebrow="Chapitre 13 · Pilotage"
        title="Politiques & sécurité"
        subtitle="MFA, DLP, shadowing, enregistrement, horaires et règles d'accès — données simulées."
        hints={[
          "Le simulateur est strictement explicatif : il lit le moteur de décision, ne crée ni exception ni autorisation.",
          "Un allow sur une ressource Break-Glass doit nommer explicitement le préfixe concerné (ADR-0191).",
        ]}
      />

      <div className="policy-block-grid">
        {POLICY_BLOCKS.map((block) => (
          <Surface key={block.id} title={block.title} sub={block.description}>
            <dl className="setting-list">
              {block.settings.map((setting) => (
                <div key={setting.label} className="setting-row">
                  <dt>{setting.label}</dt>
                  <dd>{setting.value}</dd>
                </div>
              ))}
            </dl>
          </Surface>
        ))}
      </div>

      <Surface
        title="Matrice de politiques — évaluation explicative"
        sub="Pourquoi cet accès est-il autorisé ou refusé ? Première règle applicable par priorité."
      >
        <div className="filter-grid">
          <div className="field">
            <Label htmlFor="sim-subject">Sujet</Label>
            <Select id="sim-subject" value={subject} onChange={(event) => setSubject(event.target.value)}>
              {POLICY_SUBJECTS.map((item) => (
                <option key={item.id} value={item.id}>
                  {item.label}
                </option>
              ))}
            </Select>
          </div>
          <div className="field">
            <Label htmlFor="sim-target">Cible</Label>
            <Select id="sim-target" value={target} onChange={(event) => setTarget(event.target.value)}>
              {POLICY_TARGETS.map((item) => (
                <option key={item.id} value={item.id}>
                  {item.label}
                </option>
              ))}
            </Select>
          </div>
          <div className="field">
            <Label htmlFor="sim-action">Action</Label>
            <Select id="sim-action" value={action} onChange={(event) => setAction(event.target.value)}>
              {POLICY_ACTIONS.map((item) => (
                <option key={item.id} value={item.id}>
                  {item.label}
                </option>
              ))}
            </Select>
          </div>
          <div className="field">
            <Button variant="primary" onClick={() => setResult(simulatePolicy(subject, target, action))}>
              Évaluer (explicatif)
            </Button>
          </div>
        </div>

        {result ? (
          <div className="simulator-result" role="status">
            <Callout tone={result.decision === "allow" ? "success" : "danger"}>
              <strong>{result.decision === "allow" ? "Autorisé" : "Refusé"}</strong> — règle retenue :{" "}
              {result.rule.name} (priorité {result.rule.priority}). {result.rule.condition}.
            </Callout>
            <ul className="bullet-list">
              {result.explanation.map((line) => (
                <li key={line}>
                  <span>{line}</span>
                </li>
              ))}
            </ul>
          </div>
        ) : null}
      </Surface>

      <Surface title="Règles d'accès" sub="Portée, priorité, effet et dernière modification." className="surface--flush">
        <div className="table-wrap">
          <table className="table table--wide">
            <thead>
              <tr>
                <th>Règle</th>
                <th>Effet</th>
                <th>Sujet</th>
                <th>Cible</th>
                <th>Action</th>
                <th>Condition</th>
                <th>Priorité</th>
                <th>Modifiée (UTC)</th>
              </tr>
            </thead>
            <tbody>
              {POLICY_RULES.map((rule) => (
                <tr key={rule.id}>
                  <td>
                    <span className="table__primary">{rule.name}</span>
                    <span className="table__secondary mono">{rule.id}</span>
                  </td>
                  <td>
                    <Badge tone={rule.effect === "allow" ? "ok" : "danger"}>
                      {rule.effect === "allow" ? "allow" : "deny"}
                    </Badge>
                  </td>
                  <td className="mono" style={{ fontSize: "0.78rem" }}>
                    {rule.subject}
                  </td>
                  <td className="mono" style={{ fontSize: "0.78rem" }}>
                    {rule.target}
                  </td>
                  <td className="mono" style={{ fontSize: "0.78rem" }}>
                    {rule.action}
                  </td>
                  <td>{rule.condition}</td>
                  <td className="tabular">{rule.priority}</td>
                  <td className="mono" style={{ fontSize: "0.74rem" }}>
                    {rule.updatedAt}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      </Surface>

      <Callout tone="info">
        L'éditeur guidé (diff avant/après, publication, historique) et la hiérarchie d'approbation
        demandent des contrats serveur ; la maquette ne montre que la lecture et la simulation.
      </Callout>
    </div>
  );
}
