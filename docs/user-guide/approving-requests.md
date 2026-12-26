# Décider une demande d'accès

Vous êtes approbateur quand une politique vous en donne le droit sur un compte : en général, vous êtes le responsable du demandeur dans la hiérarchie des approbateurs (ADR-0067, ADR-0138), ou un approbateur d'urgence (ADR-0012). Vous n'avez pas besoin d'être administrateur d'OpenBastion : vous décidez dans le portail.

## Dans le portail

Ouvrez le portail (`/portal/`), rubrique **Approbations**. La page « Demandes à décider » liste les demandes que le serveur vous permet de décider maintenant, les plus proches de leur échéance d'abord.

- **Ce que vous voyez** : pour chaque demande, le compte visé, son type (« Approbation » pour une demande ordinaire, « Urgence » pour un break-glass), le demandeur, le protocole, la justification, la référence (ticket ou changement) quand le compte en exige une, l'heure limite de décision et l'identifiant de la demande.
- **Session destinée à une autre personne** : quand un administrateur a fait la demande pour quelqu'un (ADR-0207), « Session destinée à » nomme cette personne. C'est elle qui se connectera, pas le demandeur.
- **Ce que vous ne voyez pas** : vos propres demandes (personne ne décide la sienne) et les comptes que votre politique ne couvre pas. Une liste vide veut dire que rien ne vous attend, ou que vous n'avez pas ce droit ; si vous attendez une demande, vérifiez votre droit avec votre administrateur.
- **Décider** : « Approuver » ou « Rejeter » ouvre une confirmation qui nomme le compte et dit ce qui suit. Approuvée, la session devient active tout de suite pour le demandeur, pour la durée demandée. Rejetée, la demande est refusée définitivement : le demandeur devra en faire une autre.
- **Après la décision** : la demande quitte la liste. Approuver ne vous ouvre pas la session : seul le demandeur peut s'y connecter.
- **Si le portail ne sait pas** si la décision a été prise (pas de réponse, erreur inattendue), il relit la liste. Vérifiez-la avant de décider à nouveau.
- **Si l'accès du demandeur est limité** à un horaire, un réseau ou un second facteur et que la condition n'est pas remplie maintenant, l'approbation est refusée. La demande reste en attente jusqu'à son échéance.
- **Si la demande n'est plus là** (déjà décidée par quelqu'un d'autre, ou échue) : le portail le dit et relit la liste.

Chaque décision est enregistrée à votre nom dans l'audit.

## Dans l'Admin UI

Un administrateur qui est aussi approbateur trouve la même liste dans l'Admin UI, **Sessions**, onglet « En direct », file « Demandes à décider ». Le serveur applique les mêmes règles : l'application ne change pas ce que vous pouvez décider.

## Par l'API

`GET /sessions?status=pending_approval` donne la même liste ; `POST /sessions/<id>/approve` ou `/reject` décide. Voir [les workflows d'approbation](../administration/approval-workflows.md) pour les règles côté administrateur.

Questions fréquentes : [où trouver une demande d'urgence à approuver](troubleshooting.md), [trop d'actions en peu de temps](troubleshooting.md).
