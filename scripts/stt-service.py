#!/usr/bin/env python3
"""Local speech-to-text sidecar for MarketPulse AI.

Exposes GET /health and POST /transcribe (multipart field "audio") using
faster-whisper. The Go API proxies transcription requests to this service via
STT_URL and never exposes it directly to browsers.

Environment:
  STT_HOST            bind host (default 0.0.0.0 so the Go API can reach WSL)
  STT_PORT            bind port (default 8010)
  STT_MODEL           faster-whisper model name/path (default small.en)
  STT_DEVICE          cpu | cuda | auto (default cpu)
  STT_COMPUTE_TYPE    int8 | int8_float16 | float16 | float32 (default int8)
  STT_CPU_THREADS     CPU inference threads (default 4)
  STT_DOWNLOAD_ROOT   optional model cache directory
  STT_LANGUAGE        optional default language hint (empty = auto-detect)
  STT_MAX_AUDIO_BYTES max upload size in bytes (default 10 MiB)

Run:
  python stt-service.py
or:
  uvicorn stt-service:app --host 0.0.0.0 --port 8010
"""

from __future__ import annotations

import logging
import os
import tempfile
import threading
from contextlib import asynccontextmanager
from pathlib import Path
from typing import Optional

import uvicorn
from fastapi import FastAPI, File, Form, HTTPException, UploadFile
from fastapi.responses import JSONResponse

MODEL_NAME = os.getenv("STT_MODEL", "small.en").strip() or "small.en"
DEVICE = os.getenv("STT_DEVICE", "cpu").strip() or "cpu"
COMPUTE_TYPE = os.getenv("STT_COMPUTE_TYPE", "int8").strip() or "int8"
CPU_THREADS = max(1, int(os.getenv("STT_CPU_THREADS", "4")))
DOWNLOAD_ROOT = os.getenv("STT_DOWNLOAD_ROOT", "").strip() or None
DEFAULT_LANGUAGE = os.getenv("STT_LANGUAGE", "").strip() or None
MAX_AUDIO_BYTES = max(1, int(os.getenv("STT_MAX_AUDIO_BYTES", str(10 * 1024 * 1024))))

ALLOWED_SUFFIXES = {
    ".webm",
    ".ogg",
    ".oga",
    ".wav",
    ".mp3",
    ".m4a",
    ".mp4",
    ".flac",
    ".opus",
    ".aac",
    ".amr",
}

SUFFIX_BY_CONTENT_TYPE = {
    "audio/webm": ".webm",
    "video/webm": ".webm",
    "audio/ogg": ".ogg",
    "audio/wav": ".wav",
    "audio/x-wav": ".wav",
    "audio/wave": ".wav",
    "audio/mpeg": ".mp3",
    "audio/mp3": ".mp3",
    "audio/mp4": ".m4a",
    "audio/m4a": ".m4a",
    "video/mp4": ".m4a",
    "audio/flac": ".flac",
    "audio/opus": ".ogg",
    "audio/aac": ".aac",
    "audio/amr": ".amr",
}

_state: dict[str, object] = {"model": None, "load_error": None}
_model_lock = threading.Lock()
_infer_lock = threading.Lock()
logger = logging.getLogger("marketpulse.stt")


def _load_model():
    """Loads the faster-whisper model once at startup."""
    from faster_whisper import WhisperModel

    return WhisperModel(
        MODEL_NAME,
        device=DEVICE,
        compute_type=COMPUTE_TYPE,
        cpu_threads=CPU_THREADS,
        download_root=DOWNLOAD_ROOT,
    )


@asynccontextmanager
async def _lifespan(_app: FastAPI):
    try:
        with _model_lock:
            _state["model"] = _load_model()
            _state["load_error"] = None
    except Exception as exc:  # pragma: no cover - depends on local runtime
        _state["model"] = None
        _state["load_error"] = f"{type(exc).__name__}: {exc}"
        logger.exception("speech-to-text model failed to load")
        raise
    yield


app = FastAPI(title="MarketPulse STT", version="0.1.0", lifespan=_lifespan)


@app.get("/health")
def health():
    if _state.get("model") is None:
        return JSONResponse(
            status_code=503,
            content={
                "status": "loading",
                "model": MODEL_NAME,
                "device": DEVICE,
                "compute_type": COMPUTE_TYPE,
                "detail": _state.get("load_error") or "model is not loaded yet",
            },
        )
    return {
        "status": "ok",
        "model": MODEL_NAME,
        "device": DEVICE,
        "compute_type": COMPUTE_TYPE,
    }


def _safe_suffix(filename: str, content_type: str) -> str:
    suffix = Path(filename or "").suffix.lower()
    if suffix in ALLOWED_SUFFIXES:
        return suffix
    base_type = (content_type or "").split(";")[0].strip().lower()
    if base_type in SUFFIX_BY_CONTENT_TYPE:
        return SUFFIX_BY_CONTENT_TYPE[base_type]
    return ".webm"


@app.post("/transcribe")
def transcribe(
    audio: UploadFile = File(...),
    language: Optional[str] = Form(default=None),
):
    model = _state.get("model")
    if model is None:
        raise HTTPException(status_code=503, detail="speech-to-text model is not loaded")

    data = audio.file.read(MAX_AUDIO_BYTES + 1)
    if not data:
        raise HTTPException(status_code=400, detail="audio file is empty")
    if len(data) > MAX_AUDIO_BYTES:
        raise HTTPException(status_code=413, detail="audio file is too large")

    suffix = _safe_suffix(audio.filename or "", audio.content_type or "")
    tmp_path = None
    try:
        with tempfile.NamedTemporaryFile(prefix="mp-stt-", suffix=suffix, delete=False) as tmp:
            tmp.write(data)
            tmp_path = tmp.name
        lang = (language or DEFAULT_LANGUAGE or "").strip() or None
        with _infer_lock:
            segments, info = model.transcribe(
                tmp_path,
                language=lang,
                vad_filter=True,
                beam_size=5,
            )
            parts = []
            for segment in segments:
                text = (segment.text or "").strip()
                if text:
                    parts.append(text)
    except Exception as exc:
        logger.exception("transcription failed")
        raise HTTPException(status_code=500, detail="transcription failed") from exc
    finally:
        if tmp_path:
            try:
                os.unlink(tmp_path)
            except OSError:
                pass

    transcript = " ".join(parts).strip()
    return {
        "text": transcript,
        "language": getattr(info, "language", "") or "",
        "language_probability": float(getattr(info, "language_probability", 0.0) or 0.0),
        "duration": float(getattr(info, "duration", 0.0) or 0.0),
        "model": MODEL_NAME,
    }


if __name__ == "__main__":
    host = os.getenv("STT_HOST", "0.0.0.0").strip() or "0.0.0.0"
    port = int(os.getenv("STT_PORT", "8010"))
    uvicorn.run(app, host=host, port=port, log_level=os.getenv("STT_LOG_LEVEL", "info"))
