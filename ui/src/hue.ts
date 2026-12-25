// Colours without a cover: a hue derived from a name or an id, the same one every time.

// FNV-1a over the UTF-16 units, then mixed once more (murmur3's finalizer): ids that differ in their last
// character only must not land on neighbouring hues.
export function hash(text: string): number {
  let h = 2166136261;
  for (let i = 0; i < text.length; i++) {
    h ^= text.charCodeAt(i);
    h = Math.imul(h, 16777619);
  }
  h ^= h >>> 16;
  h = Math.imul(h, 0x85ebca6b);
  h ^= h >>> 13;
  h = Math.imul(h, 0xc2b2ae35);
  h ^= h >>> 16;
  return h >>> 0;
}

// 0 to 359.
export function hueOf(text: string): number {
  return hash(text) % 360;
}

// A song's page takes the hue the server names: its cover's, else its artist's. Where it names none (-1), one
// derived from the artist, so an artist's songs share a colour; without an artist from the song itself.
export function pageHue(song: {
  id: string;
  artist: string;
  hue: number;
}): number {
  return song.hue >= 0 ? song.hue : hueOf(song.artist || song.id);
}

// An artist's page and the Start take the artist's hue, or one derived from the name where none is chosen.
export function artistHue(artist: { name: string; hue: number }): number {
  return artist.hue >= 0 ? artist.hue : hueOf(artist.name);
}

// A library tile is coloured by its picture: the cover's hue once the song has one, else the placeholder's.
export function tileHue(song: {
  id: string;
  coverId: string;
  hue: number;
}): number {
  return song.coverId && song.hue >= 0 ? song.hue : hueOf(song.id);
}
