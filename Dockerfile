FROM golang:1.27-alpine AS ui

WORKDIR /src
COPY go.mod go.sum ./
COPY backend ./backend
COPY frontend ./frontend
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /speak ./backend

FROM rust:bookworm AS tinyasr
WORKDIR /src
RUN git init -q \
    && git sparse-checkout set --no-cone /src/ /include/ /Cargo.toml /LICENSE \
    && git fetch -q --depth=1 --filter=blob:none https://github.com/dkaraush/tinyasr.git 39021c5372df3d311c9968583c60331e03ab097b \
    && git checkout -q --detach FETCH_HEAD \
    && cargo build --offline --release --features c-api
COPY tinyasr/transcribe.c /tmp/transcribe.c
RUN cc -std=c11 -O2 -Wall -Wextra -Werror -I include /tmp/transcribe.c \
    target/release/libtinyasr.a -lm -lpthread -ldl -o /tinyasr-transcribe

FROM debian:trixie-slim@sha256:faa19aad47c2bab02ff384beff2e98af8a452d6a089015a639b502e123d48979 AS ffmpeg
ARG FFMPEG_VERSION=9.1
ARG FFMPEG_SHA256=1a4d394ae63d190a526cd052eb4415c156b5c5e2df37efab41a7de0b8fde2433
RUN apt-get update \
    && apt-get install -y --no-install-recommends \
        build-essential ca-certificates curl nasm xz-utils \
    && rm -rf /var/lib/apt/lists/*
WORKDIR /src
RUN curl -fsSLo ffmpeg.tar.xz "https://ffmpeg.org/releases/ffmpeg-${FFMPEG_VERSION}.tar.xz" \
    && echo "${FFMPEG_SHA256}  ffmpeg.tar.xz" | sha256sum -c - \
    && tar -xf ffmpeg.tar.xz --strip-components=1 \
    && rm ffmpeg.tar.xz \
    && ./configure \
        --prefix=/usr/local \
        --disable-everything \
        --disable-autodetect \
        --disable-network \
        --disable-doc \
        --disable-debug \
        --disable-avdevice \
        --disable-swscale \
        --disable-ffplay \
        --disable-shared \
        --enable-static \
        --enable-protocol=file,pipe \
        --enable-demuxer=aac,ac3,aiff,amr,amrnb,amrwb,eac3,flac,matroska,mov,mp3,ogg,wav,w64 \
        --enable-decoder=aac,aac_fixed,ac3,adpcm_ima_wav,adpcm_ms,alac,amrnb,amrwb,eac3,flac,gsm,gsm_ms,ilbc,mp3,mp3float,opus,pcm_alaw,pcm_f32be,pcm_f32le,pcm_f32le_planar,pcm_mulaw,pcm_s16be,pcm_s16le,pcm_s16le_planar,pcm_s24be,pcm_s24le,pcm_s24le_planar,pcm_s32be,pcm_s32le,pcm_s32le_planar,pcm_u8,speex,vorbis,wavpack \
        --enable-parser=aac,aac_latm,ac3,amr,flac,mpegaudio,opus,vorbis \
        --enable-filter=aformat,anull,aresample,asetpts,atrim,volume \
        --enable-encoder=pcm_f32le,pcm_s16le \
        --enable-muxer=pcm_f32le,pcm_s16le \
    && make -j"$(nproc)" \
    && install -s -m 0755 ffmpeg ffprobe /usr/local/bin/

FROM crispasr:0.8.57-cpu AS crisp

FROM debian:trixie-slim@sha256:faa19aad47c2bab02ff384beff2e98af8a452d6a089015a639b502e123d48979 AS runtime
RUN apt-get update \
    && apt-get install -y --no-install-recommends \
        ca-certificates coreutils curl libgcc-s1 libstdc++6 \
    && rm -rf /var/lib/apt/lists/*

ENV HOME=/tmp \
    LD_LIBRARY_PATH=/opt/crispasr \
    ASR_URL=http://127.0.0.1:8080 \
    MAYA_URL=http://127.0.0.1:8081 \
    MAX_UPLOAD_MB=70 \
    MAX_AUDIO_SECONDS=600 \
    GLOBAL_REQUESTS_PER_HOUR=60 \
    APP_VERSION=1.8.4

WORKDIR /opt/speak
COPY --from=ui /speak /opt/speak/speak
COPY --from=tinyasr /tinyasr-transcribe /opt/speak/tinyasr-transcribe
COPY --from=tinyasr /src/LICENSE /opt/speak/licenses/tinyasr-LICENSE
COPY --from=ffmpeg /usr/local/bin/ffmpeg /usr/local/bin/ffprobe /usr/local/bin/
COPY --from=ffmpeg /src/LICENSE.md /opt/speak/licenses/ffmpeg-LICENSE.md
COPY --from=ffmpeg /src/COPYING.LGPLv2.1 /opt/speak/licenses/ffmpeg-COPYING.LGPLv2.1
COPY --from=crisp \
    /opt/crispasr/crispasr \
    /opt/crispasr/libc2pa_c.so \
    /opt/crispasr/libopenblas.so.0 \
    /opt/crispasr/libgfortran.so.5 \
    /opt/crispasr/libgomp.so.1 \
    /opt/crispasr/libquadmath.so.0 \
    /opt/crispasr/LICENSE \
    /opt/crispasr/THIRD_PARTY_NOTICES.txt \
    /opt/crispasr/
COPY single/run.sh /opt/speak/run.sh

USER 10001:10001
EXPOSE 3000
ENTRYPOINT ["/opt/speak/run.sh"]
CMD []
