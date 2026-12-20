# Speak operations runbook

Canonical runbook for the standalone Speak repository. Deployment-specific reverse-proxy,
DNS and host configuration is kept outside this repository.

CPU-only speech-to-text with a public voice-notes UI and one keyed direct API. One native
Compose stack runs the UI and two bundled engines in the main `speak` container; an
optional experimental English-only Kirinki adapter runs in a separate private container.
No GPU dependency.

- UI: `https://speak.example.com` (public, no login, rate-limited)
- Direct API: `POST https://speak.example.com/v1/transcribe` (public, Bearer key required; `model=cohere` default, `model=maya`, or experimental `model=kirinki`)
- Stack: native Compose at `/opt/speak` · main `speak` container running the UI and both
  bundled engines on container loopback (`127.0.0.1:8080` Cohere, `127.0.0.1:8081` Maya);
  optional `kirinki` container on the private `voice` network only (`kirinki:8000`)
- Images: `speak:1.8.0` (built on `crispasr:0.8.57-cpu` with static UI binary and shell
  supervisor) and experimental `speak-kirinki:0.1.0` (Python 3.12 + ONNX Runtime CPU + ffmpeg)
- Runtime: CrispASR 0.8.57 CPU build with `cohere_v2` and `qwen3` backends; Kirinki uses ONNX Runtime CPU
- Models: `CohereLabs/cohere-transcribe-2.0-nano` (Q4_K, 271 MiB) and
  `maya-research/maya-transcribe` converted to F16 GGUF and quantized to Q4_K (602 MiB).
  Both Apache 2.0. Experimental `FeanorLabs/Kirinki-110M` ONNX INT8 English-only files
  live under `/var/lib/speak/models/kirinki` (CC BY 4.0, derived from NVIDIA Parakeet).
- Data: `/var/lib/speak/models` (read-only in the containers). API keys are interpolated by
  Compose from `/opt/speak/secrets.env` (`SPEAK_ENGINE_API_KEYS`,
  comma-separated; `SPEAK_UI_API_KEY` is the UI proxy's upstream key). The same engine
  key list is passed to the optional Kirinki adapter as `CRISPASR_API_KEYS`.
  Old Portainer-layout env files were removed during cleanup.
- No server-side transcript state; history is IndexedDB in each browser only. Optional
  Ask Lab state lives in `/var/lib/speak/voice`.

## Why this shape

- **CPU, not the Intel iGPU.** The UHD 630 (Gen9, 24 EU, no bf16/matrix cores) measured
  ~4.8× real time through Vulkan versus ~14× on the six CPU cores. vLLM XPU needs
  Arc/data-center hardware and OpenVINO has no Cohere Transcribe 2 support.
- **CrispASR, not llama.cpp.** This is a FastConformer encoder-decoder, not a
  decoder-only LLM; llama.cpp has no `cohere_v2` implementation. CrispASR is a
  whisper.cpp-derived C++/ggml engine with a dedicated backend and the useful CPU
  optimizations already enabled: Q4_K repack, direct convolution, fused GLU, encoder
  flash attention, and batch=8.
- **Q4_K, not Q5/Q8.** Measured on two 30 s clips: Q4_K 15.0×/13.2×, Q5_K 13.1×/11.0×,
  Q8_0 13.5×/11.8×. All three produced the same 4.8% aggregate WER. Q4_K is the fastest
  and smallest.
- **4 threads, no CPU pinning.** 2–6 threads differ by only a few percent because the
  workload is memory-bound. Pinning to cores 0–3 made container latency worse under host
  load; four unpinned threads gave the best measured result. Six threads was slower.
- **VAD on, 35 s chunks.** Silero VAD removes silence before decoding (meeting audio is
  roughly twice as fast); `-ck 35` matches Cohere's native chunk length and was 14%
  faster than the default 30 s on a 6.8-minute file. Maya uses the same local Silero model
  and its own 30 s chunking.
- **Two bundled engines, one main container.** Qwen3-ASR and Cohere use different runtimes and model
  files. Both listen only on container loopback, so neither is reachable from the Docker
  network or the public host. The UI serializes one job at a time across all models and
  is the only ingress. This replaced the former two-container UI/engine split on
  14 December 2026. The optional experimental Kirinki adapter does run in a separate
  read-only container on the private `voice` network and is reached only through the Go
  gateway (`KIRINKI_URL`).

## Measured performance

Host: i5-9400T (6C/6T, 3.1 GHz, `performance` governor), 31 GB RAM, Debian 13. Cohere
times are through the local UI proxy:

| Audio | Time | Rate on the file |
|---|---|---|
| 30 s file (25.7 s speech + trailing silence), warm | 1.6–1.8 s | 17–19× (≈15× on speech) |
| 30 s file, first request after restart | ~2.1 s | 14× |
| 60 s meeting-style, half silence (VAD) | 2.2–2.4 s | ~26× |
| 6.8 min continuous speech (`vad=false`) | 29.3 s | 14.0× |
| 6.8 min continuous speech (`vad=true`) | 32.9 s | 12.5× |

Accuracy on two public 30 s samples with official references: 5 word errors in 105 words
= **4.8% WER / 95.2% word accuracy**. One clean sample was word-perfect; the other
accounted for all five errors (function words plus the name `oravec`). Published English
average for this model is 4.4–5.2% WER, so this is representative, not a lab best case.

For continuous audio, send `vad=false`; for meetings/interviews leave the server default
on. With VAD on, the response keeps one segment per speech region, so timestamps remain
usable.

Maya on the same host with 4 threads; Q4_K process peak RSS is about 0.91 GB during inference:

| Clip | Audio | Warm latency | Notes |
|---|---:|---:|---|
| `hi_ritvik` synthetic Hindi/Hinglish | 7.8 s | ~3.5–4.2 s | Natural Roman Hinglish; CLI ~3.5–3.7 s, live API ~3.9–4.2 s |
| `en_siddhant` synthetic Indian English (historical; option removed) | 8.0 s | ~2.7–2.9 s | Exact words, but not good enough in normal use; use Cohere |
| Existing English `test30` (historical) | 30 s | ~8.8 s | Slower and less accurate than Cohere |

Historical English rows were measured with Q8_0 before Maya English was removed.

Same-clip comparison through the live UI proxy, warm, 4 threads:

| Clip | Cohere | Maya | Accuracy read |
|---|---:|---:|---|
| 8.0 s `en_siddhant` Indian English (historical; option removed) | 0.69–0.73 s | 2.33–2.90 s | Both transcribed every word correctly, but Maya English was not good enough in normal use; use Cohere. |
| 7.8 s `hi_ritvik` Hindi/Hinglish | 1.07 s | ~3.5–4.2 s | Maya Q4_K was near-exact (only `MG` became `emji`/`mgi`; `shuny`/`shunya` spelling). Cohere made several errors, including `Pentales` for `paintalis`, `no` for `nau`, and `yik the bay` for `ek dabaen`. |

Accuracy ranks first, latency second: Maya wins the Hinglish clip. Cohere remains the
default for English and general use. Maya English was evaluated locally but removed from
the product after live feedback; use Cohere for English. Maya upstream focuses on
Hindi/Hinglish.

Tara (`Trelis/tara`, Apache-2.0, revision
`23ff1cf8e761ffcb8eb26840c3c8d78f16d8b219`) was evaluated three ways on the same host:

- HF Transformers, mixed-code prompt: **36.2 s for 7.8 s audio** (~0.21× real time), peak RSS **9.4 GB**.
- sherpa-onnx int8 Whisper: **30.3 s for 7.8 s audio** (~0.26×), and the export cannot
  inject Tara's `<|mixedcode|>` token.
- CrispASR Whisper F16: **137 s for 7.8 s audio** (~0.06×).

The quality was promising and its earlier offline evaluation scored 0% on the
`hi_ritvik` clip, but this CPU cannot provide interactive latency. Tara was removed from
the selector and is not deployed; these benchmark notes and its model caches are retained.
The keyed `/v1` path is model-aware; Cohere remains the default. The browser selector and
keyed API share the same language mappings.

## Model selector and language modes

The UI exposes two stable models plus one clearly marked experimental option:

| Model | State | Role |
|---|---|---|
| Cohere Nano | enabled, default | English and 13 other languages; existing baseline |
| Maya | enabled | Hindi and Hinglish; Q4_K GGUF on loopback |
| Kirinki 110M | experimental, English-only | Separate ONNX CPU container behind the same gateway; speed comparison only |

Kirinki is not the default and is not required for Speak startup or health. If `KIRINKI_URL`
is empty the gateway returns 503 for `model=kirinki` while Cohere and Maya continue to work.
See [`experimental/kirinki/README.md`](../experimental/kirinki/README.md) for the adapter.

Maya is `maya-research/maya-transcribe` (Apache-2.0, revision
`a7acd1a9e0a2476114e7456ef42a71fc3344fdb1`), converted to F16 GGUF with
`models/convert-qwen3-asr-to-gguf.py` and quantized from F16 to Q4_K with `crispasr-quantize`.
Q4_K was selected after a 14 December benchmark: about 24% faster than Q8_0 on the
i5-9400T; FLEURS Hindi WER 11.74% vs 10.68% for Q8_0, MUCS Hinglish 35.91% vs
37.02%; the 7.8 s Hinglish smoke clip produced the same text.

Maya language modes use Maya's documented style prompts. The recognition hint and style
are sent per request; both Maya modes share the `hi` hint and differ only in the tested
transcript style:

| UI mode | Recognition hint | Maya style | Output |
|---|---|---|---|
| Hinglish | `hi` | `style: mixed` | Roman Hinglish; English words stay in Latin where the model recognizes them |
| Hindi | `hi` | `style: native` | Roman Hindi; English words are transliterated |

Maya English is not offered; use Cohere. Missing, legacy `auto`, previously saved `en`, or
incompatible saved Maya language values fall back to Hindi/native. The Go proxy romanizes only Devanagari spans with the MIT-licensed
`github.com/budhash/gomanize` engine v1.2.1 (lexicon and re-ranker enabled): Latin English
words, names, numbers, and punctuation are preserved, danda becomes a period, and
sentences keep initial capitals. Non-Devanagari spans pass through unchanged. This
runs in-process in milliseconds for successful Maya responses on `/api/transcribe` and
the keyed `/v1` route with `model=maya`; Cohere responses and stored history are untouched.

The UI stores the last valid choice per model (`asr-language-cohere`,
`asr-language-maya`, `asr-language-kirinki`), migrates the older single `asr-language`
value, and keeps the choice when switching models. Cohere keeps its existing Auto plus
14-language list; Kirinki is English-only and defaults to `en`. Cohere's worker rejects
`hi`; Maya never returns Devanagari by default; Kirinki rejects non-English language values.

### Experimental Kirinki-110M English benchmark

Kirinki is a separate English-only 110M FastConformer/TDT/CTC model (CC BY 4.0, derived
from `nvidia/parakeet-tdt_ctc-110m` by Feanor Labs) running ONNX INT8 on CPU. On the same
50 public Indian-English Monsoon clips (50 speakers, 21 states, 1,034 words) with 4 threads:

| Model | WER | Mean latency | Pooled RTFx | Model disk |
|---|---:|---:|---:|---:|
| Cohere Nano Q4_K (default) | **4.64%** | 0.627 s | 13.68× | 270.5 MiB |
| Kirinki-110M ONNX INT8 raw | 8.32% | **0.332 s** | **25.83×** | 184.1 MiB |

Kirinki is faster but less accurate on varied Indian-accented English; the Edit-14M/ITN
cleanup stage tested worse (9.57% WER), so only raw Stage-1 is deployed experimentally.
The headline 74 MB Core ML size does not apply to Linux CPU; the ONNX files total 184.1 MiB.
Keep Cohere as the English default.

## Web UI

`https://speak.example.com/` is the public voice-notes interface. It has no login. There is no
private `asr` hostname or UI.

- No site header, footer, brand bar, or persistent privacy line. One scrolling transcript
  feed and a bottom composer.
- Large mic button, live timer and a compact inline 10-bar waveform with slow,
  smoothed movement, pause/resume, upload, and direct per-note copy (with check
  feedback), download, and delete with undo. No overflow menu.
- Search, export/import JSON, text export, settings (model, model-specific language,
  silence removal, Automatic/Light/Dark), and storage management live in the tabbed gear
  sheet.
- Model selector: **Cohere Nano** (default, Auto + 13 other languages), **Maya**
  (Hinglish, Hindi), and experimental **Kirinki 110M** (English-only speed test).
  The selected model and per-model language are stored locally and sent as `model` and
  `language` on `/api/transcribe`. Missing model means Cohere; unknown models are
  rejected. Maya ignores the Cohere language list; Kirinki accepts English only.
- Historical Devanagari transcripts use the self-hosted Noto Sans Devanagari subset; no
  external font request.
- History is stored **only** in the browser (IndexedDB). It reads chronologically:
  oldest at the top, newest at the bottom. The feed opens at the latest note, keeps
  new transcripts in view, and preserves the reader's position when they scroll up
  and resize. There is no server-side transcript store, account, or sync. Browser
  storage is origin-isolated but not encrypted at rest; clearing site data clears
  history.
- The browser never receives an engine key. `speak` injects the upstream key server-side for
  `POST /api/transcribe`. The keyed `/v1/transcribe` path forwards the caller's Bearer
  header to the selected engine; the engine validates it.
- The proxy rebuilds multipart uploads with only `file`, `model`, an allowlisted
  `language`, `vad`, and the Maya per-mode `context`; `response_format` is fixed to JSON
  and the upstream filename is fixed. Same-origin checks include scheme and port. Cohere
  and Maya both go to loopback engines.
- Public upload limit is 64 MB / 10 minutes. Browser recordings are WebM/Opus
  (Chrome/Firefox) or M4A/AAC (Safari); the ASR image includes ffmpeg. WAV, MP3, FLAC
  and OGG are native.
- Queued uploads poll `GET /api/queue/{job}` and show `Waiting in queue` with the number
  of requests ahead and elapsed time. State changes are announced once through a separate
  polite live region; the per-second timer is not announced.
- When reading older notes, a `Latest` pill returns to the bottom of the chronological
  feed. It hides while a toast is showing and returns after the toast clears.
- Public aggregate stats live at `https://speak.example.com/stats` with a JSON backing at
  `/api/stats`: queue, success rate, p95 latency, uptime, traffic and rejections,
  queue/processing/end-to-end percentiles, audio minutes, container resources, and a
  30-minute series. Container memory/CPU are combined; the per-process engine row reflects
  one CrispASR process, so use the container total for the whole service.
  `/internal/stats` adds model, limits, and per-process detail and is not routed through
  Caddy. No IPs, request IDs, audio, transcripts, or keys are exposed.
- No transcript or audio is stored server-side.
- No PWA, service worker, install prompt, or manifest. It is a web app; the only icon is
  `favicon.svg`, plus `og.png` for link previews.
- UI assets are self-hosted (Inter variable font, hand-drawn SVG icons). No external
  fonts, scripts, analytics, or CDN requests.

**Public exposure is the UI plus the keyed engine endpoint.** Caddy has a positive `speak` path
allowlist for the UI, `/api/*`, `/stats*`, and `POST /v1/transcribe` for the phone
Shortcut. The browser routes are free/public and rate-limited even if called by a
script. All other `/v1/*`, `/health`, `/inference*`, `/backends`, `/load`, and engine
management paths are not routed on `speak`; the engines listen only on container loopback.
No separate API hostname is routed; only the UI host is published.

## Deployment

Build and deploy through native Compose:

```bash
docker build --network host -t speak:1.8.0 .
docker build --network host -f experimental/kirinki/Dockerfile -t speak-kirinki:0.1.0 .
sudo docker network create --internal voice   # once per host if missing
sudo cp compose.yaml /opt/speak/docker-compose.yaml
docker compose -f /opt/speak/docker-compose.yaml config
docker compose -f /opt/speak/docker-compose.yaml up -d
```

Place the Kirinki model files under `/opt/speak/models/kirinki` (or the host
`SPEAK_MODELS_DIR/kirinki` path) with world-readable permissions; they are mounted
read-only. The optional `kirinki` service attaches only to the internal `voice` network;
the `speak` gateway reaches it at `http://kirinki:8000`. If the experimental service is
removed, remove its block/network and clear `KIRINKI_URL` in the `speak` environment.

The engine base image `crispasr:0.8.57-cpu` is an external prerequisite and must exist locally. The repository has one application `Dockerfile`; CrispASR binaries and model weights are not in the repo.

The supervisor starts Cohere on `127.0.0.1:8080` and Maya on `127.0.0.1:8081`, waits for
both health endpoints, then starts the UI on `0.0.0.0:3000` (the only exposed port). If
either engine or the UI exits, `wait -n` stops the siblings and the container exits; Docker
`restart: unless-stopped` applies. The Docker healthcheck runs
`/opt/speak/speak --healthcheck`, which calls `/api/health`; that endpoint checks both
engines.

The engines receive `CRISPASR_API_KEYS` and not `ASR_API_KEY`; the UI receives
`ASR_API_KEY` and not `CRISPASR_API_KEYS`. The container is read-only, non-root UID 10001,
all capabilities dropped, 2 GB memory, 1 GB `/tmp`, and 448 pids. Observed startup/idle
memory is about 487 MB; a bounded two-request Cohere+Maya smoke peaked at about 870–907 MB.
The UI still serializes one job at a time across both models, so concurrent users queue
rather than running both models at once. Killing the Maya engine on the final deployment
stopped the container with status 143; Docker restarted it and `/api/health` was healthy
again in about 6 seconds.

Rollback backups and previous images were removed on 14 December; deployment state is
kept under `/opt/speak` and `/var/lib/speak`.

If the ASR key is rotated, update `/opt/speak/secrets.env` and recreate the one
service with `docker compose -f /opt/speak/docker-compose.yaml up -d`. The previous key list is not re-read by
`restart`.

## API

Transcription on `/v1/transcribe` requires a Bearer key from
`SPEAK_ENGINE_API_KEYS` in `/opt/speak/secrets.env` (comma-separated, 32
random bytes each, never committed). The web UI uses `/api/transcribe`, which is
public by design and protected by the queue, per-IP rate limit, and
upload-size checks; the UI inserts the upstream key server-side.

| Path | Auth | Purpose |
|---|---|---|
| `GET /` on `speak` | none (public) | web UI |
| `POST /api/transcribe` on `speak` | none (public, queued/rate-limited) | UI proxy → Cohere, Maya, or experimental Kirinki; key injected server-side |
| `GET /api/health` on `speak` | none (public) | UI + both bundled engine health; optional `"kirinki":"ok|unavailable"` field |
| `GET /api/stats` on `speak` | none (public) | public aggregate service metrics |
| `GET /stats` on `speak` | none (public) | visual stats dashboard |
| `GET /api/queue/{job}` on `speak` | none (public) | queue position only; `X-Job-Id` is sent by the UI |
| `POST /v1/transcribe` on `speak` | Bearer | Shortcut/direct API; `model=cohere` (default), `model=maya`, or experimental `model=kirinki` |
| `GET /internal/stats` on container loopback | none (not routed) | aggregate metrics plus limits and process detail |

```bash
# Cohere (missing model is also Cohere)
curl -s https://speak.example.com/v1/transcribe \
  -H "Authorization: Bearer $CRISPASR_API_KEY" \
  -F "file=@meeting.wav" \
  -F "model=cohere" \
  -F "response_format=json"

# Maya Hinglish / Hindi (Roman output)
curl -s https://speak.example.com/v1/transcribe \
  -H "Authorization: Bearer $CRISPASR_API_KEY" \
  -F "file=@voice-note.m4a" \
  -F "model=maya" \
  -F "language=hinglish" \
  -F "response_format=json"
```

The public UI's `/api/transcribe` accepts `file`, `model` (`cohere`, `maya`, or
experimental `kirinki`; absent means `cohere`; any other value is rejected), `language`,
and `vad`. Cohere accepts `auto` or its 14 languages; Maya accepts `hinglish` or `hi`,
with missing/auto/incompatible values falling back to `hi`; Kirinki accepts `en` (or
empty/`auto`, normalized to English). Maya English is not offered; use Cohere.
The keyed `/v1` API accepts the same model selector: missing/empty means Cohere,
`model=maya` routes to Maya, `model=kirinki` routes to the experimental container, and an
explicit Maya `language=en` is rejected. For Maya and Kirinki, `response_format` is
limited to `json` or `text`; Cohere keeps the full format list. Kirinki rejects non-English
language values with 400 and returns 503 if `KIRINKI_URL` is not configured.

OpenAI-compatible fields are supported on `/v1`, including `language`, `response_format`
(`json`, `verbose_json`, `text`, `srt`, `vtt`), `vad`, `chunk_seconds`, and `hotwords`.
Maya's keyed route supports `json` and `text` and returns Roman script. The server loads
the model once and serializes inference through one worker; concurrent requests queue.
For two truly concurrent streams, `--server-workers 2` doubles memory (~1.2 GB) with no
aggregate throughput gain on this CPU.

### Limits and behavior

- The public UI caps uploads at 64 MB / 10 minutes. The proxy probes duration with
  `ffprobe` before queueing. The keyed `/v1` path is capped at 20 MB by the reverse proxy and still
  benefits from the engine's own limits. The container `/tmp` is a 1 GB tmpfs; ffmpeg
  temp files are removed after each request. The UI stages at most 70 MB while
  normalizing the multipart body.
- The main container is read-only, non-root UID 10001, all capabilities dropped, 2 GB
  memory, 1 GB `/tmp`, 448 pids. The optional experimental Kirinki container is separately
  read-only, non-root UID 10001, 1 GB memory, 512 MiB `/tmp`, 128 pids, attached only to
  the internal `voice` network; its port is never published.
- Cohere supports 14 languages: English, French, German, Italian, Spanish, Portuguese,
  Greek, Dutch, Polish, Mandarin, Japanese, Korean, Vietnamese, Arabic. **No Hindi.**
  Maya is the Hindi/Hinglish path; Kirinki is experimental English-only.
- No native streaming and no speaker diarization. Word timestamps are supported by the
  model/runtime; this deployment returns text/segment timestamps, not per-word karaoke.
- CPU-only by design; do not add a GPU device to this stack.
- The public UI has no login by design. The reverse proxy exposes UI/static and `/api/*` on `speak`, plus
  exactly one keyed transcription endpoint. Never route any other `/v1/*`, `/inference`, `/load`,
  `/backends`, or management path onto `speak`.

## Public keyed endpoint for the phone Shortcut (13 December 2026)

Designed so an iPhone Shortcut can transcribe from anywhere without a VPN. The reverse
proxy routes only `POST /v1/transcribe` on `speak.example.com` before the public UI
handler: other methods get 405; a request without an `Authorization: Bearer` header gets
401 at the proxy and never reaches the UI; the body is capped at 20 MB; the UI validates
the model, forwards the header to the selected engine, and the engine still validates the
key. Every other path on `speak` is unchanged. There is no proxy-level rate limit, so the key
is the control. Use a dedicated key from your password manager so it can be revoked
without touching the UI proxy or other clients.

Shortcut with a model menu: Record Audio (finish on tap) -> **Choose from Menu**
(`English`, `Hinglish / Hindi`) -> Get Contents of URL
(`POST https://speak.example.com/v1/transcribe`, header
`Authorization: Bearer <key>`, form fields `file` = recording, `response_format` = `text`).

- English: `model=cohere`, `language=en`.
- Hinglish / Hindi: `model=maya`, `language=hinglish` (use `language=hi` only when you
  deliberately want the native/Hindi style).

The menu is one extra tap and is reliable. Automatic audio language detection is not done
by the current stack; it would need a separate LID model and would still need a fallback.
A 14 s Cohere clip returns in about 1 s; Maya Hinglish is slower (about 5–6 s for 7.8 s).

Revoke: remove that key from the list in your env file, recreate `speak`, and delete the
password-manager entry. Disable the keyed route in your reverse proxy to remove the
exposure.

Verified 14 December 2026 on the one-container deployment: 200 with keyed Cohere M4A on
`/v1/transcribe`, 200 with keyed Maya Hinglish (JSON and text), 400 for keyed Maya
English, 401 for
missing/wrong key, 405 for GET, 404 for other `/v1` paths through the UI, 403 for
`/v1/models` and `/backends` on the public host, `speak` UI 200, both engines healthy. The
the real iPhone Shortcut remains a manual final check.

Verified 20 December 2026 with the experimental Kirinki option deployed:
`speak:1.8.0` and `speak-kirinki:0.1.0` both healthy; `/api/health` returns
`{"kirinki":"ok","status":"ok"}`; the Speak UI exposes Cohere (default), Maya and
Kirinki 110M, and a Playwright upload selected Kirinki with English, produced the
transcript, saved browser history and logged zero console errors; browser `/api/transcribe`
returned 200 for both default Cohere and `model=kirinki`; keyed `/v1/transcribe` returned
200 JSON/text for Cohere, Maya Hinglish and Kirinki; Kirinki rejected `language=hi` and
`response_format=srt` with 400; missing auth returned 401; Ask Lab unauthenticated
`/v1/voice/requests` returned 401; `/v1/models` and `/backends` returned 403. The physical
iPhone Shortcut remains a manual final check.

## Files

- `Dockerfile` — multi-stage UI + CrispASR runtime image
- `single/run.sh` — three-process supervisor (Cohere, Maya, UI) inside the main container
- `experimental/kirinki/` — separate experimental Python/ONNX CPU adapter (`server.py`,
  `kirinki_onnx.py`, `requirements.txt`, `Dockerfile`, `README.md`)
- `compose.yaml` — two-service native Compose stack (`speak` + optional experimental `kirinki`)
- `backend/main.go` — static server, duration probe, key-injecting proxy,
  keyed `/v1` pass-through, health checks, model routing (Cohere, Maya, experimental Kirinki),
  and Maya romanization
- `backend/main_test.go` / `backend/kirinki_test.go` — romanization, language-mode,
  fallback, Kirinki routing/validation tests
- `licenses/kirinki-LICENSE.txt`, `licenses/kirinki-NOTICE.txt` — experimental model attribution
- `backend/GOMANIZE-NOTICE.md` — romanizer attribution and licenses
- `frontend/` — main UI plus `stats.html`, `stats.css`, `stats.js`, and the Noto Devanagari subset
- External reverse-proxy config — public UI plus one keyed API route

## Updating

Model update:

1. Download the replacement GGUF from `cstr/cohere-transcribe-2.0-nano-GGUF` (or the
   upstream Cohere repo), verify its SHA-256 against the Hugging Face LFS OID, and place
   it at `/var/lib/speak/models/nano-q4.gguf` (`root:root`, `0644`).
2. `docker compose -f /opt/speak/docker-compose.yaml restart`; check `/api/health` and one transcription. No image
   rebuild needed.

Maya model update: replace `/var/lib/speak/models/maya-transcribe-q4_k.gguf` with the
converted Q4_K GGUF, verify its SHA-256, then `docker compose -f /opt/speak/docker-compose.yaml restart` and run one
Hindi/Hinglish clip and one malformed clip.

Runtime update:

1. Prepare the updated external `crispasr:<version>` base image from the CrispASR CPU release; CrispASR binaries are not stored in this repo.
2. Update `FROM crispasr:<version>` in `Dockerfile`.
3. `docker build --network host -t speak:<version> .`
4. Update the image tag in `compose.yaml`, then `docker compose -f /opt/speak/docker-compose.yaml up -d`.
5. Verify `/api/health`, Cohere and Maya modes, the keyed API, the container health check,
   and `docker stats speak`; keep the previous image until it passes.

UI update:

1. Edit `backend/` and/or `frontend/`, then rebuild the image:
   `docker build --network host -t speak:<version> .`.
2. Update `speak.image` in `compose.yaml`, then `docker compose -f /opt/speak/docker-compose.yaml up -d`.
3. Verify `/`, Cohere and Maya model/language choices, upload/recording, Roman Hinglish
   rendering, copy/delete/clear, queue feedback, the `Latest` pill, and history
   persistence.

Kirinki experimental update:

1. Model files are under `/var/lib/speak/models/kirinki`: `encoder.int8.onnx`,
   `decoder.onnx`, `joint_decision.onnx`, `mel_frontend.npz`, `parakeet_vocab.json`.
   Verify checksums from the pinned Hugging Face revision before replacing; keep them
   world-readable under the read-only `/models` mount.
2. Build the adapter if its code changed:
   `docker build --network host -f experimental/kirinki/Dockerfile -t speak-kirinki:<version> .`
   and update the `kirinki.image` tag in `compose.yaml`.
3. Apply with the existing stack helper (`scripts/stack up asr kirinki`, then
   `scripts/stack up asr speak` when the gateway changed). Keep `speak:1.7.8` and
   `speak-kirinki` previous images available for rollback; verify `/api/health` shows
   `"kirinki":"ok"` and exercise `model=kirinki` through the browser and keyed routes.
   Removing the experimental service must not require changing Cohere/Maya or Caddy.

## Checksums

```
nano-q4.gguf             8371a9b6f043166d2775094de78bf070f949959abb5739be247c5300b8deb3b6
ggml-silero-v6.3.0.bin   93ecafbf3a42360a17ae2149ed24745587ce599d981c386ea48ab6fabcffdbd1
maya-transcribe-q4_k.gguf  1abbd18d5bb5f23d91dc2d3a792088aa89052b8cdaa1b15ef54fd8e404d545ac
kirinki/encoder.int8.onnx  7d5d22f4701e9fe4d583f43d76e3c264f3b0d2df521e55c23d1b62cc30bfc749
kirinki/decoder.onnx       dbae2589277970ed042b78ba9bf7f53d7f6f9564093822d720e2d075d8c2068a
kirinki/joint_decision.onnx 9d3506b033dd8b77f6ebc9f036da730952f9660130607a3cc5b5fd13deaae8bc
kirinki/mel_frontend.npz   25bb17e39c9eba0abcde867b11e5c0de6d20f05959131f5bf43adc6f9b82a845
kirinki/parakeet_vocab.json e98fcf64e05e1e2d67941a35e8034034b672773f33a28e6d1414a304ced5ecad
```
