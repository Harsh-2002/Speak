#!/usr/bin/env bash
set -Eeuo pipefail

: "${CRISPASR_API_KEYS:?CRISPASR_API_KEYS is required}"
: "${ASR_API_KEY:?ASR_API_KEY is required}"

COHERE_PID=""
MAYA_PID=""
UI_PID=""

cleanup() {
  trap - TERM INT
  local pid
  for pid in "$UI_PID" "$MAYA_PID" "$COHERE_PID"; do
    if [[ -n "$pid" ]] && kill -0 "$pid" 2>/dev/null; then
      kill -TERM "$pid" 2>/dev/null || true
    fi
  done
  wait || true
}

trap 'cleanup; exit 143' TERM INT

wait_for_engine() {
  local name=$1 pid=$2 port=$3 status
  for _ in {1..120}; do
    if ! kill -0 "$pid" 2>/dev/null; then
      status=0
      wait "$pid" || status=$?
      echo "$name engine exited before becoming ready (status $status)" >&2
      cleanup
      exit "${status:-1}"
    fi
    if curl -fsS --max-time 2 "http://127.0.0.1:${port}/health" >/dev/null 2>&1; then
      return 0
    fi
    sleep 1
  done
  echo "$name engine health check timed out" >&2
  cleanup
  exit 1
}

cd /opt/crispasr

# Both engines listen only on loopback. The UI is the only ingress.
engine_env=(env -u ASR_API_KEY -u SPEAK_VOICE_KEY -u SPEAK_VOICE_OPENCODE_AUTH -u SPEAK_VOICE_PUSH_TOKEN -u SPEAK_VOICE_HOME_TOKEN)
"${engine_env[@]}" /opt/crispasr/crispasr \
  --server \
  --host 127.0.0.1 \
  --port 8080 \
  --backend cohere_v2 \
  -m /models/nano-q4.gguf \
  -t 4 \
  -ck 35 \
  --vad \
  -vm /models/ggml-silero-v6.3.0.bin &
COHERE_PID=$!

"${engine_env[@]}" /opt/crispasr/crispasr \
  --server \
  --host 127.0.0.1 \
  --port 8081 \
  --backend qwen3 \
  -m /models/maya-transcribe-q4_k.gguf \
  -t 4 \
  -l hi \
  --vad \
  -vm /models/ggml-silero-v6.3.0.bin \
  --context "style: native" &
MAYA_PID=$!

wait_for_engine "Cohere" "$COHERE_PID" 8080
wait_for_engine "Maya" "$MAYA_PID" 8081

cd /opt/speak
env -u CRISPASR_API_KEYS \
  ASR_URL=http://127.0.0.1:8080 \
  MAYA_URL=http://127.0.0.1:8081 \
  MAX_UPLOAD_MB="${MAX_UPLOAD_MB:-70}" \
  MAX_AUDIO_SECONDS="${MAX_AUDIO_SECONDS:-600}" \
  GLOBAL_REQUESTS_PER_HOUR="${GLOBAL_REQUESTS_PER_HOUR:-60}" \
  /opt/speak/speak &
UI_PID=$!

set +e
wait -n "$COHERE_PID" "$MAYA_PID" "$UI_PID"
status=$?
set -e
echo "a supervised process exited with status $status; stopping the container" >&2
cleanup
exit "$status"
