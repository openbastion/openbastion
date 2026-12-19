# 08 — Authentification : assistant WebAuthn en quatre étapes

**Statut** [Livré] · **Composant** `@openbastion/auth-ui`, pour le portail et l'Admin UI · **Décision** [ADR-0200](../../../adr/0200-l-enrolement-webauthn-se-fait-en-quatre-etapes.md)

![Quatre étapes de l'assistant avec leurs échecs, et la liste des clés](../images/08-authentification-webauthn.svg)

## Étapes

| Étape | Contenu | États et erreurs |
| --- | --- | --- |
| 1. Préparer | Explication, prise en charge du navigateur, code d'enrôlement | Navigateur ou origine non pris en charge, code refusé, trop d'essais |
| 2. Enregistrer | `navigator.credentials.create` avec les options **du serveur** | Attente du geste, annulation, délai, clé déjà enregistrée |
| 3. Nommer | Nom **facultatif**, envoyé avec l'enregistrement (ADR-0175) | Nom hors bornes : `400`. Défi expiré (5 min à la connexion, saisie du nom comprise) : recommencer, rien n'est créé |
| 4. Confirmer | Clé listée, proposition d'une clé de secours | Échec serveur : rien n'est annoncé comme enregistré |

## Gestion des clés

| Action | Statut |
| --- | --- |
| Lister et renommer | [Livré] |
| Ajouter une clé de secours (clé actuelle **et** code d'administrateur) | [Livré] |
| Révoquer sa propre clé | Réservée à l'administrateur (décision en vigueur) |
| Tester une clé, portée par clé, AAGUID | [Cible] |
| Choisir `attestation`, `userVerification`, `residentKey` ; défi affiché ; simulateur | [Écarté] |

## Comportements et interactions

- Les codes de récupération, quand ils sont activés, viennent du serveur et ne sont montrés qu'une fois.
- La MFA est vérifiée à la connexion. L'interface ne présente pas une clé comme protégeant chaque action.
- Le paquet partagé n'a ni client HTTP ni stockage : l'application les fournit (ADR-0165).

## Données et contrats

`/auth/mfa/webauthn/enroll/confirm` et l'ajout de clé acceptent `deviceName` ; `GET /auth/me/devices`, `PATCH /auth/me/devices/{id}`.

## Navigation et textes

Pas de route nouvelle : l'assistant s'insère dans la connexion, au second facteur (enrôlement et clé de secours). `/profile` liste et renomme les clés ; il n'enrôle ni ne révoque.
