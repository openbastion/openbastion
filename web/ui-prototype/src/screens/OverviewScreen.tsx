import { Badge, Button, Callout, Progress, Surface } from "../design/ui";
import { ArrowRight } from "../design/icons";
import { PageHeader } from "../components/PageHeader";
import {
  ACTIVITY_SERIES,
  AUDIT_EVENTS,
  AUDIT_RESULT_LABEL,
  AUDIT_RESULT_TONE,
  OVERVIEW_GATEWAYS,
  OVERVIEW_KPIS,
  TARGET_STATE_LABEL,
  TARGET_STATE_TONE,
} from "../fixtures/governance";
import type { RouteId } from "../routes";

const CHART_W = 560;
const CHART_H = 150;

function pointsFor(series: number[]): string {
  const max = Math.max(...series, 1);
  const step = CHART_W / (series.length - 1);
  return series
    .map((value, index) => {
      const x = index * step;
      const y = CHART_H - (value / max) * (CHART_H - 18) - 6;
      return `${x.toFixed(1)},${y.toFixed(1)}`;
    })
    .join(" ");
}

export function OverviewScreen({ onNavigate }: { onNavigate: (id: RouteId) => void }) {
  const line = pointsFor(ACTIVITY_SERIES);
  const peak = Math.max(...ACTIVITY_SERIES);
  const feed = AUDIT_EVENTS.slice(0, 6);

  return (
    <div className="screen">
      <PageHeader
        eyebrow="Chapitre 10 · Pilotage"
        title="Vue d'ensemble"
        subtitle="Santé de la plateforme, sessions en cours et événements critiques — données simulées."
        hints={[
          "Chaque indicateur a sa propre source ; une donnée absente est dite indisponible, jamais remplacée par zéro.",
          "Une courbe sans télémétrie réelle n'est ici qu'une illustration du gabarit.",
        ]}
        actions={
          <Button variant="primary" onClick={() => onNavigate("sessions")}>
            Voir les sessions actives <ArrowRight size={15} />
          </Button>
        }
      />

      <div className="kpi-grid">
        {OVERVIEW_KPIS.map((kpi) => (
          <Surface key={kpi.id} className="kpi-card" aria-label={kpi.label}>
            <span className="kpi-card__label">{kpi.label}</span>
            <strong className="kpi-card__value tabular">{kpi.value}</strong>
            <span className="kpi-card__sub">{kpi.sub}</span>
          </Surface>
        ))}
      </div>

      <div className="grid-2">
        <Surface
          title="Activité des sessions (24 h)"
          sub="Sessions concurrentes observées — illustration simulée."
        >
          <div className="chart">
            <svg viewBox={`0 0 ${CHART_W} ${CHART_H}`} role="img" aria-label="Courbe des sessions concurrentes sur 24 heures">
              <polyline points={line} fill="none" stroke="var(--accent)" strokeWidth="2.5" strokeLinejoin="round" />
              <line x1="0" y1={CHART_H - 1} x2={CHART_W} y2={CHART_H - 1} stroke="var(--line-strong)" strokeWidth="1" />
            </svg>
            <div className="chart-legend">
              <span>00 h</span>
              <span>12 h</span>
              <span>23 h</span>
              <span className="chart-legend__peak">Pic : {peak} sessions</span>
            </div>
          </div>
        </Surface>

        <Surface title="Répartition par passerelle" sub="Charge et état de santé des nœuds d'accès.">
          <ul className="meter-list">
            {OVERVIEW_GATEWAYS.map((gateway) => (
              <li key={gateway.name} className="meter-row">
                <div className="row-between">
                  <span>
                    <strong className="mono">{gateway.name}</strong>{" "}
                    <span className="muted">{gateway.role}</span>
                  </span>
                  <Badge tone={TARGET_STATE_TONE[gateway.state]} dot>
                    {TARGET_STATE_LABEL[gateway.state]}
                  </Badge>
                </div>
                <Progress
                  value={gateway.sessions}
                  max={gateway.capacity}
                  label={`${gateway.name} : ${gateway.sessions} sessions sur ${gateway.capacity}`}
                />
                <span className="hint tabular">
                  {gateway.sessions} / {gateway.capacity} sessions actives
                </span>
              </li>
            ))}
          </ul>
        </Surface>
      </div>

      <Surface
        title="Flux d'événements critiques"
        sub="Derniers événements notables, corrélés par session."
        actions={
          <Button size="sm" variant="ghost" onClick={() => onNavigate("audit")}>
            Journal d'audit <ArrowRight size={14} />
          </Button>
        }
      >
        <ol className="event-list">
          {feed.map((event) => (
            <li key={event.id}>
              <div className="event-item" style={{ cursor: "default" }}>
                <span className="event-item__head">
                  <time className="event-item__time" dateTime={event.at}>
                    {event.at.replace("T", " ").replace("Z", " UTC")}
                  </time>
                  <span className="mono">{event.type}</span>
                  <Badge tone={AUDIT_RESULT_TONE[event.result]}>{AUDIT_RESULT_LABEL[event.result]}</Badge>
                </span>
                <span className="event-item__detail">
                  {event.actor} → <span className="mono">{event.target}</span> · corrélation{" "}
                  <span className="mono">{event.correlationId}</span>
                </span>
              </div>
            </li>
          ))}
        </ol>
      </Surface>

      <Callout tone="info">
        La vue d'ensemble lit l'API publique ; les compteurs temps réel, courbes et santé de parc
        restent des cibles tant que les contrats correspondants ne sont pas livrés.
      </Callout>
    </div>
  );
}
