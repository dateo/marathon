# Docker Hub images come through DOCKER_REGISTRY (a pull-through cache, default
# docker.autonubil.net; docker.io for Docker Hub itself) to avoid its rate limit.
ARG DOCKER_REGISTRY=docker.autonubil.net
FROM ${DOCKER_REGISTRY}/golang:1.26-alpine AS build
WORKDIR /src
COPY broker/go.mod broker/go.sum ./
RUN go mod download
COPY broker/*.go ./
COPY broker/web ./web
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /session-broker .
# The state volume (the local model choice, llm.go): a named volume takes this
# directory's owner, so nonroot can write it.
RUN mkdir -p /state

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /session-broker /session-broker
COPY --from=build --chown=65532:65532 /state /var/lib/broker
USER nonroot
EXPOSE 8790 8791
ENTRYPOINT ["/session-broker"]
