import { useMemo, useState } from "react";
import { Badge, Button, Callout, EmptyState, Surface } from "../design/ui";
import { Pin } from "../design/icons";
import { PageHeader } from "../components/PageHeader";
import {
  PORTAL_ACTIVITY,
  PORTAL_FILTERS,
  PORTAL_RESOURCES,
  PORTAL_RESUME,
  PORTAL_STATE_LABEL,
  PORTAL_STATE_TONE,
  type PortalFamily,
  type PortalResource,
} from "../fixtures/portal";

export function PortalScreen() {
  const [filter, setFilter] = useState<PortalFamily>("all");
  const [favorites, setFavorites] = useState<string[]>(PORTAL_RESOURCES.filter((r) => r.favorite).map((r) => r.id));
  const [notice, setNotice] = useState<string | null>(null);

  const filtered = useMemo(() => {
    return PORTAL_RESOURCES.filter((resource) => {
      if (filter === "all") return true;
      if (filter === "favorites") return favorites.includes(resource.id);
      if (filter === "active") return resource.active;
      return resource.family === filter;
    });
  }, [filter, favorites]);

  function toggleFavorite(resource: PortalResource) {
    setFavorites((items) =>
      items.includes(resource.id) ? items.filter((id) => id !== resource.id) : [...items, resource.id],
    );
  }

  function connect(resource: PortalResource) {
    setNotice(
      `Connexion (simulée) — ${resource.name} : une demande de session serait envoyée au serveur ; rien n'est ouvert ici.`,
    );
  }

  return (
    <div className="screen">
      <PageHeader
        eyebrow="Chapitre 15 · Portail"
        title="Mes accès"
        subtitle="Reprise rapide, cibles assignées et activité récente — données simulées."
        hints={[
          "Seules les cibles du catalogue de l'utilisateur apparaissent ; aucun ticket ni adresse directe n'est exposé.",
          "Un favori est un réglage local par identité, jamais un droit d'accès supplémentaire.",
        ]}
      />

      {notice ? (
        <Callout tone="info" role="status">
          {notice}
        </Callout>
      ) : null}

      <Surface title="Reprise rapide" sub="Sessions actives ou suspendues de l'utilisateur.">
        <div className="resume-grid">
          {PORTAL_RESUME.map((session) => (
            <article key={session.id} className="resume-card">
              <div className="row-between">
                <strong>{session.resource}</strong>
                <div className="row" style={{ gap: "0.3rem" }}>
                  <Badge tone="neutral">{session.protocol}</Badge>
                  <Badge tone={session.state === "active" ? "ok" : "warn"} dot>
                    {session.state === "active" ? "Active" : "Détachée"}
                  </Badge>
                </div>
              </div>
              <p className="hint">
                {session.detail} · écoulé {session.elapsed}
              </p>
              <div className="row">
                <Button
                  size="sm"
                  variant="primary"
                  onClick={() =>
                    setNotice(
                      `Reprise (simulée) — ${session.resource} (${session.protocol}) : la session reprendrait côté serveur.`,
                    )
                  }
                >
                  Reprendre
                </Button>
                <Button
                  size="sm"
                  variant="subtle"
                  onClick={() =>
                    setNotice(`Signalement (simulé) — un incident serait créé pour la session ${session.id}.`)
                  }
                >
                  Signaler un problème
                </Button>
              </div>
            </article>
          ))}
        </div>
      </Surface>

      <Surface>
        <div className="chip-row" role="group" aria-label="Filtres des cibles">
          {PORTAL_FILTERS.map((item) => (
            <button
              key={item.id}
              type="button"
              className="chip"
              aria-pressed={filter === item.id}
              onClick={() => setFilter(item.id)}
            >
              {item.label}
            </button>
          ))}
        </div>
      </Surface>

      {filtered.length === 0 ? (
        <EmptyState>
          <p>Aucune cible dans cette vue.</p>
          <Button onClick={() => setFilter("all")}>Voir toutes les cibles</Button>
        </EmptyState>
      ) : (
        <div className="resource-grid">
          {filtered.map((resource) => {
            const favorite = favorites.includes(resource.id);
            const unavailable = resource.state === "offline" || resource.state === "maintenance";
            return (
              <article key={resource.id} className="resource-card">
                <header className="resource-card__head">
                  <div className="min-w-0">
                    <h2 className="resource-card__name">{resource.name}</h2>
                    <p className="resource-card__sub">{resource.subtitle}</p>
                  </div>
                  <Badge tone={PORTAL_STATE_TONE[resource.state]} dot>
                    {PORTAL_STATE_LABEL[resource.state]}
                  </Badge>
                </header>

                <div className="resource-card__meta">
                  <Badge tone="neutral">{resource.kind}</Badge>
                  <span className="tabular">
                    {resource.latencyMs !== undefined ? `${resource.latencyMs} ms` : "Latence indisponible"}
                  </span>
                  <span>Dernière connexion : {resource.lastConnection}</span>
                </div>

                <div className="tag-row">
                  {resource.tags.map((tag) => (
                    <span key={tag} className="tag">
                      {tag}
                    </span>
                  ))}
                </div>

                <div className="row-between">
                  <Button
                    variant="primary"
                    size="sm"
                    disabled={unavailable}
                    title={unavailable ? "Cible indisponible pour une nouvelle connexion" : undefined}
                    onClick={() => connect(resource)}
                  >
                    Connecter
                  </Button>
                  <Button
                    variant="ghost"
                    size="sm"
                    aria-pressed={favorite}
                    onClick={() => toggleFavorite(resource)}
                  >
                    <Pin size={14} /> {favorite ? "Favori" : "Épingler"}
                  </Button>
                </div>
              </article>
            );
          })}
        </div>
      )}

      <Surface title="Activité récente" sub="Historique personnel des connexions et demandes.">
        <ul className="activity-list">
          {PORTAL_ACTIVITY.map((entry) => (
            <li key={`${entry.at}-${entry.label}`} className="activity-item">
              <time>{entry.at}</time>
              <span>
                <strong>{entry.label}</strong> — <span className="muted">{entry.detail}</span>
              </span>
            </li>
          ))}
        </ul>
      </Surface>
    </div>
  );
}
