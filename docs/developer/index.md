# Developer guide

Building, testing and changing the stack's own code.

* [Developer guide](developer-guide.md) - How to build, test and change the stack's own code (session-broker, web UI, stackctl, agent scripts), how each change reaches a running stack, and what to check before calling it done.
* [Repository layout](repository-layout.md) - What lives where in the repository: compose and scripts, the agent image, the session-broker and its web UI, stackctl, MCP bridges and tests.
* [Conventions](conventions.md) - The rules the stack's code and docs follow: dependencies and registries, security boundaries, A2UI usage, UI design and accessibility, compatibility with running agents, and the documentation format.
* [session-broker HTTP API](broker-api.md) - Every endpoint of the session-broker's two listeners: hook and relay endpoints for the agents, the web and stackctl API, and the host worker endpoints, with authentication and purpose.
* [How do I run a test broker?](test-broker.md) - Run a second session-broker on local ports with test tokens, feed it hook events and relay reports by hand, and look at the web UI on phone and desktop widths without touching the real stack.
* [How do I add a new kind of inbox item?](add-an-inbox-kind.md) - The checklist for a new inbox item kind across the broker, the A2UI surface, the web UI, stackctl, tests and docs, using the interrupted kind as the worked example.
* [UI design: stackctl and the web UI](ui-design.md) - How stackctl and the web UI apply the dateo Design System: the marathon mark and its rules, tokens, components, wording and accessibility rules.
* [OpenSSF Baseline Level 1](openssf-baseline.md) - How marathon meets each control of the OpenSSF Open Source Project Security Baseline at Level 1, with the evidence and the GitHub settings it depends on.
* [A2UI clean-up: assessment and plan](a2ui-plan.md) - Assessment of the broker's A2UI v1.0 surfaces against the specification, with the plan, its decisions and what is done.
* [What to adopt from phei](phei-adoption.md) - What the session-broker took from phei, what to take next and what to leave out, ranked by value.
