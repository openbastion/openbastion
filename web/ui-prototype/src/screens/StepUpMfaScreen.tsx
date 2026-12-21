import { Alert, AppPage, hintClass, panelClass, surfaceClass } from "@openbastion/ui";
import { StepUpChallenge } from "../components/StepUpChallenge";

export function StepUpMfaScreen() {
  return (
    <AppPage
      title="Demande de step-up MFA"
      subtitle="Second facteur exigé pour une action sensible : compte à rebours, essais bornés, refus et expiration — simulation."
      hints={[
        "La MFA est vérifiée à la connexion et pour certaines actions ; l'interface ne présente pas une clé comme protégeant chaque action en continu.",
        "Un défi expiré ou refusé n'accorde rien : l'action ne reprend qu'avec un nouveau défi.",
      ]}
    >
      <div className="grid gap-4 lg:grid-cols-[minmax(0,1.2fr)_minmax(0,1fr)]">
        <section className={surfaceClass} aria-label="Défi de second facteur">
          <div className={`${panelClass} grid gap-3`}>
            <h2 className="m-0 text-[0.95rem] font-semibold text-fg">Défi en cours (simulé)</h2>
            <StepUpChallenge
              context="Action sensible : observer la session de camille.durand sur acc_prod_pg_01 (motif et ticket validés)."
            />
          </div>
        </section>

        <section className={surfaceClass} aria-label="Quand un step-up est demandé">
          <div className={`${panelClass} grid gap-3`}>
            <h2 className="m-0 text-[0.95rem] font-semibold text-fg">Quand un step-up est demandé</h2>
            <ul className="m-0 grid list-disc gap-1 pl-5 text-[0.84rem] text-fg-secondary">
              <li>Demande d'observation d'une session (ADR-0205), avant l'envoi.</li>
              <li>Saisie d'un secret dans une session : un facteur est demandé à chaque envoi.</li>
              <li>Changement sensible de politique, selon la capacité exigée par le serveur.</li>
            </ul>
            <Alert tone="info">
              Branches de la maquette : code <strong>123456</strong> → succès ; un autre code consomme un essai (refus après
              3 essais) ; « Simuler l'expiration » → défi expiré. Aucun facteur réel n'est vérifié.
            </Alert>
            <p className={hintClass}>
              Dans le produit, le défi vient du serveur (TOTP ou WebAuthn), sa durée est bornée et son résultat est inscrit à
              l'audit. Rien n'est accordé sans vérification serveur.
            </p>
          </div>
        </section>
      </div>
    </AppPage>
  );
}
