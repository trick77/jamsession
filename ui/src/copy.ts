// Every word the interface shows. German, Swiss spelling, informal. The vocabulary is fixed (docs/ux.md): Song,
// Text, Stil, Cover, Aufnahme, Künstler. A musician's or a machine's word (BPM, Seed) appears under "Details" only.

const lines = (n: number) => (n === 1 ? "1 Zeile" : `${n} Zeilen`);

export const copy = {
  wordmark: "jamsession",
  newSong: "Neuer Song",
  untitled: "Noch ohne Titel",
  retry: "Nochmal versuchen",
  cancel: "Abbrechen",
  current: "Aktuell",
  use: "Übernehmen",
  version: (n: number) => `Fassung ${n}`,

  start: {
    place: "Start",
    question: "Worum soll es gehen?",
    placeholder:
      "Ein Satz reicht. Zum Beispiel: der letzte Nachtzug nach Chur.",
    by: "von wem?",
    byOpen: "noch offen",
    byNobody: "Noch offen",
    byNew: "Neuer Künstler",
    byNewLabel: "Name eines neuen Künstlers",
    send: "Song beginnen",
    ideasLabel: "Ideen zum Antippen",
    ideas: [
      "Der letzte Nachtzug nach Chur",
      "Ein Geburtstagslied für Oma Trudi",
      "Sonntagmorgen, niemand muss irgendwohin",
    ],
    noArtist: "Ohne Künstler",
    emptyTitle: "Hier sammeln sich deine Songs",
    emptyText:
      "Schreib oben einen Satz. Titel, Text, Stil und die erste Aufnahme entstehen von selbst.",
    loading: "Deine Songs werden geholt.",
    loadFailed: "Deine Songs liessen sich gerade nicht holen.",
    createFailed: "Der Song liess sich gerade nicht beginnen.",
  },

  song: {
    place: "Song",
    loading: "Der Song wird geholt.",
    loadFailed: "Dieser Song liess sich nicht holen.",
    back: "Zum Start",
    actionFailed: "Das ist gerade nicht angekommen.",
    reloadFailed: "Die Verbindung ist weg, der Stand ist vielleicht alt.",
  },

  remove: {
    action: "Löschen",
    confirm: "Wirklich löschen",
    keep: "Doch nicht",
    failed: "Ging nicht.",
  },

  stand: {
    label: "Stand des Songs",
    none: "noch offen",
    recording: "läuft",
    stale: "passt nicht mehr",
  },

  thread: {
    typing: "Die Antwort wird geschrieben",
    cancelAnswer: "Antwort abbrechen",
  },

  composer: {
    label: "Nachricht",
    placeholder: "Sag, was sich ändern soll",
    send: "Senden",
    suggestions: "Vorschläge",
    unmark: (label: string) => `${label} entfernen`,
    markOnly: "Das hier bitte anders.",
  },

  details: {
    label: "Details",
    tempo: (bpm: number) => `${bpm} BPM`,
  },

  key: {
    major: (note: string) => `${note}-Dur`,
    minor: (note: string) => `${note}-Moll`,
  },

  names: {
    what: "Namen",
    forTitle: "Titel für den Song",
    forArtist: "Name für den Künstler",
    artistMessage: (name: string) => `Der Künstler soll «${name}» heissen.`,
  },

  // Section tags as the music model knows them, in the interface's words. Keys are lowercase.
  sections: {
    verse: "Strophe",
    chorus: "Refrain",
    "pre-chorus": "Vor-Refrain",
    "post-chorus": "Nach-Refrain",
    bridge: "Bridge",
    intro: "Intro",
    outro: "Outro",
    hook: "Hook",
    interlude: "Zwischenspiel",
    instrumental: "Instrumental",
    solo: "Solo",
  } as Record<string, string>,

  languages: {
    de: "Deutsch",
    en: "Englisch",
    fr: "Französisch",
    it: "Italienisch",
    es: "Spanisch",
    gsw: "Schweizerdeutsch",
  } as Record<string, string>,

  lyrics: {
    what: "Text",
    first: (version: number) => `Fassung ${version}, erster Entwurf`,
    changed: (version: number, n: number) =>
      n === 0 ? `Fassung ${version}` : `Fassung ${version}, ${lines(n)} neu`,
    lineIn: (section: string, n: number) => `${section}, Zeile ${n}`,
    line: (n: number) => `Zeile ${n}`,
    markLine: (label: string) => `${label} markieren`,
    counts: (sections: number, n: number, language: string) =>
      [
        sections === 1 ? "1 Abschnitt" : `${sections} Abschnitte`,
        lines(n),
        language,
      ]
        .filter(Boolean)
        .join(", "),
    note: (section: string, note: string) => `${section}: ${note}`,
  },

  style: {
    what: "Stil",
  },

  progress: {
    what: "Fortschritt",
    steps: {
      plan: "schreibt den Plan",
      music: "nimmt auf",
      polish: "poliert",
    },
    runs: "Läuft",
    waits: "Wartet",
    running: (n: number, of: number) =>
      `Aufnahme ${n} von ${of}. Du kannst solange weiterschreiben.`,
    queued:
      "Gleich geht es los. Du kannst die Seite ruhig verlassen, es geht nichts verloren.",
    away: "Der Mac schläft, es geht weiter, sobald er wach ist. Du kannst die Seite ruhig verlassen, es geht nichts verloren.",
    loading: "Der Mac macht sich bereit, gleich nimmt er auf.",
    plan: (of: number) =>
      of === 1
        ? "Eine Aufnahme wird gemacht."
        : `${of} Aufnahmen nacheinander, die beste zeige ich dir zuerst.`,
    ahead: (n: number) =>
      n === 1
        ? "Eine weitere Aufnahme wartet in der Schlange."
        : `${n} weitere Aufnahmen warten in der Schlange.`,
  },

  recording: {
    cancelled: "Diese Aufnahme wurde abgebrochen.",
    failed: "Die Aufnahme hat nicht geklappt.",
    restCancelled: "Der Rest wurde abgebrochen.",
    restFailed: "Der Rest hat nicht geklappt.",
    retryMessage: "Bitte nochmal aufnehmen.",
  },

  take: {
    what: "Aufnahme",
    name: (n: number) => `Aufnahme ${n}`,
    of: (n: number, of: number) => `${n} von ${of}`,
    best: (of: number) => `Die beste von ${of}`,
    play: (name: string) => `${name} abspielen`,
    seek: "Zu einer Stelle springen",
    markMoment: "Stelle markieren",
    markMomentHint: "Merkt die Stelle, die gerade läuft, für deine Nachricht",
    moment: (n: number, at: string) => `Aufnahme ${n}, bei ${at}`,
    rating: "Bewertung",
    keep: "Behalten",
    drop: "Weg",
    others: (n: number) => `${n} weitere anhören`,
    compare: "Vergleichen",
    comparing:
      "Vergleichen ist an: beim Wechseln bleibt die Stelle im Song dieselbe.",
    download: "Herunterladen",
    staleLyrics: "passt nicht mehr zum Text",
    staleStyle: "passt nicht mehr zum Stil",
    recordAgain: "Neu aufnehmen",
    recordAgainMessage: "Bitte neu aufnehmen.",
    again: "Wird neu aufgenommen",
    details: (length: string, seed: number, values: string) =>
      [length, `Seed ${seed}`, values].filter(Boolean).join(", "),
  },

  note: {
    what: "Hinweis",
  },

  player: {
    region: "Was gerade läuft",
    playing: (title: string, take: string) => `${title}, ${take}`,
    play: "Abspielen",
    pause: "Pause",
  },
};
