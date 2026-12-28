---
status: accepted
---

# Packs replace TaskSets, with no nesting and no overrides

v2 groups Tasks into **Packs**: a named set of Tasks shipped together, which may define
Stages. A Pack cannot include another Pack and cannot override a field of a Task it did not
define. To change a Task from someone else's Pack, the Owner copies it into their own Source.

The reason is what an Approval means. An Approval binds to a Revision, and a Revision must
cover everything that determines what a Task runs and may do. In v1, a Task's effective
definition depended on the chain of TaskSets above it, so the content hash had to fold in
overrides from parents the Task's author never saw, and the review surface had to resolve
that chain to show what would run. Nesting was also an attack surface: #740 had a nested ref
naming a daemon environment variable as a git credential. Without overrides, a Task's
Revision is a function of its own files, resolved permissions and image digest, and nothing
else.

## Considered options

- **Keep v1's TaskSets.** Familiar, and lets the Owner disable or patch a built-in in place.
  Rejected because every override makes "what was approved" depend on something outside the
  Task.
- **No grouping at all; a Source is the group.** Simplest, but a Source holding part of a
  factory Pack would have nowhere to define Stages.

## Consequences

Disabling a built-in Task is a property of the install (which Packs and Tasks are enabled),
not an override of the Task. Forking a Task to change one field produces a new Task with its
own Revision and its own Approval.
