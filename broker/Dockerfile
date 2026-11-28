# Docker Hub images come through DOCKER_REGISTRY: docker.io by default, or a
# pull-through cache to avoid Docker Hub's rate limit.
ARG DOCKER_REGISTRY=docker.io
FROM ${DOCKER_REGISTRY}/golang:1.26-alpine AS build
WORKDIR /src
COPY broker/go.mod broker/go.sum ./
RUN go mod download
COPY broker/*.go ./
COPY broker/web ./web
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /session-broker .

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /session-broker /session-broker
USER nonroot
EXPOSE 8790 8791
ENTRYPOINT ["/session-broker"]
