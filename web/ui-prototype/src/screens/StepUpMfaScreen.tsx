import { Callout, Surface } from "../design/ui";
import { Key } from "../design/icons";
import { PageHeader } from "../components/PageHeader";
import { StepUpChallenge } from "../components/StepUpChallenge";

export function StepUpMfaScreen() {
  return (
    <div className="screen">
      <PageHeader
        eyebrow="Chapitre 08 · Sécurité"
        title="Demande de step-up MFA"
        subtitle="Second facteur exigé pour une action sensible : compte à rebours, essais bornés, refus et expiration — simulation."
        hints={[
          "La MFA est vérifiée à la connexion et pour certaines actions ; l'interface ne présente pas une clé comme protégeant chaque action en continu.",
          "Un défi expiré ou refusé n'accorde rien : l'action ne reprend qu'avec un nouveau défi.",
        ]}
      />

      <div className="grid-2">
        <Surface aria-label="Défi de second facteur" tint>
          <div className="surface__head">
            <h2 className="surface__title">
              <Key size={16} /> Défi en cours (simulé)
            </h2>
          </div>
          <StepUpChallenge context="Action sensible : observer la session de camille.durand sur acc_prod_pg_01 (motif et ticket validés)." />
        </Surface>

        <Surface aria-label="Quand un step-up est demandé">
          <div className="stack-sm">
            <h2 className="surface__title">Quand un step-up est demandé</h2>
            <ul className="bullet-list">
              <li>Demande d'observation d'une session (ADR-0205), avant l'envoi.</li>
              <li>Prise en main partagée ou exclusive d'une session sensible (ADR-0206), avec motif et ticket.</li>
              <li>Saisie d'un secret dans une session : un facteur est demandé à chaque envoi.</li>
              <li>Changement sensible de politique, selon la capacité exigée par le serveur.</li>
            </ul>
            <p className="hint">
              Selon la politique, le défi est vérifié par TOTP ou par une clé FIDO2/WebAuthn (step-up) ; le client ne
              fabrique ni challenge ni résultat positif.
            </p>
            <Callout tone="info">
              Branches de la maquette : code <strong>123456</strong> → succès ; un autre code consomme un essai (refus
              après 3 essais) ; « Simuler l'expiration » → défi expiré. Aucun facteur réel n'est vérifié.
            </Callout>
            <p className="hint">
              Dans le produit, le défi vient du serveur (TOTP ou WebAuthn), sa durée est bornée et son résultat est
              inscrit à l'audit. Rien n'est accordé sans vérification serveur.
            </p>
          </div>
        </Surface>
      </div>
    </div>
  );
}
