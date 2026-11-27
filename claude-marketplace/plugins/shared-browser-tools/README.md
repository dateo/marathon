# Shared browser tools

A Claude Code plugin providing the same MCP server implementations as the
Playwright and Chrome DevTools plugins, via long-running Compose sidecars.

- Playwright uses Microsoft's mcr.microsoft.com/playwright/mcp image.
- Chrome DevTools uses Google's chrome-devtools-mcp Node package and Debian Chromium.

The plugin only registers network MCP endpoints. Browsers are not launched inside
Claude agent containers. Separate MCP client sessions get separate browser
processes/contexts, but do not assume browser isolation is a hardened security
boundary. Neither browser endpoint is mapped to a host port.
