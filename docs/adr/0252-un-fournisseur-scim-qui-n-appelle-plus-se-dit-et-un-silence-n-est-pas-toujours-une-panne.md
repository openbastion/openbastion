# ADR-0252 — Un fournisseur SCIM qui n'appelle plus se dit, et un silence n'est pas toujours une panne

**Statut** `Accepté` · proposé et accepté le 1ᵉʳ janvier 2027 par le propriétaire du projet (« Accepter et commencer »), avec les deux propositions de la fin

**Contexte** — ADR-0244 laisse un fournisseur d'identité annoncer les départs par SCIM. S'il cesse d'appeler, plus aucun départ n'arrive, et personne n'est prévenu : ADR-0244 (c) l'écrit, « cela se voit à l'écran seulement ». Lu dans le code, même l'écran le dit mal : un fournisseur qui a appelé une fois affiche `REÇOIT` pour toujours (`scimState`, `web/admin-ui/src/pages/settings/scimStatus.ts`).

*Ce que coûte un départ manqué.* Le fournisseur refuse déjà la connexion suivante de la personne. Restent son jeton, une heure, et les sessions ouvertes avec lui, huit heures au plus (`MaxSessionMinutes`). Une personne partie garde donc un accès neuf heures au plus, pas indéfiniment. Un groupe quitté suit la même règle : la connexion suivante lit les groupes signés.

*Pourquoi une simple minuterie ne suffit pas.* Le silence ne veut pas dire la même chose partout :

| Fournisseur | Quand il appelle | Source |
|---|---|---|
| Okta | quand une personne ou un groupe change, pas à intervalles | [documentation d'Okta](https://developer.okta.com/docs/concepts/scim/) |
| Entra ID | par cycles d'environ 40 minutes ; en quarantaine, jusqu'à un par jour | [fonctionnement](https://learn.microsoft.com/en-us/entra/identity/app-provisioning/how-provisioning-works), [quarantaine](https://learn.microsoft.com/en-us/entra/identity/app-provisioning/application-provisioning-quarantine-status) |

Les pages de Microsoft ont été lues le 1ᵉʳ janvier 2027 ; celles d'Okta ne sont connues que par des extraits de recherche. Microsoft dit qu'Entra ID demande une personne et un groupe au hasard « pour s'assurer que l'adresse et le secret sont valables » ([guide SCIM](https://learn.microsoft.com/en-us/entra/identity/app-provisioning/use-scim-to-provision-users-and-groups)), mais **pas qu'il le fait à chaque cycle, même sans changement**. Une petite entreprise sous Okta peut donc se taire des semaines sans aucune panne.

Invariants touchés : ADR-0017 (réduire un accès n'attend pas l'audit), ADR-0027 et ADR-0045 (alertes et leur seul émetteur), ADR-0229 (coupures), ADR-0244.

**Décision**

*Trois causes, de la certitude au soupçon*

1. **Une alerte, `auth.scim_provider_silent`**, avec sa cause dans `reason` :

| `reason` | Ce qui est constaté | Certitude | Délai |
|---|---|---|---|
| `no_secret` | le fournisseur a eu un secret, et aucun n'est plus en vigueur | certaine : tout appel est refusé | 1 heure |
| `secret_refused` | un secret d'ici, expiré ou révoqué, sert encore, et aucun secret valable n'a servi dans l'heure qui précède | certaine : quelqu'un appelle et se fait refuser | au premier refus |
| `no_request` | aucune requête au secret valable depuis le seuil | un soupçon, et l'alerte le dit | le seuil |

2. **Le seuil se règle par fournisseur** : `scim.silence_alert_hours` dans le fichier des fournisseurs, **168 (7 jours) par défaut**, de 2 à 2 160 (90 jours). `0` éteint `no_request` seulement. Une autre valeur arrête le service au démarrage.
3. **Le compte part de la dernière requête au secret valable**, ou de la création du premier secret si aucune n'est jamais venue : un raccordement jamais terminé se voit aussi. Créer un nouveau secret ne remet pas le compte à zéro.

*Une alerte par silence*

4. **Dite une fois**, puis une seconde seulement si la cause devient plus certaine, dans l'ordre `no_request`, `secret_refused`, `no_secret`. Une requête valable clôt le silence et écrit `auth.scim_provider_heard`, poussée elle aussi, avec la durée. Elle rappelle de vérifier les départs de cette période chez le fournisseur : Entra ID réessaie au cycle suivant une opération échouée ; pour Okta, nous ne l'avons pas trouvé écrit.
5. **Un redémarrage ne remet rien à zéro.** L'état est en base. Après un démarrage, l'alerte attend une heure, pour laisser au fournisseur le temps de réessayer. Un arrêt d'OpenBastion plus long que le seuil est donc dit : là aussi, aucun départ n'est arrivé.
6. **Plusieurs instances n'en disent qu'une** : le changement d'état et l'événement dû sont dans la même transaction, comme `auth.scim_token_expiring`.

*Ce qu'un inconnu ne peut pas faire*

7. **Une requête au secret inconnu ne déclenche rien** et n'est pas comptée : sinon n'importe qui sur Internet fabriquerait des alertes. Seul un secret tiré ici, reconnu par son empreinte, compte.
8. **`secret_refused` peut aussi être un voleur** qui essaie un secret révoqué. L'alerte donne les deux lectures, et l'identifiant du secret, jamais sa valeur.

*Ce que l'alerte ne fait pas*

9. **Elle ne coupe ni ne refuse personne.** Un silence n'est pas un départ.

*Contrats*

- Événements : ressource `identity_provider`, émetteur `authentication` seul, détails `reason`, `since` (absent si le fournisseur n'a jamais appelé) et `scim_token` pour `secret_refused`.
- Migration additive de l'Authentication Service : `scim_tokens.refused_at`, écrit une fois par minute au plus, et une table `scim_silences` (`provider`, `reason`, `since`, `told_at`).
- `GET /directory/scim` : deux champs facultatifs de plus, `silentSince` et `silentReason`.
- Écran : un état `SILENCIEUX`, avec la cause et le geste à faire ; `REÇOIT` ne s'affiche plus pendant un silence dit. Un fournisseur sous le seuil garde `REÇOIT` et sa dernière date.

**Mise en œuvre** — un seul incrément : domaine et base, alerte, écran, guide.

**Vérifications exigées**

- PostgreSQL réel et deux instances : chaque cause donne une alerte, une seule ; l'Audit Service arrêté, elle arrive ensuite, une fois.
- Attaques : dix mille requêtes au secret inconnu n'écrivent rien et n'alertent pas ; le secret d'un fournisseur ne clôt pas le silence d'un autre ; un secret révoqué qui revient ne clôt rien.
- Pas de fausse alerte : remplacement normal d'un secret, y compris les dernières requêtes de l'ancien ; redémarrage ; fournisseur sans `scim`, ou déclaré sans secret.
- Chaque garde retirée fait échouer un test.

**Conséquences**

- (+) Attendu, rien n'est mesuré : les deux pannes certaines sont dites en une heure environ, ou au premier appel refusé. Aujourd'hui, aucune ne l'est.
- (−) **Une panne sans trace attend 7 jours** : pare-feu, application supprimée, approvisionnement mis en pause chez le fournisseur. Chaque départ manqué dans l'intervalle laisse jusqu'à neuf heures d'accès.
- (−) **Entra ID s'arrête de lui-même** après quatre semaines de quarantaine : réparer ici ne suffit alors plus, il faut relancer l'approvisionnement chez lui. L'alerte le rappelle.
- (−) **Fausse alerte possible** pour un fournisseur qui n'appelle qu'au changement, dans une entreprise calme : une par silence. Le remède est de relever le seuil, ou `0`.
- (−) **Un fournisseur qui appelle sans annoncer ses départs n'est pas vu** : application mal affectée, *Deactivate Users* éteint chez Okta, `externalId` faux, erreurs de notre part qu'il abandonne. Une requête prouve un appel, pas une synchronisation complète.
- (−) Une personne **suspendue** chez Okta n'est pas annoncée, [d'après Okta](https://support.okta.com/help/s/article/differentiate-scim-update-methods-for-okta-app-integration-wizard-and-okta-integration-network-applications) : aucune alerte n'y change rien.
- (−) Non éprouvé contre un vrai Entra ID ni un vrai Okta, faute de tenant.

**Alternatives envisagées**

- **Un seuil court pour tous, 2 heures par exemple** : juste pour Entra ID si ses cycles vides appellent, ce que Microsoft n'écrit pas (qui le constate chez lui peut régler ce seuil) ; une fausse alerte par jour calme pour Okta. Une alerte ignorée ne protège plus.
- **Éteindre `no_request` par défaut** : aucune fausse alerte, mais qui ne lit pas le guide ne saura rien.
- **Apprendre le rythme de chaque fournisseur** : un seuil que personne ne peut prévoir ni expliquer, et qu'un changement d'habitude fausse.
- **Interroger le fournisseur** : un client par fournisseur, et un secret qui lit son annuaire ; déjà écarté par ADR-0244.
- **Couper les comptes d'un fournisseur silencieux** : une panne réseau fermerait la porte à toute l'entreprise.
- **Redire l'alerte chaque jour** : utile pour une panne certaine, du bruit pour un soupçon ; l'écran garde l'état.

**Décidé par le propriétaire** le 1ᵉʳ janvier 2027

| Question | Décision |
|---|---|
| Alerte de silence allumée par défaut ? | oui, à 7 jours : au pire, une fausse alerte à faire taire par un réglage |
| Dire aussi le retour du fournisseur ? | oui : c'est le moment de vérifier les départs manqués |

## Additif — 1ᵉʳ janvier 2027, livré

Tout est livré en un incrément. Ce que le code précise :

- **§5** : l'heure d'attente après un démarrage ne vaut que pour `no_request`. Les deux certitudes n'ont rien à attendre : un nouvel essai du fournisseur ne les lèverait pas. Une base injoignable compte comme un démarrage.
- **§4** : un soupçon disparaît sans un mot quand le seuil est relevé ou éteint. Une alerte peut donc compter jusqu'à trois messages dans un silence, si la cause se précise deux fois.
- **§7** : un secret valable, refusé parce que son fournisseur ne déclare plus `scim`, n'est pas compté comme un secret périmé.
- **Écran** : après `no_secret`, dès qu'un nouveau secret existe, la cause montrée devient `no_request` : c'est son premier usage qu'on attend.
- **Contrat interne** : la Gateway demande `?silence=true`, pour que l'ordre de mise à jour soit libre.

Vérifié sur PostgreSQL réel, dix appels à la fois : une alerte par cause et une par retour. Le parcours sur vrais processus, mTLS compris, dit le silence puis le retour. Dix mille secrets inconnus ne disent rien. 27 gardes retirées : chacune fait échouer un test ; deux ne se voyaient pas au premier passage, et une troisième n'était pas vérifiée côté Gateway ; les tests manquants ont été ajoutés.

**Limite ajoutée** : un service qui redémarre plus d'une fois par heure ne soupçonne jamais personne.
