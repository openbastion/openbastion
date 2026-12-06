# ADR-0170 — Les transferts de fichiers du portail passent par SFTP à travers le proxy SSH, sans nouveau chemin de données

**Statut** `Accepté` · 6 décembre 2026, sur le go du propriétaire du projet (« Accepté », le 6 décembre 2026)

**Contexte**

- **Ce que demande UP-05** (ADR-0075 § 9) : les protocoles et les transferts, « uniquement lorsque les proxies et contrats correspondants sont disponibles ». L'écran est livré (ADR-0162). Il reste les transferts de fichiers.
- **Ce qui existe déjà, côté SSH** (ADR-0038, `Accepté` le 30 octobre 2026) : le proxy SSH accepte, sur une session, le sous-système `sftp`, `scp` (par SFTP depuis OpenSSH 9.0) et l'ancien `scp -O`.
  - Chaque ouverture, modification et fermeture de fichier est écrite au Command Recorder et acquittée **avant** que le paquet soit transmis. L'enregistrement porte le chemin, la taille et le SHA-256 du contenu.
  - Le contenu n'est pas gardé.
  - Le code le confirme : `ssh_server.go` accepte `sftp` et le `scp` d'origine ; `sshcodec.relayTransfer` enregistre avant de relayer.
- **Ce que le portail en dit aujourd'hui** : rien. Le panneau du ticket SSH ne montre que `ssh -p <port> <hôte>`. Un utilisateur ne sait pas qu'il peut transférer un fichier, ni comment, ni ce qui en est gardé.
- **Les tickets** (constaté dans `ssh-proxy/internal/interfaces/http.go`) :
  - chaque `POST /sessions/{id}/connect` enregistre un ticket indépendant, valable 5 minutes par défaut et pour une seule connexion ;
  - un nouveau ticket ne révoque pas le précédent ; terminer la session les révoque tous.
  - Une connexion `sftp` à côté d'un shell demande donc un second « Se connecter ».
- **Ce qui n'existe pas** :
  - **RDP** : aucun canal virtuel n'est ouvert (ADR-0071). La redirection de lecteurs (`RDPDR`) est au lot D d'ADR-0090, `Proposé`, chacun « avec un ADR qui fixe ce qui est enregistré, chiffré et audité ».
  - **VNC** : RFB n'a pas de transfert de fichiers standard.
  - **Une politique par compte** qui autoriserait ou interdirait les transferts : toute session SSH les accepte.
- **Où les transferts sont écrits** : au Command Recorder, avec la session, et relus par un auditeur (ADR-0038). Pas dans la chaîne d'audit : « Mon activité » (ADR-0163) ne les montre donc pas.

**Décision**

1. **Les transferts du portail sont ceux du proxy SSH**, par le client SFTP de l'utilisateur. Aucun nouveau chemin de données : ni l'API publique, ni la Gateway, ni le navigateur ne portent le contenu d'un fichier.
2. **Le panneau du ticket SSH dit comment transférer**, à côté de la commande `ssh`, avec le même hôte et le même port :
   - `sftp -P <port> <hôte>` ;
   - `scp -P <port> <fichier> <hôte>:<chemin>`, et le sens inverse.
   - Le ticket est le mot de passe, comme pour `ssh`. Le panneau dit qu'un ticket ne sert qu'une connexion : une session `sftp` à côté d'un shell demande un second « Se connecter ».
3. **Le portail dit ce qui est gardé**, avant le premier transfert :
   - le nom, la taille et l'empreinte de chaque fichier sont enregistrés avec la session, avant que le fichier parte ;
   - le contenu n'est pas gardé ;
   - un auditeur peut relire ces transferts ;
   - ils ne figurent pas dans « Mon activité ».
4. **Aucun contrat nouveau.** Le panneau se construit sur la réponse actuelle de `connect` (`ConnectionTicket` : hôte, port, ticket, échéance). Aucune route, aucun message, aucune table.
5. **Les sessions RDP et VNC n'offrent aucun transfert** dans le portail. L'écran le dit en une ligne, au lieu de laisser chercher un bouton :
   - **RDP** : quand `RDPDR` aura son ADR (ADR-0090, lot D) ;
   - **VNC** : rien n'est prévu.
6. **Refusé, comme aujourd'hui** : `rsync` (ADR-0082, `Proposé`), toute autre commande, tout autre sous-système. Le portail ne propose que ce que le proxy accepte.
7. **Documentation** : guide utilisateur, README du portail, ADR-0075 (UP-05 livré pour SSH).

**Conséquences**

- (+) **Aucun nouveau chemin** pour le contenu d'un fichier : les garanties d'ADR-0038 restent les seules qui s'appliquent. Un transfert est enregistré avant de partir, sinon il ne part pas.
- (+) **Aucun coût serveur**, aucun contrat nouveau ; le changement se limite au texte et au composant du panneau.
- (+) Un utilisateur sait ce qui est gardé de ses transferts, et que l'auditeur le voit.
- (−) **Pas de transfert depuis le navigateur** : il faut un client SFTP. OpenSSH en fournit un sur Linux, macOS et Windows 10 et suivants. Sans terminal, pas de transfert.
- (−) **Pas de transfert pour RDP et VNC.**
- (−) **Aucune politique par compte** sur les transferts : qui peut ouvrir une session SSH peut transférer. C'est l'état d'ADR-0038, que cet ADR ne change pas. L'interdire par compte serait un ADR à part, au Vault et au proxy.
- (−) Les transferts restent **hors de la chaîne d'audit**, donc hors de « Mon activité ». Un événement d'audit par transfert serait un ADR à part : il ajouterait un aller-retour par fichier au chemin du transfert.
- (−) Les limites d'ADR-0038 restent : un téléchargement est enregistré à la fermeture du fichier, quand ses octets sont déjà partis ; l'empreinte d'un transfert non contigu n'est pas calculée.

**Alternatives envisagées**

- **Envoi et réception depuis le navigateur**, via la Gateway (`POST`/`GET` de fichiers sur une session, que le proxy SSH relaie en client SFTP) :
  - avantage : pas de terminal ;
  - écarté pour cet incrément : c'est un nouveau chemin de données, où la Gateway porte le contenu des fichiers, avec des bornes de taille à décider, un mode « client SFTP » à écrire dans le proxy, et l'ordre « enregistré puis transmis » à prouver sur ce chemin. Ce serait son propre ADR, à proposer quand un besoin sans terminal sera exprimé.
- **Redirection de lecteurs RDP (`RDPDR`) d'abord** : écarté ici. C'est le lot D d'ADR-0090, avec ses propres décisions (contenu chiffré et gardé, lecture seule ou écriture selon politique), et il suppose le socle des canaux virtuels, pas encore construit.
- **Ne rien dire dans le portail** : écarté. La capacité existe et elle est enregistrée ; la taire laisse l'utilisateur sans mode d'emploi et sans savoir ce qui est gardé.
- **Proposer `rsync`** : écarté tant qu'ADR-0082 n'est pas accepté et mis en œuvre ; le portail ne propose que ce que le proxy accepte.

**Mise en œuvre — incrément 2, 6 décembre 2026**

- **Panneau du ticket SSH** (`TicketPanel.tsx`) : une partie « Transférer des fichiers », avec l'hôte et le port du ticket.
  - Les commandes : `sftp -P <port> <hôte>`, `scp -P` dans les deux sens, et `rsync -a -e 'ssh -p <port>' <dossier>/ <hôte>:<chemin>/`.
  - Elle dit qu'un ticket ne sert qu'une connexion.
  - Elle dit ce qui est gardé : nom, taille et SHA-256 pour SFTP et scp ; pour rsync, le dossier, les options et le résultat, sans le détail des fichiers. Le contenu n'est jamais gardé, un auditeur relit les transferts, et ils ne figurent pas dans « Mon activité ».
- **Écart à la décision § 6** : `rsync` y figure. ADR-0082 a été accepté et mis en œuvre le même jour (#402), et le portail ne propose que ce que le proxy accepte : rsync l'est désormais.
- **Écran RDP ou VNC** : une ligne sous l'écran dit qu'il n'y a pas de transfert par un écran, et qu'il faut une session SSH pour transférer.
- **Aucun contrat, aucune route, aucun appel nouveau** : le panneau se construit sur la réponse de `connect` déjà vérifiée.
- **Tests** :
  - Vitest : 199 tests du portail, dont les assertions ajoutées aux tests du ticket SSH et de l'écran.
  - Quatre contre-épreuves, toutes détectées : panneau des transferts retiré, port retiré de la commande `sftp`, phrase sur ce qui est gardé retirée, ligne de l'écran retirée.
- **Reste** l'incrément 3 : un vrai `sftp` à travers le proxy avec un ticket obtenu comme le portail l'obtient. Les parcours `sftp`, `scp` et `rsync` sur processus réels existent déjà (`transfer_flow_test.go`, `rsync_interop_test.go`) ; ce qui reste à prouver est le lien entre le ticket affiché et la commande.

**Mise en œuvre — incrément 3, 6 décembre 2026**

- `test/integration/portal_transfer_browser_test.go` : le portail construit, servi par la Gateway, dans un Chrome sans tête, sur huit services réels.
  - Un clic sur « Se connecter » ; le test lit le ticket et les quatre commandes du panneau.
  - Chaque commande est lancée telle qu'elle est écrite, avec un ticket neuf comme mot de passe. Le test ne fait que remplir `<fichier>`, `<chemin>` et `<dossier>`, et ajouter les options qui font accepter à ssh la cible de test.
  - `sftp`, `scp` dans les deux sens et `rsync` arrivent intacts.
  - Un ticket déjà servi n'ouvre pas de seconde connexion.
  - L'auditeur relit le nom, la taille et le SHA-256 de chaque fichier SFTP et scp, et le début et la fin du rsync. Aucun contenu n'est dans l'enregistrement.
- Contre-épreuve : un portail qui écrit `scp -p` (horodatage) au lieu de `scp -P` (port) fait échouer le test. La commande n'atteint pas le proxy (statut 255) et l'enregistrement n'a pas le transfert.
- En CI, le test tourne dans le job PostgreSQL, qui construit le portail et a Chrome. Ailleurs, il se saute sans portail construit ou sans Chrome. ADR-0170 est mis en œuvre.

**Mise en œuvre prévue**

1. Incrément 1 : cet ADR.
2. Incrément 2 : le panneau du ticket (commandes `sftp` et `scp`, ce qui est gardé), la ligne de l'écran pour RDP et VNC, tests Vitest et mutations, guide utilisateur et README du portail.
3. Incrément 3 : un vrai `sftp` (OpenSSH) à travers le proxy avec un ticket obtenu par le portail. Le test vérifie que le fichier arrive intact, et qu'un auditeur relit son nom, sa taille et son SHA-256.
