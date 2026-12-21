---
name: sdd-orchestrate-docs
description: Orchestrates SDD documentation updates (SPEC_UPDATE protocol) in AGY using native sub-agents (define_subagent / invoke_subagent) and agent-instructor workflow CLI.
---

# SDD Documentation Orchestrator (AGY)

## Harness Resolution (Run First)

Before reading sub-agent profiles or starting the workflow, detect the active harness:

```bash
agent-instructor harness --show
```

- Confirm the detected harness with the user (or ask the user to pick from `available_harnesses` if `unknown`).
- Use `.sdd/models/<harness>.yaml` (for `agy`: `.sdd/models/agy.yaml`) and `.sdd/sub-agents/<harness>/` for the rest of the session.

Apply the rules defined in `.sdd/protocols/tools/CODE_INSPECT_TOOLS.md`.
Then, follow instructions on `.sdd/protocols/agents/orchestrator/DOCS.md`.

## Sub-agent Model Resolution & Registration

1. **Read `.sdd/models/agy.yaml` before dispatching:** Look up the target sub-agent profile's `default` model in `.sdd/models/agy.yaml`. If the value carries an `agy@` prefix (e.g., `agy@flash`, `agy@flash_lite`), strip the `agy@` prefix before passing `Model` to `invoke_subagent` (`inherit | flash_lite | flash | pro`).
2. **Register custom profiles via `define_subagent`:** Before calling `invoke_subagent` for `.sdd/harness/agy/agents/<profile>.md` (such as `sdd-doc-updater`), register it with `define_subagent` (setting `EnableWriteTools: true` for profiles that create/edit files or run commands) so it has the required write permissions.

## Per-Task Review Rule

- **One `sdd-reviewer` per task:** In the review phase, dispatch **one `sdd-reviewer` per `DOD-TASK<NNN>.md`** (evaluating only that task's ACKs). NEVER batch multiple tasks or all ACKs into a single `sdd-reviewer` invocation.
- **Approve by task:** When all ACKs for a task are approved, run `agent-instructor workflow review mark --task <TASK_ID> --status approved` instead of looping over individual `--ack` flags.

## Explicit `--harness` and `--model` Rule

- Every `agent-instructor workflow update` (including `--status in_progress` when starting a task and `--status completed|failed` on completion) and every `agent-instructor workflow judge` invocation MUST pass `--harness <harness>` (e.g., `agy`) and `--model <model>` (the resolved sub-agent model) explicitly. Never omit them.
