import { useEffect, useMemo, useState } from "react";
import { Badge, Button, Callout, Input, Label, Select, Surface, cx } from "../design/ui";
import { Pause, Play } from "../design/icons";
import { PageHeader } from "../components/PageHeader";
import { MockScreen } from "../components/MockScreen";
import {
  KIND_LABEL,
  REPLAY_DURATION_SECONDS,
  REPLAY_EVENTS,
  REPLAY_GAPS,
  REPLAY_SESSION_ID,
  formatTimecode,
  gapAt,
  lastEventAt,
  type ReplayEventKind,
} from "../fixtures/recording";
import { SESSIONS } from "../fixtures/sessions";
import type { RouteId } from "../routes";

const KIND_CLASS: Record<ReplayEventKind, string> = {
  command: "marker--command",
  clipboard: "marker--clipboard",
  session: "marker--session",
};

export function ReplayScreen({ onNavigate }: { onNavigate: (id: RouteId) => void }) {
  const session = SESSIONS[0];
  const [time, setTime] = useState(0);
  const [playing, setPlaying] = useState(false);
  const [speed, setSpeed] = useState(1);
  const [query, setQuery] = useState("");

  useEffect(() => {
    if (!playing) return;
    const timer = window.setInterval(() => {
      setTime((value) => Math.min(REPLAY_DURATION_SECONDS, value + 2 * speed));
    }, 500);
    return () => window.clearInterval(timer);
  }, [playing, speed]);

  useEffect(() => {
    if (playing && time >= REPLAY_DURATION_SECONDS) setPlaying(false);
  }, [playing, time]);

  function jump(seconds: number) {
    setPlaying(false);
    setTime(Math.max(0, Math.min(REPLAY_DURATION_SECONDS, Math.round(seconds))));
  }

  const currentEvent = lastEventAt(time);
  const currentGap = gapAt(time);
  const lines = useMemo(
    () => [
      "$ psql -U postgres -d production",
      "production=# select pid, state from pg_stat_activity where state <> 'idle';",
      "  pid  | state  | wait_event_type",
      "-------+--------+-----------------",
      " 48213 | active | Lock",
      " 48240 | active | IO",
      "",
      currentEvent
        ? `[${formatTimecode(currentEvent.atSeconds)}] ${currentEvent.label}`
        : "[00:00] Début de l'enregistrement",
    ],
    [currentEvent],
  );

  const needle = query.trim().toLowerCase();
  const visibleEvents = REPLAY_EVENTS.filter(
    (event) =>
      !needle ||
      [event.label, event.detail, KIND_LABEL[event.kind]].some((value) => value.toLowerCase().includes(needle)),
  );

  return (
    <div className="screen">
      <PageHeader
        eyebrow="Chapitre 07 · Sessions"
        title="Replay d'un enregistrement"
        subtitle="Image, timeline et événements d'une session enregistrée — données simulées."
        hints={[
          "Les marqueurs de relecture sont des événements latéraux (ADR-0111) ; ils ne remplacent pas l'enregistrement.",
          "Vitesse, navigation temporelle et marqueurs ne sont proposés que lorsque le Recorder fournit réellement les données ; un segment absent est signalé.",
          "Les événements d'audit réels viendront des API officielles ; aucun événement fictif n'est présenté comme réel ici.",
        ]}
        actions={<Button onClick={() => onNavigate("inspection")}>Retour au tiroir d'inspection</Button>}
      />

      <Callout tone="info">
        Enregistrement simulé de la session de <strong>{session.requester}</strong> sur{" "}
        <strong>{session.account}</strong> (<span className="mono">{REPLAY_SESSION_ID}</span>), durée{" "}
        {formatTimecode(REPLAY_DURATION_SECONDS)}. L'image et les événements sont des données d'illustration.
      </Callout>

      <MockScreen
        title={`Replay — ${session.account}`}
        subtitle="Reconstitution de l'écran à l'instant choisi"
        timecode={`${formatTimecode(time)} / ${formatTimecode(REPLAY_DURATION_SECONDS)}`}
        lines={lines}
      />

      <Surface aria-label="Timeline et contrôles">
        <div className="stack-sm">
          <div className="replay-controls">
            <Button variant="primary" onClick={() => setPlaying((value) => !value)}>
              {playing ? <Pause size={14} /> : <Play size={14} />} {playing ? "Pause" : "Lire"}
            </Button>
            <Button onClick={() => jump(time - 5)}>− 5 s</Button>
            <Button onClick={() => jump(time + 5)}>+ 5 s</Button>
            <Button variant="ghost" onClick={() => jump(0)}>
              Début
            </Button>
            <span className="replay-time" role="status">
              {formatTimecode(time)} / {formatTimecode(REPLAY_DURATION_SECONDS)}
            </span>
            <div className="field" style={{ minWidth: "6.5rem" }}>
              <Label htmlFor="replay-speed">Vitesse</Label>
              <Select
                id="replay-speed"
                value={String(speed)}
                onChange={(event) => setSpeed(Number(event.target.value))}
              >
                {[0.5, 1, 2, 4].map((value) => (
                  <option key={value} value={value}>
                    {value}×
                  </option>
                ))}
              </Select>
            </div>
          </div>

          <div className="field">
            <Label htmlFor="replay-position">Position dans l'enregistrement</Label>
            <input
              id="replay-position"
              className="range"
              type="range"
              min={0}
              max={REPLAY_DURATION_SECONDS}
              step={1}
              value={time}
              onChange={(event) => jump(Number(event.target.value))}
            />
          </div>

          <div className="marker-track" role="group" aria-label="Marqueurs d'événements">
            {REPLAY_GAPS.map((gap) => (
              <span
                key={gap.id}
                className="replay-gap"
                title={gap.reason}
                aria-label={gap.reason}
                style={{
                  left: `${(gap.fromSeconds / REPLAY_DURATION_SECONDS) * 100}%`,
                  width: `${((gap.toSeconds - gap.fromSeconds) / REPLAY_DURATION_SECONDS) * 100}%`,
                }}
              />
            ))}
            {REPLAY_EVENTS.map((event) => {
              const left = Math.max(1, Math.min(99, (event.atSeconds / REPLAY_DURATION_SECONDS) * 100));
              return (
                <button
                  key={event.id}
                  type="button"
                  title={`${formatTimecode(event.atSeconds)} — ${event.label}`}
                  aria-label={`Aller à ${formatTimecode(event.atSeconds)} — ${event.label}`}
                  aria-current={currentEvent?.id === event.id ? "true" : undefined}
                  onClick={() => jump(event.atSeconds)}
                  className={cx("marker", KIND_CLASS[event.kind])}
                  style={{ left: `${left}%` }}
                />
              );
            })}
          </div>
          <p className="legend">
            <span>
              <i style={{ background: "var(--accent)" }} aria-hidden="true" /> Commandes
            </span>
            <span>
              <i style={{ background: "var(--warn)" }} aria-hidden="true" /> Presse-papiers
            </span>
            <span>
              <i style={{ background: "var(--info)" }} aria-hidden="true" /> Session
            </span>
            <span>
              <i className="legend__gap" aria-hidden="true" /> Segment absent
            </span>
          </p>
          {currentGap ? (
            <Callout tone="warning" role="status">
              <strong>{currentGap.reason}</strong> — aucune image ni événement pour cet intervalle (
              {formatTimecode(currentGap.fromSeconds)} – {formatTimecode(currentGap.toSeconds)}).
            </Callout>
          ) : null}
        </div>
      </Surface>

      <Surface aria-label="Événements de l'enregistrement">
        <div className="surface__head">
          <h2 className="surface__title">
            Événements ({visibleEvents.length} / {REPLAY_EVENTS.length})
          </h2>
          <div className="field" style={{ flex: "1 1 15rem", maxWidth: "22rem" }}>
            <Label htmlFor="replay-search">Rechercher</Label>
            <Input
              id="replay-search"
              value={query}
              onChange={(event) => setQuery(event.target.value)}
              placeholder="Commande, presse-papiers, session"
            />
          </div>
        </div>

        {visibleEvents.length === 0 ? (
          <div className="empty">Aucun événement ne correspond à cette recherche.</div>
        ) : (
          <ol className="event-list">
            {visibleEvents.map((event) => (
              <li key={event.id}>
                <button
                  type="button"
                  onClick={() => jump(event.atSeconds)}
                  aria-current={currentEvent?.id === event.id ? "true" : undefined}
                  className="event-item"
                >
                  <span className="event-item__head">
                    <span className="event-item__time">{formatTimecode(event.atSeconds)}</span>
                    <Badge tone={event.kind === "command" ? "info" : event.kind === "clipboard" ? "warn" : "neutral"}>
                      {KIND_LABEL[event.kind]}
                    </Badge>
                    <span className="break">{event.label}</span>
                  </span>
                  <span className="event-item__detail">{event.detail}</span>
                </button>
              </li>
            ))}
          </ol>
        )}
      </Surface>
    </div>
  );
}
