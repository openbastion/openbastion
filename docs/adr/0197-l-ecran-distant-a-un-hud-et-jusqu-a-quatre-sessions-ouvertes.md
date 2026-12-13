# ADR-0197 — L'écran distant a une barre flottante, garde le clavier et accepte jusqu'à quatre sessions ouvertes

**Statut** `Accepté` · 12 décembre 2026 · accepté par le propriétaire du projet (« Go prochaine étape »). La conception a été validée sur maquettes le 11 décembre 2026 ([proposition](../ui/proposition-ui-ux/README.md)).

**Contexte** — Le portail affiche un seul écran à la fois. Dans l'Admin UI, un test des composants réels (`ScreenViewer` et `useAppShortcuts`, sous jsdom, pas dans un navigateur) montre que `Ctrl+K` et `Alt+Maj+2`, saisis dans l'écran distant, sont envoyés à la cible **et** déclenchent la palette et le changement de destination, ce qui quitterait la page. Touche ADR-0162 (paquet `screen`), ADR-0132 (profil d'écran par compte). Écran [04](../ui/proposition-ui-ux/ecrans/04-portail-ecran-rdp-vnc.md).

**Décision**

La mise en œuvre est autorisée par incréments, en commençant par la correction clavier. Les incréments d’interface et de multi-écrans restent soumis à leurs tests de non-régression et de bout en bout décrits ci-dessous.

1. Les raccourcis globaux ignorent tout événement venant de l'écran distant ou déjà traité, `Ctrl/Cmd+K` compris. Un test de non-régression couvre les deux applications. Ce point est un correctif et peut être livré seul.
2. Une barre flottante porte identité, mention « Enregistrée » (visible même repliée), affichage, saisie, « Fermer l'écran » et « Terminer la session » (confirmé). Elle se replie après 3 s si elle n'est ni épinglée, ni focalisée, ni accompagnée d'un panneau, et si l'expiration n'est pas proche.
3. Jusqu'à **4** écrans en onglets, une connexion chacun, un seul avec le clavier. Un onglet masqué reste enregistré, le dit, et n'envoie aucun redimensionnement. Les écrans vivent dans la coque, au-dessus des routes ; la déconnexion les ferme.
4. `ScreenView` expose la résolution, les images et les octets **reçus par le navigateur**.
5. Les onglets ne sont livrés qu'après un test de bout en bout avec deux écrans sur une Gateway réelle.
6. Refusé : mesure estimée ou fixe, interrupteur pour une redirection qui n'existe pas.

**Conséquences**

- (+) Rien n'est mesuré après changement : non mis en œuvre. Le défaut du point 1 est observé (jsdom).
- (−) Le plafond de 4 est un choix de prudence, pas une mesure de mémoire. Ce plafond n'est tenu que par le navigateur : aucune limite de ce type n'a été trouvée côté serveur. Le navigateur garde pour lui certains raccourcis (Alt+Tab, touche Windows). Les compteurs ne disent rien de la latence (ADR-0208).

**Alternatives envisagées**

- **Un onglet de navigateur par session** : le jeton reste en mémoire, chaque onglet redemande la connexion.
- **Aucun plafond** : consommation mémoire non bornée dans le navigateur.
- **Barre toujours visible** : masque le haut du bureau distant.

## 2026-12-13 — incrément 4 : mesures observées par le navigateur

`ScreenView` expose dans le HUD la résolution du dernier message image accepté, le nombre de messages image reçus (images clés et mises à jour partielles) et la somme de leurs tailles WebSocket. Le compteur d'octets inclut l'en-tête du protocole écran et le contenu du message tel que livré au navigateur ; il exclut HELLO, END, presse-papiers et messages d'entrée. Il ne représente ni les octets Ethernet/IP/TCP/TLS ni le trafic réseau total. Les compteurs repartent à zéro à chaque nouveau rattachement d'écran et leur publication visuelle est limitée à une fois par seconde, sauf première image ou changement de résolution.

La mention de ces mesures reste explicite : elles sont observées côté navigateur, ne sont ni estimées ni extrapolées en FPS ou en débit réseau. Les valeurs sont localisées en français et en anglais. Le HUD replié conserve son comportement antérieur et masque la ligne de mesures.

## 2026-12-13 — incrément 5 : test multi-écrans ajouté

Le test `TestScreenFlow_VNCInAHeadlessBrowser` ouvre deux sessions VNC distinctes depuis le User Portal servi par une Gateway réelle, avec les services Gateway, Broker, Vault, Authorization, Authentication, proxy écran et Video Recorder démarrés comme processus réels. Chrome ouvre les deux écrans depuis la liste des sessions. Le test vérifie deux onglets et deux canevas montés, l'exclusivité du panneau visible, le maintien des deux connexions à l'état `live` après bascule, l'acheminement d'une frappe depuis l'écran actif vers la cible, puis la réception de la terminaison des deux sessions. Les deux comptes Vault sont distincts et pointent vers la cible RFB de test ; les deux sessions passent chacune par leur propre demande de connexion et leur propre rattachement d'écran.

Ce test est la preuve attendue pour lever la condition de livraison du point 5. La décision ne sera considérée validée qu'après son succès dans le job PostgreSQL de la CI, qui construit les deux interfaces, exige Chrome et impose une cible TigerVNC réelle au lieu d'autoriser un saut silencieux.


## Précisions contractuelles — portée réelle du plafond multi-session

L'ADR fixe actuellement le plafond de quatre écrans dans le navigateur. Il ne définit ni plafond global par utilisateur, ni limite côté Session Broker ou proxy ; il ne faut donc pas présenter cette limite comme une protection serveur ou comme une limite partagée entre appareils. Un client modifié ou plusieurs navigateurs peuvent dépasser le plafond de l'interface. Si le besoin produit est un plafond global, une décision complémentaire devra définir son périmètre (utilisateur, session, navigateur ou appareil), le composant qui l'applique, le comportement en concurrence et les erreurs API. Jusqu'à cette décision, aucune limite serveur nouvelle n'est présumée.

Le focus clavier reste exclusif : un seul écran reçoit les entrées à un instant donné ; un écran masqué ne reçoit aucune entrée et n'émet aucun redimensionnement. La perte du focus est traitée avant l'envoi de toute entrée. Les tests doivent couvrir les bascules rapides, les écrans masqués et la déconnexion ; le test VNC à deux sessions décrit plus haut ne prouve pas à lui seul un plafond à quatre.
