# Kirinki-110M experimental adapter

Separate internal container for testing **FeanorLabs/Kirinki-110M** (raw Stage-1 ONNX INT8)
as an English-only, CPU speech-to-text option behind Speak's existing gateway.

- **Endpoint**: `POST /v1/audio/transcriptions` (multipart `file`, optional `language=en`,
  `response_format=json|text`), Bearer auth using `CRISPASR_API_KEYS`.
- **Health**: `GET /health` returns `{"status":"ok","backend":"kirinki_onnx",...}`.
- **Model files**: read-only mount at `/models/kirinki` containing:
  `encoder.int8.onnx`, `decoder.onnx`, `joint_decision.onnx`, `mel_frontend.npz`,
  `parakeet_vocab.json`.
- **Runtime**: Python 3.12 + ONNX Runtime CPU + ffmpeg; no GPU.
- **Scope**: experimental only; English-only; raw Stage-1 ASR (no Edit-14M/ITN stage).
  Cohere remains the default and Maya remains the Hindi/Hinglish option.

Build from the Speak repository root:

```bash
docker build -f experimental/kirinki/Dockerfile -t speak-kirinki:0.1.0 .
```

License notices: `licenses/kirinki-LICENSE.txt`, `licenses/kirinki-NOTICE.txt` and
[`THIRD_PARTY_NOTICES.md`](../../THIRD_PARTY_NOTICES.md). Model weights are not stored in
this repository.
