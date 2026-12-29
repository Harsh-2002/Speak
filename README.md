# Speak — self-hosted CPU speech-to-text

Speak is a self-hosted speech-to-text service with a public voice-notes web UI and an
authenticated transcription API. It runs two CPU models in one container:

- **Cohere Nano** — fast multilingual default (14 languages, no Hindi)
- **Maya** — Hindi/Hinglish with Roman-script output

For the optional owner-only voice command endpoint and iPhone handoff, see
[Ask Lab](docs/ASK-LAB.md).

The service is designed for a small CPU-only host. No GPU, cloud ASR fallback, or
server-side transcript storage is used.

## Architecture

```text
Browser UI / API client
          │
          ▼
   Caddy (TLS + access)
          │
          ▼
   speak container (:3000 UI)
     ├─ Go UI / API proxy
     ├─ Cohere engine  (127.0.0.1:8080, cohere_v2)
     └─ Maya engine    (127.0.0.1:8081, qwen3)
```

- The Go UI is the only ingress. Both model engines listen only on container loopback.
- Browser history lives in IndexedDB; no server-side transcript store.
- Models are mounted read-only from `/var/lib/speak/models`; they are not in this repo.
- The supervised layout (`single/run.sh`) starts both engines, waits for health, then
  starts the UI. If any process exits, the container stops and Docker restarts it.

## Layout

- `backend/` — Go API/UI server, tests, build script and romanization notice
- `frontend/` — HTML/CSS/JS, fonts, icons and the embedded asset package
- `single/run.sh` — model/UI process supervisor
- `Dockerfile` — single multi-stage application image
- `compose.yaml` — deployment template
- `docs/RUNBOOK.md` — detailed operations, models, benchmarks and limitations
- `licenses/` and notices — third-party attribution

## Features

- Voice recording, upload, progress/queue feedback, copy, download, delete/undo, search,
  export/import, and browser-only history
- Model selector with model-specific language choices
- Self-hosted Inter and Noto Sans Devanagari fonts; no external asset requests
- Public aggregate `/stats` dashboard and JSON `/api/stats`
- Keyed API with Bearer authentication
- 64 MB / 10 minute browser upload cap, per-IP/global quotas, and a bounded queue
- Read-only, non-root, capability-dropped container; 2 GiB memory limit by default

## Models and checksums

| Model | Runtime | File | Size | SHA-256 |
|---|---|---|---:|---|
| Cohere Nano Q4_K | CrispASR `cohere_v2` | `nano-q4.gguf` | 271 MiB | `8371a9b6f043166d2775094de78bf070f949959abb5739be247c5300b8deb3b6` |
| Maya Q4_K | CrispASR `qwen3` | `maya-transcribe-q4_k.gguf` | 602 MiB | `1abbd18d5bb5f23d91dc2d3a792088aa89052b8cdaa1b15ef54fd8e404d545ac` |
| Silero VAD v6.3.0 | CrispASR | `ggml-silero-v6.3.0.bin` | 865 KiB | `93ecafbf3a42360a17ae2149ed24745587ce599d981c386ea48ab6fabcffdbd1` |

Model files are pinned deployment data, not repository contents. Maya’s Q4_K was
quantized from an F16 GGUF of `maya-research/maya-transcribe` revision
`a7acd1a9e0a2476114e7456ef42a71fc3344fdb1`; the Q8 model and old rollback images are not
kept in the current deployment.

See [`docs/RUNBOOK.md`](docs/RUNBOOK.md) for the full operational history, benchmarks,
dataset notes and model conversion details.

## API

### Keyed transcription endpoint

```text
POST https://speak.example.com/v1/transcribe
Authorization: Bearer <key>
Content-Type: multipart/form-data
```

Form fields:

- `file` — audio file
- `model` — `cohere` (default when omitted) or `maya`
- `language` — Cohere: `en`, `fr`, `de`, `it`, `es`, `pt`, `el`, `nl`, `pl`, `zh`, `ja`,
  `ko`, `vi`, `ar`; Maya: `hinglish` or `hi` (missing/auto falls back to `hi`)
- `response_format` — `json` or `text` (Cohere supports its full runtime format list;
  Maya supports JSON and text)

Maya returns Roman-script output. Maya English is not offered; use Cohere. The old
`/v1/audio/transcriptions` endpoint is removed. Engine management paths are not exposed.

```bash
curl -s https://speak.example.com/v1/transcribe \
  -H "Authorization: Bearer $SPEAK_API_KEY" \
  -F "file=@voice-note.m4a" \
  -F "model=cohere" \
  -F "language=en" \
  -F "response_format=text"
```

```bash
curl -s https://speak.example.com/v1/transcribe \
  -H "Authorization: Bearer $SPEAK_API_KEY" \
  -F "file=@voice-note.m4a" \
  -F "model=maya" \
  -F "language=hinglish" \
  -F "response_format=text"
```

### Browser API

`POST /api/transcribe` is intentionally public and rate-limited, matching the public UI.
It accepts `file`, `model`, `language`, and `vad`; the server inserts the engine key.

### Shortcut menu

For an Apple Shortcut, add a `Choose from Menu` after recording:

- `English` → `model=cohere`, `language=en`
- `Hinglish / Hindi` → `model=maya`, `language=hinglish`

Both branches post to `/v1/transcribe` with `response_format=text` and copy the returned
text. Failed or missing auth returns 401; use a dedicated key from your password manager.

## Build and test

Requirements: Go 1.27+, Node (for `node --check`), Bash, Docker with a local
`crispasr:0.8.57-cpu` local CrispASR image, and the model files present on the host.
The CrispASR image is a build-time source for the runtime binaries; the final image
starts from pinned `debian:trixie-slim`, adds a minimal FFmpeg build, and does not
include model weights. CrispASR binaries are not in this repository.

```bash
# Tests and checks (from repo root)
go test ./...
go vet ./...
node --check frontend/app.js
bash -n single/run.sh

# Application image (CrispASR base image must exist locally)
docker build --network host -t speak:1.8.3 .
```

## Deployment

The `compose.yaml` template runs one service (`speak`) on an external `proxy` network,
mounts `${SPEAK_MODELS_DIR:-/var/lib/speak/models}:/models:ro`, and reads two runtime
secrets:

```dotenv
SPEAK_ENGINE_API_KEYS=<comma-separated 64-hex engine keys>
SPEAK_UI_API_KEY=<64-hex UI upstream key>
```

Copy `.env.example` to a protected `.env` or pass an env file; never commit it. Deploy
behind your own reverse proxy at `speak.example.com` (dummy URL; replace it with your
domain). Host-specific deployment details are intentionally kept outside this repository.

Image version: `speak:1.8.3` (see `Dockerfile`/`compose.yaml`).

The browser offers the installed **TinyASR** packs as language and script
choices. The complete 37-pack installation gives 94 choices. Cohere Nano
remains the default; use Maya for Roman Hindi or Hinglish.

TinyASR shows a live preview while recording. Cohere Nano and Maya return
the transcript after you stop by default. Settings shows what the selected
model supports. TinyASR's preview grows in the notes feed while the recorder
stays in reach. Only the final transcript is saved.
The browser checks transcription availability before opening the microphone
and shows the reason and suggested wait if it cannot start.
