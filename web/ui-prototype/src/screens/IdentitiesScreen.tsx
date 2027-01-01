import { useState } from "react";
import { Badge, Button, Callout, Modal, Surface, TabList } from "../design/ui";
import { PageHeader } from "../components/PageHeader";
import {
  ACCESS_LEVEL_LABEL,
  GOVERNANCE_GROUPS,
  GOVERNANCE_USERS,
  ROLE_LABEL,
  type Assignment,
  type GovernanceUser,
} from "../fixtures/governance";
import type { RouteId } from "../routes";

type View = "users" | "groups";

export function IdentitiesScreen({ onNavigate }: { onNavigate: (id: RouteId) => void }) {
  const [view, setView] = useState<View>("users");
  const [selected, setSelected] = useState<GovernanceUser | null>(null);

  const inherited = (user: GovernanceUser): Assignment[] => {
    const groups = GOVERNANCE_GROUPS.filter((group) => user.groups.includes(group.name));
    return groups.flatMap((group) => group.assignments);
  };

  return (
    <div className="screen">
      <PageHeader
        eyebrow="Chapitre 12 · Pilotage"
        title="Utilisateurs & groupes"
        subtitle="Identités, rôles, quotas et affectations aux cibles — données simulées."
        hints={[
          "Les droits effectifs résolvent l'héritage des groupes ; le serveur reste seul juge au moment de l'action.",
          "Une identité suspendue ne peut plus ouvrir de session, même avec une affectation existante.",
        ]}
      />

      <Surface>
        <TabList
          label="Vue des identités"
          items={[
            { id: "users", label: "Utilisateurs" },
            { id: "groups", label: "Groupes" },
          ]}
          value={view}
          onChange={(id) => setView(id as View)}
        />
      </Surface>

      {view === "users" ? (
        <Surface className="surface--flush">
          <div className="table-wrap">
            <table className="table table--wide">
              <thead>
                <tr>
                  <th>Utilisateur</th>
                  <th>Rôle</th>
                  <th>Source</th>
                  <th>Groupes</th>
                  <th>Statut</th>
                  <th>Quotas</th>
                  <th>Actions</th>
                </tr>
              </thead>
              <tbody>
                {GOVERNANCE_USERS.map((user) => (
                  <tr key={user.id}>
                    <td>
                      <span className="table__primary">{user.displayName}</span>
                      <span className="table__secondary mono">
                        {user.name} · {user.id}
                      </span>
                    </td>
                    <td>
                      <Badge tone={user.role === "admin" ? "accent" : "neutral"}>{ROLE_LABEL[user.role]}</Badge>
                    </td>
                    <td>{user.source === "annuaire" ? "Annuaire / IdP" : "Local"}</td>
                    <td className="mono" style={{ fontSize: "0.78rem" }}>
                      {user.groups.length ? user.groups.join(", ") : "—"}
                    </td>
                    <td>
                      <Badge tone={user.status === "active" ? "ok" : "danger"} dot>
                        {user.status === "active" ? "Actif" : "Suspendu"}
                      </Badge>
                    </td>
                    <td className="tabular" style={{ fontSize: "0.78rem" }}>
                      {user.maxSessions} sess. · {user.maxDurationMin} min · inact. {user.idleTimeoutMin} min
                    </td>
                    <td>
                      <Button size="sm" onClick={() => setSelected(user)}>
                        Inspecter
                      </Button>
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        </Surface>
      ) : (
        <Surface className="surface--flush">
          <div className="table-wrap">
            <table className="table">
              <thead>
                <tr>
                  <th>Groupe</th>
                  <th>Rôle</th>
                  <th>Membres</th>
                  <th>Affectations</th>
                </tr>
              </thead>
              <tbody>
                {GOVERNANCE_GROUPS.map((group) => (
                  <tr key={group.id}>
                    <td>
                      <span className="table__primary mono">{group.name}</span>
                      <span className="table__secondary">{group.id}</span>
                    </td>
                    <td>
                      <Badge tone={group.role === "admin" ? "accent" : "neutral"}>{ROLE_LABEL[group.role]}</Badge>
                    </td>
                    <td className="tabular">{group.members}</td>
                    <td>
                      {group.assignments.length
                        ? group.assignments.map((assignment) => (
                            <span key={assignment.target} className="table__secondary">
                              <span className="mono">{assignment.target}</span> —{" "}
                              {ACCESS_LEVEL_LABEL[assignment.level]}
                            </span>
                          ))
                        : "—"}
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        </Surface>
      )}

      <Surface title="Matrice d'affectation & quotas" sub="Utilisateur → cibles, niveau d'accès et limites d'usage.">
        <div className="table-wrap">
          <table className="table">
            <thead>
              <tr>
                <th>Utilisateur</th>
                <th>Cible</th>
                <th>Niveau</th>
                <th>Origine</th>
              </tr>
            </thead>
            <tbody>
              {GOVERNANCE_USERS.flatMap((user) => {
                const direct = user.assignments.map((assignment) => ({ ...assignment, origin: "directe" }));
                const viaGroups = inherited(user).map((assignment) => ({ ...assignment, origin: "héritée du groupe" }));
                return [...direct, ...viaGroups].map((assignment, index) => (
                  <tr key={`${user.id}-${assignment.target}-${index}`}>
                    <td>{user.name}</td>
                    <td className="mono" style={{ fontSize: "0.78rem" }}>
                      {assignment.target}
                    </td>
                    <td>
                      <Badge tone={assignment.level === "admin-local" ? "accent" : assignment.level === "shadow" ? "info" : "neutral"}>
                        {ACCESS_LEVEL_LABEL[assignment.level]}
                      </Badge>
                    </td>
                    <td className="muted">{assignment.origin}</td>
                  </tr>
                ));
              })}
            </tbody>
          </table>
        </div>
      </Surface>

      <Callout tone="info">
        La synchronisation annuaire et la résolution des noms d'affichage passent par le serveur (lecture
        bornée et auditée, ADR-0214). La maquette ne contacte aucun annuaire.
      </Callout>

      <Modal
        open={selected !== null}
        onClose={() => setSelected(null)}
        variant="sheet"
        title={selected ? `${selected.displayName} — ${selected.name}` : ""}
        description={
          selected ? (
            <>
              {ROLE_LABEL[selected.role]} · {selected.source === "annuaire" ? "Annuaire / IdP" : "Local"} ·{" "}
              <span className="mono">{selected.id}</span>
            </>
          ) : undefined
        }
        footer={
          <>
            <Button onClick={() => setSelected(null)}>Fermer</Button>
            <Button variant="primary" onClick={() => onNavigate("audit")}>
              Voir dans le journal d'audit
            </Button>
          </>
        }
      >
        {selected ? (
          <div className="stack">
            <div className="row" style={{ flexWrap: "wrap", gap: "0.4rem" }}>
              <Badge tone={selected.status === "active" ? "ok" : "danger"} dot>
                {selected.status === "active" ? "Actif" : "Suspendu"}
              </Badge>
              {selected.groups.map((group) => (
                <Badge key={group} tone="neutral">
                  {group}
                </Badge>
              ))}
            </div>

            <div>
              <h3 className="surface__title">Quotas</h3>
              <dl className="detail-list">
                <dt>Sessions simultanées</dt>
                <dd className="tabular">{selected.maxSessions} au maximum</dd>
                <dt>Durée max de session</dt>
                <dd className="tabular">{selected.maxDurationMin} min</dd>
                <dt>Déconnexion sur inactivité</dt>
                <dd className="tabular">{selected.idleTimeoutMin} min</dd>
              </dl>
            </div>

            <div>
              <h3 className="surface__title">Droits effectifs</h3>
              {selected.assignments.length === 0 && inherited(selected).length === 0 ? (
                <p className="hint">Aucune affectation directe ni héritée.</p>
              ) : (
                <ul className="bullet-list">
                  {selected.assignments.map((assignment) => (
                    <li key={`d-${assignment.target}`}>
                      <span>
                        <span className="mono">{assignment.target}</span> — {ACCESS_LEVEL_LABEL[assignment.level]}{" "}
                        <span className="muted">(directe)</span>
                      </span>
                    </li>
                  ))}
                  {inherited(selected).map((assignment, index) => (
                    <li key={`g-${assignment.target}-${index}`}>
                      <span>
                        <span className="mono">{assignment.target}</span> — {ACCESS_LEVEL_LABEL[assignment.level]}{" "}
                        <span className="muted">(héritée du groupe)</span>
                      </span>
                    </li>
                  ))}
                </ul>
              )}
            </div>

            <div>
              <h3 className="surface__title">Sessions récentes</h3>
              {selected.recentSessions.length === 0 ? (
                <p className="hint">Aucune session récente.</p>
              ) : (
                <ul className="activity-list">
                  {selected.recentSessions.map((session) => (
                    <li key={`${session.at}-${session.target}`} className="activity-item">
                      <time dateTime={session.at}>{session.at.replace("T", " ").replace("Z", " UTC")}</time>
                      <span>
                        <span className="mono">{session.target}</span> — {session.result}
                      </span>
                    </li>
                  ))}
                </ul>
              )}
            </div>
          </div>
        ) : null}
      </Modal>
    </div>
  );
}
