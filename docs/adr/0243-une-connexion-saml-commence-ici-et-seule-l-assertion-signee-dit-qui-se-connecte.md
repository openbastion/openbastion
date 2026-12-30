# ADR-0243 — Une connexion SAML commence chez OpenBastion, et seule l'assertion signée dit qui se connecte

**Statut** `Accepté` · proposé et accepté le 30 décembre 2026 par le propriétaire du projet (« Accepter les deux ADR »), avec les trois propositions de fin de document, dont les dépendances `goxmldsig` et `etree`

**Contexte** — La feuille de route (§6) prévoit un connecteur SAML en v0.0.1. Une entreprise dont le fournisseur d'identité ne parle que SAML 2.0 (ADFS ancien, fédération d'université ou d'administration) ne peut pas s'en servir : OpenBastion connaît les comptes locaux, LDAP et OIDC (ADR-0035, ADR-0061, ADR-0076). Un fournisseur qui parle les deux devrait rester en OIDC, plus simple à vérifier.

SAML est aussi une source connue de contournements de connexion. En Go, dans les bibliothèques mêmes :

- CVE-2020-27846 : un document non signé passait pour signé, parce que la vérification et la lecture n'interprétaient pas le XML de la même façon ;
- CVE-2022-41912 : une réponse à plusieurs assertions, dont une seule était signée ;
- CVE-2026-33487 : le contenu d'un élément signé remplacé par un autre (`goxmldsig` avant 1.6.0).

**Relevé en lisant le code** (30 décembre 2026, non essayé) : le retour d'une connexion OIDC n'est pas lié au navigateur qui l'a commencée. `POST /auth/oidc/callback` prend `code` et `state`, et rien que seul ce navigateur connaisse. Quelqu'un pourrait donc faire ouvrir à une victime un lien qui la connecte au compte de l'attaquant, où ses gestes seraient visibles. SAML aurait le même défaut ; la règle 6 le ferme pour les deux.

Invariants touchés : l'identité qui décide est celle que le service vérifie ; un compte est lié à son fournisseur (ADR-0076) ; défaut strict ; pas de jeton sans audit (ADR-0064).

**Décision**

*Le fournisseur*

1. **Une liste `saml` de plus dans `IDENTITY_PROVIDERS_FILE`**, avec les règles d'ADR-0076 : identifiant unique, libellé, table des rôles propre, 16 fournisseurs au plus tous types confondus. Rien n'est activé par défaut. Pas de variables d'environnement propres à SAML.
2. **Le certificat du fournisseur est épinglé** : un fichier local, avec un second pour préparer un renouvellement. Aucune métadonnée n'est téléchargée. Un certificat porté par la réponse est ignoré. Un certificat expiré est signalé au journal avant sa date, et refusé après.
3. **L'identifiant stable est déclaré** : un `NameID` persistant, ou un attribut nommé (l'`objectidentifier` d'Entra ID). Un `NameID` transitoire ou une adresse e-mail est refusé : l'un change à chaque fois, l'autre peut être réattribuée. Le compte s'appelle `saml:<fournisseur>:<identifiant>`. L'`entityID` d'un fournisseur est retenu comme l'émetteur OIDC (ADR-0078).

*La connexion*

4. **Elle commence toujours ici.** Une réponse qui ne répond pas à une demande en cours est refusée ; la connexion lancée depuis le portail du fournisseur n'est donc pas possible. Une demande sert une fois et vit 10 minutes.
5. **La demande part par redirection, la réponse revient par `POST /auth/saml/{fournisseur}/acs`** : une route publique de la Gateway, dans le budget de connexion par adresse, 256 Kio au plus. La Gateway ne lit pas la réponse ; elle la remet à l'Authentication Service.
6. **Le retour est lié au navigateur.** La page de connexion tire un secret, le garde dans l'onglet et n'envoie que son empreinte au départ. Après vérification, l'ACS renvoie le navigateur vers l'application avec un code à usage unique, valable une minute ; ce code ne donne un jeton qu'avec le secret. Un jeton n'est jamais dans une adresse. **Le même lien est ajouté à OIDC**, dans son propre incrément.

*La vérification*, dans l'Authentication Service ; tout écart est un refus, la même réponse pour tous :

7. **On ne lit que ce qui a été vérifié.** La signature est contrôlée sur l'assertion, et l'identité est lue dans l'élément que la vérification rend, jamais dans le document reçu. Une réponse signée dont l'assertion ne l'est pas est refusée.
8. **Forme** : une seule assertion ; pas de DTD ni d'entité ; pas d'identifiant XML en double ; signature RSA d'au moins 2048 bits ou ECDSA, avec SHA-256 ou mieux ; SHA-1 refusé.
9. **Contenu** : `Issuer`, `Audience`, `Recipient`, `Destination` et `InResponseTo` exacts ; dates valables à 60 s près ; statut de succès.
10. **Les groupes** viennent d'un attribut déclaré et passent par la table des rôles. Aucun rôle : `403`, aucun compte créé. Une liste de groupes remplacée par un lien (trop de groupes, chez Entra ID) est refusée, comme en ADR-0079.
11. **Le second facteur, la désactivation, l'audit et les budgets** sont ceux d'une connexion OIDC. L'audit reçoit une raison tirée d'une liste fixe, jamais un extrait de la réponse.

*La dépendance*

12. **`github.com/russellhaering/goxmldsig` (Apache-2.0, 1.6.2 ou plus) et `github.com/beevik/etree`**, dans le seul module `authentication`. La bibliothèque standard n'a ni canonicalisation XML ni signature XML, et les écrire soi-même serait le pire choix. Les règles 7 à 9 restent notre code, court et testé.

**Mise en œuvre**

- **(a)** le lien au navigateur, pour OIDC ;
- **(b)** la vérification, les routes, la configuration ;
- **(c)** le bouton dans l'Admin UI et le User Portal, et le guide (Entra ID, ADFS, Keycloak).

**Vérifications exigées**

- Un vrai fournisseur en test, Keycloak épinglé par empreinte, sur de vrais processus et PostgreSQL.
- Attaques, chacune avec sa contre-épreuve : assertion non signée, seconde assertion ajoutée, contenu signé déplacé (les huit formes connues d'enveloppement de signature), commentaire dans le `NameID`, DTD, certificat glissé dans la réponse, SHA-1, réponse d'un autre fournisseur, pour un autre destinataire, rejouée, expirée, sans demande, achevée dans un autre navigateur.
- Un test de robustesse (*fuzzing*) de l'analyse de la réponse, en CI.

**Conséquences**

- (+) Attendu, rien n'est mesuré : une entreprise en SAML seul peut se connecter, avec les mêmes garanties qu'en OIDC.
- (−) **Une surface publique qui analyse du XML hostile**, avec deux dépendances à surveiller. Éteinte, la route répond `404`.
- (−) Un renouvellement de certificat chez le fournisseur demande un geste ici.
- (−) Pas de connexion depuis le portail du fournisseur (« My Apps ») : un lien vers la page de connexion d'OpenBastion la remplace.
- (−) Ni demande signée, ni assertion chiffrée, ni déconnexion commune. Un fournisseur qui les exige est refusé ; le guide le dit.
- (−) Un départ ne prend effet qu'à la connexion suivante, comme en OIDC. C'est l'objet d'[ADR-0244](0244-un-fournisseur-pousse-les-departs-par-scim-et-ne-donne-jamais-un-acces.md).

**Alternatives envisagées**

- **`crewjam/saml`** (BSD-2) : un connecteur complet, qui repose lui aussi sur `goxmldsig`. Écarté : il apporte un fournisseur d'identité, un intergiciel HTTP et des liaisons dont on n'a pas besoin, et ses refus ne suivent pas notre audit. C'est la solution de repli si nos règles 7 à 9 s'avèrent trop lourdes.
- **Un courtier (Keycloak, Dex) devant OpenBastion** : possible dès aujourd'hui côté client, OpenBastion n'y voyant qu'un fournisseur OIDC. Écarté comme seule réponse : un composant de plus à opérer (ADR-0076).
- **Accepter la connexion lancée par le fournisseur** : sans demande, rien ne distingue une réponse volée d'une vraie.
- **Lire les métadonnées par leur adresse** : le certificat de confiance dépendrait d'une requête au démarrage.

**Décidé par le propriétaire le 30 décembre 2026**

| Question | Réponse |
|---|---|
| Les deux dépendances de la règle 12 ? | oui |
| Refuser la connexion lancée depuis le portail du fournisseur ? | oui |
| Lier aussi le retour OIDC au navigateur, en premier incrément ? | oui |

**Livré (b), le 30 décembre 2026.** Choix pris en l'écrivant, tous renversables :

- L'adresse `acs_url` doit finir par `/auth/saml/<id>/acs` : une erreur de recopie arrête le démarrage au lieu d'échouer à la première connexion.
- Un certificat déjà expiré n'arrête pas le démarrage, ce qui fermerait la porte à tous les autres comptes ; ses connexions sont refusées et le journal le dit.
- Une assertion chiffrée est refusée, une demande n'est pas signée, et `RelayState` est ignoré.
- Un attribut écrit plusieurs fois apporte toutes ses valeurs (Keycloak écrit `Role` une fois par rôle) ; l'identifiant, lui, doit être unique.
- Les signatures ECDSA au format de la norme (r et s côte à côte) sont converties : la bibliothèque ne sait lire que le format de Go.
- L'orientation par domaine (ADR-0180) ne couvre pas SAML.

**Livré (c), le 30 décembre 2026.** Les boutons des deux applications, leurs pages de retour, et le guide. L'ADR est complet. Choix renversables :

- Les boutons SAML suivent les boutons OIDC, sans dire le protocole : le libellé du fournisseur suffit à la personne.
- La page de retour ne montre que trois refus (sans rôle, indisponible, refusé), d'une liste fixe ; une adresse forgée ne peut pas y écrire un texte.
- Entra ID et AD FS sont documentés sans avoir été essayés ; le guide le dit.
