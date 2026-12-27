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

FROM crispasr:0.8.57-cpu

COPY --from=ui /speak /opt/speak/speak
COPY --from=tinyasr /tinyasr-transcribe /opt/speak/tinyasr-transcribe
COPY --from=tinyasr /src/LICENSE /opt/speak/licenses/tinyasr-LICENSE
COPY single/run.sh /opt/speak/run.sh

ENV HOME=/tmp \
    ASR_URL=http://127.0.0.1:8080 \
    MAYA_URL=http://127.0.0.1:8081 \
    MAX_UPLOAD_MB=70 \
    MAX_AUDIO_SECONDS=600 \
    GLOBAL_REQUESTS_PER_HOUR=60 \
    APP_VERSION=1.7.9

USER 10001:10001
WORKDIR /opt/speak
EXPOSE 3000

ENTRYPOINT ["/opt/speak/run.sh"]
CMD []
