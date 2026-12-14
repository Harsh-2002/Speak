FROM golang:1.27-alpine AS build

WORKDIR /src
COPY go.mod ./
COPY go.sum ./
COPY main.go ./
COPY static ./static
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /asr-ui .

FROM alpine:3.22

RUN apk add --no-cache ffmpeg
COPY --from=build /asr-ui /asr-ui

ENV HOME=/tmp \
    APP_VERSION=1.7.4
USER 10001:10001
EXPOSE 3000

ENTRYPOINT ["/asr-ui"]
