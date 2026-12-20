FROM golang:1.27-alpine AS ui

WORKDIR /src
COPY go.mod go.sum ./
COPY backend ./backend
COPY frontend ./frontend
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /speak ./backend

FROM crispasr:0.8.57-cpu

COPY --from=ui /speak /opt/speak/speak
COPY single/run.sh /opt/speak/run.sh

ENV HOME=/tmp \
    ASR_URL=http://127.0.0.1:8080 \
    MAYA_URL=http://127.0.0.1:8081 \
    MAX_UPLOAD_MB=70 \
    MAX_AUDIO_SECONDS=600 \
    GLOBAL_REQUESTS_PER_HOUR=60 \
    APP_VERSION=1.8.0

USER 10001:10001
WORKDIR /opt/speak
EXPOSE 3000

ENTRYPOINT ["/opt/speak/run.sh"]
CMD []
