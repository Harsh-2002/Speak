FROM debian@sha256:8aa5a7bf5a1955bddbe7d74fcdd0b91ab30e74362a8b73af672b0481b35b44a0

ENV HOME=/tmp \
    LD_LIBRARY_PATH=/opt/crispasr

RUN apt-get update \
    && apt-get install -y --no-install-recommends ca-certificates curl ffmpeg \
    && rm -rf /var/lib/apt/lists/*

COPY crispasr-linux-x86_64/ /opt/crispasr/
RUN chmod 0755 /opt/crispasr/crispasr

USER 10001:10001
WORKDIR /opt/crispasr
EXPOSE 8080

ENTRYPOINT ["/opt/crispasr/crispasr"]
CMD ["--server", "--host", "0.0.0.0", "--port", "8080", \
     "--backend", "cohere_v2", "-m", "/models/nano-q4.gguf", \
     "-t", "4", "-ck", "35", "--vad", "-vm", "/models/ggml-silero-v6.3.0.bin"]
