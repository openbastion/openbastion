# Sécurité de l'authentification

- **Émission de jetons** : Keycloak comme IdP de plateforme (ADR-0007), JWT à courte durée pour toute session opérateur.
- **Fédération externe** : LDAP, AD, Entra ID, OIDC, SAML délèguent l'authentification sans dupliquer de logique cryptographique par connecteur (ADR-0007).
- **MFA natif** (ADR-0062/0065) : TOTP et WebAuthn/FIDO2 pour les comptes locaux et LDAP ; les rôles stricts n'acceptent que WebAuthn. Les comptes OIDC conservent le MFA de leur fournisseur (ADR-0035).
- **Appareils de confiance** (ADR-0178) : dispense MFA facultative, désactivée par défaut, durée fixe de 1 à 30 jours, jamais pour un rôle strict ou OIDC ; cookie HttpOnly/SameSite Strict, révocable depuis le User Portal. Voir [le guide du second facteur](../administration/second-factor.md).
- **Protection anti brute-force** : verrouillage d'identifiant côté Authentication Service, partagé entre réplicas et actif par défaut (ADR-0181) ; le proxy edge ne constitue jamais l'unique défense.

Les rôles, facteurs, codes de récupération, passkeys et appareils de confiance sont détaillés dans le [guide d'administration du second facteur](../administration/second-factor.md). Les comptes OIDC restent soumis au fournisseur d'identité ; OpenBastion ne contourne jamais son MFA.
