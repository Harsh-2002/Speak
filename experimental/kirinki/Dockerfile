FROM python:3.12-slim

ENV PYTHONDONTWRITEBYTECODE=1 \
    PYTHONUNBUFFERED=1 \
    PIP_NO_CACHE_DIR=1 \
    HOME=/tmp \
    TMPDIR=/tmp

RUN apt-get update \
    && apt-get install -y --no-install-recommends ffmpeg \
    && rm -rf /var/lib/apt/lists/* \
    && groupadd -g 10001 kirinki \
    && useradd -u 10001 -g 10001 -M -d /tmp -s /usr/sbin/nologin kirinki

WORKDIR /app

COPY experimental/kirinki/requirements.txt ./requirements.txt
RUN python -m pip install --no-cache-dir --requirement requirements.txt

COPY experimental/kirinki/kirinki_onnx.py experimental/kirinki/server.py ./

USER 10001:10001
EXPOSE 8000

ENV KIRINKI_MODEL_DIR=/models/kirinki \
    KIRINKI_THREADS=4 \
    KIRINKI_PORT=8000

ENTRYPOINT ["python", "/app/server.py"]
