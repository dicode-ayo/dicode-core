---
status: accepted
---

# Stages come from Packs, not from Plans

A **Plan** says *what*: it splits a Work Item into child Work Items, each with Acceptance
Criteria. The **Stages** a Work Item moves through (for the factory: plan, implement,
validate, review) say *how*, and they come from the Owner's Packs, never from a Plan.

Plans are written by a planner, usually an agent. If a Plan could list its own Stages, the
planner could leave out the validate Stage, or point it at a Validation it wrote, and the
Work Item would reach Acceptance without anything independent having judged it. Keeping
Stages out of the Plan means the planner chooses what gets built, while the Owner's Packs
choose how every Work Item is built and checked. A Stage is a Work Item state plus the one
Task that moves it on, which is what the level-triggered reconcile loop acts on.

## Considered options

- **Each Plan lists its own Stages.** More flexible per item, but every Plan becomes a small
  workflow definition authored by the agent being judged.
- **A fixed Stage list built into the platform.** Simplest for the tracer bullet, but it hard-
  codes the code-factory shape into a platform that is also for non-code automation.
