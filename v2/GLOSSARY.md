# dicode v2

A local agent platform that runs Owner-defined automations in microVMs and drives planned,
validated work from a tracker.

## Language

### Automation

**Task**:
An Owner-defined automation: a definition of what to run, when, and with which permissions.
_Avoid_: Job, automation, script, subtask

**Run**:
One execution of a Task.
_Avoid_: Task (for an execution), job, invocation, attempt

**Retry**:
A new Run of the same Revision with the same input, linked to the Run it repeats.
_Avoid_: Attempt, rerun

**Source**:
A place Task definitions come from, such as a git repository or a local folder.
_Avoid_: Repo, catalog, TaskSet

**Revision**:
One exact, immutable version of a Task, covering everything that determines what it runs and may do.
_Avoid_: Version, hash, commit

**Pack**:
A named group of Tasks shipped together, which may define Stages.
_Avoid_: TaskSet, bundle, plugin, collection

### Work

**Work Item**:
A unit of work tracked in a tracker, which a Plan may split into child Work Items.
_Avoid_: Subtask, task, ticket, issue, card

**Plan**:
The split of a Work Item into child Work Items, each with its Acceptance Criteria.
_Avoid_: Pipeline, workflow, breakdown

**Stage**:
A state a Work Item is in, together with the one Task that moves it to its next state.
_Avoid_: Step, phase, pipeline step

**Claim**:
One machine's hold on a Work Item, which lapses unless renewed; only the holder acts on the item.
_Avoid_: Lease, lock, assignment

### Gates

**Gate**:
A point where only the Owner in person can let work go on: an Approval, a Plan Sign-off, an Acceptance or an Answer.
_Avoid_: Checkpoint, approval step

**Approval**:
The Owner's decision that a specific Revision of a Task may run.
_Avoid_: Trust, review, sign-off, Revision Approval, lock

**Plan Sign-off**:
The Owner's acceptance of a Plan, after which its work may start.
_Avoid_: Plan approval, approval

**Acceptance**:
The Owner's decision to merge a specific commit, made on that commit's Evidence.
_Avoid_: Merge approval, approval, sign-off

### Validation

**Validation**:
A Task whose purpose is to check a commit.
_Avoid_: Validator, test, check

**Acceptance Criterion**:
A statement in a Plan of what must hold for a Work Item to be done, naming the Validations that prove it.
_Avoid_: Requirement, definition of done

**Validation Set**:
The Validations a Work Item must pass, pinned by hash at Plan Sign-off.
_Avoid_: Test suite, checks

**Verdict**:
The pass or fail of one Validation for one commit, decided by the host.
_Avoid_: Result, status, outcome

**Evidence**:
The material a Verdict was decided from, bound to the commit it was produced for.
_Avoid_: Proof, report, artifacts

### Events

**Event**:
A fact recorded in the Event Log.
_Avoid_: Domain event, message, notification

**Event Log**:
The append-only record of every Event, which is the only way contexts learn what happened elsewhere.
_Avoid_: Queue, bus, stream

**Delivery**:
Something a vendor sent in, before the Gateway has verified it; only a verified Delivery becomes an Event.
_Avoid_: Webhook event, inbound event, payload

**Trigger**:
A rule on a Task saying when to start a Run: on a schedule, on matching Events, or by hand.
_Avoid_: Hook, chain, schedule (as the general term)

### Integration

**Gateway**:
The one boundary where the outside world reaches dicode and dicode reaches the Owner's outside accounts.
_Avoid_: Relay, broker, tunnel, edge

**Connection**:
One outside account the Owner has authorized dicode to act on; its credential is never handed to a Run.
_Avoid_: OAuth token, credential, account link

**Contract**:
A versioned interface the core calls and a Task implements.
_Avoid_: Integration, plugin, connector, adapter

**Tracker**:
A Task implementing the Tracker Contract: where the Owner's Work Items live.
_Avoid_: Issue tracker, backlog, board

**Telemetry Sink**:
A Task implementing the Telemetry Sink Contract, which receives Events for outside observation.
_Avoid_: Exporter, sink, collector

### Interaction

**Channel**:
A Task implementing the Channel Contract: one way of reaching the Owner, such as the web UI, Slack or Telegram.
_Avoid_: Notifier, transport, integration

**Notification**:
A one-way message to the Owner through a Channel.
_Avoid_: Alert, message, notice

**Question**:
Something a Run asks the Owner through a Channel, which waits for an Answer.
_Avoid_: Ask, prompt, ApprovalRequest

**Answer**:
The reply to one Question, which counts only once and only from the Owner's Channel Identity on that Channel.
_Avoid_: Response, reply, resume

**Channel Identity**:
The Owner's own verified account on a Channel, such as their Slack user.
_Avoid_: Channel user, handle, ChannelIdentity

### People and machines

**Owner**:
The one person a dicode install serves, and the only one who can give an Approval, a Plan Sign-off, an Acceptance or an Answer.
_Avoid_: User, operator, admin

**Machine**:
One computer running dicode for the Owner.
_Avoid_: Node, host, instance, device

### Access

**Grant**:
What a Revision is allowed to do once approved: its resolved permissions.
_Avoid_: Permissions, scope, capabilities

**Run Token**:
A Run's credential, never broader than its Revision's Grant and never able to pass a gate.
_Avoid_: Scoped token, ephemeral token, MCP token

**API Key**:
A credential that lets an outside client act for the Owner, except at the gates.
_Avoid_: Token, PAT, MCP key

### Secrets

**Secret**:
A value the Owner stored, which a Task may declare in its Grant to receive and which is removed from everything a Run outputs.
_Avoid_: Credential, env var, key
