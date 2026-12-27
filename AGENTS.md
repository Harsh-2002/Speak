# Speak — agent instructions

## Purpose

Speak is the standalone repository for the Speak application: Go UI/API, model supervisor,
Docker build files, Compose template, static assets and operational documentation. The
service runs Cohere Nano and Maya Q4_K on CPU in one container, with optional
browser-only TinyASR in a short-lived subprocess. Keep changes scoped and
preserve the public contract and privacy properties.

## Layout

- `backend/` — Go server (`main.go`), tests, build script and romanization notice
- `frontend/` — browser HTML/CSS/JS, fonts, icons and embed package
- `single/run.sh` — starts Cohere (:8080), Maya (:8081) and UI (:3000), health-gates engines, stops siblings on failure
- `Dockerfile` — multi-stage application image (Go UI + CrispASR-based engine runtime)
- `compose.yaml` — one-service deployment template (`speak`)
- `docs/RUNBOOK.md` — detailed operations, API, models, benchmarks, limitations
- `licenses/`, `backend/GOMANIZE-NOTICE.md`, `frontend/OFL*.txt` — third-party attribution
- Model weights and runtime secrets are never committed; they live outside the repo.

## Required checks

Run from the repository root unless noted:

```bash
go test ./...
go vet ./...
node --check frontend/app.js
bash -n single/run.sh
git diff --check
```

If you changed the image, also run:

```bash
docker build --network host -t speak:<version> .
```

Run the built container against pinned read-only models and verify health and representative
Cohere and Maya requests before considering a deployment complete. Do not add model weights
or secrets to Git, build layers, tests, logs or chat.

## API and UI contract

- `POST /v1/transcribe` is the only public transcription path. Missing `model` means
  `cohere`. `model=maya` supports `language=hinglish|hi`, Roman JSON/text output and rejects
  `language=en`. Do not resurrect `/v1/audio/transcriptions`.
- Cohere supports its 14-language list; Maya is Hindi/Hinglish only. Missing/legacy/
  incompatible Maya language values fall back to `hi`.
- `POST /api/transcribe` is the public browser route and remains public by design, protected by queue/per-IP/global limits and upload checks. Keep the keyed route
  authenticated; engine listeners stay loopback-only and management paths stay closed.
- Preserve model-specific language persistence and migration, Roman Hinglish output,
  browser-only history, copy/history behavior and the self-hosted fonts.
- TinyASR lists only languages from installed pinned packs. It uses
  voice-activity detection. Keep it out of the keyed route and do not change
  the Cohere default.
- `/api/live` provides temporary browser mic previews for supported models.
  Keep it same-origin, bounded, and independent of the final queue. Only save
  the final transcript. Failed previews must never stop or discard a recording.
- Never expose `/v1/models`, `/inference`, `/load`, `/backends`, engine ports or secrets
  through the public UI or reverse proxy.

## Ask Lab voice relay

- `POST /v1/voice/requests` is optional and owner-keyed; keep the existing Shortcut contract (`id` + `text`, JSON), `202` acknowledgement after durable save, and Speak model routes unchanged.
- Outbound notification bodies are converted to plain text before delivery (Markdown emphasis/headings/links/code fences stripped; line breaks, lists and Unicode preserved; trimmed to 420 runes after conversion). Keep the full reply in OpenCode; ordinary acknowledgements and errors stay clear.
- Assistant chat state lives in `session.json` in the voice state directory. Only an authoritative OpenCode 404 `SessionNotFoundError` may trigger recreation; use persisted idempotent session IDs and `msg_voice_<request-id>` message IDs. Never replay a submitted or outcome-uncertain request to a replacement chat; notify that completion could not be verified and route fresh requests to the replacement.
- `SPEAK_VOICE_SESSION` is the operator override and takes precedence over stale persisted replacements on restart. Preserve the notification channel (Home Assistant companion) and existing assistant agent/model/workspace configuration.
- Run `go test ./...` for the voice/session/notification tests; integration checks must use isolated temporary sessions/state and delete only the temporary OpenCode sessions they create.

## Runtime and security constraints

- Models are mounted read-only under `/var/lib/speak/models`; keep their checksums pinned.
- Deployment-specific host paths, reverse-proxy config and DNS are kept outside this
  repository; the examples here are generic. Follow `docs/RUNBOOK.md` for deployment and
  model notes. The `crispasr:0.8.57-cpu` CrispASR base image is an external prerequisite;
  the repo has one application Dockerfile.
- The container is read-only, non-root (UID 10001), capability-dropped, and limited to
  2 GiB memory, 1 GiB `/tmp`, and 448 pids. Keep both engines on loopback.
- Do not commit credentials, `.env` files, `secrets.env`, audio, transcripts or model
  weights. Do not add cloud ASR fallback or external font/script requests.

## Release checklist

1. Update version strings consistently in `Dockerfile` and `compose.yaml`.
2. Run all required checks above.
3. Build and smoke-test the image with both models and the keyed and browser routes.
4. Update `README.md`/`docs/RUNBOOK.md` and any checksum/version references.
5. Commit and push only the scoped changes; verify remote `HEAD`.
