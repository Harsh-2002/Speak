# Third-party notices

Speak includes or uses the following third-party components and model artifacts. Model
weights are not stored in this repository.

- **CrispASR** (MIT) — CPU/GPU ggml ASR runtime, including `cohere_v2` and `qwen3` backends.
  https://github.com/CrispStrobe/CrispASR
- **FFmpeg 9.1** (LGPL-2.1-or-later) — audio decoding and duration probing, built with a
  minimal audio-only component set. Its license files are installed at
  `/opt/speak/licenses/ffmpeg-LICENSE.md` and `/opt/speak/licenses/ffmpeg-COPYING.LGPLv2.1`.
  https://ffmpeg.org/
- **Cohere Transcribe 2.0 Nano** (Apache-2.0) — model weights quantized to Q4_K as
  `nano-q4.gguf`. https://huggingface.co/CohereLabs/cohere-transcribe-2.0
- **Maya Transcribe** (Apache-2.0) — model weights converted from F16 GGUF and quantized
  to Q4_K as `maya-transcribe-q4_k.gguf`. The upstream license is in
  [`licenses/maya-LICENSE`](licenses/maya-LICENSE). https://huggingface.co/maya-research/maya-transcribe
- **gomanize** (MIT) — Hindi Devanagari-to-Latin romanization; attribution and embedded
  data notices are in [`backend/GOMANIZE-NOTICE.md`](backend/GOMANIZE-NOTICE.md).
- **Inter** and **Noto Sans Devanagari** fonts — licensed under the SIL Open Font License
  1.1; see [`frontend/OFL.txt`](frontend/OFL.txt) and
  [`frontend/OFL-Noto.txt`](frontend/OFL-Noto.txt).
- **Silero VAD v6.3.0** — bundled with the CrispASR deployment data; see the upstream
  CrispASR distribution for its license.

No model weights, credentials, audio or transcripts are distributed in this repository.
TinyASR is built as a separate executable from
[dkaraush/tinyasr](https://github.com/dkaraush/tinyasr/tree/39021c5372df3d311c9968583c60331e03ab097b)
under GPL-3.0-or-later. Its license is installed at
`/opt/speak/licenses/tinyasr-LICENSE`. The executable's build instructions
and launcher source are in `Dockerfile` and `tinyasr/transcribe.c`.
Optional TinyASR weights are supplied separately from the same pinned
upstream revision. Silero VAD is [MIT-licensed](https://github.com/snakers4/silero-vad).
