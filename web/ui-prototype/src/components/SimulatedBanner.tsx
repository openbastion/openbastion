// Présent sur chaque écran, hors de l'écran lui-même : une action simulée n'est jamais présentée comme réelle.
export function SimulatedBanner() {
  return (
    <div className="ribbon" role="status" data-slot="simulated-banner">
      <span className="ribbon__dot" aria-hidden="true" />
      <div>
        <strong>Données simulées.</strong> Maquette interactive : aucune requête réseau, aucun jeton, aucune action réelle.
        Les noms, identifiants, heures et mesures affichés sont fictifs.
      </div>
    </div>
  );
}
