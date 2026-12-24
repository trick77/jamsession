# jamsession

Songs from a chat: lyrics, cover and renders refined in conversation. `backend/`: Go on ship's kit, embeds `ui/`.

## Git
- Commit subjects + PR titles: Go style `area: what` (`backend: …`, `ui: …`), gated by ship; release notes list them by area.
- Fresh clone: `make hooks` before the first push (no Makefile: `go run github.com/trick77/ship@master hooks`; check, conform and init install it too); without the pre-push hook a push skips the gate.

## Shape
- App on a Raspberry Pi (arm64 image), renders on the Mac by a native worker (no Metal in Docker). Worker not built
  yet; how the Pi reaches it (TLS pin or not) is undecided.
- Pi: no heavy work, no model, no audio or image processing.
- Nothing encrypted (owner): SQLite in the clear, unlike scener.
- No sign-in (owner): Caddy lets in the LAN only (`LAN_CIDR`). Never publish the app's port.
- Kit over hand-rolled (missing → add to kit).
- Stored names never carry the product's name (database file, env vars, tables): a rename then touches no data.
- DB: `docs/schema.md`, generated (`SCHEMADOC_UPDATE=1 go test ./... -run TestSchemaDoc` in `backend/`). `songs` in
  0001 is a placeholder: replace the migration before the first release, never after.

## UI
- Direction: `docs/mockups/chat-e.html` (owner's pick): one song is one conversation, the page takes its colour
  from the chosen cover. Not the family's Warm Editorial tokens.
- Wordmark `jamsession`, lowercase, one word.
- Feature reference is Suno, not its look or flow (owner: "optisch und UX sehr schlecht gemacht").
