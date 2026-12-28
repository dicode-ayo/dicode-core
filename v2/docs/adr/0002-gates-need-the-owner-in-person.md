---
status: accepted
---

# Gates need the Owner in person

Approval, Plan Sign-off, Acceptance and Answer are **Gates**, and only the Owner in person
passes one: through a signed-in browser session, or through their verified Channel Identity.
An **API Key** acts for the Owner everywhere else. A **Run Token** never exceeds its
Revision's Grant. Neither can pass a Gate, and no setting changes that.

v1's ADR-0002 rests on one sentence: an agent must not hold a credential that can approve or
merge its own work. In v2 the agents are not only Tasks inside microVMs holding Run Tokens;
they are also outside clients such as Claude Code driving dicode over MCP with an API Key. If
an API Key were the full Owner, any agent handed one could approve its own Task and accept
its own commit, and "the Owner approved it" would stop meaning a person looked.

## Considered options

- **An API Key is the full Owner.** Simplest, and rejected for the reason above.
- **Per-key scopes chosen by the Owner.** Flexible, but a scope that includes the Gates is
  then one checkbox away, and the guarantee becomes a configuration the Owner must get right.
