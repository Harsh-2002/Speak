# Speak operations runbook

Canonical runbook for the standalone Speak repository. The Homelab repo keeps the active
Compose stack, Caddy routes and architecture inventory.

CPU-only speech-to-text with a public voice-notes UI and one keyed direct API. One native
Compose container runs the UI and both model engines; no GPU dependency.

- UI: `https://stt.l3b.cc.cd` (public, no login, rate-limited)
- Direct API: `POST https://stt.l3b.cc.cd/v1/transcribe` (public, Bearer key required; `model=cohere` default or `model=maya`)
- Stack: native Compose at `/srv/compose/asr` · one `stt` container running the UI and both
  engines on container loopback (`127.0.0.1:8080` Cohere, `127.0.0.1:8081` Maya)
- Image: `l3b/stt:1.7.4` (`sha256:5e8f82b9c6b9d4080f4c5415f50b4f89e4f29d8f29e575a5a0ffdf7bea0e2ec2`),
  built on `l3b/asr:0.8.57-2` with a static UI binary and a small shell supervisor
- Runtime: CrispASR 0.8.57 CPU build, `cohere_v2` and `qwen3` backends
- Models: `CohereLabs/cohere-transcribe-2.0-nano` (Q4_K, 271 MiB) and
  `maya-research/maya-transcribe` converted to F16 GGUF and quantized to Q4_K (602 MiB).
  Both Apache 2.0.
- Data: `/data/apps/asr/models` (read-only in the container). API keys are interpolated by
  Compose from `/srv/compose/asr/secrets.env` (`L3B_ASR_UI_CRISPASR_API_KEYS`,
  comma-separated; `L3B_ASR_UI_ASR_API_KEY` is the UI proxy's upstream key).
  Old Portainer-layout env files were removed during cleanup.
- No server-side transcript state; history is IndexedDB in each browser only.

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
- **Two engines, one container.** Qwen3-ASR and Cohere use different runtimes and model
  files. Both listen only on container loopback, so neither is reachable from the Docker
  network or the public host. The UI serializes one job at a time across both models and
  is the only ingress. This replaced the former two-container `asr-ui`/`asr-maya` split on
  14 December 2026.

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

The UI exposes exactly two models:

| Model | State | Role |
|---|---|---|
| Cohere Nano | enabled, default | English and 13 other languages; existing baseline |
| Maya | enabled | Hindi and Hinglish; Q4_K GGUF on loopback |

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
`asr-language-maya`), migrates the older single `asr-language` value, and keeps the choice
when switching models. Cohere keeps its existing Auto plus 14-language list. Cohere's
worker rejects `hi`; Maya never returns Devanagari by default.

## Web UI

`https://stt.l3b.cc.cd/` is the public voice-notes interface. It has no login. There is no
private `asr` hostname or UI.

- No site header, footer, brand bar, or persistent privacy line. One scrolling transcript
  feed and a bottom composer.
- Large mic button, live timer and a compact inline 10-bar waveform with slow,
  smoothed movement, pause/resume, upload, and direct per-note copy (with check
  feedback), download, and delete with undo. No overflow menu.
- Search, export/import JSON, text export, settings (model, model-specific language,
  silence removal, Automatic/Light/Dark), and storage management live in the tabbed gear
  sheet.
- Model selector: **Cohere Nano** (default, Auto + 13 languages) and **Maya**
  (Hinglish, Hindi). The selected model and per-model language are stored locally and sent
  as `model` and `language` on `/api/transcribe`. Missing model means Cohere; any other
  model is rejected. Maya ignores the Cohere language list.
- Historical Devanagari transcripts use the self-hosted Noto Sans Devanagari subset; no
  external font request.
- History is stored **only** in the browser (IndexedDB). It reads chronologically:
  oldest at the top, newest at the bottom. The feed opens at the latest note, keeps
  new transcripts in view, and preserves the reader's position when they scroll up
  and resize. There is no server-side transcript store, account, or sync. Browser
  storage is origin-isolated but not encrypted at rest; clearing site data clears
  history.
- The browser never receives an ASR key. `stt` injects the upstream key server-side for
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
- Public aggregate stats live at `https://stt.l3b.cc.cd/stats` with a JSON backing at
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

**Public exposure is the UI plus the keyed engine endpoint.** Caddy has a positive `stt` path
allowlist for the UI, `/api/*`, `/stats*`, and `POST /v1/transcribe` for the phone
Shortcut. The browser routes are free/public and rate-limited even if called by a
script. All other `/v1/*`, `/health`, `/inference*`, `/backends`, `/load`, and engine
management paths are not routed on `stt`; the engines listen only on container loopback.
`asr.l3b.cc.cd` has no Caddy block and its public DNS record was removed on 14 December
2026. A generic internal wildcard may still resolve the name, but no STT service exists
there.

## Deployment

Build and deploy through native Compose:

```bash
docker build --network host -t l3b/stt:1.7.4 \
  -f Dockerfile.single .
sudo cp compose.yaml /srv/compose/asr/docker-compose.yaml
scripts/stack config asr
scripts/stack up asr stt
```

The engine base image `l3b/asr:0.8.57-2` must exist locally; rebuild it with
`Dockerfile` and `/data/apps/asr/build` if needed.

The supervisor starts Cohere on `127.0.0.1:8080` and Maya on `127.0.0.1:8081`, waits for
both health endpoints, then starts the UI on `0.0.0.0:3000` (the only exposed port). If
either engine or the UI exits, `wait -n` stops the siblings and the container exits; Docker
`restart: unless-stopped` applies. The Docker healthcheck runs
`/opt/stt/asr-ui --healthcheck`, which calls `/api/health`; that endpoint checks both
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
kept under `/srv/compose/asr` and `/data/apps/asr`.

If the ASR key is rotated, update `/srv/compose/asr/secrets.env` and recreate the one
service with `scripts/stack up asr stt`. The previous key list is not re-read by
`restart`.

## API

Transcription on `/v1/transcribe` requires a Bearer key from
`L3B_ASR_UI_CRISPASR_API_KEYS` in `/srv/compose/asr/secrets.env` (comma-separated, 32
random bytes each, never committed). The web UI uses `/api/transcribe`, which is
unauthenticated by owner request and protected by the queue, per-IP rate limit, and
upload-size checks; the UI inserts the upstream key server-side.

| Path | Auth | Purpose |
|---|---|---|
| `GET /` on `stt` | none (public) | web UI |
| `POST /api/transcribe` on `stt` | none (public, queued/rate-limited) | UI proxy → Cohere or Maya, key injected server-side |
| `GET /api/health` on `stt` | none (public) | UI + both engine health |
| `GET /api/stats` on `stt` | none (public) | public aggregate service metrics |
| `GET /stats` on `stt` | none (public) | visual stats dashboard |
| `GET /api/queue/{job}` on `stt` | none (public) | queue position only; `X-Job-Id` is sent by the UI |
| `POST /v1/transcribe` on `stt` | Bearer | Shortcut/direct API; `model=cohere` (default) or `model=maya` |
| `GET /internal/stats` on container loopback | none (not routed) | aggregate metrics plus limits and process detail |

```bash
# Cohere (missing model is also Cohere)
curl -s https://stt.l3b.cc.cd/v1/transcribe \
  -H "Authorization: Bearer $CRISPASR_API_KEY" \
  -F "file=@meeting.wav" \
  -F "model=cohere" \
  -F "response_format=json"

# Maya Hinglish / Hindi (Roman output)
curl -s https://stt.l3b.cc.cd/v1/transcribe \
  -H "Authorization: Bearer $CRISPASR_API_KEY" \
  -F "file=@voice-note.m4a" \
  -F "model=maya" \
  -F "language=hinglish" \
  -F "response_format=json"
```

The public UI's `/api/transcribe` accepts `file`, `model` (`cohere` or `maya`; absent
means `cohere`; any other value is rejected), `language`, and `vad`. Cohere accepts
`auto` or its 14 languages; Maya accepts `hinglish` or `hi`, with missing/auto/
incompatible values falling back to `hi`. Maya English is not offered; use Cohere.
The keyed `/v1` API accepts the same model selector: missing/empty means Cohere,
`model=maya` routes to Maya, and an explicit Maya `language=en` is rejected. For Maya,
`response_format` is limited to `json` or `text`; Cohere keeps the full format list.

OpenAI-compatible fields are supported on `/v1`, including `language`, `response_format`
(`json`, `verbose_json`, `text`, `srt`, `vtt`), `vad`, `chunk_seconds`, and `hotwords`.
Maya's keyed route supports `json` and `text` and returns Roman script. The server loads
the model once and serializes inference through one worker; concurrent requests queue.
For two truly concurrent streams, `--server-workers 2` doubles memory (~1.2 GB) with no
aggregate throughput gain on this CPU.

### Limits and behavior

- The public UI caps uploads at 64 MB / 10 minutes. The proxy probes duration with
  `ffprobe` before queueing. The keyed `/v1` path is capped at 20 MB by Caddy and still
  benefits from the engine's own limits. The container `/tmp` is a 1 GB tmpfs; ffmpeg
  temp files are removed after each request. The UI stages at most 70 MB while
  normalizing the multipart body.
- One container, 2 GB memory, 1 GB `/tmp`, 448 pids. Both engines and the UI are read-only
  roots, non-root UID 10001, all capabilities dropped.
- Cohere supports 14 languages: English, French, German, Italian, Spanish, Portuguese,
  Greek, Dutch, Polish, Mandarin, Japanese, Korean, Vietnamese, Arabic. **No Hindi.**
  Maya is the Hindi/Hinglish path; it is not an English-first model.
- No native streaming and no speaker diarization. Word timestamps are supported by the
  model/runtime; this deployment returns text/segment timestamps, not per-word karaoke.
- CPU-only by design; do not add a GPU device to this stack.
- The public UI has no login by design. Caddy exposes UI/static and `/api/*` on `stt`, plus
  exactly one keyed transcription endpoint. Never route any other `/v1/*`, `/inference`, `/load`,
  `/backends`, or management path onto `stt`.

## Public keyed endpoint for the phone Shortcut (13 December 2026)

Owner-approved so an iPhone Shortcut can transcribe from anywhere without WireGuard (the
OpenCode iOS composer mic is on-device and cannot use this service). Live Caddy handler
`@stt_keyed` on `stt.l3b.cc.cd`, before the public UI handler: only
`POST /v1/transcribe`; other methods get 405; a request without an
`Authorization: Bearer` header gets 401 at Caddy and never reaches the UI; the body is
capped at 20 MB; the UI validates the model, forwards the header to the selected engine,
and the engine still validates the key. Every other path on `stt` is unchanged. There is no Caddy rate limit (the build
has no such module), so the key is the control. The phone has its own key, stored in
1Password (HomeLab vault, item `ASR phone key (voice Shortcut)`), so it can be revoked
without touching the UI proxy or other clients.

Shortcut with a model menu: Record Audio (finish on tap) -> **Choose from Menu**
(`English`, `Hinglish / Hindi`) -> Get Contents of URL
(`POST https://stt.l3b.cc.cd/v1/transcribe`, header
`Authorization: Bearer <key>`, form fields `file` = recording, `response_format` = `text`).

- English: `model=cohere`, `language=en`.
- Hinglish / Hindi: `model=maya`, `language=hinglish` (use `language=hi` only when you
  deliberately want the native/Hindi style).

The menu is one extra tap and is reliable. Automatic audio language detection is not done
by the current stack; it would need a separate LID model and would still need a fallback.
A 14 s Cohere clip returns in about 1 s; Maya Hinglish is slower (about 5–6 s for 7.8 s).

Revoke: remove that key from the list in `secrets.env`, recreate `stt`, and delete the
1Password item. Roll back the exposure: remove the `@stt_keyed` block from the live
Caddyfile and run
`docker exec caddy caddy reload --config /etc/caddy/Caddyfile`.

Verified 14 December 2026 on the one-container deployment: 200 with keyed Cohere M4A on
`/v1/transcribe`, 200 with keyed Maya Hinglish (JSON and text), 400 for keyed Maya
English, 401 for
missing/wrong key, 405 for GET, 404 for other `/v1` paths through the UI, 403 for
`/v1/models` and `/backends` on the public host, `stt` UI 200, both engines healthy. The
real iPhone Shortcut remains the owner's final check.

## Files

- `Dockerfile` — Debian slim + CrispASR CPU binary + ffmpeg
- `Dockerfile.single` — combined UI + both engines image
- `single/run.sh` — three-process supervisor (Cohere, Maya, UI)
- `compose.yaml` — one-service native Compose stack (`stt`)
- `ui/main.go` — static server, duration probe, key-injecting proxy,
  keyed `/v1` pass-through, health checks, and Maya romanization
- `ui/main_test.go` — romanization, language-mode, and fallback tests
- `ui/GOMANIZE-NOTICE.md` — romanizer attribution and licenses
- `ui/static/` — main UI plus `stats.html`, `stats.css`, `stats.js`, and
  the Noto Devanagari subset
- `ui/Dockerfile` — standalone UI image for development
- `infrastructure/l3b/Caddyfile` — public UI plus one keyed API route

## Updating

Model update:

1. Download the replacement GGUF from `cstr/cohere-transcribe-2.0-nano-GGUF` (or the
   upstream Cohere repo), verify its SHA-256 against the Hugging Face LFS OID, and place
   it at `/data/apps/asr/models/nano-q4.gguf` (`root:root`, `0644`).
2. `scripts/stack restart asr stt`; check `/api/health` and one transcription. No image
   rebuild needed.

Maya model update: replace `/data/apps/asr/models/maya-transcribe-q4_k.gguf` with the
converted Q4_K GGUF, verify its SHA-256, then `scripts/stack restart asr stt` and run one
Hindi/Hinglish clip and one malformed clip.

Runtime update:

1. Download the new CrispASR CPU release, extract it under `/data/apps/asr/build/`, and
   update the base image tag/digest in `Dockerfile`.
2. `docker build --network host -t l3b/asr:<version> -f Dockerfile /data/apps/asr/build`
3. `docker build --network host -t l3b/stt:<version> -f Dockerfile.single .`
4. Update the image tag in `compose.yaml`, then `scripts/stack up asr stt`.
5. Verify `/api/health`, Cohere and Maya modes, the keyed API, the container health check,
   and `docker stats stt`; keep the previous image until it passes.

UI update:

1. Edit `ui/` and rebuild the combined image:
   `docker build --network host -t l3b/stt:<version> -f Dockerfile.single .`.
2. Update `stt.image` in `compose.yaml`, then `scripts/stack up asr stt`.
3. Verify `/`, Cohere and Maya model/language choices, upload/recording, Roman Hinglish
   rendering, copy/delete/clear, queue feedback, the `Latest` pill, and history
   persistence.

## Checksums

```
nano-q4.gguf             8371a9b6f043166d2775094de78bf070f949959abb5739be247c5300b8deb3b6
ggml-silero-v6.3.0.bin   93ecafbf3a42360a17ae2149ed24745587ce599d981c386ea48ab6fabcffdbd1
maya-transcribe-q4_k.gguf  1abbd18d5bb5f23d91dc2d3a792088aa89052b8cdaa1b15ef54fd8e404d545ac
```
