// Présent sur chaque écran, hors de l'écran lui-même : une action simulée n'est jamais présentée comme réelle.
export function SimulatedBanner() {
  return (
    <div className="ribbon" role="status" data-slot="simulated-banner">
      <span className="ribbon__dot" aria-hidden="true" />
      <div>
        <strong>Données simulées.</strong> Maquette interactive : hors de l'onglet « API réelle » du tiroir
        d'inspection (lecture de l'API publique sur votre demande, jeton en mémoire), aucune requête réseau n'est
        émise et aucune action n'est réelle. Les noms, identifiants, heures et mesures affichés sont fictifs.
      </div>
    </div>
  );
}
