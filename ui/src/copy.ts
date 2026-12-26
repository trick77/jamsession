// Every word the interface shows. English, plain, informal. The vocabulary is fixed (docs/ux.md): song, lyrics,
// style, cover, tune, recording, artist, reference. A musician's or a machine's word (BPM, seed) appears under "Details"
// only.

const lines = (n: number) => (n === 1 ? "1 line" : `${n} lines`);

export const copy = {
  wordmark: "jamsession",
  newSong: "New song",
  untitled: "No title yet",
  retry: "Try again",
  cancel: "Cancel",
  current: "Current",
  use: "Use this",
  version: (n: number) => `Version ${n}`,

  start: {
    place: "Start",
    question: "What is it about?",
    placeholder: "One sentence is enough.",
    by: "Artist",
    byOpen: "open",
    byNobody: "Leave open",
    byNew: "New artist",
    byNewLabel: "Name of a new artist",
    send: "Start the song",
    ideasLabel: "Ideas to tap",
    noArtist: "No artist",
    sheets: "Pinned references",
    inStyle: (name: string) => `in the style of "${name}"`,
    emptyTitle: "Your songs gather here",
    emptyText:
      "Write a sentence above. Title, lyrics, style and the first recording come by themselves.",
    loading: "Getting your songs.",
    loadFailed: "Your songs could not be loaded just now.",
    createFailed: "The song could not be started just now.",
  },

  song: {
    place: "Song",
    loading: "Getting the song.",
    loadFailed: "This song could not be loaded.",
    back: "Back to start",
    actionFailed: "That did not get through just now.",
    reloadFailed: "The connection is gone, what you see may be out of date.",
  },

  remove: {
    action: "Delete",
    confirm: "Really delete",
    keep: "Keep it",
    failed: "Did not work.",
  },

  artist: {
    place: "Artist",
    loading: "Getting the artist.",
    loadFailed: "This artist could not be loaded.",
    profile: "Profile",
    sound: "Sound",
    look: "Look",
    voice: "Writing voice",
    proven: "What has worked",
    noSound: "Nothing noted yet. Say below how the music should sound.",
    noLook: "Nothing noted yet. Say below how the covers should look.",
    noVoice: "Nothing noted yet. Say below how the lyrics should speak.",
    noProven: "Still empty. What works in the songs gathers here.",
    songs: "Songs",
    noSongs: "No songs yet.",
    changing: "The profile is being rewritten",
    nameTaken: "Another artist already has this name.",
    changeFailed: "That did not get through just now.",
  },

  stand: {
    label: "Where the song stands",
    none: "open",
    recording: "running",
    stale: "out of date",
    coverMaking: "in the making",
    coverChosen: "chosen",
    toCover: "To the cover",
    tuneListening: "listening",
  },

  thread: {
    typing: "The answer is being written",
    cancelAnswer: "Cancel the answer",
  },

  composer: {
    label: "Message",
    placeholder: "Say what should change",
    send: "Send",
    suggestions: "Suggestions",
    unmark: (label: string) => `Remove ${label}`,
    markOnly: "This one differently, please.",
  },

  details: {
    label: "Details",
    tempo: (bpm: number) => `${bpm} BPM`,
  },

  key: {
    major: (note: string) => `${note} major`,
    minor: (note: string) => `${note} minor`,
  },

  names: {
    what: "Names",
    forTitle: "Title for the song",
    forArtist: "Name for the artist",
    forAlbum: "Name for the album",
    artistMessage: (name: string) => `The artist is called "${name}".`,
    albumMessage: (name: string) => `The song belongs on the album "${name}".`,
  },

  // Section tags as the music model knows them, in the interface's words. Keys are lowercase.
  sections: {
    verse: "Verse",
    chorus: "Chorus",
    "pre-chorus": "Pre-chorus",
    "post-chorus": "Post-chorus",
    bridge: "Bridge",
    intro: "Intro",
    outro: "Outro",
    hook: "Hook",
    interlude: "Interlude",
    instrumental: "Instrumental",
    solo: "Solo",
  } as Record<string, string>,

  languages: {
    de: "German",
    en: "English",
    fr: "French",
    it: "Italian",
    es: "Spanish",
    gsw: "Swiss German",
  } as Record<string, string>,

  lyrics: {
    what: "Lyrics",
    first: (version: number) => `Version ${version}, first draft`,
    changed: (version: number, n: number) =>
      n === 0 ? `Version ${version}` : `Version ${version}, ${lines(n)} new`,
    lineIn: (section: string, n: number) => `${section}, line ${n}`,
    line: (n: number) => `Line ${n}`,
    markLine: (label: string) => `Mark ${label}`,
    counts: (sections: number, n: number, language: string) =>
      [
        sections === 1 ? "1 section" : `${sections} sections`,
        lines(n),
        language,
      ]
        .filter(Boolean)
        .join(", "),
    note: (section: string, note: string) => `${section}: ${note}`,
  },

  style: {
    what: "Style",
    fromSheet: (version: string, name: string) =>
      `${version}, after the reference: ${name}`,
  },

  sheet: {
    what: "Reference",
    sources: "Read up at",
    fromKnowledge: "From what the model knows, the web was not searched.",
    guess: "A guess: the model does not know this well.",
    search: "Search the web",
    searchAgain: "Search again",
    searching: "Searching the web",
    noSearch: "Web search is not set up here.",
    nothingFound: "The web had nothing on this.",
    searchFailed: "The search did not get through just now.",
    save: "Pin",
    saved: "Pinned",
  },

  cover: {
    what: "Cover",
    picture: (summary: string) => (summary ? `Cover: ${summary}` : "The cover"),
    making: "The cover is being made",
    cancel: "Cancel the cover",
    cancelled: "This cover was cancelled.",
    failed: "The cover did not work out.",
    retryMessage: "Please try the cover again.",
    misspelt: (read: string, lettering: string) =>
      read
        ? `The picture says "${read}" instead of "${lettering}".`
        : `The lettering "${lettering}" is missing from the picture.`,
    fixLettering: "Fix the lettering",
    fixLetteringMessage: (read: string, lettering: string) =>
      read
        ? `The cover says "${read}" instead of "${lettering}". Please fix the lettering.`
        : `The lettering "${lettering}" is missing from the cover. Please add it.`,
    about: (number: number, text: string) => `Cover ${number}: ${text}`,
    titleChanged: "The title has changed.",
    retitle: "Update the title",
    retitleMessage: (title: string) =>
      `The title is now "${title}". Please update the lettering on the cover.`,
    noLettering: "No lettering",
    noLetteringMessage: "Please make the cover without lettering.",
    madeBy: (model: string) => `Painted by ${model}`,
  },

  tune: {
    what: "Tune",
    drop: "Drop it, and the song follows its tune",
    dropHint: "Only the melody is taken. Lyrics and style stay your own.",
    add: "Add a tune",
    addHint: "Pick a recording whose melody the song should follow",
    remove: (name: string) => `Remove the tune ${name}`,
    notAudio: "That is not a recording. Try an audio file, an MP3 for example.",
    tooLarge: "That file is too large. Up to 100 MB works.",
    brokeOff: "The recording did not arrive whole.",
    tooLate:
      "The song went on without that recording. Send it again if you still want its tune.",
    sending: (name: string) => `Sending "${name}"…`,
    // The song is there already, its tune is not.
    startFailed: "The song has started, but the tune did not get through.",
    startWithout: "Go on without it",
    listening: "Listening to the tune…",
    listeningNote: "You can leave the page, nothing gets lost.",
    heldUp:
      "The recording waits for it. Stop, and it is recorded without this tune.",
    away: "The Mac is asleep, it listens as soon as it wakes. You can leave the page, nothing gets lost.",
    loading: "The Mac is getting ready and listens in a moment.",
    stop: "Stop",
    follows:
      "New recordings follow its melody, with the song's own lyrics and style.",
    without: "Record without it",
    // Why is in the note the server adds.
    failed: "The song does not follow this one.",
    another: "Pick another recording",
    cancelled: (name: string) => `Stopped listening to "${name}".`,
    // How it sounds, for someone who cannot name a tempo or a key.
    pace: {
      slow: "slow",
      ratherSlow: "rather slow",
      medium: "neither slow nor fast",
      ratherFast: "rather fast",
      fast: "fast",
    },
    minor: "in a minor key",
    major: "in a major key",
    octaves: (n: number) => {
      if (n === 0) return "Sung as high as in the recording.";
      const by = Math.abs(n) === 1 ? "1 octave" : `${Math.abs(n)} octaves`;
      return `Sung ${by} ${n > 0 ? "higher" : "lower"} than in the recording.`;
    },
    pitch: "How high it is sung",
    lower: "Sing it lower",
    higher: "Sing it higher",
  },

  progress: {
    what: "Progress",
    steps: {
      plan: "writing the plan",
      music: "recording",
      polish: "polishing",
    },
    runs: "Running",
    waits: "Waiting",
    running: (n: number, of: number) =>
      `Recording ${n} of ${of}. You can keep writing meanwhile.`,
    queued: "It starts in a moment. You can leave the page, nothing gets lost.",
    away: "The Mac is asleep, it goes on as soon as it wakes. You can leave the page, nothing gets lost.",
    loading: "The Mac is getting ready and records in a moment.",
    tune: "It starts once the tune has been listened to. You can leave the page, nothing gets lost.",
    plan: (of: number) =>
      of === 1
        ? "One recording is being made."
        : `${of} recordings one after the other, I show you the best one first.`,
    ahead: (n: number) =>
      n === 1
        ? "One more recording is waiting in the queue."
        : `${n} more recordings are waiting in the queue.`,
  },

  recording: {
    cancelled: "This recording was cancelled.",
    failed: "The recording did not work out.",
    restCancelled: "The rest was cancelled.",
    restFailed: "The rest did not work out.",
    retryMessage: "Please record again.",
  },

  take: {
    what: "Recording",
    name: (n: number) => `Recording ${n}`,
    of: (n: number, of: number) => `${n} of ${of}`,
    best: (of: number) => `The best of ${of}`,
    play: (name: string) => `Play ${name}`,
    seek: "Jump to a moment",
    markMoment: "Mark this moment",
    markMomentHint: "Notes the moment that is playing for your message",
    moment: (n: number, at: string) => `Recording ${n}, at ${at}`,
    fromHere: "New from here",
    fromHereHint:
      "Keeps the recording up to this moment and records the rest anew",
    fromHereMessage: "Record anew from here.",
    retake: (sub: string, at: string) => `${sub}, new from ${at}`,
    readAlong: "Read along",
    lines: "Lyrics to read along",
    unsung: "not sung",
    listening: "Listening for where each line is sung.",
    rating: "Rating",
    keep: "Keep",
    drop: "Drop",
    others: (n: number) => `Listen to ${n} more`,
    compare: "Compare",
    comparing: "Compare is on: switching keeps the same moment in the song.",
    download: "Download",
    // By model.ts's Staleness.
    stale: {
      lyrics: "no longer matches the lyrics",
      style: "no longer matches the style",
      noTune: "does not follow the tune",
      otherTune: "follows another tune",
      tuneOff: "still follows the tune you took off",
      higher: "sings the tune higher than it is set now",
      lower: "sings the tune lower than it is set now",
    },
    recordAgain: "Record again",
    recordAgainMessage: "Please record again.",
    again: "Being recorded again",
    details: (length: string, seed: number, values: string) =>
      [length, `Seed ${seed}`, values].filter(Boolean).join(", "),
  },

  note: {
    what: "Note",
  },

  player: {
    region: "Now playing",
    playing: (title: string, take: string) => `${title}, ${take}`,
    play: "Play",
    pause: "Pause",
  },
};
