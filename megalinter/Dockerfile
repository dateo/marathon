FROM ghcr.io/oxsecurity/megalinter:v10

# Reuse all MegaLinter tools already present in the official image.
# No Docker daemon/socket is exposed to either Claude agent.
COPY megalinter/server.py /opt/claude-megalinter/server.py
EXPOSE 8079
ENTRYPOINT ["python", "/opt/claude-megalinter/server.py"]
