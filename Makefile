SHELL := /bin/bash
.PHONY: setup build up down ps check agents skills logs tui tui-build web test serve-install hooks web-if-missing
setup:
	./scripts/setup.sh
build:
	python3 scripts/agents-config.py
	source scripts/common.sh && export_claude_version && check_phei_src && docker compose build
up:
	./scripts/up.sh
ps:
	docker compose ps
check:
	./scripts/smoke.sh
agents:
	./scripts/agents.sh
skills:
	./scripts/skills.sh
# make agent-N attaches claude-N (any N up to AGENT_COUNT).
agent-%:
	./scripts/agent.sh $*
logs:
	docker compose logs --tail=100 --follow
down:
	@echo 'Removing all containers, preserving named Claude home volumes'
	docker compose down --remove-orphans
tui-build:
	cd tui && go build -o ../bin/stackctl .
tui: tui-build
	./bin/stackctl
# Host worker for the web UI's Containers page (stackctl serve) as a systemd user service.
serve-install: tui-build
	mkdir -p $(HOME)/.config/systemd/user
	sed "s|@ROOT@|$(CURDIR)|g" scripts/stackctl-serve.service > $(HOME)/.config/systemd/user/stackctl-serve.service
	systemctl --user daemon-reload
	@echo "Installed. Start it with: systemctl --user enable --now stackctl-serve"
web:
	cd broker/webui && npm ci --no-audit --no-fund && npm run build
# The broker embeds broker/web/ (build output, not in Git): build it once if missing.
web-if-missing:
	@[ -f broker/web/index.html ] || $(MAKE) web
# Tests: broker (incl. A2UI v1.0 schema checks), docker-gate, stackctl, web renderer.
test: web-if-missing
	cd broker && go test ./...
	cd docker-gate && go test ./...
	cd tui && go test ./...
	cd broker/webui && npm test
# Commit hooks that keep tooling attribution out of commits (also checked in CI).
hooks:
	git config core.hooksPath scripts/hooks
