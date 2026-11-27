---
name: browser-debug
description: Investigate web UI failures using Playwright MCP for reproduction and Chrome DevTools MCP for console, network and performance evidence.
---

# Browser debugging

1. Confirm target URL, expected behavior and observed failure; do not enter live credentials or submit destructive forms without explicit approval.
2. Reproduce navigation and interaction with Playwright MCP; gather screenshots and selector-based steps.
3. Use Chrome DevTools MCP to inspect console exceptions, network failures and performance bottlenecks.
4. Report exact URL paths, requests, status codes and affected frontend source paths; redact secrets and cookies.
5. Browser MCP backends are shared across Claude agents. Coordinate sessions or configure separate browser backends if tests may interfere.
6. Suggest a regression test and the smallest fix supported by the evidence.
