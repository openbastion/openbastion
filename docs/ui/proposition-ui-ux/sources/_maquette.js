// SPDX-License-Identifier: AGPL-3.0-only
// Coque commune des maquettes, celle des applications livrées : barre latérale (et, pour l’Admin UI,
// barre du haut), icônes du paquet @openbastion/icons
// (fichiers de web/packages/icons/assets, couleurs ramenées à currentColor). Rien d'autre : le
// contenu de chaque écran est écrit dans sa page.
const navs = {
  portal: {
    sub: "Portail",
    label: "Espace personnel",
    items: [["home", "Accueil", "dashboard"], ["resources", "Ressources", "privileged-access"], ["requests", "Demandes", "approval"], ["sessions", "Sessions", "session"], ["approvals", "Approbations", "session-approval"], ["activity", "Activité", "audit-trail"], ["profile", "Profil", "user"]],
  },
  admin: {
    sub: "Accès privilégiés",
    label: "Espace de travail",
    items: [["overview", "Vue d’ensemble", "dashboard"], ["access", "Accès privilégiés", "users"], ["sessions", "Sessions", "session"], ["infrastructure", "Infrastructure", "infrastructure"], ["audit", "Audit & conformité", "shield"], ["security", "Sécurité", "security"], ["settings", "Paramètres", "settings"]],
  },
};

const mark = `<svg viewBox="0 0 32 32" aria-hidden="true"><rect width="32" height="32" rx="7" fill="#0B5ED7"/><g transform="translate(3.52 3.52) scale(1.04)" fill="none" stroke="#FFFFFF" stroke-width="2.5" stroke-linecap="round" stroke-linejoin="round"><path d="M12 3 4.5 6v5.4c0 4.4 3.1 8.2 7.5 9.6 4.4-1.4 7.5-5.2 7.5-9.6V6L12 3Z"/><path d="m9.4 12.2 1.9 1.9 3.5-3.8"/></g></svg>`;

async function icons() {
  const manifest = await (await fetch("/web/packages/icons/manifest.json")).json();
  const where = Object.fromEntries(manifest.icons.map((i) => [i.name, i.category]));
  const cache = {};
  for (const el of document.querySelectorAll("i[data-icon]")) {
    const name = el.dataset.icon;
    if (!where[name]) throw new Error(`icône inconnue : ${name}`);
    cache[name] ??= (await (await fetch(`/web/packages/icons/assets/${where[name]}/light/${name}.svg`)).text())
      .replace(/<style>[^<]*<\/style>/, "")
      .replace(/(stroke|fill)="#0B1F3B"/g, (_, a) => `${a}="currentColor"`)
      .replace(/class="(accent|secondary)"/g, 'style="stroke:var(--icon-accent, currentColor)"')
      .replace(/ (width|height)="24"/g, "");
    el.outerHTML = cache[name];
  }
}

function shell() {
  const b = document.body;
  const app = navs[b.dataset.app];
  if (!app) return;
  const main = document.querySelector("main");
  const [crumbA, crumbB] = (b.dataset.crumb ?? "").split("|");
  const [name, role] = (b.dataset.user ?? "").split("|");
  // Le portail livré n'a pas de barre du haut ; son pied de barre latérale montre l'identifiant de
  // connexion, puis la langue et le thème en listes déroulantes.
  const portal = b.dataset.app === "portal";
  const login = name.normalize("NFD").replace(/[\u0300-\u036f]/g, "").toLowerCase().replace(/ +/g, ".");
  const frame = document.createElement("div");
  frame.className = "frame";
  frame.innerHTML = `
    <aside class="sidebar">
      <div class="brand">${mark}<div><b>OpenBastion</b><small>${app.sub}</small></div></div>
      <div class="nav-label">${app.label}</div>
      <nav class="nav">${app.items.map(([id, label, icon]) => `<a class="${id === b.dataset.active ? "on" : ""}"><i data-icon="${icon}"></i>${label}</a>`).join("")}</nav>
      ${portal ? `<div class="who portal"><span class="login">${login}</span><span class="lbl">Langue</span><span class="sel">Français</span><span class="lbl">Thème</span><span class="sel">${b.dataset.themeLabel ?? "Système"}</span><span class="out">Se déconnecter</span></div>`
        : `<div class="who"><b>${name}</b>${role}<div class="row"><span><strong>FR</strong> · EN</span><span>Thème : ${b.dataset.themeLabel ?? "Système"}</span></div><div class="out">Se déconnecter</div></div>`}
    </aside>
    <div class="main">
      ${portal ? "" : `<header class="topbar">
        <div class="crumb">${crumbA}<i>/</i><b>${crumbB}</b></div>
        <div class="search"><i data-icon="search"></i><span>Rechercher une ressource…</span><span class="kbd">Ctrl K</span></div>
        <span class="env"><span class="dot"></span>Production</span>
        <span class="iconbtn"><i data-icon="notifications"></i></span>
      </header>`}
    </div>`;
  main.classList.add("content");
  frame.querySelector(".main").appendChild(main);
  for (const extra of document.querySelectorAll("[data-in-main]")) frame.querySelector(".main").appendChild(extra);
  b.prepend(frame);
}

window.addEventListener("DOMContentLoaded", async () => {
  shell();
  for (const el of document.querySelectorAll("[data-mark]")) el.outerHTML = mark;
  await icons();
  document.body.dataset.ready = "1";
});
