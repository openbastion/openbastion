# Phase 5 — Lot 4 : accessibilité, UX de sécurité et états d'autorisation

**Statut : terminé — 27 décembre 2026**

**Périmètre :** prototype `web/ui-prototype/` uniquement. Aucun changement dans l'Admin UI ou le User Portal de production, aucun contrat API modifié, aucune dépendance ajoutée.

## Objectifs et changements

### Navigation clavier et restitution du focus

- Le tiroir de navigation mobile prend le rôle de dialogue modal (`role="dialog"`, `aria-modal="true"`) uniquement lorsqu'il est ouvert ; la navigation reste un landmark sur desktop.
- À l'ouverture, le focus est placé sur le bouton Fermer.
- `Tab` et `Maj+Tab` bouclent dans les éléments interactifs du tiroir ; le focus ne peut pas sortir du menu au clavier.
- `Échap`, le bouton Fermer et le clic sur le fond ferment le tiroir et restituent le focus au bouton d'ouverture.
- Après un changement de route, le focus est placé sur le contenu principal. Si l'utilisateur ouvre puis sélectionne la route déjà active, le focus revient au bouton d'ouverture.

### Dialogue natif et navigation

- Les dialogues HTML natifs conservent leur comportement modal : focus initial à l'intérieur, fermeture par `Échap` et restitution du focus à l'élément déclencheur.
- Le titre du document est synchronisé avec le libellé de la route, ce qui facilite l'identification de l'écran dans les onglets et technologies d'assistance.
- Le landmark principal porte un nom accessible explicite.

### Actions sensibles et autorisation

- Les actions de prise en main RDP/VNC restent désactivées. Les contrôles concernés référencent désormais une explication textuelle masquée visuellement mais disponible aux lecteurs d'écran (`aria-describedby`).
- L'explication énumère les conditions ADR-0206 non validées : canal d'entrée, attribution aux identités réelles, bandeau/consentement persistants, restitution et preuves E2E.
- L'opacité des boutons désactivés est relevée de 0,45 à 0,62 pour conserver une meilleure lisibilité ; les contrôles HTML désactivés partagent un état visuel cohérent.
- Le lien d'évitement, les indicateurs `:focus-visible`, les onglets au clavier et la règle `prefers-reduced-motion` existaient déjà ; ils ont été conservés et vérifiés dans cette passe.

## Validation navigateur

Chromium Headless 154, via le protocole DevTools, avec viewport mobile 390 × 844 et desktop 1440 × 960 :

| Contrôle | Résultat |
| --- | --- |
| Navigation mobile annoncée comme dialogue modal | OK |
| Focus initial sur Fermer | OK |
| `Tab` et `Maj+Tab` confinés dans le tiroir | OK |
| `Tab` dernier → premier et `Maj+Tab` premier → dernier | OK |
| Fermeture `Échap` et restitution du focus au menu | OK |
| Fermeture après navigation, focus sur le contenu principal | OK |
| Route courante sélectionnée, focus rendu au menu | OK |
| Titre de document mis à jour avec la route | OK |
| Description ADR-0206 associée aux commandes désactivées | OK |
| Préférence `prefers-reduced-motion` respectée | OK |
| Dialogue natif : focus initial, fermeture `Échap`, focus restitué au déclencheur | OK |

**Résultat : 20 assertions navigateur réussies, 0 échec.** Les tests de navigation et de mouvement réduit couvrent 17 assertions ; le dialogue natif en couvre 3.

Vérifications techniques :

- `npm ci` : 27 paquets installés, 0 vulnérabilité signalée.
- `npm run build` : TypeScript et Vite réussis après les changements.
- `git diff --check` : réussi.
- Aucun paquet ajouté.

## Frontière de sécurité et limites

- Les scénarios 403/409/429/503 de l'Approval Inbox restent des scénarios de démonstration locaux. Ils ne représentent pas des réponses HTTP observées et ne constituent pas une autorisation serveur.
- L'interface ne simule pas de capacités IAM/ABAC réelles, d'expiration de session authentifiée ou de révocation effective. Ces décisions doivent être prises et réévaluées côté Gateway/services à chaque action, avec refus par défaut si l'autorité est indisponible.
- Aucune prise de contrôle RDP/VNC n'est activée par ce lot ; aucun proxy, enregistrement ou événement d'audit réel n'est appelé.
- Cette passe n'est pas un audit WCAG 2.2 AA complet : aucun lecteur d'écran réel, audit exhaustif de contraste, test d'accessibilité mobile natif ou test multi-navigateur n'a été exécuté.

**Décision : Lot 4 terminé dans le périmètre prototype.** Les comportements clavier critiques et les explications des actions sensibles sont vérifiés ; les autorisations effectives restent exclusivement une responsabilité backend.
