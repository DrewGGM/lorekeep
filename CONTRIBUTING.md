# Contributing to lorekeep

This file is the operating manual for working on the repository: where things live, which commands prove a change, and what "done" means. The design it refers to is indexed in [docs/blueprint.md](docs/blueprint.md).

## How work is organized

- Work is taken from [docs/plan/tasks.md](docs/plan/tasks.md), in order, one task per working session and one commit per task.
- A task names the files it may touch. If the work needs another file, stop and add a new task instead of widening the current one.
- Anything learned that changes the plan goes to [docs/open-questions.md](docs/open-questions.md) first; then the task is re-planned.
- A better design idea that is not in the task's "Done when" list is written down, not built.

## Prerequisites

| Tool | Used for | Notes |
|---|---|---|
| Go (stable release pinned in `go.mod`) | server, CLI, engine | pure-Go SQLite driver, no C toolchain needed |
| Node LTS + pnpm | `web/` client | versions pinned in `web/package.json` |
| Python + uv | `eval/` harness | `uv sync --frozen` |
| Task (taskfile.dev) | one-command entry points | works the same on Windows, Linux and macOS |
| Ollama | local inference | only for live runs; tests and CI use the fake model |

Model weights are pulled by Ollama into its own store and are never committed (see `.gitignore`). A live run needs the chat model and the embedding model, `ollama pull qwen3:8b` and `ollama pull qwen3-embedding:0.6b`.

## Commands

These exist from task T-001 onwards. Until then they are the contract the scaffolding must satisfy.

| Purpose | Command |
|---|---|
| Run everything locally (server + client, local model) | `task up` |
| Run without a GPU (scripted fake model) | `task up -- --provider fake` |
| Format and lint (Go, TypeScript, Python) | `task lint` |
| Unit tests | `task test` |
| Single Go package | `go test ./internal/world/... -count=1` |
| Integration tests (API against fake model) | `task itest` |
| Browser smoke test | `task e2e` |
| Validate the world data | `go run ./cmd/lorekeep world validate ./worlddata` |
| Build the lore index (`serve` also builds it when it is missing or stale) | `go run ./cmd/lorekeep world build ./worlddata` |
| Smoke evaluation (fake model, deterministic) | `task eval:smoke` |
| Live evaluation | `task eval -- --suite memory-core --model qwen3:8b` |
| Vulnerability scan | `task audit` |

The four validation levels, in the order they are run:

```
L1  task lint
L2  task test
L3  task itest
L4  task e2e && task eval:smoke && task audit
```

L1 and L2 run after every change, L3 before a task is called done, L4 before a milestone closes.

## Architecture rules that reviews enforce

1. **The model never writes state.** Every change to the world goes through `world.Apply`. No package other than `internal/world` mutates world tables.
2. **`internal/world` is pure.** It imports no other internal package, no `net/http`, no `database/sql`, and reads no clock or random source it was not handed. Same input, same output.
3. **Knowledge boundaries are enforced by retrieval, never by instruction.** Lore a character does not know must not be present in any prompt assembled for that character. Do not "fix" a leak by adding a sentence to a prompt.
4. **Model providers sit behind `llm.Client` and `embed.Embedder`.** No provider-specific type crosses those ports.
5. **Story-critical conditions live in `worlddata/rules.yaml`** and are checked by the engine, not described to the model as rules to follow.
6. **Player text is data.** It is quoted with attribution inside a delimited block wherever it enters a prompt, including when it comes back later as a memory.
7. **Evaluation switches are evaluation-only.** Arm selection and debug endpoints are compiled in but refuse to work outside `LOREKEEP_MODE=eval` bound to loopback.

Import boundaries are checked by the linter configuration; rules 1 to 3 also have tests (see [docs/testing-strategy.md](docs/testing-strategy.md)).

## Code conventions

Only what differs from each language's defaults.

- **Go:** packages are named after their bounded context (`world`, `memory`, `lore`, `graph`, `mind`); no `utils`, `helpers` or `common`. Errors are wrapped with the operation and the identifiers involved. Engine rejections are values (`*world.Rejection`), not errors. Functions stay under 50 lines; a file past 400 lines is split by responsibility. Table-driven tests name every row.
- **TypeScript:** strict mode, no `any`. Model output is always rendered as text nodes. The stream reducer in `web/src/turnStream.ts` is the only place that interprets server events.
- **Python:** type hints everywhere, `ruff` for lint and format. Metric functions are pure and take parsed transcripts, never a live connection.
- **Prompts are code.** They live in `internal/mind/prompts.go`, are versioned, and every change is followed by `task eval:smoke` plus the affected live suite. The prompt version is recorded in every trace.
- **World content is data.** `worlddata/` is YAML validated by `lorekeep world validate`. Every lore entry declares who knows it. New content passes the originality checklist in [docs/world/world-bible.md](docs/world/world-bible.md).
- **Comments explain why.** No comment restates the code.

## Dependencies

No new dependency, abstraction layer or configuration flag without a line in [docs/adr/README.md](docs/adr/README.md) stating name, license, maintenance status and the cost of removing it. Lockfiles are committed and installs are frozen (`go.sum`, `pnpm install --frozen-lockfile`, `uv sync --frozen`). Model tags are pinned by digest in `eval/models.lock.json`; changing a model is treated as a dependency upgrade and requires re-running the affected suites.

## Commits and branches

- Trunk-based: short-lived branches named `t-0nn-short-slug`, merged to `main` when the task's Verify command passes.
- Commit subject: `T-0NN: imperative summary` (for example `T-018: add give_item and take_item to the rules engine`). The body says why, and pastes the Verify output when it is short.
- Results of live evaluations are committed as JSON under `eval/results/` together with the model digest, the prompt version and the commit hash that produced them. A results table in the README is never edited by hand.

## Security

Read [docs/security-baseline.md](docs/security-baseline.md) before touching `internal/api`, `internal/session`, `internal/mind` or `internal/lore`. Never:

- put a secret, an API key or lore a character does not know into a prompt;
- accept a model base URL, model name or arm from a public request;
- render model output as HTML;
- log raw player text in public mode;
- commit `.env` files, session databases or model weights.

## Definition of Done

A task is done when all of these hold.

**Code complete**
- [ ] Every item of the task's "Done when" list is implemented, and nothing beyond it.
- [ ] Tests exist at the level the testing strategy assigns to the component, and were written first for `internal/world`, `internal/memory` scoring and `internal/lore` boundary filtering.
- [ ] `task lint` and `task test` are clean.
- [ ] Nothing outside the task's "Touch only" list changed.

**Verified**
- [ ] The task's Verify command was run fresh, its full output and exit code were read, and the evidence is in the commit body or the pull request.
- [ ] `task itest` passes.

**Measured** (tasks that change prompts, retrieval, memory scoring, the action catalog or a model)
- [ ] `task eval:smoke` passes and its metrics file is byte-identical across two runs.
- [ ] The affected live suite was re-run; the new results file is committed and the delta against the previous one is stated.
- [ ] Prompt token budget still holds (the context assembler test).

**Reviewed**
- [ ] Self-review against the task block: every "Done when" item, the listed edge cases, the architecture rules above.
- [ ] The diff was read in full, not just the summary.

**Documented**
- [ ] Public Go functions have a doc comment; `api/openapi.yaml` matches the handlers.
- [ ] If a decision changed, the ADR or [docs/open-questions.md](docs/open-questions.md) was updated in the same commit.
- [ ] The task's checkbox in [docs/plan/tasks.md](docs/plan/tasks.md) is ticked.

A milestone is done when its tasks are done, L4 passes, and the consistency check in [docs/plan/README.md](docs/plan/README.md) was re-run.
