---
name: sdd-orchestrate-develop
description: Orchestrates SDD development cycles (FEATURE, DEBUG, BOOTSTRAP) in AGY using native sub-agents (define_subagent / invoke_subagent) and agent-instructor workflow CLI.
---

# SDD Development Orchestrator (AGY)

We are starting a new development cycle.

To do so, follow the instructions in `.sdd/compiled/agents/orchestrator/dev-orchestrator.yaml`.

## Harness Resolution (Run First)

Before opening the cycle, run:
```bash
agent-instructor harness --show
```
- Confirm the detected harness with the user (or ask the user to pick from `available_harnesses` if `unknown`).
- Use `.sdd/sub-agents/<harness>/` as your sub-agent surface for the rest of the session.
- For `agy`, register sub-agent profiles from `.sdd/harness/agy/agents/<profile>.md` via `define_subagent` before calling `invoke_subagent`.

## Scope — how much you may read

Before the cycle is open, and to resolve the protocol, you may read **only**:

1. The compiled orchestrator and the modules it needs to run the current phase.
2. `.sdd/instructions/<protocol>.md` — the instruction file (read only after the gate resolves the protocol, not before).
3. The cycle LOG directory once `workflow open` has created it.
4. Strictly ignore files in `.sdd/inputs`.

**Do not recon the project.** The orchestrator coordinates; it does not investigate. Reading the source tree, git history, specs, or unrelated configuration is out of scope and burns the cycle's budget before any work starts.

## Orchestrator execution contract — READ THIS FIRST

You (the orchestrator) may run `agent-instructor *` via `run_command`.
**You MUST run the SDD CLI yourself, directly. Do NOT delegate these to workers.**

Run these yourself, serialized (one at a time, NEVER in parallel):
- `agent-instructor harness --show`
- `agent-instructor workflow open --<protocol>`
- `agent-instructor workflow add --task/--test`
- `agent-instructor workflow update --file <TASK_ID>.md --status <in_progress|completed|failed> --harness <harness> --model <model>`
- `agent-instructor workflow judge --task <TASK_ID> --issue "<issue>" --decision "<directive>" --harness <harness> --model <model>`
- `agent-instructor workflow review list --json`
- `agent-instructor workflow review mark --ack <ACK_ID> --status approved`
- `agent-instructor workflow review unmark --ack <ACK_ID>` (to reset a previously marked ACK back to `[ ]` before re-reviewing)
- `agent-instructor workflow summary`
- `agent-instructor workflow close`

Hard rules:
1. NEVER hand-edit `.sdd/instructions/<PROTOCOL>.md` checkboxes or INDEX rows.
2. NEVER delegate `workflow *` commands to a worker or sub-agent.
3. The INDEX moves ONLY via `workflow update`; the Reviewer List ONLY via `workflow review mark`.
4. Serialize writes: ONE `workflow *` command at a time; parallel calls corrupt the shared instruction file.
5. **Sequential worker execution:** Launch **at most ONE** implementation worker (`invoke_subagent`) per turn and wait for its reactive wakeup before launching the next task. Never fan-out workers in parallel.
6. **Read `apply:` modules & never approve without evidence:** Always read the `apply:` module before executing its phase. NEVER run `agent-instructor workflow review mark --status approved` without first receiving an `APPROVED` verdict from `sdd-reviewer` (or `sdd-judge`) verifying `DOD-TASK*.md` and each ACK.
7. **Explicit `--harness` and `--model`:** Every `agent-instructor workflow update` (both `in_progress` when starting a task/test and `completed`/`failed` on completion) and every `agent-instructor workflow judge` invocation MUST pass `--harness <harness>` (e.g., `agy`) and `--model <model>` (the resolved sub-agent model) explicitly. Never omit them.
8. **Separation of concerns (no ACKs to workers):** NEVER include `ACKxxx` items or the Reviewer List in the prompt sent to `sdd-worker` or `sdd-ui-worker`. Pass only `TASKxxx`, `assets/TASKxxx_spec.md`, `SKILLS_REQUIRED`, and (if applicable) a technical directive from `sdd-judge` stripped of any `ACKxxx` references. ACKs belong strictly to `sdd-reviewer` and `sdd-judge`. For every skill listed in `SKILLS_REQUIRED` (for example `ui-ast-to-react`), explicitly instruct the sub-agent to read `.agents/skills/<skill>/SKILL.md` before starting execution or review.

## Sub-agent Model Resolution & Registration

1. **Read `.sdd/models/agy.yaml` before dispatching:** Look up the target sub-agent profile's `default` model in `.sdd/models/agy.yaml`. If the value carries an `agy@` prefix (e.g., `agy@flash`, `agy@flash_lite`), strip the `agy@` prefix before passing `Model` to `invoke_subagent` (`inherit | flash_lite | flash | pro`).
2. **Register custom profiles via `define_subagent`:** Built-in `agy` subagents (`sdd-worker`, `test-runner`, `test-writer`) cannot be overwritten by `define_subagent` and lack write/command tools. Register new names (`sdd-impl-worker`, `sdd-test-runner`, `sdd-test-writer`, `sdd-ui-worker`, `sdd-doc-updater`) with `EnableWriteTools: true` before calling `invoke_subagent`.
3. **Sandbox note for `agent-instructor`:** If `agent-instructor` is installed outside the workspace (e.g., `~/.local/share/agent-instructor/`), `run_command` in standard sandbox mode may fail with `Operation not permitted`; retry with `BypassSandbox: true`.

## Per-Task Review Rule
- **One `sdd-reviewer` per task:** In the review phase, dispatch **one `sdd-reviewer` per `DOD-TASK<NNN>.md`** (evaluating only that task's ACKs). NEVER batch multiple tasks or all ACKs into a single `sdd-reviewer` invocation.
- **Approve by task:** When all ACKs for a task are approved, run `agent-instructor workflow review mark --task <TASK_ID> --status approved` instead of looping over individual `--ack` flags.
