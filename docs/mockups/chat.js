// Behaviour of the chat mock (chat-e.html): one song is one conversation. A scripted thread, sample
// data, no backend. What you type is answered by keyword: cover words make cover variants, render words start a
// take, anything else rewrites the lyrics.
const $ = (s) => document.querySelector(s);
const esc = (s) => s.replace(/[&<>]/g, (c) => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;" })[c]);

function coverSVG(c, id) {
  const sky = `hsl(${c.h} ${c.s}% ${c.l}%)`;
  const glow = `hsl(${(c.h + 150) % 360} 80% ${Math.min(c.l + 38, 78)}%)`;
  const far = `hsl(${c.h} ${c.s}% ${Math.max(c.l - 9, 4)}%)`;
  const near = `hsl(${c.h} ${c.s + 5}% ${Math.max(c.l - 16, 2)}%)`;
  const fg =
    c.shape === "rails"
      ? `<g stroke="${glow}" stroke-width="2.5" opacity=".9"><path d="M150 176 L40 300"/><path d="M150 176 L260 300"/></g>
         <g stroke="${glow}" stroke-width="1.5" opacity=".45"><path d="M127 202h46M108 224h84M84 250h132M58 280h184"/></g>`
      : `<rect x="-10" y="196" width="320" height="40" fill="${near}"/><g fill="${glow}">${[14, 62, 110, 158, 206, 254].map((x) => `<rect x="${x}" y="206" width="34" height="16" rx="3"/>`).join("")}</g>`;
  const title = c.text
    ? `<text x="18" y="40" fill="#fff" font-family="Futura, 'Avenir Next', sans-serif" font-weight="700" font-size="22" letter-spacing="1">NACHTZUG</text>`
    : "";
  return `<svg viewBox="0 0 300 300" xmlns="http://www.w3.org/2000/svg" role="img" aria-label="Cover">
    <defs><linearGradient id="${id}" x1="0" y1="0" x2="0" y2="1"><stop offset="0" stop-color="${sky}"/><stop offset="1" stop-color="${glow}" stop-opacity=".55"/></linearGradient></defs>
    <rect width="300" height="300" fill="${far}"/><rect width="300" height="190" fill="url(#${id})"/>
    <circle cx="${c.moon}" cy="78" r="30" fill="${glow}"/>
    <path d="M0 176 L48 118 L92 160 L140 96 L196 158 L238 122 L300 172 V300 H0Z" fill="${far}"/>
    <path d="M0 300 V214 L70 180 L150 176 L230 184 L300 210 V300Z" fill="${near}"/>${fg}${title}</svg>`;
}

// ---------- state ----------
const V1 = [
  { tag: "Verse 1", lines: ["Gleis sieben, kurz nach elf", "Der Kaffee kalt, die Stadt wird klein", "Ich zähl die Lichter bis zum Tunnel", "Und schlaf im Fensterrahmen ein"] },
  { tag: "Chorus", lines: ["Nachtzug nach Chur", "Nimm mich mit, so weit du fährst", "Nachtzug nach Chur", "Bis der Morgen mir gehört"] },
  { tag: "Verse 2", lines: ["Ein Fremder summt ein altes Lied", "Der Schaffner nickt und geht vorbei", "Draussen ziehen Dörfer ohne Namen", "Und drinnen bin ich endlich frei"] },
  { tag: "Bridge", lines: ["Kein Netz, kein Plan, kein Zurück", "Nur Schienen und ein Stück vom Glück"] },
];
const ALT = {
  "Verse 1": ["Gleis sieben, die Uhr bleibt stehn", "Ein letzter Blick, dann roll ich los", "Die Stadt verglüht im Rückspiegel", "Und meine Welt wird wieder gross"],
  Chorus: ["Nachtzug nach Chur", "Trag mich durch die Dunkelheit", "Nachtzug nach Chur", "Ich hab alle Zeit der Welt"],
  "Verse 2": ["Im Speisewagen brennt noch Licht", "Zwei Gläser klirren leis im Takt", "Der See liegt schwarz und ohne Ufer", "Ich hab die Sorgen eingepackt"],
  Bridge: ["Und wenn der Zug im Nebel hält", "Dann bleibt für einen Atemzug die Welt"],
};
const clone = (v) => v.map((s) => ({ tag: s.tag, lines: [...s.lines], changed: false }));
const style = "synthpop, 80s, analog bass, warm pads, female vocals, 118 bpm";
const lyrics = [clone(V1), clone(V1).map((s) => (s.tag === "Chorus" ? { ...s, lines: [...ALT.Chorus], changed: true } : s))];
const covers = [
  { h: 262, s: 48, l: 24, moon: 214, shape: "rails", text: true },
  { h: 222, s: 52, l: 20, moon: 78, shape: "train", text: false },
  { h: 196, s: 44, l: 22, moon: 214, shape: "rails", text: false },
];
let cover = 2;
const takes = [{ pct: 100, seed: 48213, len: "3:10", lv: 1 }];
let playing = -1;

const thread = [
  { who: "me", text: "Ein Song über den letzten Nachtzug nach Chur. 80er Synthpop, Frauenstimme." },
  { who: "ai", text: "Hier ein erster Text. Als Stil nehme ich: " + style + ".", card: { kind: "lyrics", i: 0 } },
  { who: "me", text: "Der Refrain ist mir zu kitschig." },
  { who: "ai", text: "Refrain neu, der Rest bleibt wie er war.", card: { kind: "lyrics", i: 1 } },
  { who: "me", text: "Passt. Mach Cover dazu, ohne Schrift wäre mir lieber." },
  { who: "ai", text: "Drei Varianten. Die erste noch mit Titel zum Vergleich.", card: { kind: "covers", list: [0, 1, 2] } },
  { who: "me", text: "Die dritte. Und rendern, gut drei Minuten." },
  { who: "ai", text: "Fertig, 3:10 mit Lyrics v2.", card: { kind: "take", i: 0 } },
];

// ---------- cards ----------
const secsHTML = (v) =>
  v.map((s) => `<div class="sec${s.changed ? " changed" : ""}"><span class="tag">${s.tag}</span><div class="lines">${s.lines.map(esc).join("<br>")}</div></div>`).join("");

function wave(seed, pct) {
  let x = seed;
  let out = "";
  for (let i = 0; i < 64; i++) {
    x = (x * 9301 + 49297) % 233280;
    const h = 18 + Math.round((x / 233280) * 82 * (0.55 + 0.45 * Math.sin((i / 64) * Math.PI)));
    out += `<i style="height:${h}%" class="${(i / 64) * 100 < pct ? "p" : ""}"></i>`;
  }
  return out;
}

function cardHTML(c, n) {
  if (c.kind === "lyrics") {
    return `<div class="card lyr" data-open="lyrics" data-i="${c.i}">
      <div class="card-head"><b>Lyrics v${c.i + 1}</b><span>${lyrics[c.i].filter((s) => s.changed).map((s) => s.tag).join(", ") || "first draft"}</span></div>
      <div class="card-body">${secsHTML(lyrics[c.i])}</div></div>`;
  }
  if (c.kind === "covers") {
    return `<div class="card cov"><div class="card-head"><b>Cover</b><span>pick one</span></div><div class="cov-grid">${c.list
      .map((i) => `<button class="cv${i === cover ? " on" : ""}" data-cover="${i}" aria-label="Cover ${i + 1}">${coverSVG(covers[i], `t${n}c${i}`)}</button>`)
      .join("")}</div></div>`;
  }
  const t = takes[c.i];
  const done = t.pct >= 100;
  return `<div class="card take${done ? "" : " run"}" data-take="${c.i}">
    <span class="take-cover">${coverSVG(covers[cover], `t${n}k`)}</span>
    <div class="take-main">
      <div class="card-head"><b>Take ${c.i + 1}</b><span class="take-state">${done ? `${t.len}, seed ${t.seed}, lyrics v${t.lv + 1}` : `rendering on the Mac, ${Math.round(t.pct)} %`}</span></div>
      <div class="wave">${wave(t.seed, done ? (playing === c.i ? 34 : 0) : t.pct)}</div>
    </div>
    <button class="playbtn" data-play="${c.i}" aria-label="Play" aria-pressed="${playing === c.i}" ${done ? "" : "disabled"}></button></div>`;
}

function render() {
  $("#thread").innerHTML = thread
    .map((m, n) => `<div class="msg ${m.who}">${m.typing ? `<div class="bubble typing"><i></i><i></i><i></i></div>` : `<div class="bubble">${esc(m.text)}</div>`}${m.card ? cardHTML(m.card, n) : ""}</div>`)
    .join("");
  document.documentElement.style.setProperty("--h", covers[cover].h);
  $("#now-cover").innerHTML = coverSVG(covers[cover], "now");
  $("#now").textContent = playing < 0 ? "" : `Nachtzug nach Chur, take ${playing + 1}`;
  document.body.classList.toggle("playing", playing >= 0);
}

function say(text) {
  thread.push({ who: "me", text }, { who: "ai", typing: true });
  render();
  scrollDown();
  setTimeout(() => {
    thread.pop();
    const w = text.toLowerCase();
    if (/cover|bild|hülle|schrift/.test(w)) {
      const base = covers[cover];
      const a = covers.push({ ...base, h: (base.h + 47) % 360, l: /dunk/.test(w) ? 14 : base.l, moon: 78 }) - 1;
      const b = covers.push({ ...base, h: (base.h + 300) % 360, l: /dunk/.test(w) ? 12 : base.l, shape: base.shape === "rails" ? "train" : "rails" }) - 1;
      cover = a;
      thread.push({ who: "ai", text: "Zwei neue Varianten, die linke ist gewählt.", card: { kind: "covers", list: [a, b] } });
    } else if (/render|nochmal|take|seed|instrumental|minuten|länger|kürzer/.test(w)) {
      takes.push({ pct: 0, seed: Math.floor(Math.random() * 90000) + 10000, len: "3:10", lv: lyrics.length - 1 });
      thread.push({ who: "ai", text: "Läuft auf dem Mac. Du kannst solange weiterschreiben.", card: { kind: "take", i: takes.length - 1 } });
    } else {
      const next = clone(lyrics[lyrics.length - 1]);
      const pick = /refrain|chorus/.test(w) ? "Chorus" : /bridge/.test(w) ? "Bridge" : /zweite|verse 2/.test(w) ? "Verse 2" : "Verse 1";
      next.forEach((s) => {
        if (s.tag === pick) {
          s.lines = s.lines.join() === ALT[pick].join() ? [...V1.find((x) => x.tag === pick).lines] : [...ALT[pick]];
          s.changed = true;
        }
      });
      lyrics.push(next);
      thread.push({ who: "ai", text: `${pick} neu geschrieben, der Rest bleibt.`, card: { kind: "lyrics", i: lyrics.length - 1 } });
    }
    render();
    scrollDown();
  }, 700);
}

function scrollDown() {
  const s = $("#scroll") || document.scrollingElement;
  s.scrollTop = s.scrollHeight;
}

document.addEventListener("click", (e) => {
  const t = e.target.closest("[data-cover],[data-play],[data-say]");
  if (!t || t.disabled) return;
  if (t.dataset.cover !== undefined) cover = +t.dataset.cover;
  else if (t.dataset.play !== undefined) playing = playing === +t.dataset.play ? -1 : +t.dataset.play;
  else return say(t.dataset.say);
  render();
});
const send = () => {
  const v = $("#msg").value.trim();
  if (!v) return;
  $("#msg").value = "";
  say(v);
};
$("#send").addEventListener("click", send);
$("#msg").addEventListener("keydown", (e) => e.key === "Enter" && !e.shiftKey && (e.preventDefault(), send()));

setInterval(() => {
  const t = takes.find((x) => x.pct < 100);
  if (!t) return;
  t.pct = Math.min(t.pct + 4, 100);
  render();
}, 500);

render();
scrollDown();
