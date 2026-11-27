SHELL := /bin/bash
.PHONY: setup build up down ps check agents skills agent-1 agent-2 agent-3 agent-4 agent-5 logs
setup:
	./scripts/setup.sh
build:
	docker compose build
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
agent-1 agent-2 agent-3 agent-4 agent-5:
	./scripts/agent.sh $(patsubst agent-%,%,$@)
logs:
	docker compose logs --tail=100 --follow
down:
	@echo 'Removing ALL instance profiles, preserving named Claude home volumes'
	docker compose --profile instances-5 down --remove-orphans
