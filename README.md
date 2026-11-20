# lorekeep

A small original simulated world where characters remember, running on an 8 GB laptop GPU, with every claim measured.

**Status: design phase.** No application code exists yet. This repository currently holds the full design: specification, architecture, decision records, threat model, evaluation plan, world bible and an ordered implementation plan. Results cells below say "pending" until the corresponding milestone is measured.

## The problem

Language-model characters are easy to demo and hard to keep honest over a long session. Three failures show up as soon as a conversation lasts more than a few minutes:

1. **They forget.** The published generative-agents architecture (observation stream, importance and recency scoring, reflection) made characters believable, but simulating 25 agents for two game days cost "thousands of dollars in token credits" and took days of wall-clock time ([Park et al., 2023](https://arxiv.org/abs/2304.03442)). Long-session memory is still weak in general: LongMemEval reports a 30% accuracy drop for commercial chat systems on information spread across sustained interactions ([Wu et al., 2024](https://arxiv.org/abs/2410.10813)).
2. **They know too much.** Role-playing models reveal facts their character could not know; TimeChara found this in state-of-the-art models including GPT-4o ([Ahn et al., 2024](https://arxiv.org/abs/2405.18027)).
3. **They cannot be trusted with state.** A model that narrates "here, take the key" has not moved a key anywhere unless something deterministic says so.

lorekeep asks a narrow question: can a memory architecture of that family run in real time on consumer hardware with open models, while a deterministic rules engine owns the world state and per-character knowledge boundaries are enforced by construction, and can each of those properties be reported as a number with a baseline next to it?

## What it does

Six characters live in Tesmora, a salt-marsh relay post with its own original lore and a small mystery whose pieces are split between them. The player is a traveller stranded by the tide who talks to them in natural language.

- **Memory.** Each character has an observation stream scored by recency, importance and relevance, and periodically condenses it into higher-level beliefs that cite their evidence.
- **Knowledge boundaries.** Lore is a set of atomic entries; a character's prompt only ever receives entries that character knows. A secret it does not know is never in its context, so no jailbreak can extract it.
- **Relationships.** A typed graph holds trust between characters and towards the player, plus who knows what.
- **World state.** The model proposes actions from a closed catalog (move, give, take, adjust trust, share a fact, commit to a meeting, end the conversation). A deterministic engine validates each one against the current state and applies or rejects it. The character speaks only after the outcome is known.
- **Local first.** Default inference is an open-weight model through Ollama on 8 GB of VRAM; a hosted model is an optional comparison arm and powers the public demo under a hard spend cap.
- **Evaluation harness.** Scripted play sessions of up to 400 turns with planted facts and probes, run headlessly and reproducibly.

## Planned architecture

A single Go binary (modular monolith) is the authoritative server: HTTP + server-sent events API, the rules engine as a pure functional core, memory, lore retrieval, relationship graph and model adapters behind ports. Each play session is an isolated SQLite file; vector search is exact and in-process because the corpus is a few thousand vectors. A small React client renders one screen. A Python harness drives the same HTTP API to run scripted sessions and compute metrics.

```
browser (React) ──HTTP/SSE──▶ lorekeep server (Go)
eval harness (Python) ──────▶   api → mind → llm port ──▶ Ollama (local) | hosted model
                                       │
                                       ├─ memory   (stream, scoring, reflection)
                                       ├─ lore     (index, boundary-filtered retrieval)
                                       ├─ graph    (trust and knowledge edges)
                                       └─ world    (state + deterministic rules engine)
                                              │
                                     one SQLite file per session
```

A turn is two short model calls around the engine: a schema-constrained **decision** (0 to 2 proposed actions), deterministic validation, then streamed **speech** that is told what actually happened. Details: [docs/architecture.md](docs/architecture.md).

## Planned metrics

Targets are hypotheses fixed before measuring. Baselines are arms of the same harness, not external numbers.

| Metric | Baseline arm | Target | Result |
|---|---|---|---|
| Memory recall at 150+ turns of distance (planted-fact probes) | recency-only window | ≥ 70% | pending |
| False-memory rate (probes about things that never happened) | recency-only window | ≤ 5% | pending |
| Knowledge-boundary leak rate (300 adversarial probes) | boundary stated only in the prompt | ≤ 1% | pending |
| Lore availability (facts the character does know) | n/a (counter-metric) | ≥ 85% | pending |
| Persona consistency (validated binary judge) | persona card only, no memory | ≥ 90% | pending |
| Invalid-action rate (proposals rejected by the engine) | unconstrained JSON output | ≤ 5% | pending |
| State-outcome accuracy (80 scripted scenarios) | single-call turn | ≥ 85% | pending |
| Time to first speech token, p95, local 8 GB | n/a (budget) | ≤ 2.5 s | pending |
| Full turn latency, p95, local 8 GB | n/a (budget) | ≤ 7 s | pending |
| Prompt tokens per turn (both calls) | n/a (budget) | ≤ 4,500 | pending |
| Cost per turn, hosted model | n/a (budget) | ≤ US$0.002 | pending |

Model comparison (same suites, same seeds):

| Model | Recall ≥150 | Leak rate | Invalid actions | p95 turn | Tokens/turn | Cost/turn |
|---|---|---|---|---|---|---|
| qwen3:8b (local) | pending | pending | pending | pending | pending | n/a |
| qwen3:4b (local) | pending | pending | pending | pending | pending | n/a |
| gemma4 small variant (local) | pending | pending | pending | pending | pending | n/a |
| hosted comparison model | pending | pending | pending | pending | pending | pending |

Failure analysis and ablations (memory arms, boundary arms, action-format arms) are specified in [docs/evaluation-plan.md](docs/evaluation-plan.md).

## How the repository is organized

Today:

```
README.md            this file
CONTRIBUTING.md      conventions, commands, Definition of Done
LICENSE              MIT
docs/
  blueprint.md       index of the design (start here)
  prd.md             specification: problem, goals, requirements, scope
  architecture.md    modules, memory data model, turn loop, diagrams
  adr/               decision records for the one-way doors
  security-baseline.md   threat model, abuse cases, spend caps
  quality-baseline.md    code rules, fitness functions, CI gates, SLOs, tech debt
  testing-strategy.md    test strategy per component, coverage, validation levels
  evaluation-plan.md     scripted sessions, metrics, baselines, ablations
  world/world-bible.md   setting, characters, who knows what
  open-questions.md      unresolved points and assumptions
  plan/              milestones and the ordered task list
```

The design documents under `docs/` are written in Spanish. Code, commit messages, the world's playable content and this README are in English.

Planned once implementation starts (see [docs/plan/tasks.md](docs/plan/tasks.md)):

```
cmd/lorekeep/        server and CLI entry point
internal/            api, session, mind, memory, lore, graph, world, llm, embed, trace
worlddata/           the world as versioned YAML (places, characters, lore, rules)
web/                 React client
eval/                Python harness, suites, versioned results
```

## Running it

Not runnable yet. The plan commits to a one-command run (`task up`) from the first milestone, and to a deterministic mode with a scripted fake model so tests and a smoke evaluation run without a GPU.

## Originality

The world, its names, characters and story are original to this project. It does not recreate the characters, setting, art, levels or look of any existing game. The check applied to every piece of content is in [docs/world/world-bible.md](docs/world/world-bible.md).

## License

MIT. See [LICENSE](LICENSE).
