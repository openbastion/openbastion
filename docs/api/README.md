# API

L'API REST publique est servie par la Gateway sous `/api/v1`. Sa spécification est [`rest/openapi.yaml`](rest/openapi.yaml) (OpenAPI 3.1) ; ses conventions (version, authentification, pagination, erreurs, limitation de débit) sont dans [`conventions.md`](conventions.md). Les contrats entre services sont dans [`grpc/README.md`](grpc/README.md) et `proto/`. Les contrats HTTP internes sous mTLS (non exposés par la Gateway) sont documentés dans [`internal/audit-service.md`](internal/audit-service.md) et [`rest/session-shadow-internal.md`](rest/session-shadow-internal.md).

> **Source de vérité :** le tableau ci-dessous est un résumé fonctionnel non exhaustif. La spécification [`rest/openapi.yaml`](rest/openapi.yaml) reste la référence pour la liste complète des routes publiques, leurs schémas, permissions et codes d'erreur.

## Table récapitulative des endpoints

| Endpoint | Méthode | Domaine | Description |
|---|---|---|---|
| `/auth/login` | POST | auth | Authentification locale (mot de passe) |
| `/auth/oidc/start` | POST | auth | Commence une connexion fédérée OIDC : URL du fournisseur (ADR-0035) ; `loginHint` (ADR-0180) et `browserChallenge` (ADR-0243) facultatifs |
| `/auth/discover` | POST | auth | Oriente un identifiant vers le fournisseur OIDC de son domaine, ou vers le mot de passe ; ne cherche aucun compte (ADR-0180) |
| `/auth/oidc/callback` | POST | auth | Termine une connexion fédérée OIDC : `code` et `state` → jeton (ADR-0035) ; `browserSecret` si le départ portait `browserChallenge` |
| `/auth/saml` | GET | auth | Les fournisseurs SAML déclarés (ADR-0243) |
| `/auth/saml/start` | POST | auth | Commence une connexion SAML ; `browserChallenge` obligatoire (ADR-0243) |
| `/auth/saml/{provider}/acs` | POST | auth | Reçoit la réponse du fournisseur, postée par le navigateur ; renvoie vers la page de l'application (ADR-0243) |
| `/auth/saml/finish` | POST | auth | Échange le code de la page de retour contre un jeton, une fois, dans l'onglet de départ (ADR-0243) |
| `/directory/scim` | GET | auth | Pour chaque fournisseur qui déclare SCIM : dernière requête, personnes, groupes, fin du secret, départs en attente ; aucune personne nommée (ADR-0244) |
| `/scim/v2/Users` | GET, POST | auth | Pour un fournisseur d'identité, avec son secret : cherche ou annonce une personne (ADR-0244) |
| `/scim/v2/Users/{id}` | GET, PUT, PATCH, DELETE | auth | Lit, change ou supprime une personne annoncée ; inactive ou supprimée, elle perd tout accès (ADR-0244) |
| `/scim/v2/Groups` | GET, POST | auth | Cherche ou annonce un groupe, qui ne donne aucun rôle (ADR-0244) |
| `/scim/v2/Groups/{id}` | GET, PUT, PATCH, DELETE | auth | Lit, change ou supprime un groupe annoncé ; qui le quitte perd les rôles que lui seul valait (ADR-0244) |
| `/scim/v2/ServiceProviderConfig`, `/scim/v2/ResourceTypes`, `/scim/v2/Schemas` | GET | auth | Ce que ce SCIM sait faire (ADR-0244) |
| `/auth/ldap` | GET | auth | Dit si la connexion par annuaire est activée (ADR-0061) |
| `/auth/ldap/login` | POST | auth | Connexion avec le mot de passe de l'annuaire LDAP ou Active Directory → jeton (ADR-0061) |
| `/auth/mfa/verify` | POST | auth | Second facteur : le défi d'un `401 {mfa: required}` et le code TOTP → jeton (ADR-0062) |
| `/auth/mfa/enroll`, `/auth/mfa/enroll/confirm` | POST | auth | Enrôlement : le code d'un administrateur → le secret TOTP ou les options d'une clé ; un premier code → jeton (ADR-0062, ADR-0065) |
| `/auth/mfa/webauthn/verify`, `/auth/mfa/webauthn/enroll/confirm` | POST | auth | Clé de sécurité (WebAuthn) : la signature du navigateur → jeton ; la clé créée → enregistrée, jeton (ADR-0065) |
| `/auth/mfa/webauthn/keys/add` | POST | auth | Clé de secours : la signature de la clé actuelle et un code d'administrateur → les options de la nouvelle clé (ADR-0066) |
| `/auth/mfa/recovery/verify` | POST | auth | Code de récupération : le défi d'un `401 {mfa: required}` qui annonce `recovery` et un code → jeton, une fois par code (ADR-0177) |
| `/auth/me/recovery-codes/start`, `/auth/me/recovery-codes` | POST | auth | Le titulaire prouve son second facteur, puis reçoit dix codes de récupération, affichés une fois (ADR-0177) |
| `/auth/token/refresh` | POST | auth | Renouvellement de jeton |
| `/auth/me` | GET | auth | Profil courant |
| `/auth/me/capabilities` | GET | auth | Capacités de l'Admin UI pour l'appelant : une valeur par fonction, d'après ses politiques ; image, jamais autorisation (ADR-0131) |
| `/sessions` | GET / POST | sessions | Lister les demandes break-glass en attente que l'on peut décider (`status=pending_approval` seul, ADR-0012) / demander une session |
| `/sessions/{id}` | GET / DELETE | sessions | Détail (demandeur, décideur, ou politique `session-read:account:{id}`) / terminaison |
| `/sessions/terminate` | POST | sessions | Terminer 1 à 50 sessions avec un motif, un résultat par session (ADR-0224) |
| `/sessions/on-behalf` | POST | sessions | Ouvrir une session pour une autre personne, qui seule s'y connecte (ADR-0207) |
| `/sessions/{id}/connect` | POST | sessions | Ticket de connexion vers le SSH Proxy (réservé au demandeur) |
| `/sessions/{id}/approve` | POST | sessions | Approuver une demande break-glass (autre personne, politique `breakglass-approve:*`) |
| `/sessions/{id}/reject` | POST | sessions | Rejeter une demande break-glass |
| `/sessions/{id}/recording` | GET | sessions | Enregistrement texte de la session |
| `/sessions/{id}/shadow-step-up`, `/shadow-requests` | POST / GET | sessions | Step-up MFA, demande d’observation et lecture de son statut (ADR-0205, RDP/VNC) |
| `/sessions/{id}/shadow-requests/{requestId}/decision`, `/end` | POST | sessions | Consentement du demandeur, fin ou révocation de l’observation (ADR-0205) |
| `/sessions/{id}/shadow-attach-ticket`, `/shadow` | POST / GET | sessions | Ticket one-shot et relais WebSocket Shadow read-only (ADR-0205) |
| `/vault/accounts` | GET / POST | vault | Lister / onboarder un compte privilégié |
| `/vault/accounts/{id}` | GET / DELETE | vault | Détail / suppression |
| `/vault/accounts/{id}/host-key` | PUT | vault | Épingler la clé d'hôte de la cible (ADR-0039) |
| `/vault/accounts/{id}/shadow-policy` | GET / PUT | vault | Activer Shadow et définir le consentement et la durée par défaut (ADR-0205), et la durée maximale d'une prise en main (ADR-0206) |
| `/vault/accounts/{id}/screen-profile` | PUT | vault | Profil d'écran d'un compte RDP : canaux (`graphics`, `bitmap`) et profondeurs (16, 32) permis, et leurs défauts ; l'opérateur choisit dans ces limites (ADR-0132) |
| `/vault/accounts/{id}/kerberos` | PUT | vault | Royaume et KDC (1 à 4) d'un compte RDP : ses sessions s'authentifient par Kerberos seul, sans repli vers NTLM ; le ticket nomme `TERMSRV/<nom épinglé>` ; `null` revient à NTLMv2 (ADR-0100) |
| `/vault/accounts/{id}/rotate` | POST | vault | Rotation manuelle |
| `/sites` | GET / POST | sites | Sites isolés, leurs agents et leur état ; en déclarer un (ADR-0250) |
| `/sites/{site}/agents` | POST | sites | Déclarer un agent ; rend son jeton d'enrôlement, une fois |
| `/sites/{site}/agents/{agent}/enrollment` et `/revocation` | POST | sites | Nouveau jeton ; révocation, qui coupe ses sessions |
| `/hosts` | GET / POST | hosts | Hôtes surveillés par un Security Agent et leur état ; en déclarer un, avec le jeton de son agent (ADR-0251) |
| `/hosts/{host}/enrollment` et `/revocation` | POST | hosts | Nouveau jeton ; révocation, qui n'efface rien |
| `/host-events` | GET | hosts | Connexions SSH, `sudo` et pertes vues par les agents, sous `host:telemetry:read` ; chaque lecture est auditée |
| `/policies` | GET / POST | policies | Politiques RBAC |
| `/audit/events` | GET | audit | Page du journal d'audit vérifié, sous `audit:journal:read` (ADR-0212) |
| `/audit/events/{id}` | GET | audit | Détail d'un événement, avec signature (ADR-0212), et motif d'une terminaison groupée (ADR-0224), identités d'une session ouverte pour un tiers (ADR-0207) |

## Extensions prévues (hors MVP, non rupturantes)

- `/sessions/{id}/approve` et `/reject` existent déjà pour le break-glass (ADR-0011, dans le Session Broker). v0.0.1 les généralisera (Workflow/Approval Engine : quorum, N+1, ticket ITSM, fenêtre horaire) et ajoutera `/mfa/*` (MFA Service natif), et des variantes de `protocol` (`rdp`, `vnc`, `database`, `kubernetes`) sur `SessionRequest`.
- v0.0.2 étendra l'énumération `protocol` aux familles restantes (`docker`, `hypervisor`, `winrm`, `telnet`, `http`) et ajoutera `/risk/scores`.
- Toute extension se fait par ajout de champs optionnels et de nouveaux endpoints — jamais par modification d'un champ existant sur `/api/v1`, conformément à la convention de versionning (`docs/api/conventions.md`).
