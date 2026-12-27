import { useEffect, useMemo, useState } from "react";
import { Badge, Button, Callout, EmptyState, Input, Label, Select, Surface } from "../design/ui";
import { Copy } from "../design/icons";
import { PageHeader } from "../components/PageHeader";
import {
  AUDIT_EVENTS,
  AUDIT_RESULT_LABEL,
  AUDIT_RESULT_TONE,
  AUDIT_TYPES,
  type AuditResult,
} from "../fixtures/governance";

type Period = "1h" | "24h" | "7d";

const PERIOD_LABEL: Record<Period, string> = {
  "1h": "Dernière heure",
  "24h": "Dernières 24 heures",
  "7d": "7 derniers jours",
};

export function AuditScreen() {
  const [period, setPeriod] = useState<Period>("24h");
  const [type, setType] = useState("all");
  const [actor, setActor] = useState("all");
  const [resultFilter, setResultFilter] = useState<"all" | AuditResult>("all");
  const [target, setTarget] = useState("");
  const [selectedId, setSelectedId] = useState<string>(AUDIT_EVENTS[0].id);
  const [correlationFilter, setCorrelationFilter] = useState<string | null>(null);
  const [copied, setCopied] = useState(false);
  const [notice, setNotice] = useState<string | null>(null);

  const actors = useMemo(() => Array.from(new Set(AUDIT_EVENTS.map((event) => event.actor))), []);

  const filtered = useMemo(() => {
    const needle = target.trim().toLowerCase();
    return AUDIT_EVENTS.filter((event) => {
      if (period === "1h" && event.at.slice(11, 16) < "20:30") return false;
      if (type !== "all" && event.type !== type) return false;
      if (actor !== "all" && event.actor !== actor) return false;
      if (resultFilter !== "all" && event.result !== resultFilter) return false;
      if (needle && !`${event.target} ${event.sessionId ?? ""} ${event.correlationId}`.toLowerCase().includes(needle)) {
        return false;
      }
      if (correlationFilter && event.correlationId !== correlationFilter) return false;
      return true;
    });
  }, [period, type, actor, resultFilter, target, correlationFilter]);

  const selected = filtered.find((event) => event.id === selectedId) ?? filtered[0] ?? null;

  useEffect(() => {
    if (selected && selected.id !== selectedId) setSelectedId(selected.id);
  }, [selected, selectedId]);

  function exportEvents(format: "json" | "csv") {
    setNotice(`Export ${format.toUpperCase()} (simulé) — ${filtered.length} événement(s) filtré(s). Aucun fichier n'est produit.`);
  }

  async function copyCorrelation() {
    if (!selected) return;
    try {
      if (!navigator.clipboard?.writeText) throw new Error("Clipboard API unavailable");
      await navigator.clipboard.writeText(selected.correlationId);
      setCopied(true);
      setNotice("Identifiant de corrélation copié dans le presse-papiers.");
      window.setTimeout(() => setCopied(false), 1600);
    } catch {
      setCopied(false);
      setNotice("Copie indisponible dans ce contexte. Sélectionnez manuellement l'identifiant dans le détail.");
    }
  }

  function resetFilters() {
    setPeriod("24h");
    setType("all");
    setActor("all");
    setResultFilter("all");
    setTarget("");
    setCorrelationFilter(null);
  }

  return (
    <div className="screen">
      <PageHeader
        eyebrow="Chapitre 14 · Pilotage"
        title="Journal d'audit"
        subtitle="Événements corrélés par session et par intervention — données simulées."
        hints={[
          "Horodatage en UTC ISO 8601 ; la conversion locale reste identifiée à l'affichage.",
          "Dans le produit, le journal se lit par la Gateway (ADR-0212) ; la route /audit/events n'est pas encore servie.",
        ]}
        actions={
          <>
            <Button size="sm" onClick={() => exportEvents("json")}>
              Exporter JSON (simulé)
            </Button>
            <Button size="sm" onClick={() => exportEvents("csv")}>
              Exporter CSV (simulé)
            </Button>
          </>
        }
      />

      {notice ? (
        <Callout tone="info" role="status">
          {notice}
        </Callout>
      ) : null}

      <Surface>
        <div className="filter-grid">
          <div className="field">
            <Label htmlFor="audit-period">Période</Label>
            <Select id="audit-period" value={period} onChange={(event) => setPeriod(event.target.value as Period)}>
              {(Object.keys(PERIOD_LABEL) as Period[]).map((key) => (
                <option key={key} value={key}>
                  {PERIOD_LABEL[key]}
                </option>
              ))}
            </Select>
          </div>
          <div className="field">
            <Label htmlFor="audit-type">Type d'événement</Label>
            <Select id="audit-type" value={type} onChange={(event) => setType(event.target.value)}>
              <option value="all">Tous les types</option>
              {AUDIT_TYPES.map((item) => (
                <option key={item} value={item}>
                  {item}
                </option>
              ))}
            </Select>
          </div>
          <div className="field">
            <Label htmlFor="audit-actor">Acteur</Label>
            <Select id="audit-actor" value={actor} onChange={(event) => setActor(event.target.value)}>
              <option value="all">Tous les acteurs</option>
              {actors.map((item) => (
                <option key={item} value={item}>
                  {item}
                </option>
              ))}
            </Select>
          </div>
          <div className="field">
            <Label htmlFor="audit-result">Résultat</Label>
            <Select
              id="audit-result"
              value={resultFilter}
              onChange={(event) => setResultFilter(event.target.value as "all" | AuditResult)}
            >
              <option value="all">Tous les résultats</option>
              <option value="success">Succès</option>
              <option value="denied">Refusé</option>
              <option value="error">Erreur</option>
            </Select>
          </div>
          <div className="field">
            <Label htmlFor="audit-target">Cible / session / corrélation</Label>
            <Input
              id="audit-target"
              placeholder="srv-fin-01, corr-…"
              value={target}
              onChange={(event) => setTarget(event.target.value)}
            />
          </div>
        </div>
        {correlationFilter ? (
          <p className="stat-line">
            Filtre actif : corrélation <span className="mono">{correlationFilter}</span>
            <Button size="sm" variant="ghost" onClick={() => setCorrelationFilter(null)}>
              Retirer
            </Button>
          </p>
        ) : null}
      </Surface>

      {filtered.length === 0 ? (
        <EmptyState>
          <p>Aucun événement ne correspond à ces filtres.</p>
          <Button onClick={resetFilters}>Réinitialiser les filtres</Button>
        </EmptyState>
      ) : (
        <>
          <Surface className="surface--flush audit-table-surface">
            <div className="table-wrap">
              <table className="table table--wide">
                <thead>
                  <tr>
                    <th>Horodatage (UTC)</th>
                    <th>Type d'événement</th>
                    <th>Acteur</th>
                    <th>Cible</th>
                    <th>IP source</th>
                    <th>Résultat</th>
                    <th>Corrélation</th>
                  </tr>
                </thead>
                <tbody>
                  {filtered.map((event) => (
                    <tr
                      key={event.id}
                      tabIndex={0}
                      aria-selected={selected?.id === event.id}
                      onClick={() => setSelectedId(event.id)}
                      onKeyDown={(keyEvent) => {
                        if (keyEvent.key === "Enter" || keyEvent.key === " ") {
                          keyEvent.preventDefault();
                          setSelectedId(event.id);
                        }
                      }}
                    >
                      <td className="mono" style={{ fontSize: "0.76rem" }}>
                        {event.at}
                      </td>
                      <td className="mono" style={{ fontSize: "0.78rem" }}>
                        {event.type}
                      </td>
                      <td>{event.actor}</td>
                      <td className="mono" style={{ fontSize: "0.78rem" }}>
                        {event.target}
                      </td>
                      <td className="mono" style={{ fontSize: "0.76rem" }}>
                        {event.sourceIp}
                      </td>
                      <td>
                        <Badge tone={AUDIT_RESULT_TONE[event.result]}>{AUDIT_RESULT_LABEL[event.result]}</Badge>
                      </td>
                      <td className="mono" style={{ fontSize: "0.76rem" }}>
                        {event.correlationId}
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          </Surface>
          <Surface className="audit-event-list" aria-label="Événements d'audit — vue compacte">
            <div className="audit-event-cards">
              {filtered.map((event) => (
                <button
                  key={event.id}
                  type="button"
                  className="audit-event-card"
                  aria-pressed={selected?.id === event.id}
                  onClick={() => setSelectedId(event.id)}
                >
                  <span className="audit-event-card__top">
                    <span className="mono">{event.at}</span>
                    <Badge tone={AUDIT_RESULT_TONE[event.result]}>{AUDIT_RESULT_LABEL[event.result]}</Badge>
                  </span>
                  <strong>{event.type}</strong>
                  <span className="audit-event-card__meta">Acteur · {event.actor}</span>
                  <span className="audit-event-card__target mono">{event.target}</span>
                  <span className="audit-event-card__meta">IP source · {event.sourceIp}</span>
                  <span className="audit-event-card__meta">Corrélation · {event.correlationId}</span>
                </button>
              ))}
            </div>
          </Surface>
        </>
      )}

      {selected ? (
        <Surface
          title="Détail de l'événement"
          sub={
            <>
              <span className="mono">{selected.id}</span> · {selected.type}
            </>
          }
          actions={
            <Button size="sm" variant="ghost" onClick={copyCorrelation}>
              <Copy size={14} /> {copied ? "Copié" : "Copier la corrélation"}
            </Button>
          }
        >
          <dl className="detail-list audit-detail">
            <dt>Horodatage</dt>
            <dd className="mono">{selected.at}</dd>
            <dt>Acteur</dt>
            <dd>{selected.actor}</dd>
            <dt>Cible</dt>
            <dd className="mono">{selected.target}</dd>
            <dt>Résultat</dt>
            <dd>
              <Badge tone={AUDIT_RESULT_TONE[selected.result]}>{AUDIT_RESULT_LABEL[selected.result]}</Badge>
            </dd>
            <dt>Session</dt>
            <dd className="mono">{selected.sessionId ?? "—"}</dd>
            <dt>Corrélation</dt>
            <dd className="mono">{selected.correlationId}</dd>
            {Object.entries(selected.details).map(([key, value]) => (
              <div key={key} style={{ display: "contents" }}>
                <dt>{key}</dt>
                <dd className="mono">{value}</dd>
              </div>
            ))}
          </dl>
          <div className="row" style={{ marginTop: "0.8rem" }}>
            <Button size="sm" variant="primary" onClick={() => setCorrelationFilter(selected.correlationId)}>
              Voir tous les événements de cette corrélation
            </Button>
          </div>
        </Surface>
      ) : null}
    </div>
  );
}
