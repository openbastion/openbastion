import { Alert } from "@openbastion/ui";

// Present on every screen, outside the screen itself: a simulated action is never presented as real.
export function SimulatedBanner() {
  return (
    <Alert tone="warning" role="status" className="mb-4" data-slot="simulated-banner">
      <div>
        <strong>Données simulées.</strong> Maquette interactive : aucune requête réseau, aucun jeton, aucune action réelle.
        Les noms, identifiants, heures et mesures affichés sont fictifs.
      </div>
    </Alert>
  );
}
