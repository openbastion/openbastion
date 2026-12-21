import { useEffect, useMemo, useState } from "react";
import {
  Alert,
  AppPage,
  Badge,
  Button,
  Input,
  Label,
  Slider,
  cn,
  emptyStateClass,
  hintClass,
  panelClass,
  surfaceClass,
} from "@openbastion/ui";
import { MockScreen } from "../components/MockScreen";
import {
  KIND_LABEL,
  REPLAY_DURATION_SECONDS,
  REPLAY_EVENTS,
  REPLAY_SESSION_ID,
  formatTimecode,
  lastEventAt,
} from "../fixtures/recording";
import { SESSIONS } from "../fixtures/sessions";
import type { RouteId } from "../routes";

const KIND_TONE = {
  command: "bg-accent",
  clipboard: "bg-warning",
  session: "bg-info",
} as const;

export function ReplayScreen({ onNavigate }: { onNavigate: (id: RouteId) => void }) {
  const session = SESSIONS[0];
  const [time, setTime] = useState(0);
  const [playing, setPlaying] = useState(false);
  const [query, setQuery] = useState("");

  useEffect(() => {
    if (!playing) return;
    const timer = window.setInterval(() => {
      setTime((value) => Math.min(REPLAY_DURATION_SECONDS, value + 2));
    }, 500);
    return () => window.clearInterval(timer);
  }, [playing]);

  useEffect(() => {
    if (playing && time >= REPLAY_DURATION_SECONDS) setPlaying(false);
  }, [playing, time]);

  function jump(seconds: number) {
    setPlaying(false);
    setTime(Math.max(0, Math.min(REPLAY_DURATION_SECONDS, Math.round(seconds))));
  }

  const currentEvent = lastEventAt(time);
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
  const visibleEvents = REPLAY_EVENTS.filter((event) =>
    !needle ||
    [event.label, event.detail, KIND_LABEL[event.kind]].some((value) => value.toLowerCase().includes(needle)),
  );

  return (
    <AppPage
      title="Replay d'un enregistrement"
      subtitle="Image, timeline et événements d'une session enregistrée — données simulées."
      hints={[
        "Les marqueurs de relecture sont des événements latéraux (ADR-0111) ; ils ne remplacent pas l'enregistrement.",
        "Les événements d'audit réels viendront des API officielles ; aucun événement fictif n'est présenté comme réel ici.",
      ]}
      actions={
        <Button onClick={() => onNavigate("inspection")}>Retour au tiroir d'inspection</Button>
      }
    >
      <Alert tone="info">
        Enregistrement simulé de la session de <strong>{session.requester}</strong> sur <strong>{session.account}</strong> (
        <span className="font-mono">{REPLAY_SESSION_ID}</span>), durée {formatTimecode(REPLAY_DURATION_SECONDS)}. L'image
        et les événements sont des données d'illustration.
      </Alert>

      <MockScreen
        title={`Replay — ${session.account}`}
        subtitle="Reconstitution de l'écran à l'instant choisi"
        timecode={`${formatTimecode(time)} / ${formatTimecode(REPLAY_DURATION_SECONDS)}`}
        lines={lines}
      />

      <section className={surfaceClass} aria-label="Timeline et contrôles">
        <div className={`${panelClass} grid gap-3`}>
          <div className="flex flex-wrap items-center gap-2">
            <Button variant="primary" onClick={() => setPlaying((value) => !value)}>
              {playing ? "Pause" : "Lire"}
            </Button>
            <Button onClick={() => jump(time - 5)}>− 5 s</Button>
            <Button onClick={() => jump(time + 5)}>+ 5 s</Button>
            <Button variant="ghost" onClick={() => jump(0)}>Début</Button>
            <span className="ms-auto font-mono text-[0.84rem] tabular-nums text-fg-secondary" role="status">
              {formatTimecode(time)} / {formatTimecode(REPLAY_DURATION_SECONDS)}
            </span>
          </div>

          <div className="grid gap-1">
            <Label htmlFor="replay-position">Position dans l'enregistrement</Label>
            <Slider
              id="replay-position"
              min={0}
              max={REPLAY_DURATION_SECONDS}
              step={1}
              value={time}
              onChange={(event) => jump(Number(event.target.value))}
            />
          </div>

          <div className="relative h-8 rounded-sm border border-edge bg-surface-muted" aria-label="Marqueurs d'événements">
            {REPLAY_EVENTS.map((event) => {
              const left = Math.max(1, Math.min(99, (event.atSeconds / REPLAY_DURATION_SECONDS) * 100));
              return (
                <button
                  key={event.id}
                  type="button"
                  title={`${formatTimecode(event.atSeconds)} — ${event.label}`}
                  aria-label={`Aller à ${formatTimecode(event.atSeconds)} — ${event.label}`}
                  onClick={() => jump(event.atSeconds)}
                  className={cn(
                    "absolute top-1/2 h-3 w-3 -translate-x-1/2 -translate-y-1/2 rounded-full border border-surface focus-visible:[outline:2px_solid_var(--ob-color-focus)] focus-visible:[outline-offset:2px]",
                    KIND_TONE[event.kind],
                    currentEvent?.id === event.id && "h-4 w-4",
                  )}
                  style={{ left: `${left}%` }}
                />
              );
            })}
          </div>
          <p className={hintClass}>
            Commandes <span className="inline-block h-2 w-2 rounded-full bg-accent" aria-hidden="true" /> · presse-papiers{" "}
            <span className="inline-block h-2 w-2 rounded-full bg-warning" aria-hidden="true" /> · session{" "}
            <span className="inline-block h-2 w-2 rounded-full bg-info" aria-hidden="true" />
          </p>
        </div>
      </section>

      <section className={surfaceClass} aria-label="Événements de l'enregistrement">
        <div className={`${panelClass} grid gap-3`}>
          <div className="flex flex-wrap items-end justify-between gap-3">
            <h2 className="m-0 text-[0.95rem] font-semibold text-fg">Événements ({visibleEvents.length} / {REPLAY_EVENTS.length})</h2>
            <div className="grid min-w-[14rem] flex-1 gap-1 sm:max-w-[22rem]">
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
            <p className={emptyStateClass}>Aucun événement ne correspond à cette recherche.</p>
          ) : (
            <ol className="m-0 grid list-none gap-1 p-0">
              {visibleEvents.map((event) => (
                <li key={event.id}>
                  <button
                    type="button"
                    onClick={() => jump(event.atSeconds)}
                    aria-current={currentEvent?.id === event.id ? "true" : undefined}
                    className={cn(
                      "grid w-full gap-1 rounded-sm border bg-surface-muted px-3 py-2 text-left text-[0.84rem] text-fg [&:hover]:bg-surface-subtle focus-visible:[outline:2px_solid_var(--ob-color-focus)] focus-visible:[outline-offset:2px]",
                      currentEvent?.id === event.id ? "border-accent" : "border-edge",
                    )}
                  >
                    <span className="flex flex-wrap items-center gap-2">
                      <span className="font-mono tabular-nums text-fg-secondary">{formatTimecode(event.atSeconds)}</span>
                      <Badge tone={event.kind === "command" ? "info" : event.kind === "clipboard" ? "warning" : "neutral"}>
                        {KIND_LABEL[event.kind]}
                      </Badge>
                      <span className="break-all">{event.label}</span>
                    </span>
                    <span className="text-[0.78rem] text-fg-secondary">{event.detail}</span>
                  </button>
                </li>
              ))}
            </ol>
          )}
        </div>
      </section>
    </AppPage>
  );
}
