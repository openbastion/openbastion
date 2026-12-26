import { useEffect, useState } from "react";
import { Badge, Button, Callout, Progress, Surface } from "../design/ui";
import { FileTransfer } from "../design/icons";
import { PageHeader } from "../components/PageHeader";

type TransferStatus = "idle" | "sending" | "unconfirmed" | "refused" | "cancelled";

interface SimulatedFile {
  id: string;
  name: string;
  direction: "depuis la cible" | "vers la cible";
  size: string;
  refusedReason?: string;
}

const FILES: SimulatedFile[] = [
  { id: "file_01", name: "rapport-paie-2026-12.csv", direction: "depuis la cible", size: "48,2 Kio" },
  { id: "file_02", name: "correctif-lot.sql", direction: "vers la cible", size: "3,1 Kio" },
  {
    id: "file_03",
    name: "sauvegarde-complete.tar.gz",
    direction: "depuis la cible",
    size: "512 Mio",
    refusedReason: "Refusé — au-delà de la borne de taille simulée ; la session continue et le refus est audité.",
  },
];

export function TransfersScreen() {
  const [status, setStatus] = useState<TransferStatus>("idle");
  const [progress, setProgress] = useState(0);
  const [selected, setSelected] = useState<SimulatedFile>();

  useEffect(() => {
    if (status !== "sending") return;
    const reduceMotion = window.matchMedia?.("(prefers-reduced-motion: reduce)").matches ?? false;
    if (reduceMotion) {
      setProgress(100);
      return;
    }
    const timer = window.setInterval(() => {
      setProgress((value) => Math.min(100, value + 8));
    }, 200);
    return () => window.clearInterval(timer);
  }, [status]);

  useEffect(() => {
    if (status === "sending" && progress >= 100) setStatus("unconfirmed");
  }, [status, progress]);

  function simulate(file: SimulatedFile) {
    setSelected(file);
    setProgress(0);
    if (file.refusedReason) {
      setStatus("refused");
      return;
    }
    setStatus("sending");
  }

  function reset() {
    setStatus("idle");
    setProgress(0);
    setSelected(undefined);
  }

  return (
    <div className="screen">
      <PageHeader
        eyebrow="Chapitre 06 · Sessions"
        title="Transferts de fichiers"
        subtitle="États d'un transfert entre l'opérateur et la cible — simulation visuelle uniquement."
        hints={[
          "Transfert de fichiers : [Cible], ADR-0209 — aucune capacité serveur n'existe aujourd'hui.",
          "L'interface n'annonce jamais un succès avant la confirmation du backend : sans accusé serveur, le résultat reste inconnu.",
        ]}
      />

      <Callout tone="warning">
        <strong>Fonctionnalité non implémentée (ADR-0209).</strong> Cet écran n'illustre que des états d'interface :
        aucun fichier n'est lu, envoyé ni écrit, et aucune opération backend n'est déclenchée.
      </Callout>

      <Surface aria-label="Fichiers de la session">
        <div className="surface__head">
          <h2 className="surface__title">Fichiers (simulés)</h2>
          <FileTransfer size={18} className="muted" />
        </div>
        <ul className="file-list">
          {FILES.map((file) => (
            <li key={file.id} className="file-row">
              <div className="min-w-0">
                <p className="file-row__name">{file.name}</p>
                <p className="file-row__meta">
                  {file.direction} · {file.size}
                </p>
              </div>
              <div className="row">
                <Badge tone={file.refusedReason ? "danger" : "neutral"}>
                  {file.refusedReason ? "Refus simulé" : "Simulable"}
                </Badge>
                <Button
                  onClick={() => simulate(file)}
                  disabled={status === "sending"}
                  variant={file.refusedReason ? "default" : "primary"}
                >
                  {file.refusedReason ? "Simuler le refus" : "Simuler le transfert"}
                </Button>
              </div>
            </li>
          ))}
        </ul>
      </Surface>

      {selected && status !== "idle" ? (
        <Surface aria-label="Transfert simulé">
          <div className="stack-sm">
            <div className="row-between">
              <h2 className="surface__title">
                {selected.name} <span className="muted">— {selected.direction}</span>
              </h2>
              <Button variant="ghost" size="sm" onClick={reset}>
                Réinitialiser
              </Button>
            </div>

            {status === "sending" ? (
              <>
                <Progress value={progress} max={100} label="Progression simulée du transfert" />
                <p className="secondary small" role="status">
                  Envoi simulé — {progress} % — en attente de l'accusé serveur.
                </p>
                <div className="row">
                  <Button
                    variant="ghost"
                    onClick={() => {
                      setProgress(0);
                      setStatus("cancelled");
                    }}
                  >
                    Annuler le transfert (simulé)
                  </Button>
                </div>
                <Callout tone="info">
                  La progression est une animation locale. Aucun octet ne circule et aucun accusé n'est attendu d'un
                  serveur.
                </Callout>
              </>
            ) : null}

            {status === "cancelled" ? (
              <Callout tone="warning" role="status">
                Transfert annulé par l'opérateur (simulé) — aucun accusé serveur n'a été reçu ; le résultat reste
                inconnu jusqu'à vérification de la liste.
              </Callout>
            ) : null}

            {status === "unconfirmed" ? (
              <>
                <Progress value={100} max={100} label="Progression simulée du transfert" />
                <Callout tone="warning" role="status">
                  Simulation terminée à 100 % —{" "}
                  <strong>aucun accusé serveur n'a été reçu : le résultat reste inconnu.</strong> Aucun fichier n'a été
                  transféré.
                </Callout>
                <p className="hint">
                  Réponse incertaine : dans le produit, on vérifie la liste avant de réessayer — jamais de seconde
                  tentative à l'aveugle.
                </p>
              </>
            ) : null}

            {status === "refused" ? (
              <Callout tone="danger" role="status">
                {selected.refusedReason}
              </Callout>
            ) : null}
          </div>
        </Surface>
      ) : null}

      <Surface aria-label="États du transfert">
        <div className="stack-sm">
          <h2 className="surface__title">États attendus</h2>
          <ul className="bullet-list">
            <li>Préparation puis envoi : progression affichée, actions concurrentes désactivées, annulation possible.</li>
            <li>Refus : taille ou quota — motif dit à l'opérateur, la session continue, le refus est audité.</li>
            <li>Résultat inconnu : pas d'accusé serveur — jamais présenté comme un succès.</li>
            <li>Succès : uniquement après confirmation du backend (hors maquette).</li>
          </ul>
        </div>
      </Surface>
    </div>
  );
}
