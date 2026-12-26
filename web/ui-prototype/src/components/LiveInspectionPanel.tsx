import { FormEvent, useEffect, useRef, useState } from "react";
import { Badge, Button, Callout, Input, Label } from "../design/ui";
import { Lock, Refresh } from "../design/icons";
import {
  LiveApiError,
  clearLiveToken,
  hasLiveToken,
  liveAccount,
  liveClaims,
  liveLogin,
  liveRecording,
  liveSession,
  liveVideoEvents,
  type LiveAccount,
  type LiveClaims,
  type LiveRecordingPage,
  type LiveSession,
  type LiveVideoEventPage,
} from "../api/live";

type Result<T> = { state: "ok"; data: T } | { state: "error"; error: unknown };

interface LoadedResults {
  session?: Result<LiveSession>;
  account?: Result<LiveAccount>;
  recording?: Result<LiveRecordingPage>;
  video?: Result<LiveVideoEventPage>;
}

function formatDateTime(value: string): string {
  const date = new Date(value);
  return Number.isNaN(date.getTime()) ? value : date.toLocaleString("fr-FR");
}

function formatTime(value: string): string {
  const date = new Date(value);
  return Number.isNaN(date.getTime()) ? value : date.toLocaleTimeString("fr-FR", { hour12: false });
}

function describeError(error: unknown): string {
  if (!(error instanceof LiveApiError)) {
    return error instanceof Error ? error.message : String(error);
  }
  switch (error.status) {
    case 401:
      return `Non authentifié (401) — ${error.message}`;
    case 403:
      return `Accès refusé (403) — ${error.message}`;
    case 404:
      return `Introuvable (404) — ${error.message}`;
    case 429:
      return `Trop de requêtes (429)${error.retryAfter ? ` — réessayez dans ${error.retryAfter} s` : ""}.`;
    case 503:
      return `Service indisponible (503) — ${error.message}`;
    default:
      return `Erreur ${error.status} — ${error.message}`;
  }
}

function statusTone(status: string): "ok" | "warn" | "neutral" {
  if (status === "active") return "ok";
  if (status === "pending_approval") return "warn";
  return "neutral";
}

const VIDEO_EVENT_LABEL: Record<string, string> = {
  secret_injection_started: "Injection de secret (début)",
  secret_paste_started: "Collage opérateur (début)",
};

// Onglet « API réelle » du tiroir d'inspection : lit la session, le compte cible et les
// événements enregistrés depuis l'API publique. Chaque lecture d'enregistrement est auditée
// côté serveur : elle n'est déclenchée que sur un geste explicite.
export function LiveInspectionPanel({ sessionId }: { sessionId: string }) {
  const [signedIn, setSignedIn] = useState<LiveClaims | null>(() => (hasLiveToken() ? liveClaims() : null));
  const [username, setUsername] = useState("");
  const [password, setPassword] = useState("");
  const [authBusy, setAuthBusy] = useState(false);
  const [authError, setAuthError] = useState<string>();

  const [targetId, setTargetId] = useState(sessionId);
  const [loading, setLoading] = useState(false);
  const [loadError, setLoadError] = useState<string>();
  const [results, setResults] = useState<LoadedResults | null>(null);
  const requestRef = useRef(0);

  // Changer de session simulée remet l'identifiant à charger ; rien n'est lu sans geste.
  useEffect(() => {
    requestRef.current += 1;
    setTargetId(sessionId);
    setLoading(false);
    setLoadError(undefined);
    setResults(null);
  }, [sessionId]);

  async function signIn(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (authBusy) return;
    const name = username.trim();
    if (!name || !password) {
      setAuthError("Saisissez le nom d'utilisateur et le mot de passe.");
      return;
    }
    setAuthError(undefined);
    setAuthBusy(true);
    try {
      const claims = await liveLogin(name, password);
      setSignedIn(claims);
      setUsername("");
      setPassword("");
    } catch (error) {
      setAuthError(describeError(error));
    } finally {
      setAuthBusy(false);
    }
  }

  function signOut() {
    clearLiveToken();
    setSignedIn(null);
    setResults(null);
    setLoadError(undefined);
  }

  function noteAuthFailure(next: LoadedResults) {
    const values = [next.session, next.account, next.recording, next.video];
    const unauthorized = values.some(
      (value) => value?.state === "error" && value.error instanceof LiveApiError && value.error.status === 401,
    );
    if (unauthorized) {
      clearLiveToken();
      setSignedIn(null);
    }
  }

  async function load() {
    const id = targetId.trim();
    if (!id) {
      setLoadError("Saisissez l'identifiant d'une session réelle.");
      return;
    }
    if (!hasLiveToken()) {
      setLoadError("Connectez-vous d'abord à l'API.");
      return;
    }
    const requestId = ++requestRef.current;
    setLoading(true);
    setLoadError(undefined);
    setResults(null);

    const [sessionOutcome, recordingOutcome] = await Promise.allSettled([liveSession(id), liveRecording(id)]);
    const next: LoadedResults = {
      session:
        sessionOutcome.status === "fulfilled"
          ? { state: "ok", data: sessionOutcome.value }
          : { state: "error", error: sessionOutcome.reason },
      recording:
        recordingOutcome.status === "fulfilled"
          ? { state: "ok", data: recordingOutcome.value }
          : { state: "error", error: recordingOutcome.reason },
    };

    if (sessionOutcome.status === "fulfilled") {
      const session = sessionOutcome.value;
      const accountResult = (await Promise.allSettled([liveAccount(session.privilegedAccountId)]))[0];
      next.account =
        accountResult.status === "fulfilled"
          ? { state: "ok", data: accountResult.value }
          : { state: "error", error: accountResult.reason };
      if (session.protocol === "vnc" || session.protocol === "rdp") {
        const videoResult = (await Promise.allSettled([liveVideoEvents(id)]))[0];
        next.video =
          videoResult.status === "fulfilled"
            ? { state: "ok", data: videoResult.value }
            : { state: "error", error: videoResult.reason };
      }
    }

    if (requestRef.current !== requestId) return;
    noteAuthFailure(next);
    setResults(next);
    setLoading(false);
  }

  const session = results?.session?.state === "ok" ? results.session.data : undefined;
  const account = results?.account?.state === "ok" ? results.account.data : undefined;
  const recording = results?.recording?.state === "ok" ? results.recording.data : undefined;
  const video = results?.video?.state === "ok" ? results.video.data : undefined;

  return (
    <div className="stack-sm">
      <Callout tone="info">
        Cet onglet interroge l'API publique réelle (<code>GET /sessions/&#123;id&#125;</code>,{" "}
        <code>/vault/accounts/&#123;id&#125;</code>, <code>/sessions/&#123;id&#125;/recording</code>). Le jeton
        d'accès reste en mémoire uniquement, jamais dans le stockage du navigateur. Chaque lecture d'enregistrement
        est inscrite à l'audit.
      </Callout>

      <section className="live-block" aria-label="Connexion à l'API">
        <div className="row-between">
          <strong className="live-block__title">Connexion à l'API</strong>
          {signedIn ? (
            <Badge tone="ok" dot>
              Connecté · {signedIn.username || signedIn.sub}
            </Badge>
          ) : (
            <Badge tone="neutral">
              <Lock size={12} /> Non connecté
            </Badge>
          )}
        </div>
        {signedIn ? (
          <>
            <p className="hint">
              Rôles du jeton : {signedIn.roles.length > 0 ? signedIn.roles.join(", ") : "aucun"}.
            </p>
            <div className="row">
              <Button onClick={signOut}>Se déconnecter</Button>
            </div>
          </>
        ) : (
          <form className="live-auth-grid" onSubmit={signIn} noValidate>
            <div className="field">
              <Label htmlFor="live-username">Utilisateur</Label>
              <Input
                id="live-username"
                autoComplete="username"
                value={username}
                onChange={(event) => setUsername(event.target.value)}
              />
            </div>
            <div className="field">
              <Label htmlFor="live-password">Mot de passe</Label>
              <Input
                id="live-password"
                type="password"
                autoComplete="current-password"
                value={password}
                onChange={(event) => setPassword(event.target.value)}
              />
            </div>
            <div className="field">
              <Button type="submit" variant="primary" disabled={authBusy}>
                {authBusy ? "Connexion…" : "Se connecter"}
              </Button>
            </div>
          </form>
        )}
        {authError ? <Callout tone="danger" role="alert">{authError}</Callout> : null}
      </section>

      <section className="live-block" aria-label="Session réelle à lire">
        <strong className="live-block__title">Session réelle</strong>
        <div className="live-load-grid">
          <div className="field">
            <Label htmlFor="live-session-id">Identifiant de session (API)</Label>
            <Input
              id="live-session-id"
              className="mono"
              value={targetId}
              onChange={(event) => setTargetId(event.target.value)}
              placeholder="session_…"
            />
          </div>
          <div className="field">
            <Button variant="primary" onClick={load} disabled={loading}>
              <Refresh size={15} /> {loading ? "Lecture…" : results ? "Relire depuis l'API" : "Charger depuis l'API"}
            </Button>
          </div>
        </div>
        <p className="hint">
          L'identifiant de la session simulée sélectionnée est prérempli ; remplacez-le par une session réelle de
          l'installation. Le chargement est manuel car chaque lecture est auditée.
        </p>
        {loadError ? <Callout tone="danger" role="alert">{loadError}</Callout> : null}
      </section>

      {loading ? (
        <p role="status" className="hint">
          Lecture de la session, du compte cible et des événements…
        </p>
      ) : null}

      {results ? (
        <>
          <section className="live-block" aria-label="Données réelles de connexion">
            <strong className="live-block__title">Connexion — session réelle</strong>
            {results.session?.state === "error" ? (
              <Callout tone="danger" role="alert">{describeError(results.session.error)}</Callout>
            ) : null}
            {session ? (
              <>
                <div className="row">
                  <Badge tone={statusTone(session.status)} dot>
                    {session.status}
                  </Badge>
                  <Badge tone="info">{session.protocol.toUpperCase()}</Badge>
                  {session.breakGlass ? <Badge tone="danger">Break-Glass</Badge> : null}
                </div>
                <dl className="detail-list">
                  <dt>Identifiant</dt>
                  <dd className="mono break">{session.id}</dd>
                  <dt>Demandeur</dt>
                  <dd className="mono break">{session.requestedBy}</dd>
                  <dt>Compte cible</dt>
                  <dd className="mono break">{session.privilegedAccountId}</dd>
                  <dt>Justification</dt>
                  <dd>{session.justification || "—"}</dd>
                  <dt>Ticket</dt>
                  <dd className="mono">{session.ticket || "—"}</dd>
                  <dt>Approbation requise</dt>
                  <dd>{session.approvalRequired ? "Oui" : "Non"}</dd>
                  <dt>Créée à</dt>
                  <dd>
                    <time dateTime={session.createdAt}>{formatDateTime(session.createdAt)}</time>
                  </dd>
                  <dt>Échéance</dt>
                  <dd>
                    <time dateTime={session.expiresAt}>{formatDateTime(session.expiresAt)}</time>
                  </dd>
                  {session.decidedBy ? (
                    <>
                      <dt>Décidée par</dt>
                      <dd className="mono break">{session.decidedBy}</dd>
                    </>
                  ) : null}
                  {session.decidedAt ? (
                    <>
                      <dt>Décidée à</dt>
                      <dd>
                        <time dateTime={session.decidedAt}>{formatDateTime(session.decidedAt)}</time>
                      </dd>
                    </>
                  ) : null}
                </dl>
              </>
            ) : null}

            {results.account ? (
              <strong className="live-block__title">Connexion — compte cible</strong>
            ) : null}
            {results.account?.state === "error" ? (
              <Callout tone="warning" role="status">
                Compte cible non lisible — {describeError(results.account.error)}
              </Callout>
            ) : null}
            {account ? (
              <dl className="detail-list">
                <dt>Nom</dt>
                <dd>{account.name}</dd>
                <dt>Utilisateur</dt>
                <dd className="mono">{account.username}</dd>
                <dt>Hôte cible</dt>
                <dd className="mono break">{account.targetHost}</dd>
                <dt>Protocole</dt>
                <dd>{account.protocol.toUpperCase()}</dd>
                <dt>Clé d'hôte épinglée</dt>
                <dd className="mono break">{account.hostKeyFingerprint || "Non épinglée"}</dd>
                <dt>Certificat TLS épinglé</dt>
                <dd className="mono break">
                  {account.tlsCertificateSha256 || "—"}
                  {account.targetDomain ? ` (${account.targetDomain})` : ""}
                </dd>
                <dt>Rotation</dt>
                <dd>
                  {account.rotationPolicy}
                  {account.lastRotatedAt ? ` — dernière : ${formatDateTime(account.lastRotatedAt)}` : ""}
                </dd>
              </dl>
            ) : null}
          </section>

          <section className="live-block" aria-label="Événements réels">
            <strong className="live-block__title">Événements — commandes enregistrées</strong>
            {results.recording?.state === "error" ? (
              <Callout tone="danger" role="alert">{describeError(results.recording.error)}</Callout>
            ) : null}
            {recording ? (
              <>
                <p className="hint">
                  {recording.totalEntries} entrée(s) — page {recording.page}, {recording.entries.length} affichée(s)
                  (taille de page {recording.pageSize}).
                </p>
                {recording.entries.length === 0 ? (
                  <div className="empty">Aucune commande enregistrée pour cette session.</div>
                ) : (
                  <ol className="activity-list">
                    {recording.entries.map((entry, index) => (
                      <li key={`${entry.timestamp}-${index}`} className="activity-item">
                        <time className="tabular" dateTime={entry.timestamp} title={formatDateTime(entry.timestamp)}>
                          {formatTime(entry.timestamp)}
                        </time>
                        <code className="break">{entry.command}</code>
                      </li>
                    ))}
                  </ol>
                )}
              </>
            ) : null}

            {results.video || (session && (session.protocol === "vnc" || session.protocol === "rdp")) ? (
              <>
                <strong className="live-block__title">Événements — timeline vidéo</strong>
                {results.video?.state === "error" ? (
                  results.video.error instanceof LiveApiError && results.video.error.status === 404 ? (
                    <p className="hint">Aucun enregistrement vidéo pour cette session.</p>
                  ) : (
                    <Callout tone="warning" role="status">{describeError(results.video.error)}</Callout>
                  )
                ) : null}
                {video ? (
                  video.events.length === 0 ? (
                    <div className="empty">Aucun événement vidéo pour cette session.</div>
                  ) : (
                    <ol className="activity-list">
                      {video.events.map((event) => (
                        <li key={event.eventId} className="activity-item">
                          <time className="tabular" dateTime={event.occurredAt} title={formatDateTime(event.occurredAt)}>
                            {formatTime(event.occurredAt)}
                          </time>
                          <span>
                            <strong>{VIDEO_EVENT_LABEL[event.eventType] ?? event.eventType}</strong> — source{" "}
                            {event.source}
                            {event.source === "operator" && event.pasteBytes
                              ? ` · ${event.pasteBytes} octets`
                              : ""}{" "}
                            <span className="mono muted">({event.accountId})</span>
                          </span>
                        </li>
                      ))}
                    </ol>
                  )
                ) : null}
              </>
            ) : null}
          </section>
        </>
      ) : null}
    </div>
  );
}
