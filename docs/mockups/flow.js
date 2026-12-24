// Behaviour of the flow mock (flow.html): three places, one scripted song thread, sample data, no backend.
// The thread plays out beat by beat whenever something is sent; ?all=1 shows every beat at once.
const $ = (s) => document.querySelector(s);
const esc = (s) => String(s).replace(/[&<>"]/g, (c) => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;" })[c]);
const ALL = new URLSearchParams(location.search).get("all") === "1";
const calm = matchMedia("(prefers-reduced-motion: reduce)").matches;

// ---------- covers: placeholders with the title as lettering, as the image model will draw it ----------
let uid = 0;
function coverSVG(c, title) {
  const id = "g" + uid++;
  const s = c.s ?? 48;
  const l = c.l ?? 22;
  const sky = `hsl(${c.h} ${s}% ${l}%)`;
  const glow = `hsl(${(c.h + 150) % 360} 80% ${Math.min(l + 38, 78)}%)`;
  const far = `hsl(${c.h} ${s}% ${Math.max(l - 9, 4)}%)`;
  const near = `hsl(${c.h} ${s + 5}% ${Math.max(l - 16, 2)}%)`;
  const fg = {
    rails: `<g stroke="${glow}" stroke-width="2.5" opacity=".55"><path d="M150 176 L40 300"/><path d="M150 176 L260 300"/></g>`,
    train: `<rect x="-10" y="184" width="320" height="30" fill="${far}"/><g fill="${glow}" opacity=".85">${[14, 62, 110, 158, 206, 254].map((x) => `<rect x="${x}" y="191" width="34" height="13" rx="3"/>`).join("")}</g>`,
    lake: `<g stroke="${glow}" stroke-width="3" stroke-linecap="round" opacity=".5"><path d="M${c.moon - 34} 196h68M${c.moon - 22} 208h44M${c.moon - 12} 220h24"/></g>`,
  }[c.shape || "rails"];
  const lines = [];
  for (const w of (title || "").toUpperCase().split(" ").filter(Boolean)) {
    const last = lines.length - 1;
    if (last >= 0 && (lines[last] + " " + w).length <= 10) lines[last] += " " + w;
    else lines.push(w);
  }
  const longest = Math.max(1, ...lines.map((x) => x.length));
  const fs = Math.min(40, Math.round(258 / (longest * 0.84)), Math.round(96 / (lines.length || 1)));
  const text = lines
    .map((t, i) => `<text x="20" y="${282 - (lines.length - 1 - i) * fs * 1.04}" fill="#fff" font-family="Futura, 'Avenir Next', sans-serif" font-weight="700" font-size="${fs}" letter-spacing="1">${esc(t)}</text>`)
    .join("");
  return `<svg viewBox="0 0 300 300" xmlns="http://www.w3.org/2000/svg" role="img" aria-label="Cover ${esc(title || "")}">
    <defs><linearGradient id="${id}" x1="0" y1="0" x2="0" y2="1"><stop offset="0" stop-color="${sky}"/><stop offset="1" stop-color="${glow}" stop-opacity=".55"/></linearGradient></defs>
    <rect width="300" height="300" fill="${far}"/><rect width="300" height="190" fill="url(#${id})"/>
    <circle cx="${c.moon ?? 214}" cy="72" r="30" fill="${glow}"/>
    <path d="M0 176 L48 118 L92 160 L140 96 L196 158 L238 122 L300 172 V300 H0Z" fill="${far}"/>
    <path d="M0 300 V214 L70 180 L150 176 L230 184 L300 210 V300Z" fill="${near}"/>${fg}${text}</svg>`;
}

// ---------- sample data ----------
const ARTISTS = [
  { name: "Nachtzug", h: 222, albums: [
    { title: "Letzte Verbindung", h: 222, moon: 78, shape: "train", songs: [
      { t: "Nachtzug nach Chur", h: 196, moon: 214, shape: "rails", len: "3:12" },
      { t: "Gleis sieben", h: 262, moon: 78, shape: "train", len: "2:58" },
      { t: "Speisewagen", h: 222, moon: 150, shape: "lake", len: "3:40" },
    ] },
    { title: "Fensterplatz", h: 320, moon: 214, shape: "lake", songs: [
      { t: "Morgen in Thusis", h: 28, l: 26, moon: 110, shape: "lake", len: "3:05" },
      { t: "Kein Netz", h: 320, moon: 214, shape: "rails", len: "2:44" },
    ] },
  ] },
  { name: "Fräulein Föhn", h: 28, albums: [
    { title: "Wetterwechsel", h: 28, moon: 150, shape: "lake", songs: [
      { t: "Föhnsturm", h: 12, l: 24, moon: 214, shape: "lake", len: "3:21" },
      { t: "Balkon im Juli", h: 48, l: 24, moon: 78, shape: "train", len: "2:36" },
      { t: "Seegfrörni", h: 176, moon: 150, shape: "lake", len: "4:02" },
    ] },
  ] },
];
const IDEAS = ["Der letzte Nachtzug nach Chur", "Ein Geburtstagslied für Oma Trudi", "Sonntagmorgen, niemand muss irgendwohin"];
const PROFILE = [
  ["Klang", "Langsame, warme Lieder in Moll. Eine Frauenstimme ganz nah am Mikrofon, gezupfte Gitarre, manchmal ein leiser Kontrabass."],
  ["Bildsprache", "Nachtblau und ein einzelnes warmes Licht. Berge als Schattenriss, Schienen, Fenster. Der Titel steht gross und schlicht im Bild."],
  ["Textstimme", "Erzählt in der Ich-Form und in einfachen Sätzen. Kleine Beobachtungen statt grosser Gefühle, immer ein wenig unterwegs."],
];
const TITLES = ["Nachtzug nach Chur", "Kurz nach elf", "Bis der Morgen mir gehört"];
const V1 = [
  { tag: "Strophe 1", lines: ["Gleis sieben, kurz nach elf", "Der Kaffee kalt, die Stadt wird klein", "Ich zähl die Lichter bis zum Tunnel", "Und schlaf im Fensterrahmen ein"] },
  { tag: "Refrain", lines: ["Nachtzug nach Chur", "Nimm mich mit, so weit du fährst", "Nachtzug nach Chur", "Bis der Morgen mir gehört"] },
  { tag: "Strophe 2", lines: ["Ein Fremder summt ein altes Lied", "Der Schaffner nickt und geht vorbei", "Draussen ziehen Dörfer ohne Namen", "Und drinnen bin ich endlich frei"] },
  { tag: "Bridge", lines: ["Kein Netz, kein Plan, kein Zurück", "Nur Schienen und ein Stück vom Glück"] },
];
const NEW_LINE = "Draussen liegt der See, schwarz und still";
const TEXTS = [
  { secs: V1, note: "erster Entwurf", chg: "" },
  { secs: V1.map((s) => (s.tag === "Strophe 2" ? { ...s, lines: s.lines.map((x, i) => (i === 2 ? NEW_LINE : x)) } : s)), note: "Strophe 2, Zeile 3 geändert", chg: "Strophe 2, Zeile 3" },
];
const COVERS = [{ h: 196, moon: 214, shape: "rails" }, { h: 262, moon: 78, shape: "train" }, { h: 22, l: 24, moon: 150, shape: "lake" }];
const TAKES = [
  { len: "3:12", why: "singt den ganzen Text", seed: 48213 },
  { len: "3:08", why: "lässt in Strophe 2 eine Zeile aus", seed: 48214 },
  { len: "3:20", why: "Stimme im Refrain etwas leise", seed: 48215 },
];
const FLAT = V1.flatMap((s) => s.lines.map((line, i) => ({ line, at: `${s.tag}, Zeile ${i + 1}` })));

// The golden path. says: what the composer suggests to get to this beat (at most three).
const BEATS = [
  { me: "Ein Song über den letzten Nachtzug nach Chur.", ai: [
    ["Schön. So könnte er heissen, der erste Vorschlag gilt, bis du einen anderen antippst.", { kind: "namen" }],
    ["Der Text. Tippe auf eine Zeile, wenn dich dort etwas stört.", { kind: "text", v: 0 }],
    ["So soll er klingen.", { kind: "stil" }],
    ["Ich nehme schon auf, das Cover entsteht nebenbei.", { kind: "prog", mode: "run" }],
  ] },
  { says: ["Zeig mir das Cover", "Wie weit bist du?"], me: "Zeig mir das Cover", fx: () => (S.cover = 0), ai: [
    ["Drei Varianten, die erste ist gewählt. Tippe eine andere an und die Seite zieht mit.", { kind: "cover" }],
    ["Bei der Aufnahme gibt es eine kurze Pause.", { kind: "prog", mode: "wait" }],
  ] },
  { says: ["Ist die Aufnahme fertig?", "Spiel sie mir vor"], me: "Ist die Aufnahme fertig?", fx: () => (S.ready = true), ai: [
    ["Fertig. Ich habe drei Aufnahmen gemacht und zeige dir die beste.", { kind: "take" }],
  ] },
  { says: ["Lieber ein See statt Dörfer", "Strophe 2 ist mir zu brav"], me: "Lieber ein See statt Dörfer.", marks: ["Strophe 2, Zeile 3"], ai: [
    ["Eine Zeile neu, der Rest bleibt, wie er war.", { kind: "text", v: 1 }],
  ] },
  { says: ["Übernehmen und neu aufnehmen"], me: "Übernehmen und neu aufnehmen", fx: () => (takeText(1), (S.retake = true)), ai: [
    ["Die neue Aufnahme ist da, aber etwas stimmt noch nicht.", { kind: "hint" }],
  ] },
  { says: ["Nochmal versuchen"], me: "Nochmal versuchen", ai: [["Ich nehme noch einmal auf.", { kind: "prog", mode: "run" }]] },
  { says: ["Ich habe noch eine alte Demo davon"], me: "Ich habe noch eine alte Demo davon. Mach daraus eine Neuinterpretation.", ai: [
    ["Angekommen. So würde ich sie neu interpretieren.", { kind: "vorlage" }],
  ] },
];

// ---------- state ----------
const S = { beat: 0, busy: false, title: 0, coverTitle: 0, text: 0, cover: -1, ready: false, retake: false, vorlage: false,
  take: { sel: 0, cur: 0, more: false, compare: false, stale: false, rate: {}, pos: 5 }, playing: false,
  open: new Set(), marks: [], who: 0, whoOpen: false, klang: false };
let log = [];
let kLog = [];

function takeText(v) {
  S.text = v;
  S.take.stale = v !== 0; // the takes were sung from the first version
}
function reveal(i, withMe) {
  const b = BEATS[i];
  if (withMe) log.push({ who: "me", text: b.me, marks: b.marks || [] });
  b.ai.forEach(([text, card]) => log.push({ who: "ai", text, card }));
  if (b.fx) b.fx();
  S.beat = i + 1;
}
function resetSong() {
  Object.assign(S, { beat: 0, title: 0, coverTitle: 0, text: 0, cover: -1, ready: false, retake: false, vorlage: false, playing: false, marks: [] });
  Object.assign(S.take, { sel: 0, cur: 0, more: false, compare: false, stale: false, rate: {}, pos: 5 });
  log = [];
}

// ---------- the card family ----------
const AKTUELL = `<span class="badge">Aktuell</span>`;
const mainBtn = (label, attrs) => `<button class="main" ${attrs}>${label}</button>`;
// o.main: badge or main button; o.sec: up to two [label, attrs]; o.det: content of "Details"
function card(id, what, sub, body, o) {
  const open = S.open.has(id);
  const sec = (o.sec || []).slice(0, 2).map(([label, attrs]) => `<button class="ghost" ${attrs || ""}>${label}</button>`).join("");
  return `<article class="card" id="${id}"><div class="card-head"><b>${what}</b><span${o.warn ? ' class="warn"' : ""}>${sub}</span></div>
    ${body}
    <div class="card-foot">${o.main}${sec}<button class="more" data-act="details" data-v="${id}" aria-expanded="${open}">Details</button></div>
    ${open ? `<div class="details">${o.det}</div>` : ""}</article>`;
}
function wave(seed, n, cls) {
  let x = seed;
  let out = "";
  for (let i = 0; i < n; i++) {
    x = (x * 9301 + 49297) % 233280;
    out += `<i style="height:${18 + Math.round((x / 233280) * 82 * (0.55 + 0.45 * Math.sin((i / n) * Math.PI)))}%"></i>`;
  }
  return `<div class="wave" ${cls}>${out}</div>`;
}
const again = `<button class="ghost" data-act="noop">genau so nochmal</button>`;

function cardHTML(c, n) {
  if (c.kind === "namen") {
    const chips = TITLES.map((t, i) => `<button class="chip${i === S.title ? " on" : ""}" data-act="title" data-v="${i}" aria-pressed="${i === S.title}">${t}</button>`).join("");
    return card("c-name", "Namen", "Titel für den Song", `<div class="chips">${chips}</div>`,
      { main: AKTUELL, sec: [["Andere Vorschläge", 'data-act="noop"']], det: "<p>Der Titel steht als Schriftzug auf dem Cover. Änderst du ihn, bietet das Cover «Titel anpassen» an.</p>" });
  }
  if (c.kind === "text") {
    const t = TEXTS[c.v];
    const secs = t.secs.map((s) => `<div class="sec"><span class="tag">${s.tag}</span>${s.lines.map((line, i) => {
      const at = `${s.tag}, Zeile ${i + 1}`;
      return `<button class="ln${at === t.chg ? " chg" : ""}" data-act="mark" data-v="${at}" title="${at} markieren">${esc(line)}</button>`;
    }).join("")}</div>`).join("");
    return card(`c-text-${c.v}`, "Text", `Fassung ${c.v + 1}, ${t.note}`, `<div class="lyr-body">${secs}</div>`,
      { main: c.v === S.text ? AKTUELL : mainBtn("Übernehmen", `data-act="text" data-v="${c.v}"`), sec: [["Nochmal schreiben", 'data-act="noop"'], ["Kürzer", 'data-act="noop"']],
        det: "<p>4 Abschnitte, 14 Zeilen, Deutsch. Frühere Fassungen bleiben im Verlauf stehen und lassen sich wieder übernehmen.</p>" });
  }
  if (c.kind === "stil") {
    return card("c-stil", "Stil", "Fassung 1", `<p class="prose">Eher langsam, in Moll. Eine warme Frauenstimme, ganz nah. Gezupfte Gitarre, dazu ein leiser Kontrabass.</p>`,
      { main: AKTUELL, sec: [["Etwas schneller", 'data-act="noop"'], ["Andere Stimme", 'data-act="noop"']], det: `<p>84 BPM, a-Moll, 4/4, Deutsch</p>${again}` });
  }
  if (c.kind === "prog") {
    const wait = c.mode === "wait";
    const body = `<ol class="steps"><li class="done">schreibt den Plan</li><li class="now-step">nimmt auf</li><li>poliert</li></ol>
      <div class="meter${wait ? " wait" : ""}" role="progressbar" aria-valuemin="0" aria-valuemax="100" aria-valuenow="${wait ? 40 : 55}"><i style="width:${wait ? 40 : 55}%"></i></div>
      <p class="note">${wait ? "Der Mac schläft, es geht weiter, sobald er wach ist. Du bist als Nächster dran und kannst die Seite ruhig verlassen, es geht nichts verloren." : "Aufnahme 2 von 3, noch etwa zwei Minuten. Du kannst solange weiterschreiben."}</p>`;
    return card(`c-prog-${n}`, "Fortschritt", "Aufnahme", body,
      { main: `<span class="badge calm">${wait ? "Wartet" : "Läuft"}</span>`, sec: [["Abbrechen", 'data-act="noop"']], det: "<p>Drei Aufnahmen nacheinander, jede dauert etwa drei Minuten. Platz 1 in der Warteschlange.</p>" });
  }
  if (c.kind === "cover") {
    const strip = COVERS.map((cv, i) => `<button class="cv${i === S.cover ? " on" : ""}" data-act="cover" data-v="${i}" aria-pressed="${i === S.cover}" aria-label="Variante ${i + 1}">${coverSVG(cv, TITLES[S.coverTitle])}</button>`).join("");
    const off = S.title !== S.coverTitle;
    return card("c-cover", "Cover", off ? "der Titel hat sich geändert" : `Variante ${S.cover + 1} von 3`, `<div class="cov-grid">${strip}</div>`,
      { warn: off, main: off ? mainBtn("Titel anpassen", 'data-act="retitle"') : AKTUELL, sec: [["Mehr Varianten", 'data-act="noop"'], ["Dunkler", 'data-act="noop"']],
        det: "<p>Quadratisch. Der Titel ist ins Bild gezeichnet, nicht darübergelegt.</p>" });
  }
  if (c.kind === "take") {
    const t = S.take;
    const k = TAKES[t.sel];
    const rate = (v, label) => `<button data-act="rate" data-v="${v}" aria-pressed="${t.rate[t.sel] === v}">${label}</button>`;
    const list = t.more ? `<div class="takes">${TAKES.map((x, i) => `<button class="tk${i === t.sel ? " on" : ""}${t.rate[i] === "drop" ? " drop" : ""}" data-act="sel" data-v="${i}" aria-pressed="${i === t.sel}"><b>Aufnahme ${i + 1}</b><span>${x.len}, ${x.why}</span></button>`).join("")}</div>
      ${t.compare ? `<p class="note">Vergleichen ist an: beim Wechseln bleibt die Stelle im Song dieselbe.</p>` : ""}` : "";
    const body = `<div class="player"><button class="playbtn" data-act="play" aria-label="Abspielen" aria-pressed="${S.playing}"></button>${wave(k.seed, 56, 'data-act="moment" title="Stelle markieren"')}<span class="note">${k.len}</span></div>
      <div class="why"><p class="note">${t.sel === 0 ? "Die beste von drei" : `Aufnahme ${t.sel + 1}`}: <b>${k.why}</b>.</p><span class="rate">${rate("keep", "Behalten")}${rate("drop", "Weg")}</span></div>
      <div class="run" id="run" aria-label="Text zum Mitlesen"></div>${list}`;
    const main = t.stale ? (S.retake ? `<span class="badge calm">Wird neu aufgenommen</span>` : mainBtn("Neu aufnehmen", 'data-say="Neu aufnehmen"')) : t.sel === t.cur ? AKTUELL : mainBtn("Übernehmen", 'data-act="takecur"');
    return card("c-take", "Aufnahme", t.stale ? "passt nicht mehr zum Text" : `${t.sel + 1} von 3, zu Text Fassung 1`, body,
      { warn: t.stale, main, sec: [["2 weitere anhören", `data-act="moretakes" aria-expanded="${t.more}"`], ...(t.more ? [["Vergleichen", `data-act="compare" aria-pressed="${t.compare}"`]] : [])],
        det: `<p>${k.len}, Seed ${k.seed}, −14 LUFS, 84 BPM, a-Moll</p>${again}` });
  }
  if (c.kind === "hint") {
    return card("c-hint", "Hinweis", "zur neuen Aufnahme", `<p class="prose">In Strophe 2 fehlt eine Zeile. Nochmal versuchen?</p>`,
      { main: mainBtn("Nochmal versuchen", 'data-say="Nochmal versuchen"'), sec: [["So lassen", 'data-act="noop"']],
        det: `<p>Gesungen und geschrieben wurden verglichen. Es fehlt: «${NEW_LINE}».</p>` });
  }
  const body = `<div class="file"><div><b>chur-demo-2019.m4a</b><p class="note">2:48, von dir hochgeladen</p></div>${wave(771, 40, "")}</div>
    <p class="prose">Neuinterpretation: als Bossa Nova mit Frauenstimme. Melodie und Text bleiben, alles andere wird neu gespielt.</p>`;
  return card("c-vorlage", "Vorlage", "ein Stück zum Neuinterpretieren", body,
    { main: S.vorlage ? AKTUELL : mainBtn("Übernehmen", 'data-act="vorlage"'), sec: [["Anders interpretieren", 'data-act="noop"'], ["Näher am Original", 'data-act="noop"']],
      det: "<p>Aus dem Stück gelesen: 96 BPM, G-Dur, 4/4. Die Vorlage selbst wird nie verändert.</p>" });
}

// ---------- rendering ----------
const bubble = (m, n) =>
  `<div class="msg ${m.who}">${m.typing ? `<div class="bubble typing"><i></i><i></i><i></i></div>` : `<div class="bubble">${(m.marks || []).map((x) => `<span class="mk">${x}</span>`).join("")}${esc(m.text)}</div>`}${m.card ? cardHTML(m.card, n) : ""}</div>`;

function renderStart() {
  const others = S.whoOpen ? ARTISTS.map((a, i) => `<button class="chip${i === S.who ? " on" : ""}" data-act="who" data-v="${i}">${a.name}</button>`).join("") + `<button class="chip" data-act="noop">Neuer Künstler</button>` : "";
  $("#who").innerHTML = `<button class="ghost" data-act="whoopen" aria-expanded="${S.whoOpen}">von wem? <b>${ARTISTS[S.who].name}</b></button>${others}<button class="send" data-act="start" aria-label="Song beginnen">↑</button>`;
  $("#ideas").innerHTML = IDEAS.map((t) => `<button class="chip" data-act="idea" data-v="${t}">${t}</button>`).join("");
  $("#lib").innerHTML = ARTISTS.map((a) => `<section class="artist"><h2><a href="#kuenstler">${a.name}</a></h2>${a.albums.map((al) =>
    `<div class="album"><h3>${al.title}</h3><div class="tiles">${al.songs.map((s) =>
      `<a class="tile hue" style="--h:${s.h}" href="#song">${coverSVG(s, s.t)}<span><b>${s.t}</b>${s.len}</span></a>`).join("")}</div></div>`).join("")}</section>`).join("");
}

function renderSong() {
  $("#p-song").innerHTML = log.map(bubble).join("");
  const t = S.take;
  const part = (label, value, to, on, cls) => `<button class="part ${cls || ""}" data-act="jump" data-v="${to}" ${on ? "" : "disabled"}><span class="in"><small>${label}</small><span>${value}</span></span></button>`;
  const thumb = `<span class="thumb">${coverSVG(S.cover < 0 ? ARTISTS[0] : COVERS[S.cover], S.cover < 0 ? "" : TITLES[S.coverTitle])}</span>`;
  $("#stand").innerHTML = `<button class="stand-title" data-act="jump" data-v="c-name">${TITLES[S.title]}</button>
    ${part("Text", `Fassung ${S.text + 1}`, `c-text-${S.text}`, true)}${part("Stil", "langsam, Moll", "c-stil", true)}
    <button class="part has-thumb" data-act="jump" data-v="c-cover" ${S.cover < 0 ? "disabled" : ""}>${thumb}<span class="in"><small>Cover</small><span>${S.cover < 0 ? "entsteht" : `Variante ${S.cover + 1}`}</span></span></button>
    ${part("Aufnahme", !S.ready ? "läuft" : t.stale ? (S.retake ? "wird neu" : "passt nicht mehr") : `${t.cur + 1} von 3`, S.ready ? "c-take" : "c-prog-4", true, S.ready && t.stale ? "warn" : "")}`;
}

function renderArtist() {
  const a = ARTISTS[0];
  $("#p-kuenstler").innerHTML = `<div><p class="kicker">Künstler</p><h1 class="k-name">${a.name}</h1></div>
    <div class="profile">${PROFILE.map(([tag, text], i) => `<div class="${i === 0 && S.klang ? "chg" : ""}"><span class="tag">${tag}</span><p>${i === 0 && S.klang ? "Langsame, warme Lieder in Moll. Eine tiefere Frauenstimme ganz nah am Mikrofon, gezupfte Gitarre, manchmal ein leiser Kontrabass." : text}</p></div>`).join("")}</div>
    <p class="kicker">Alben</p>
    ${a.albums.map((al) => `<div class="k-album hue" style="--h:${al.h}"><span class="cv-al">${coverSVG(al, al.title)}</span><div><h3>${al.title}</h3>
      <ol>${al.songs.map((s) => `<li><a href="#song">${s.t}<span>${s.len}</span></a></li>`).join("")}</ol></div></div>`).join("")}
    ${kLog.map(bubble).join("")}`;
}

function renderDock() {
  const p = place();
  const says = p === "kuenstler" ? ["Stimme etwas tiefer", "Mehr Klavier", "Neues Album beginnen"] : S.busy ? [] : (BEATS[S.beat] || {}).says || [];
  $("#says").innerHTML = says.slice(0, 3).map((t) => `<button data-say="${t}">${t}</button>`).join("");
  $("#marks").innerHTML = p === "song" ? S.marks.map((m) => `<button data-act="unmark" data-v="${m}" aria-label="${m} entfernen">${m}</button>`).join("") : "";
  $("#now-cover").innerHTML = coverSVG(COVERS[Math.max(S.cover, 0)], TITLES[S.coverTitle]);
  $("#now-t").textContent = `${TITLES[S.title]}, Aufnahme ${S.take.sel + 1}`;
}

// What moves while a take plays; touches only what changes so focus and scroll stay put.
function paint() {
  document.body.classList.toggle("playing", S.playing);
  const pos = S.take.pos;
  const frac = (pos + 0.5) / FLAT.length;
  document.querySelectorAll("#c-take .player .wave i").forEach((b, i, all) => b.classList.toggle("p", i / all.length < frac));
  document.querySelectorAll('[data-act="play"]').forEach((b) => b.setAttribute("aria-pressed", S.playing));
  $(".now-bar i").style.width = `${Math.round(frac * 100)}%`;
  const run = $("#run");
  if (run) {
    const from = Math.max(0, Math.min(pos - 1, FLAT.length - 4));
    run.innerHTML = FLAT.slice(from, from + 4).map((x, i) => `<button class="ln${from + i === pos ? " cur" : ""}" data-act="seek" data-v="${from + i}" title="hierhin springen">${esc(x.line)}</button>`).join("");
  }
}

const place = () => (["song", "kuenstler"].includes(location.hash.slice(1)) ? location.hash.slice(1) : "start");
function render() {
  const p = place();
  document.body.dataset.place = p;
  const hue = p === "song" ? (S.cover < 0 ? ARTISTS[0].h : COVERS[S.cover].h) : p === "kuenstler" ? ARTISTS[0].h : ARTISTS[S.who].h;
  document.documentElement.style.setProperty("--h", hue);
  uid = 0;
  renderStart();
  renderSong();
  renderArtist();
  renderDock();
  paint();
}
const scrollDown = () => !ALL && scrollTo({ top: document.documentElement.scrollHeight, behavior: calm ? "auto" : "smooth" });

// ---------- talking ----------
function say(text) {
  if (S.busy) return;
  const marks = S.marks.splice(0);
  if (place() === "kuenstler") {
    S.klang = S.klang || /stimme|tief/i.test(text);
    kLog.push({ who: "me", text }, { who: "ai", text: S.klang ? "Der Klang ist angepasst, oben farbig markiert. Bestehende Songs bleiben, wie sie sind." : "Notiert. Das gilt für alles, was dieser Künstler ab jetzt aufnimmt." });
    return render(), scrollDown();
  }
  log.push({ who: "me", text, marks }, { who: "ai", typing: true });
  S.busy = true;
  render();
  scrollDown();
  setTimeout(() => {
    log.pop();
    S.busy = false;
    if (S.beat < BEATS.length) reveal(S.beat, false);
    else log.push({ who: "ai", text: "Hier endet der vorgezeichnete Ablauf dieser Vorschau." });
    render();
    scrollDown();
  }, 700);
}
function startSong() {
  const text = $("#idea").value.trim() || BEATS[0].me;
  $("#idea").value = "";
  resetSong();
  location.hash = "#song";
  say(text);
}
function send() {
  const v = $("#msg").value.trim();
  if (!v && !S.marks.length) return;
  $("#msg").value = "";
  say(v || "Das hier bitte anders.");
}

document.addEventListener("click", (e) => {
  const sayBtn = e.target.closest("[data-say]");
  if (sayBtn) return say(sayBtn.dataset.say);
  const el = e.target.closest("[data-act]");
  if (!el || el.disabled) return;
  const { act, v } = el.dataset;
  const t = S.take;
  if (act === "jump") {
    const to = document.getElementById(v) || $('[id^="c-prog"]');
    if (!to) return;
    to.scrollIntoView({ behavior: calm ? "auto" : "smooth", block: "start" });
    to.classList.add("flash");
    return void setTimeout(() => to.classList.remove("flash"), 1200);
  }
  if (act === "mark" || act === "moment") {
    let m = v;
    if (act === "moment") {
      const r = el.getBoundingClientRect();
      const sec = Math.round(((e.clientX - r.left) / r.width) * 192);
      m = `Aufnahme ${t.sel + 1}, bei ${Math.floor(sec / 60)}:${String(sec % 60).padStart(2, "0")}`;
    }
    if (!S.marks.includes(m)) S.marks = [...S.marks, m].slice(-3);
    renderDock();
    return $("#msg").focus();
  }
  if (act === "seek") return (t.pos = +v), paint();
  if (act === "play") return (S.playing = !S.playing), paint();
  if (act === "idea") return ($("#idea").value = v), $("#idea").focus();
  if (act === "start") return startSong();
  if (act === "upload") return say(BEATS[6].me);
  if (act === "details") S.open.has(v) ? S.open.delete(v) : S.open.add(v);
  else if (act === "title") S.title = +v;
  else if (act === "retitle") S.coverTitle = S.title;
  else if (act === "text") takeText(+v);
  else if (act === "cover") S.cover = +v;
  else if (act === "vorlage") S.vorlage = true;
  else if (act === "rate") t.rate[t.sel] = t.rate[t.sel] === v ? undefined : v;
  else if (act === "moretakes") t.more = !t.more;
  else if (act === "compare") t.compare = !t.compare;
  else if (act === "sel") (t.sel = +v), t.compare || (t.pos = 0);
  else if (act === "takecur") t.cur = t.sel;
  else if (act === "unmark") S.marks = S.marks.filter((m) => m !== v);
  else if (act === "whoopen") S.whoOpen = !S.whoOpen;
  else if (act === "who") (S.who = +v), (S.whoOpen = false);
  else return;
  // Re-render, then hand keyboard focus back to the control that was used.
  const host = el.closest("[id]");
  render();
  if (e.detail === 0 && host) {
    const back = document.querySelector(`#${host.id} [data-act="${act}"]${v === undefined ? "" : `[data-v="${CSS.escape(v)}"]`}`);
    if (back) back.focus({ preventScroll: true });
  }
});
$("#send").addEventListener("click", send);
$("#msg").addEventListener("keydown", (e) => e.key === "Enter" && !e.shiftKey && (e.preventDefault(), send()));
$("#idea").addEventListener("keydown", (e) => e.key === "Enter" && !e.shiftKey && (e.preventDefault(), startSong()));
addEventListener("hashchange", () => (render(), scrollTo(0, 0)));

setInterval(() => {
  if (!S.playing || ALL) return;
  S.take.pos = (S.take.pos + 1) % FLAT.length;
  paint();
}, 1600);

// ?all=1: the whole thread at once, in the state after the changed text was taken over. Otherwise the first beat.
if (ALL) {
  document.body.classList.add("all");
  BEATS.forEach((_, i) => reveal(i, true));
  Object.assign(S, { playing: true, retake: false });
  S.take.more = true;
  S.open.add("c-stil");
} else reveal(0, true);
render();
