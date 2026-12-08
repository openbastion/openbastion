# User Portal — vérification d'accessibilité

L'ADR-0075 § 8 fixe WCAG 2.2 AA comme objectif de conception. Cette page décrit les contrôles automatisés ajoutés au portail ; elle ne constitue pas une déclaration de conformité.

## Contrôles automatisés

`web/user-portal/src/app/accessibility.test.tsx` exécute axe-core sur :

- la page de connexion en français ;
- la coque authentifiée et chacune des routes livrées (`/`, `/resources`, `/requests`, `/sessions`, `/approvals`, `/activity`, `/profile`) en français et en anglais ;
- les états d'indisponibilité des lectures API pour les routes dont les données ne sont pas nécessaires à cet audit de structure.

Le test vérifie également le lien d'évitement vers `#main-content` et la cible réelle de `aria-controls` du bouton de repli de navigation. Les tests fonctionnels propres à chaque page restent responsables des états de données, des formulaires et des mutations.

L'environnement jsdom ne calcule pas le contraste des couleurs. La règle axe `color-contrast` est donc désactivée dans ces tests, et non considérée comme réussie. `make ui-tokens-test` vérifie séparément les paires de tokens documentées pour les thèmes clair et sombre ; ce contrôle ne couvre pas toutes les combinaisons effectivement rendues par les pages.

## Vérification manuelle encore requise

Avant toute revendication de conformité WCAG 2.2 AA, vérifier dans un navigateur réel, dans les deux langues et les deux thèmes :

- parcours complet au clavier seul, ordre de tabulation, focus visible, activation et retour des dialogues ;
- lecteur d'écran (au minimum NVDA avec Firefox ou Chrome, et VoiceOver avec Safari) : titres, régions, annonces d'erreur, changements d'état et formulaires ;
- affichage à 320 px, zoom 200 % et 400 %, sans perte d'action ni défilement horizontal de la page entière ;
- préférence de réduction des animations et mode contraste forcé ;
- écran distant : alternative textuelle, commandes clavier et annonces de connexion/déconnexion, sans prétendre que le canevas transmet l'image à un lecteur d'écran.

Les résultats doivent être consignés par écran, langue, thème, navigateur et technologie d'assistance. Toute anomalie doit être corrigée et couverte par un test de non-régression lorsqu'elle est automatisable.


Le test d'intégration `TestUserPortal_BilingualAndAddressableRoutesInARealBrowser` injecte également axe-core dans Chromium via le Chrome DevTools Protocol et exécute les règles WCAG 2.2 AA, y compris le contraste calculé sur le rendu réel, sur la connexion et les routes en français et en anglais. Il s'exécute dans l'étape navigateur dédiée de la CI après `npm ci` et le build du portail. Il complète les tests jsdom ; il ne remplace pas les essais clavier, lecteur d'écran, zoom et contraste forcé ci-dessus.

Le même parcours Chromium vérifie aussi des interactions rendues : Tab atteint le lien d'évitement, Entrée déplace le focus vers le repère principal, les fenêtres de 640 px et 320 px ne provoquent pas de débordement horizontal au niveau de la page, `prefers-reduced-motion: reduce` supprime les transitions de la coque et `forced-colors: active` conserve un indicateur de focus visible. Les fenêtres de 640 px et 320 px sont des approximations de viewport pour examiner les effets d'un zoom de 200 % et 400 % ; elles ne remplacent pas une vérification réelle du zoom navigateur à 200 % et 400 %, ni l'essai sur un appareil physique.
