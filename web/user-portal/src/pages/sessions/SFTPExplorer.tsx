import { useCallback, useEffect, useRef, useState } from "react";
import { Alert, Button, Table, TableBody, TableCell, TableHead, TableHeader, TableRow, mutedTextClass } from "@openbastion/ui";
import { type Api } from "../../shared/api";
import { text } from "../../shared/text";
import { localeCode } from "../../shared/i18n/language";
import { downloadAttachment, SFTPClient, SFTP_MAX_FILE_BYTES, SFTP_BROWSER_SUBPROTOCOL, sftpWebSocketURL, validSFTPAttach, validSFTPAttachAck, validSFTPAttachTicket, type SFTPEntry } from "./sftp";
import { portalActionsClass, portalSectionHeadClass, portalSftpClass, portalSftpPathClass, portalSftpToolbarClass } from "../../app/portal-classes";

type Phase = "connecting" | "ready" | "closed" | "failed";

function parentPath(path: string): string {
  if (path === ".") return ".";
  const slash = path.lastIndexOf("/");
  return slash < 0 ? "." : path.slice(0, slash);
}

function fileSize(size: number | null): string {
  if (size === null) return text.sftp.sizeUnknown;
  return new Intl.NumberFormat(localeCode(), { maximumFractionDigits: 1 }).format(size / (1024 * 1024)) + (localeCode().startsWith("fr") ? " Mio" : " MiB");
}

export function SFTPExplorer({ api, sessionId, onClose }: { api: Api; sessionId: string; onClose: () => void }) {
  const [phase, setPhase] = useState<Phase>("connecting");
  const [path, setPath] = useState(".");
  const [entries, setEntries] = useState<SFTPEntry[]>([]);
  const [busy, setBusy] = useState<string | null>(null);
  const [problem, setProblem] = useState<string | null>(null);
  const [waiting, setWaiting] = useState(false);
  const [notice, setNotice] = useState<string | null>(null);
  const [policy, setPolicy] = useState<{ uploadEnabled: boolean; downloadEnabled: boolean }>({ uploadEnabled: false, downloadEnabled: false });
  const clientRef = useRef<SFTPClient | null>(null);
  const fileInput = useRef<HTMLInputElement>(null);

  const fail = useCallback((error: unknown) => {
    if (error instanceof Error && error.message === "file size limit exceeded") setProblem(text.sftp.fileTooLarge);
    else if (error instanceof Error && error.message === "invalid filename") setProblem(text.sftp.invalidEntry);
    else setProblem(text.sftp.transferFailed);
  }, []);

  const refresh = useCallback(async (directory: string) => {
    const client = clientRef.current;
    if (!client) return;
    setBusy("list");
    try {
      const rows = await client.list(directory);
      setEntries(rows);
      setPath(directory);
      setNotice(null);
    } catch (error) { fail(error); }
    finally { setBusy(null); }
  }, [fail]);

  useEffect(() => {
    let disposed = false;
    let socket: WebSocket | null = null;
    let client: SFTPClient | null = null;
    const failConnection = () => {
      if (disposed) return;
      setProblem(text.sftp.unavailable);
      setPhase("failed");
      socket?.close(1000, "SFTP setup failed");
    };
    async function start() {
      try {
        const rawAttach = await api.connectSFTP<unknown>(sessionId);
        if (disposed) return;
        const attach = validSFTPAttach(rawAttach, sessionId);
        if (!attach) throw new Error("invalid attach");
        setPolicy(attach.browserSftpPolicy);
        const rawTicket = await api.createSFTPAttachTicket<unknown>(sessionId, attach.attachId);
        if (disposed) return;
        const ticket = validSFTPAttachTicket(rawTicket, attach.attachId);
        if (!ticket) throw new Error("invalid ticket");
        const url = sftpWebSocketURL(attach.attach);
        if (!url) throw new Error("invalid URL");
        socket = new WebSocket(url, SFTP_BROWSER_SUBPROTOCOL);
        socket.binaryType = "arraybuffer";
        await new Promise<void>((resolve, reject) => {
          const timer = window.setTimeout(() => reject(new Error("timeout")), 10_000);
          const finish = (error?: Error) => {
            window.clearTimeout(timer);
            socket?.removeEventListener("message", firstMessage);
            socket?.removeEventListener("error", onError);
            socket?.removeEventListener("close", onClose);
            if (error) reject(error); else resolve();
          };
          const firstMessage = (event: MessageEvent) => {
            if (!validSFTPAttachAck(event.data, attach.attachId)) finish(new Error("attach rejected"));
            else finish();
          };
          const onError = () => finish(new Error("socket failed"));
          const onClose = () => finish(new Error("socket closed"));
          socket!.addEventListener("open", () => {
            if (socket!.protocol !== SFTP_BROWSER_SUBPROTOCOL) { finish(new Error("subprotocol mismatch")); return; }
            socket!.send(JSON.stringify({ type: "attach", ticket: ticket.ticket }));
            socket!.addEventListener("message", firstMessage, { once: true });
          }, { once: true });
          socket!.addEventListener("error", onError, { once: true });
          socket!.addEventListener("close", onClose, { once: true });
        });
        if (disposed || !socket || socket.readyState !== WebSocket.OPEN) return;
        client = new SFTPClient(socket, (value) => { if (!disposed) setWaiting(value); });
        clientRef.current = client;
        await client.init();
        if (disposed) return;
        const rows = await client.list(".");
        if (disposed) return;
        setEntries(rows);
        setPhase("ready");
        socket.addEventListener("close", () => { if (!disposed) setPhase("closed"); });
        socket.addEventListener("error", () => { if (!disposed) setPhase("closed"); });
      } catch {
        failConnection();
      }
    }
    void start();
    return () => {
      disposed = true;
      clientRef.current = null;
      if (client) void client.close();
      else socket?.close(1000, "SFTP explorer closed");
    };
  }, [api, sessionId]);

  async function upload(file: File | undefined) {
    if (!file || !clientRef.current) return;
    if (file.size > SFTP_MAX_FILE_BYTES) { setProblem(text.sftp.fileTooLarge); return; }
    const destination = path === "." ? file.name : `${path}/${file.name}`;
    setBusy("upload"); setProblem(null); setNotice(null);
    try {
      await clientRef.current.upload(destination, file);
      await refresh(path); // it clears the notice
      setNotice(text.sftp.uploadComplete);
    } catch (error) { fail(error); }
    finally { setBusy(null); if (fileInput.current) fileInput.current.value = ""; }
  }

  async function download(entry: SFTPEntry) {
    if (!clientRef.current || entry.kind !== "file") return;
    setBusy(entry.path); setProblem(null); setNotice(null);
    try {
      const bytes = await clientRef.current.download(entry.path, entry.size);
      downloadAttachment(entry.name, bytes);
      setNotice(text.sftp.downloadComplete);
    } catch (error) { fail(error); }
    finally { setBusy(null); }
  }

  return (
    <section className={portalSftpClass} aria-labelledby="portal-sftp-title" aria-busy={phase === "connecting" || busy !== null}>
      <header className={portalSectionHeadClass}>
        <div><h1 id="portal-sftp-title">{text.sftp.title}</h1><p className={mutedTextClass}>{text.sessions.sessionId} <code>{sessionId}</code></p></div>
        <Button type="button" variant="secondary" onClick={onClose}>{text.sftp.close}</Button>
      </header>
      {phase === "connecting" ? <p role="status">{text.sftp.connecting}</p> : null}
      {waiting ? <Alert tone="warning">{text.sftp.waiting}</Alert> : null}
      {phase === "failed" ? <Alert tone="danger">{problem ?? text.sftp.unavailable}</Alert> : null}
      {phase === "closed" ? <Alert tone="warning">{text.sftp.unavailable}</Alert> : null}
      {problem && phase === "ready" ? <Alert tone="danger">{problem}</Alert> : null}
      {notice ? <p role="status" className={mutedTextClass}>{notice}</p> : null}
      {phase === "ready" ? (
        <>
          <div className={portalSftpToolbarClass}>
            <div className={portalSftpPathClass} aria-label={text.sftp.root}><span>{text.sftp.root}</span><code>{path}</code></div>
            <div className={portalActionsClass}>
              <Button type="button" variant="secondary" disabled={busy !== null || path === "."} onClick={() => void refresh(parentPath(path))}>{text.sftp.parent}</Button>
              {policy.uploadEnabled ? <Button type="button" variant="primary" disabled={busy !== null} onClick={() => fileInput.current?.click()}>{busy === "upload" ? text.sftp.uploading : text.sftp.upload}</Button> : null}
              {policy.uploadEnabled ? <input ref={fileInput} type="file" hidden onChange={(event) => void upload(event.currentTarget.files?.[0])} aria-label={text.sftp.upload} /> : null}
            </div>
          </div>
          {busy === "list" ? <p role="status">{text.sftp.loading}</p> : null}
          {entries.length === 0 && busy !== "list" ? <p role="status">{text.sftp.empty}</p> : null}
          {entries.length > 0 ? (
            <Table>
              <TableHeader><TableRow><TableHead>{text.sftp.name}</TableHead><TableHead>{text.sftp.type}</TableHead><TableHead>{text.sftp.size}</TableHead><TableHead>{text.sessions.actions}</TableHead></TableRow></TableHeader>
              <TableBody>
                {entries.map((entry) => (
                  <TableRow key={entry.path}>
                    <TableCell>{entry.kind === "directory" ? <Button type="button" variant="ghost" disabled={busy !== null} onClick={() => void refresh(entry.path)}>{entry.name}</Button> : <span>{entry.name}</span>}</TableCell>
                    <TableCell>{entry.kind === "directory" ? text.sftp.directory : entry.kind === "file" ? text.sftp.file : text.sftp.other}</TableCell>
                    <TableCell>{fileSize(entry.size)}</TableCell>
                    <TableCell>{entry.kind === "file" && policy.downloadEnabled ? <Button type="button" variant="secondary" disabled={busy !== null} onClick={() => void download(entry)}>{busy === entry.path ? text.sftp.downloading : text.sftp.download}</Button> : "—"}</TableCell>
                  </TableRow>
                ))}
              </TableBody>
            </Table>
          ) : null}
          <p className={mutedTextClass}>{text.sftp.maxFile}</p>
        </>
      ) : null}
      <p className={mutedTextClass}>{text.sftp.security}</p>
    </section>
  );
}
