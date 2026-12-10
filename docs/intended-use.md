---
type: Concept
title: "Who is marathon for, and how may it be used?"
description: "marathon is for personal, business and local use, with Claude accounts, hosted providers with an OpenAI-compatible API (OpenAI with its Codex models, and others) and your own model servers (vLLM, Ollama, OpenAI-compatible). Each account is used under its provider's terms; marathon is not a way to pool accounts or get around plan limits."
tags: [concept, use, providers, accounts, limits, local-model]
aliases: [intended use, terms, providers, plan limits, acceptable use]
status: stable
generated: {by: claude-code/opus-5-5, at: "2026-12-10T10:00:00Z"}
sources:
  - {id: agents-config, resource: ../scripts/agents-config.py, title: "AGENT_COUNT and LOCAL_AGENT_COUNT; either may be 0"}
  - {id: llm, resource: ../broker/llm.go, title: "The /llm gateway and its model servers"}
  - {id: llmopenai, resource: ../broker/llmopenai.go, title: "The translation for OpenAI-compatible servers"}
  - {id: compose, resource: ../compose.yaml, title: "Each agent's own home volume and login"}
---

# Who is marathon for, and how may it be used?

marathon is for people and organizations that run coding agents on their own machine and want
to follow and answer them from one place. It suits personal use, business use and fully local
use. It works with more than one model provider: Claude accounts, hosted providers such as
OpenAI (with its Codex models) through their API, and your own model servers.

Every account you connect stays bound by its provider's terms. marathon does not change those
terms, and it is not a tool to pool accounts or to get around plan or usage limits.

# Which uses does marathon support?

| Use | What it looks like |
|---|---|
| **Personal** | One person on their own machine, with their own account, answering their agents from the phone. |
| **Business** | A team or company runs the stack on its own server: each agent logs in with an account the organization holds for that use (for example seats of a team plan, or API billing through the Console), people sign in to the web UI through the company's OIDC provider, and the code stays on company machines. |
| **Local** | Agents run on your own model server, with no cloud model at all. Set `AGENT_COUNT=0` and `LOCAL_AGENT_COUNT` to the number you need.[^agents-config] Data stays in your infrastructure. |

You can mix them: for example Claude agents for open-source work and local-model agents for
code or data that must not leave the company network.

# Which model providers can the agents use?

| Provider | Agents | How they connect |
|---|---|---|
| Anthropic (Claude subscription or Console/API account) | `claude-1` … `claude-N` | Each agent logs in to its own account with `claude auth login` or `/login`; the login stays in that agent's volume.[^compose] |
| Your own model server: vLLM, Ollama | `claude-local-1` … | Through the broker's `/llm` gateway, which passes Claude Code's requests on as they are.[^llm] |
| Your own OpenAI-compatible server: LM Studio, llama.cpp, TGI, LiteLLM | `claude-local-1` … | Through the same gateway, which translates the requests to `/v1/chat/completions`.[^llmopenai] |
| A hosted provider with an OpenAI-compatible API: OpenAI (GPT and Codex models), or others such as OpenRouter or Mistral | `claude-local-1` … | Added as an OpenAI-compatible server with that provider's API key; the broker sends the requests, the agent never sees the key.[^llm] |

These agents need no Claude login. On your own model server they need no cloud account at all.

All agents use Claude Code as the agent program; the provider supplies the model. A hosted
provider is reached with an API key under that provider's API terms, not through a personal chat
subscription such as ChatGPT or Claude.ai. Data sent to a hosted provider leaves your
infrastructure, so keep the local agents' data on your own servers when it must stay there. The
Codex CLI itself does not run as an agent in marathon. See
[Run an agent on our own model server](how-to/run-local-model-agents.md).

# What is not intended?

marathon runs many agents, so it is easy to connect many accounts. Use each one as its provider
allows:

- **Do not use marathon to get around plan or usage limits.** Do not create or rotate accounts
  to multiply a plan's limits, and do not switch an agent to another account because the first
  one reached its limit. Circumventing limits violates the provider's terms, and it can get every
  account involved suspended.
- **Several subscriptions of one person do not add up.** Paying for each of them does not make
  it allowed to hold several personal plans and move between them, by hand or through agents
  and teams, whenever one runs out. Handing a task to another agent of the same person because
  of a limit is the same thing. Choose a plan or API billing that covers the work instead.
- **Do not share one person's subscription.** A personal plan belongs to the person who holds
  it. When several people or many agents need Claude, use accounts meant for that, such as
  seats of a team or enterprise plan, or API billing.
- **Use each account under its own terms.** Read the terms of every provider and plan you
  connect, and follow them for automated and parallel use. When in doubt, ask the provider.

When an agent reaches its limit, wait for the limit to reset, change to a larger plan or to API
billing, or give the work to a local-model agent on your own hardware. The **Usage** page and
stackctl's **Accounts** tab show each account's plan-limit use, so you can see a limit coming.

# Who is responsible?

You are. marathon is self-hosted software under the Apache License 2.0. dateo does not run it
for you and does not see your accounts. The operator of a stack decides which accounts and model
servers it uses, and is responsible for using them within their terms. marathon is independent
of Anthropic and not affiliated with or endorsed by Anthropic.

[^agents-config]: `scripts/agents-config.py`: `AGENT_COUNT` and `LOCAL_AGENT_COUNT` take any number from 0 up to the maximum.
[^compose]: `compose.yaml`: every agent has its own home and state volumes, which hold its login.
[^llm]: `broker/llm.go`: the `/llm` gateway, its servers and each local agent's model.
[^llmopenai]: `broker/llmopenai.go`: the translation from `/v1/messages` to `/v1/chat/completions`, streamed and with tool calls.
