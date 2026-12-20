#!/usr/bin/env python3
"""CPU ONNX inference for FeanorLabs/Kirinki-110M (raw Stage-1 English ASR).

Weights: FeanorLabs/Kirinki-110M, CC BY 4.0, derived from nvidia/parakeet-tdt_ctc-110m.
See THIRD_PARTY_NOTICES.md and licenses/kirinki-*.txt in the Speak repository.
"""
from __future__ import annotations

import json
import time
import wave
from pathlib import Path
from typing import List, Tuple

import numpy as np
import onnxruntime as ort

SAMPLE_RATE = 16000
N_FFT = 512
WIN_LENGTH = 400
HOP_LENGTH = 160
N_MELS = 80
PREEMPH = 0.97
LOG_GUARD = 2.0 ** -24
BLANK_ID = 1024
DECODER_HIDDEN = 640
MAX_SYMBOLS_PER_STEP = 10
MAX_AUDIO_SECONDS = 15.0
MAX_AUDIO_SAMPLES = int(SAMPLE_RATE * MAX_AUDIO_SECONDS)


class MelFrontend:
    def __init__(self, model_dir: Path):
        z = np.load(model_dir / "mel_frontend.npz")
        fb = np.asarray(z["fb"], dtype=np.float32)
        if fb.shape == (N_FFT // 2 + 1, N_MELS):
            fb = fb.T
        if fb.shape != (N_MELS, N_FFT // 2 + 1):
            raise ValueError(f"unexpected filterbank shape {fb.shape}")
        self.fb = np.ascontiguousarray(fb, dtype=np.float32)
        win = np.asarray(z["window"], dtype=np.float32).reshape(-1)
        if win.shape[0] != WIN_LENGTH:
            raise ValueError(f"unexpected window shape {win.shape}")
        padded = np.zeros(N_FFT, dtype=np.float32)
        start = (N_FFT - WIN_LENGTH) // 2
        padded[start:start + WIN_LENGTH] = win
        self.window = padded

    def features(self, samples: np.ndarray) -> Tuple[np.ndarray, int]:
        x = np.asarray(samples, dtype=np.float32).reshape(-1)
        if x.size == 0:
            return np.zeros((N_MELS, 0), dtype=np.float32), 0
        y = np.empty_like(x)
        y[0] = x[0]
        y[1:] = x[1:] - np.float32(PREEMPH) * x[:-1]
        valid_frames = y.size // HOP_LENGTH
        y = np.pad(y, (N_FFT // 2, N_FFT // 2), mode="constant")
        n_frames = valid_frames + 1
        idx = np.arange(N_FFT)[None, :] + (np.arange(n_frames) * HOP_LENGTH)[:, None]
        frames = y[idx] * self.window[None, :]
        spec = np.fft.rfft(frames, n=N_FFT, axis=1)
        power = (spec.real ** 2 + spec.imag ** 2).astype(np.float32)
        mel = power @ self.fb.T
        mel = np.log(mel + np.float32(LOG_GUARD))
        feat = mel[:valid_frames]
        if valid_frames > 0:
            mean = feat.mean(axis=0, keepdims=True, dtype=np.float32)
            if valid_frames > 1:
                std = feat.std(axis=0, keepdims=True, ddof=1, dtype=np.float32)
            else:
                std = np.zeros((1, N_MELS), dtype=np.float32)
            std = std + np.float32(1e-5)
            feat = (feat - mean) / std
        return np.ascontiguousarray(feat.T, dtype=np.float32), valid_frames


class KirinkiOnnx:
    def __init__(self, model_dir: Path, threads: int = 4):
        self.model_dir = Path(model_dir)
        required = (
            "encoder.int8.onnx",
            "decoder.onnx",
            "joint_decision.onnx",
            "mel_frontend.npz",
            "parakeet_vocab.json",
        )
        missing = [name for name in required if not (self.model_dir / name).is_file()]
        if missing:
            raise FileNotFoundError(f"missing Kirinki model files: {', '.join(missing)}")
        self.vocab = json.loads((self.model_dir / "parakeet_vocab.json").read_text(encoding="utf-8"))
        self.mel = MelFrontend(self.model_dir)
        so = ort.SessionOptions()
        so.intra_op_num_threads = threads
        so.inter_op_num_threads = 1
        so.graph_optimization_level = ort.GraphOptimizationLevel.ORT_ENABLE_ALL
        self.enc = ort.InferenceSession(str(self.model_dir / "encoder.int8.onnx"), sess_options=so, providers=["CPUExecutionProvider"])
        self.dec = ort.InferenceSession(str(self.model_dir / "decoder.onnx"), sess_options=so, providers=["CPUExecutionProvider"])
        self.joint = ort.InferenceSession(str(self.model_dir / "joint_decision.onnx"), sess_options=so, providers=["CPUExecutionProvider"])
        self.h0 = np.zeros((1, 1, DECODER_HIDDEN), dtype=np.float32)
        self.c0 = np.zeros((1, 1, DECODER_HIDDEN), dtype=np.float32)

    def encode_features(self, feat: np.ndarray, length: int) -> Tuple[np.ndarray, int]:
        if length <= 0:
            return np.zeros((1, 512, 0), dtype=np.float32), 0
        outputs = self.enc.run(
            ["outputs", "encoded_lengths"],
            {
                "audio_signal": feat[None, :, :],
                "length": np.array([length], dtype=np.int64),
            },
        )
        enc = np.asarray(outputs[0], dtype=np.float32)
        enc_len = min(int(np.asarray(outputs[1]).reshape(-1)[0]), enc.shape[2])
        return enc, enc_len

    def decode_chunk(self, chunk: np.ndarray, chunk_start_sec: float) -> List[Tuple[int, float]]:
        feat, length = self.mel.features(chunk)
        enc, enc_len = self.encode_features(feat, length)
        if enc_len <= 0:
            return []
        dec_out = self.dec.run(
            ["decoder", "h_out", "c_out"],
            {
                "targets": np.array([[BLANK_ID]], dtype=np.int32),
                "h_in": self.h0,
                "c_in": self.c0,
            },
        )
        dec_step = np.asarray(dec_out[0], dtype=np.float32)
        h_state = self.h0
        c_state = self.c0
        tokens: List[Tuple[int, float]] = []
        t = 0
        emitted_at_t = 0
        steps = 0
        while t < enc_len:
            steps += 1
            if steps > enc_len * 20 + 1000:
                raise RuntimeError("decoder loop guard tripped")
            enc_step = np.ascontiguousarray(enc[:, :, t:t + 1])
            j_out = self.joint.run(
                ["token_id", "token_prob", "duration"],
                {"encoder_step": enc_step, "decoder_step": dec_step},
            )
            tok = int(np.asarray(j_out[0]).reshape(-1)[0])
            dur = int(np.asarray(j_out[2]).reshape(-1)[0])
            if tok == BLANK_ID:
                t += max(1, dur)
                emitted_at_t = 0
            else:
                tokens.append((tok, chunk_start_sec + t * 0.08))
                dec_out = self.dec.run(
                    ["decoder", "h_out", "c_out"],
                    {
                        "targets": np.array([[tok]], dtype=np.int32),
                        "h_in": h_state,
                        "c_in": c_state,
                    },
                )
                dec_step = np.asarray(dec_out[0], dtype=np.float32)
                h_state = np.asarray(dec_out[1], dtype=np.float32)
                c_state = np.asarray(dec_out[2], dtype=np.float32)
                if dur > 0:
                    t += dur
                    emitted_at_t = 0
                else:
                    emitted_at_t += 1
                    if emitted_at_t >= MAX_SYMBOLS_PER_STEP:
                        t += 1
                        emitted_at_t = 0
        return tokens

    @staticmethod
    def detokenize(vocab: List[str], tokens: List[Tuple[int, float]]) -> str:
        pieces = [vocab[tid] for tid, _ in tokens if 0 <= tid < len(vocab)]
        text = "".join(pieces).replace("\u2581", " ")
        return " ".join(text.split())

    def transcribe_samples(self, samples: np.ndarray) -> Tuple[str, float]:
        samples = np.asarray(samples, dtype=np.float32).reshape(-1)
        if samples.size == 0:
            return "", 0.0
        start = time.perf_counter()
        if samples.size <= MAX_AUDIO_SAMPLES:
            tokens = self.decode_chunk(samples, 0.0)
        else:
            step = int(SAMPLE_RATE * 13.0)
            tokens = []
            starts = list(range(0, samples.size, step))
            for i, s in enumerate(starts):
                e = min(s + MAX_AUDIO_SAMPLES, samples.size)
                chunk_start = s / SAMPLE_RATE
                chunk_end = e / SAMPLE_RATE
                chunk_tokens = self.decode_chunk(samples[s:e], chunk_start)
                lo = chunk_start + 1.0 if i > 0 else -1.0
                hi = chunk_end - 1.0 if e < samples.size else float("inf")
                tokens.extend((tid, ts) for tid, ts in chunk_tokens if lo <= ts < hi)
        return self.detokenize(self.vocab, tokens), time.perf_counter() - start


def load_wav_16k(path: Path) -> np.ndarray:
    """Load a 16 kHz mono PCM16 WAV; used only for local tests/benchmarks."""
    with wave.open(str(path), "rb") as wf:
        if wf.getframerate() != SAMPLE_RATE or wf.getnchannels() != 1 or wf.getsampwidth() != 2:
            raise ValueError("expected 16 kHz mono PCM16 WAV")
        raw = wf.readframes(wf.getnframes())
    return np.frombuffer(raw, dtype="<i2").astype(np.float32) / 32768.0
