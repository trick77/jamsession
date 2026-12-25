# jamsession

Songs from a chat: lyrics, cover and renders refined in conversation. `backend/`: Go on ship's kit, embeds `ui/`.

## Git
- Commit subjects + PR titles: Go style `area: what` (`backend: …`, `ui: …`), gated by ship; release notes list them by area.
- Fresh clone: `make hooks` before the first push (no Makefile: `go run github.com/trick77/ship@master hooks`; check, conform and init install it too); without the pre-push hook a push skips the gate.

## Shape
- App on a Raspberry Pi (arm64 image), renders on the Mac by a native worker (no Metal in Docker). The Pi calls
  the worker (direction as in scener), plain HTTP, no token, no TLS (owner: "läuft im LAN und braucht keine
  absicherung"). Worker: thin proxy before `acemusic` (localhost only), no state of its own.
- Audience: enthusiasts without music or mixing experience (owner). `docs/ux.md` binds every screen. No
  publishing features (owner: "ohne publishing aspekte").
- `align/` (Python, `uv`, started by the worker, Apple Silicon only): Whisper says THAT a line is sung, forced
  alignment says WHEN; Whisper's own line starts are off by 1-4 s on singing. mlx-whisper, not faster-whisper
  (2 s against 35 s per take, same words). Full mix is enough: vocal stem moved starts by ≤ 0.06 s.
- `acemusic` continues a take from a point only for songs of its Flash model, one at a time, and cancels a
  running song it is asked to retake: the worker refuses that first.
- Parts meet only in `backend/internal/api` and `backend/internal/workerapi`; build and test against those.
- Out leaves MP3 320 only, tagged, timed lyrics as SYLT: `../music` plays them, M4A has no common field for it.
- LLMs through `toolkit/llmwire`, by role: chat `glm-5.3-flash`, writing (lyrics, style, names) a Claude model.
- Studio prompts come from `../music/backend/internal/studio`, which loses them later; never import from there.
- Pi: no heavy work, no model, no audio or image processing.
- Nothing encrypted (owner): SQLite in the clear, unlike scener.
- No sign-in (owner): Caddy lets in the LAN only (`LAN_CIDR`). Never publish the app's port.
- Kit over hand-rolled (missing → add to kit).
- Stored names never carry the product's name (database file, env vars, tables): a rename then touches no data.
- DB: `docs/schema.md`, generated (`SCHEMADOC_UPDATE=1 go test ./... -run TestSchemaDoc` in `backend/`). `0001`
  may still change until the first release, never after.

## UI
- Direction: `docs/mockups/chat-e.html` (owner's pick): one song is one conversation, the page takes its colour
  from the chosen cover. Not the family's Warm Editorial tokens.
- Wordmark `jamsession`, lowercase, one word.
- Feature reference is Suno, not its look or flow (owner: "optisch und UX sehr schlecht gemacht").
