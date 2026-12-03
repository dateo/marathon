# Docker Hub images come through DOCKER_REGISTRY: docker.io by default, or a
# pull-through cache to avoid Docker Hub's rate limit.
ARG DOCKER_REGISTRY=docker.io

FROM ${DOCKER_REGISTRY}/golang:1.26-alpine AS build
WORKDIR /src
# Standard library only: there is no go.sum and nothing to download.
COPY docker-gate/go.mod ./
COPY docker-gate/*.go ./
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /docker-gate .

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /docker-gate /docker-gate
USER nonroot
EXPOSE 2375
ENTRYPOINT ["/docker-gate"]
