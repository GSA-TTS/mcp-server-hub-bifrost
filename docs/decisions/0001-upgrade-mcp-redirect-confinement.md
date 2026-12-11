---
title: "Apply upstream MCP redirect policy to released Bifrost core"
description: "Isolated candidate security patch, pending verification and adoption"
status: draft
decision_status: proposed
tier: 2
date: "2026-12-10"
nist_controls: ["SC-7", "AC-4", "SI-10", "SA-11", "SR-3"]
related_files: ["../../core/mcp/clientmanager.go", "../../core/mcp/clientmanager_test.go", "../../core/mcp/redirect_integration_test.go"]
---

# Apply upstream MCP redirect policy to released Bifrost core

## Context and decision

Released core v1.18.0 lacks the custom-client redirect policy introduced by
upstream commit 09afa65919ab22c33893d29f7e4287ca33e1c7e4 (PR #10436).
Apply its policy semantics to both factory branches without importing unrelated
development/harness changes. Preserve proxy/TLS/dial guards and schemas.

Same-origin redirects and same-host default-port HTTP-to-HTTPS upgrades remain
allowed. Other origins and excessive chains return the original 3xx response.
This differs from the stricter fallback backport's transport-error behavior.

## Verification and limits

Factory tests assert both branches, origin/default-port/upgrade behavior and
hop limits. Ported live harness covers shared HTTP/SSE, per-user acquisition,
OAuth/header verification and injected proxy transport. Execution is pending.
Zero forbidden-target contact is required, not merely an error return.

Obot's alternate module file selects this local core with upstream mcp-go v1.8.0;
core's own dependency-module replacement is not inherited by Obot. Standalone
core execution with its original maximhq/mcp-go replacement is not equivalent
to that composition. Compile and test via Obot selection before adoption.
SSE-origin security, guardrails, stored configuration and final scans/review
remain gates. No dependency-module files, CI or production pins changed here.

## Alternatives and rollback

### Native inference post-hook panic policy

The candidate upstream default recovers a post-LLM panic and passes original
output onward. Obot's mandatory native inference checks require fail-closed
behavior. The approved draft adds a trusted-caller context opt-in and private
typed panic identification. Opted-in panic returns no response and a constant
error before later hooks can recover it. Ordinary errors and opt-out behavior
are preserved. Obot enables this only for native ChatCompletion; its existing
deferred cancellation controls child context lifetime without canceling caller.
Tests cover streaming dispatch and nonstreaming, opt-in/out, ordinary errors and
later-hook exclusion. Already delivered stream bytes cannot be recalled.
Execution and independent review are pending; no production approval implied.

Retain tested old-version backports as fallback; reject broad dev adoption solely
to obtain this policy. No release is authorized. Rollback removing confinement
would reintroduce risk and requires human approval. OpenCode AI agent authored
this draft; independent review required.
