# whisper: speech to text for the web UI's microphone button (SPEECH_TO_TEXT=on,
# compose.speech.yaml). whisper.cpp's server, built from a pinned release, with
# one model baked in and checked against its published SHA-256. It runs on this
# machine's CPU: the audio never leaves the stack.
# Docker Hub images come through DOCKER_REGISTRY: docker.io by default, or a
# pull-through cache to avoid Docker Hub's rate limit.
ARG DOCKER_REGISTRY=docker.io

FROM ${DOCKER_REGISTRY}/debian:trixie-slim AS build
# whisper.cpp v1.9.5 (2026-10-06), MIT; the tag must point at this commit.
ARG WHISPER_VERSION=v1.9.5
ARG WHISPER_COMMIT=d1be6fde11ac6e0407606b4e42fe72d34add8037
RUN apt-get update && apt-get install -y --no-install-recommends \
      build-essential cmake git ca-certificates curl && \
    rm -rf /var/lib/apt/lists/*
WORKDIR /src
RUN git clone --depth 1 --branch "$WHISPER_VERSION" https://github.com/ggml-org/whisper.cpp . && \
    test "$(git rev-parse HEAD)" = "$WHISPER_COMMIT"
# Built for this machine's CPU (GGML_NATIVE, the default): the image is built
# where it runs. Static, so the runtime image needs only libgomp.
RUN cmake -B build -DCMAKE_BUILD_TYPE=Release -DBUILD_SHARED_LIBS=OFF \
      -DWHISPER_BUILD_TESTS=OFF -DWHISPER_SDL2=OFF && \
    cmake --build build -j"$(nproc)" --target whisper-server

# The model (ggerganov/whisper.cpp on Hugging Face, the OpenAI Whisper weights,
# MIT). WHISPER_MODEL picks one; each is checked against its LFS SHA-256.
ARG WHISPER_MODEL=large-v3-turbo-q5_0
RUN case "$WHISPER_MODEL" in \
      base)                sum=60ed5bc3dd14eea856493d334349b405782ddcaf0028d4b5df4088345fba2efe ;; \
      small)               sum=1be3a9b2063867b937e64e2ec7483364a79917e157fa98c5d94b5c1fffea987b ;; \
      medium-q5_0)         sum=19fea4b380c3a618ec4723c3eef2eb785ffba0d0538cf43f8f235e7b3b34220f ;; \
      large-v3-turbo-q5_0) sum=394221709cd5ad1f40c46e6031ca61bce88931e6e088c188294c6d5a55ffa7e2 ;; \
      large-v3-turbo-q8_0) sum=317eb69c11673c9de1e1f0d459b253999804ec71ac4c23c17ecf5fbe24e259a1 ;; \
      *) echo "WHISPER_MODEL=$WHISPER_MODEL: choose base, small, medium-q5_0, large-v3-turbo-q5_0 or large-v3-turbo-q8_0" >&2; exit 1 ;; \
    esac && \
    curl -fsSL --retry 3 -o /model.bin "https://huggingface.co/ggerganov/whisper.cpp/resolve/main/ggml-${WHISPER_MODEL}.bin" && \
    echo "$sum  /model.bin" | sha256sum -c -

FROM ${DOCKER_REGISTRY}/debian:trixie-slim
RUN apt-get update && apt-get install -y --no-install-recommends libgomp1 && \
    rm -rf /var/lib/apt/lists/*
COPY --from=build /src/build/bin/whisper-server /usr/local/bin/whisper-server
COPY --from=build /model.bin /models/model.bin
USER 65532:65532
EXPOSE 8080
# The language comes with each request (the web UI's choice, or auto).
ENTRYPOINT ["/bin/sh", "-c", "exec /usr/local/bin/whisper-server --host 0.0.0.0 --port 8080 -m /models/model.bin -l auto -t \"${WHISPER_THREADS:-4}\" --public /nonexistent"]
