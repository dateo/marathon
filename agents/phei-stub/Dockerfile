# Placeholder phei image: used when PHEI_SRC is empty or its source cannot be
# reached. It carries the `phei` command the agent image copies (a no-op for
# hooks) and runs nothing.
ARG DOCKER_REGISTRY=docker.io
FROM ${DOCKER_REGISTRY}/busybox:1.37.0
COPY phei /usr/local/bin/phei
CMD ["sleep", "infinity"]
