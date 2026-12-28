---
status: accepted
---

# A Connection's credential never enters a VM; a declared Secret may

There are two kinds of credential. A **Connection** (an outside account the Owner authorized,
usually through OAuth) is never handed to a Run: the host inserts its credential into
outbound requests at the egress filter. A **Secret** (a value the Owner stored) may be
declared in a Task's Grant, and then the Run receives it, while it is removed from
everything the Run outputs.

Connections carry the most power (write access to the Owner's GitHub, Slack, calendars) and
are the credentials agents most need, so they are the ones a prompt-injected agent would
exfiltrate. Inserting them at egress means the VM never holds them. Applying the same rule
to every Secret would break any tool that reads a token from an environment variable or a
config file, which is most CLIs and SDKs, so plain Secrets stay usable inside the VM.

## Considered options

- **No credential ever enters a VM.** Strongest, but most tools stop working inside the VM.
- **Any declared credential enters the VM, as in v1.** Simplest, but OAuth tokens become
  exfiltratable by any agent that reads untrusted text.

## Consequences

Whether the model API key used by agents can move to the egress-only side is left to
experiment U4 (pi in a VM with key injection).
