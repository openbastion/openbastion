import { useEffect, useState } from "react";
import { Alert, AppPage, Badge, Button, Progress, hintClass, panelClass, surfaceClass } from "@openbastion/ui";

type TransferStatus = "idle" | "sending" | "unconfirmed" | "refused";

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
    <AppPage
      title="Transferts de fichiers"
      subtitle="États d'un transfert entre l'opérateur et la cible — simulation visuelle uniquement."
      hints={[
        "Transfert de fichiers : [Cible], ADR-0209 — aucune capacité serveur n'existe aujourd'hui.",
        "L'interface n'annonce jamais un succès avant la confirmation du backend : sans accusé serveur, le résultat reste inconnu.",
      ]}
    >
      <Alert tone="warning">
        <strong>Fonctionnalité non implémentée (ADR-0209).</strong> Cet écran n'illustre que des états d'interface : aucun
        fichier n'est lu, envoyé ni écrit, et aucune opération backend n'est déclenchée.
      </Alert>

      <section className={surfaceClass} aria-label="Fichiers de la session">
        <div className={`${panelClass} grid gap-3`}>
          <h2 className="m-0 text-[0.95rem] font-semibold text-fg">Fichiers (simulés)</h2>
          <ul className="m-0 grid list-none gap-2 p-0">
            {FILES.map((file) => (
              <li
                key={file.id}
                className="flex flex-wrap items-center justify-between gap-3 rounded-md border border-edge bg-surface-muted p-3"
              >
                <div className="min-w-0">
                  <p className="m-0 break-all font-mono text-[0.84rem] text-fg">{file.name}</p>
                  <p className="m-0 text-[0.78rem] text-fg-secondary">
                    {file.direction} · {file.size}
                  </p>
                </div>
                <div className="flex flex-wrap items-center gap-2">
                  <Badge tone={file.refusedReason ? "danger" : "neutral"}>
                    {file.refusedReason ? "Refus simulé" : "Simulable"}
                  </Badge>
                  <Button
                    onClick={() => simulate(file)}
                    disabled={status === "sending"}
                    variant={file.refusedReason ? "secondary" : "primary"}
                  >
                    {file.refusedReason ? "Simuler le refus" : "Simuler le transfert"}
                  </Button>
                </div>
              </li>
            ))}
          </ul>
        </div>
      </section>

      {selected && status !== "idle" ? (
        <section className={surfaceClass} aria-label="Transfert simulé">
          <div className={`${panelClass} grid gap-3`}>
            <div className="flex flex-wrap items-center justify-between gap-2">
              <h2 className="m-0 text-[0.95rem] font-semibold text-fg">
                {selected.name} <span className="text-fg-secondary">— {selected.direction}</span>
              </h2>
              <Button variant="ghost" onClick={reset}>Réinitialiser</Button>
            </div>

            {status === "sending" ? (
              <>
                <Progress value={progress} max={100} label="Progression simulée du transfert" />
                <p className="m-0 text-[0.84rem] text-fg-secondary" role="status">
                  Envoi simulé — {progress} % — en attente de l'accusé serveur.
                </p>
                <Alert tone="info">
                  La progression est une animation locale. Aucun octet ne circule et aucun accusé n'est attendu d'un
                  serveur.
                </Alert>
              </>
            ) : null}

            {status === "unconfirmed" ? (
              <>
                <Progress value={100} max={100} label="Progression simulée du transfert" />
                <Alert tone="warning">
                  Simulation terminée à 100 % — <strong>aucun accusé serveur n'a été reçu : le résultat reste inconnu.</strong>{" "}
                  Aucun fichier n'a été transféré.
                </Alert>
                <p className={hintClass}>
                  Réponse incertaine : dans le produit, on vérifie la liste avant de réessayer — jamais de seconde tentative
                  à l'aveugle.
                </p>
              </>
            ) : null}

            {status === "refused" ? <Alert tone="danger">{selected.refusedReason}</Alert> : null}
          </div>
        </section>
      ) : null}

      <section className={surfaceClass} aria-label="États du transfert">
        <div className={`${panelClass} grid gap-2`}>
          <h2 className="m-0 text-[0.95rem] font-semibold text-fg">États attendus</h2>
          <ul className="m-0 grid list-disc gap-1 pl-5 text-[0.84rem] text-fg-secondary">
            <li>Préparation puis envoi : progression affichée, actions concurrentes désactivées.</li>
            <li>Refus : taille ou quota — motif dit à l'opérateur, la session continue, le refus est audité.</li>
            <li>Résultat inconnu : pas d'accusé serveur — jamais présenté comme un succès.</li>
            <li>Succès : uniquement après confirmation du backend (hors maquette).</li>
          </ul>
        </div>
      </section>
    </AppPage>
  );
}
