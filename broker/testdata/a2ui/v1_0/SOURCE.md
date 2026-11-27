A2UI v1.0 JSON Schemas, vendored unchanged for the surface tests (a2ui_test.go).

- agent_to_renderer.json, renderer_to_agent.json, common_types.json:
  github.com/google/A2UI, specification/v1_0/json/ at commit 24d1bf9c830071f74c9c908433e73cc6cbe0aa33
- basic_catalog.json: https://a2ui.org/specification/v1_0/catalogs/basic/catalog.json,
  retrieved 2026-11-27 (the schemas refer to it as "catalog.json")

Replace them together when the spec changes, then run `go test ./...`.
