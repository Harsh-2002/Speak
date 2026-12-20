# Speak — self-hosted CPU speech-to-text

Speak is a self-hosted speech-to-text service with a public voice-notes web UI and an
authenticated transcription API. Two stable CPU models run inside the main `speak`
container, with an optional experimental English-only model in a separate container:

- **Cohere Nano** — fast multilingual default (14 languages, no Hindi)
- **Maya** — Hindi/Hinglish with Roman-script output
- **Kirinki 110M (experimental)** — separate CPU container, English-only speed test;
  not the default and not part of the stable path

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

   kirinki container (internal network :8000, experimental)
     └─ Kirinki-110M ONNX INT8 CPU adapter
```

- The Go UI is the only ingress. The bundled engines listen only on container loopback;
  the optional Kirinki container is reachable only on the private `voice` network.
- Browser history lives in IndexedDB; no server-side transcript store.
- Models are mounted read-only from `/var/lib/speak/models`; they are not in this repo.
- The supervised layout (`single/run.sh`) starts the two bundled engines, waits for health,
  then starts the UI. If any bundled process exits, the container stops and Docker restarts
  it. Kirinki is deliberately optional: if `KIRINKI_URL` is empty, `model=kirinki` returns
  503 while Cohere and Maya continue normally.

## Layout

- `backend/` — Go API/UI server, tests, build script and romanization notice
- `frontend/` — HTML/CSS/JS, fonts, icons and the embedded asset package
- `single/run.sh` — model/UI process supervisor
- `Dockerfile` — multi-stage Speak application image (Go UI + CrispASR-based engine runtime)
- `experimental/kirinki/` — separate experimental ONNX CPU adapter container
- `compose.yaml` — two-service deployment template (`speak` + optional `kirinki`)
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
| Kirinki 110M ONNX INT8 (experimental) | separate Python/ORT adapter | `kirinki/{encoder.int8.onnx,decoder.onnx,joint_decision.onnx,mel_frontend.npz,parakeet_vocab.json}` | 184.1 MiB | HF revision `53cffce9c6a4825ea5e9a99f9ad7b4d951f12012` |

Model files are pinned deployment data, not repository contents. Maya’s Q4_K was
quantized from an F16 GGUF of `maya-research/maya-transcribe` revision
`a7acd1a9e0a2476114e7456ef42a71fc3344fdb1`; the Q8 model and old rollback images are not
kept in the current deployment. Kirinki is English-only, experimental, and licensed
CC BY 4.0 (derived from NVIDIA Parakeet); see `experimental/kirinki/README.md` and
`THIRD_PARTY_NOTICES.md`.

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
- `model` — `cohere` (default when omitted), `maya`, or experimental `kirinki`
- `language` — Cohere: `en`, `fr`, `de`, `it`, `es`, `pt`, `el`, `nl`, `pl`, `zh`, `ja`,
  `ko`, `vi`, `ar`; Maya: `hinglish` or `hi` (missing/auto falls back to `hi`);
  Kirinki: English only (`en`, or empty/`auto`)
- `response_format` — `json` or `text` (Cohere supports its full runtime format list;
  Maya and Kirinki support JSON and text)

Maya returns Roman-script output. Maya English is not offered; use Cohere. Kirinki is an
optional experimental English-only model; it is not the default and does not replace
Cohere or Maya. The old `/v1/audio/transcriptions` endpoint is removed. Engine management
paths are not exposed.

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
`crispasr:0.8.57-cpu` CrispASR CPU base image, and the model files present on the host.
The base image is an external prerequisite; the repository contains the Speak Dockerfile
and the experimental Kirinki adapter Dockerfile, and does not include CrispASR binaries or
model weights.

```bash
# Tests and checks (from repo root)
go test ./...
go vet ./...
node --check frontend/app.js
node --check frontend/stats.js
node --check frontend/theme.js
bash -n single/run.sh

# Application image (CrispASR base image must exist locally)
docker build --network host -t speak:1.8.0 .

# Experimental Kirinki adapter image (models are mounted at runtime; not in image)
docker build --network host -f experimental/kirinki/Dockerfile -t speak-kirinki:0.1.0 .
```

## Deployment

The `compose.yaml` template runs `speak` on the external `proxy` network plus the optional
experimental `kirinki` service on the private external `voice` network (`docker network
create --internal voice`). Both mount `${SPEAK_MODELS_DIR:-/var/lib/speak/models}:/models:ro`
and read the same runtime secrets (`SPEAK_ENGINE_API_KEYS` is shared as
`CRISPASR_API_KEYS` to the engines; `SPEAK_UI_API_KEY` is Speak's upstream key). Set
`KIRINKI_MODEL_DIR=/models/kirinki` and place the model files under
`${SPEAK_MODELS_DIR}/kirinki/`.

Runtime secrets:

```dotenv
SPEAK_ENGINE_API_KEYS=<comma-separated 64-hex engine keys>
SPEAK_UI_API_KEY=<64-hex UI upstream key>
```

Copy `.env.example` to a protected `.env` or pass an env file; never commit it. Deploy
behind your own reverse proxy at `speak.example.com` (dummy URL; replace it with your
domain). Host-specific deployment details are intentionally kept outside this repository.

Image version: `speak:1.8.0`; experimental adapter `speak-kirinki:0.1.0` (see
`Dockerfile`/`compose.yaml`).
