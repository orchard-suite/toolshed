---
name: toolshed
description: Answer what a managed machine holds for its agents and whether it should. Use when asked which plugins, skills, agents, MCP servers, agent apps, or command lines a person's machine has, at what version, from where, whether a copy is a duplicate or unapproved, who has a tool, or what a pack hands out.
---

# Toolshed

Toolshed's tools answer from what each machine last reported. Its
connection instructions say what each tool and status means; read them,
not this file, for that.

1. A question about one person or one machine: `toolshed_machines` with
   `person`, then `toolshed_machine` with the machine's id. Narrow a long
   answer with `status`.
2. A question about one tool across the estate (who has it, which
   versions, who has two): `toolshed_installs` with its kind and name.
3. A question about what should be there: `toolshed_shed`, with `pack`
   for one pack.

On a machine Tender keeps, a plugin from the marketplace `toolshed` is one
Tender put there. Who holds a tool is changed by an administrator in the
estate's Vantage, never here.

Say when a machine last reported (`scannedAt`), in the person's time
zone. A machine that has not reported is not in Toolshed: say so, never
guess what it holds.
