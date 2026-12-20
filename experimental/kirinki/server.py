#!/usr/bin/env python3
"""Experimental Kirinki-110M HTTP adapter for Speak.

Internal-only OpenAI-compatible transcription endpoint, authenticated with the
same engine API key list as CrispASR. Raw Stage-1 English ASR only.
"""
from __future__ import annotations

import hmac
import json
import logging
import os
import subprocess
import tempfile
import threading
import time
from pathlib import Path
from typing import List

import numpy as np
from flask import Flask, Response, jsonify, request
from waitress import serve

from kirinki_onnx import KirinkiOnnx, SAMPLE_RATE

MAX_SECONDS = 600.0
logging.basicConfig(level=logging.INFO, format="%(asctime)s %(levelname)s %(message)s")
log = logging.getLogger("kirinki")


def _api_keys() -> List[str]:
    keys = [part.strip() for part in os.environ.get("CRISPASR_API_KEYS", "").split(",") if part.strip()]
    if not keys:
        raise SystemExit("CRISPASR_API_KEYS is required")
    return keys


def _model_dir() -> Path:
    raw = os.environ.get("KIRINKI_MODEL_DIR", "/models/kirinki")
    return Path(raw)


def _threads() -> int:
    try:
        return max(1, min(16, int(os.environ.get("KIRINKI_THREADS", "4"))))
    except ValueError:
        return 4


def _port() -> int:
    try:
        return int(os.environ.get("KIRINKI_PORT", "8000"))
    except ValueError:
        return 8000


API_KEYS = _api_keys()
TRANSCRIBER = KirinkiOnnx(_model_dir(), threads=_threads())
INFER_LOCK = threading.Lock()
app = Flask(__name__)
app.config["MAX_CONTENT_LENGTH"] = int(os.environ.get("MAX_UPLOAD_MB", "70")) * 1024 * 1024


def _error(message: str, status: int) -> Response:
    response = jsonify({"error": message})
    response.status_code = status
    response.headers["Cache-Control"] = "no-store"
    return response


def _authenticated() -> bool:
    header = request.headers.get("Authorization", "").strip()
    if not header.lower().startswith("bearer "):
        return False
    token = header[7:].strip()
    return any(hmac.compare_digest(token, key) for key in API_KEYS)


def _decode_audio(data: bytes) -> np.ndarray:
    if not data:
        raise ValueError("empty audio")
    temp_path = None
    try:
        with tempfile.NamedTemporaryFile(prefix="kirinki-", suffix=".audio", dir="/tmp", delete=False) as tmp:
            temp_path = tmp.name
            tmp.write(data)
        proc = subprocess.run(
            [
                "ffmpeg", "-nostdin", "-v", "error", "-i", temp_path,
                "-vn", "-ac", "1", "-ar", str(SAMPLE_RATE),
                "-f", "s16le", "-acodec", "pcm_s16le", "pipe:1",
            ],
            stdout=subprocess.PIPE,
            stderr=subprocess.PIPE,
            timeout=120,
            check=False,
        )
        if proc.returncode != 0 or not proc.stdout:
            raise ValueError("could not decode audio")
        samples = np.frombuffer(proc.stdout, dtype="<i2").astype(np.float32) / 32768.0
        if samples.size == 0:
            raise ValueError("could not decode audio")
        return samples
    finally:
        if temp_path:
            try:
                os.unlink(temp_path)
            except OSError:
                pass


@app.errorhandler(413)
def too_large(_error):
    return _error("audio is too large", 413)


@app.get("/health")
def health() -> Response:
    response = jsonify({
        "status": "ok",
        "backend": "kirinki_onnx",
        "model": "Kirinki-110M",
        "variant": "experimental",
    })
    response.headers["Cache-Control"] = "no-store"
    return response


@app.post("/v1/audio/transcriptions")
def transcribe() -> Response:
    if not _authenticated():
        response = _error("invalid API key", 401)
        response.headers["WWW-Authenticate"] = "Bearer"
        return response

    uploaded = request.files.get("file")
    if uploaded is None:
        return _error("audio file is required", 400)

    language = request.form.get("language", "").strip().lower()
    if language not in ("", "auto", "en"):
        return _error("Kirinki is English-only (use language=en)", 400)

    response_format = request.form.get("response_format", "").strip().lower() or "json"
    if response_format not in ("json", "text"):
        return _error("Kirinki supports response_format=json or text", 400)

    data = uploaded.read()
    try:
        samples = _decode_audio(data)
    except (ValueError, subprocess.TimeoutExpired) as exc:
        if isinstance(exc, subprocess.TimeoutExpired):
            log.warning("audio decode timed out")
        return _error("could not decode audio", 400)

    duration = samples.size / float(SAMPLE_RATE)
    if duration > MAX_SECONDS + 2.0:
        return _error("audio exceeds the 10 minute limit", 422)

    started = time.perf_counter()
    with INFER_LOCK:
        try:
            text, infer_seconds = TRANSCRIBER.transcribe_samples(samples)
        except Exception:
            log.exception("transcription failed")
            return _error("transcription failed", 500)
    total_seconds = time.perf_counter() - started
    log.info("transcribed audio_s=%.2f infer_ms=%.1f total_ms=%.1f chars=%d",
             duration, infer_seconds * 1000.0, total_seconds * 1000.0, len(text))

    if response_format == "text":
        response = Response(text, mimetype="text/plain")
    else:
        response = jsonify({"text": text})
    response.headers["Cache-Control"] = "no-store"
    return response


if __name__ == "__main__":
    # Warm up ORT sessions once so the first real request is not slowed by arena setup.
    try:
        with INFER_LOCK:
            TRANSCRIBER.transcribe_samples(np.zeros(SAMPLE_RATE, dtype=np.float32))
    except Exception:
        log.warning("warmup failed", exc_info=True)
    log.info("kirinki adapter listening on 0.0.0.0:%d model=%s threads=%d", _port(), _model_dir(), _threads())
    serve(app, host="0.0.0.0", port=_port(), threads=4, ident="speak-kirinki")
