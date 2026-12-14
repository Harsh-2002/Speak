# Speak — agent instructions

## Purpose

Speak is the standalone repository for the STT application: Go UI/API, model supervisor,
Docker build files, Compose template, static assets and operational documentation. The
service runs Cohere Nano and Maya Q4_K on CPU in one container. Keep changes scoped and
preserve the public contract and privacy properties.

## Layout

- `ui/` — Go server (`main.go`), tests, static browser assets, romanization notice
- `single/run.sh` — starts Cohere (:8080), Maya (:8081) and UI (:3000), health-gates engines, stops siblings on failure
- `Dockerfile.single` — application image (Go UI + both engine runtimes)
- `Dockerfile` — optional base CrispASR engine image; build context needs the external CPU build
- `compose.yaml` — one-service deployment template (`stt`)
- `docs/RUNBOOK.md` — detailed operations, API, models, benchmarks, limitations
- `licenses/`, `ui/GOMANIZE-NOTICE.md`, `ui/static/OFL*.txt` — third-party attribution
- Model weights and runtime secrets are never committed; they live outside the repo.

## Required checks

Run from the repository root unless noted:

```bash
cd ui && go test ./... && go vet ./...
cd ..
node --check ui/static/app.js
bash -n single/run.sh
git diff --check
```

If you changed the image, also run:

```bash
docker build --network host -t l3b/stt:<version> -f Dockerfile.single .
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
- `POST /api/transcribe` is the public browser route and remains unauthenticated by owner
  request, protected by queue/per-IP/global limits and upload checks. Keep the keyed route
  authenticated; engine listeners stay loopback-only and management paths stay closed.
- Preserve model-specific language persistence and migration, Roman Hinglish output,
  browser-only history, copy/history behavior and the self-hosted fonts.
- Never expose `/v1/models`, `/inference`, `/load`, `/backends`, engine ports or secrets
  through the public UI/Caddy.

## Runtime and security constraints

- Models are mounted read-only under `/data/apps/asr/models`; keep their checksums pinned.
- Current deployment lives on the Homelab host at `/srv/compose/asr`; Caddy and DNS are
  managed in the Homelab repo. Follow `docs/RUNBOOK.md` for deployment and model notes.
- The container is read-only, non-root (UID 10001), capability-dropped, and limited to
  2 GiB memory, 1 GiB `/tmp`, and 448 pids. Keep both engines on loopback.
- Do not commit credentials, `.env` files, `secrets.env`, audio, transcripts or model
  weights. Do not add cloud ASR fallback or external font/script requests.

## Release checklist

1. Update version strings consistently in `Dockerfile.single`, `ui/Dockerfile` and
   `compose.yaml`.
2. Run all required checks above.
3. Build and smoke-test the image with both models and the keyed and browser routes.
4. Update `README.md`/`docs/RUNBOOK.md` and any checksum/version references.
5. Commit and push only the scoped changes; verify remote `HEAD`.
