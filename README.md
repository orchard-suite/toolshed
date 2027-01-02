# Toolshed

Toolshed answers one question for an estate: what may run on its
machines, where it came from, and whether each machine holds it. It is a
member of the Orchard suite, on the floor beside Rootstock: Rootstock
delivers software to environments, Toolshed delivers tools to machines.

It says who holds what, and Tender, the suite's device agent, makes each
person's machine match: it asks every few minutes, and installs only what a
list signed by the estate names. A machine Tender does not keep gets its
tools from the estate's own installers (device management, a configuration
tool, the sandbox base image). Tender also reports what each machine really
holds, and Toolshed sets that against the estate's shed.

## What it does today

- **Takes each machine's report.** Tender's agent-tooling reader, in
  `reader/`, reads the machine's host name, every AI agent or assistant
  app and command line it knows (each copy, its version, and how it was
  installed), every plugin and the marketplace it came from, the skills
  and agents placed outside a plugin, and every MCP server each harness
  is wired to: Claude Code and Codex in full, and the MCP servers of
  Gemini CLI and Cursor. It finds a desktop app where the operating
  system records it: a bundle in `/Applications` or `~/Applications` on a
  Mac; on Windows, the installed programs (for every person in both
  registry views, and for the person) and the person's MSIX and Store
  packages. Tender posts the report, signed with the device's
  certificate, to `/tender/v1/readers/toolshed`. The ask's answer names
  every command line and app the shed admits (`look.tools`, with
  `look.clis` for an older reader), so an estate adds a tool to look for
  with no release. Anything found that the shed does not admit is
  `unapproved`. A machine shows by the host name it reports, and keeps
  its device id. A skill Toolshed placed reports the version its
  installer recorded.
- **Sets a machine against its packs.** Each row is `ok`, `behind`,
  `ahead`, `differs`, `missing`, `duplicate`, `wrong_source`,
  `not_in_pack`, or `unapproved`, worst first.
- **Answers people and agents.** `/v1` on the machine door, and four
  read-only agent tools on `/mcp`: `toolshed_machines`,
  `toolshed_machine`, `toolshed_installs`, and `toolshed_shed`.

- **Gives a tool, and takes it.** Letting a new tool in is a reviewed
  change to the shed. Who has it is a record here: `POST /v1/changes`
  gives a tool to one person or one directory group, or takes it, names
  who pressed, and holds at once in every session they start and on every
  computer Tender keeps. See "Give and take".
- **Keeps each laptop on its person's tools.** Tender asks which tools its
  person holds, gets the missing ones, and takes away the ones that are no
  longer theirs. See "Keep a machine".
- **Checks who signed what it admits.** `toolshed shed verify <file>`
  takes every tool that names its `signer` and checks that the admitted
  version is published at its `artifact` with that signature. It names each
  digest it proved, and fails on any it could not. An estate's pipeline runs
  it on a change to the shed, before a marketplace serves the version. It
  runs `cosign`, which must be on the PATH.

- **Keeps Intune holding every laptop pack.** `toolshed intune apply`
  renders the shed into Intune's own objects and makes Intune match: the
  Claude Code policy (a macOS preference profile and a Windows
  remediation), one more policy for each settings ring with its Codex
  config, and for each pack a macOS script for its command lines,
  a macOS script for its plugins and skills, and one Windows remediation.
  Each object goes to the groups of the pack's rings. It owns only objects
  whose names start with the estate's prefix: a pack removed or renamed
  leaves nothing behind, and a tool dropped from a pack is removed from
  the laptops it put it on. `toolshed intune plan` says what it would
  change. The estate's pipeline runs apply after a change to the shed
  lands; the hub never writes to Intune.

  A plugin installs as the person signed in, with their Claude Code
  command line: the script adds the plugin's marketplace when they do not
  have it, and updates Claude Code once when it is too old to read the
  marketplace or its cached copy lacks the plugin. A laptop
  with no Claude Code command line lacks it: detection says Claude Code
  is not installed and its plugins wait for it, and the laptop is not
  counted as holding the pack.
  A failure carries its reason into Intune: every failure the Windows
  remediation meets goes to its errors, which Intune keeps, as well as
  the next detection's `lacks` line.

Owed, on the suite's roadmap: intake that checks each source's proof on its
own and re-signs, renderers for a configuration tool and the sandbox base image,
rollout by ring, events to Annals, inventory to Orrery, sign-in for
people and OAuth on `/mcp`.

## The shed file

One reviewed file in the estate's own repository is the desired state:
the marketplaces plugins may come from, every admitted tool with its source
and version, and the packs. [`examples/shed.yaml`](examples/shed.yaml) has
one of everything.

- A **tool** has a `name`, a `kind` (`plugin`, `skill`, `agent`,
  `mcp_server`, `cli`, `app`, `image`), a `source`, and a `version`, or a
  `digest` for a skill or an agent. A tool whose source signs its releases
  names its `signer`, the whole address of the workflow that signs, and its
  `artifact`, the OCI reference of a release with `{version}` where the
  version goes. A plugin names its `marketplace`; an
  MCP server names the `host` it must point at. A plugin, skill, agent, or
  MCP server belongs to `claude_code` unless it names a `harness`. A `cli`
  or an `app` may list `aliases`: the other names it is installed under,
  which Tender's reader finds it by (more commands for a `cli`; for an
  `app`, its bundle's, its installed program's, or its MSIX package's
  name).
- A `cli` may be a **service**: `service: {settings: {...}}`. An
  installer writes the settings as `<name>/<name>.yaml` in the machine's
  settings folder (`/Library/Application Support` on a Mac,
  `%ProgramData%` on Windows), then runs `<name> install --all-users` as
  an administrator: on a Mac on every run, elsewhere after an install or
  update or when the settings change. Installing it again must stop a
  copy of an older build and start the new one, leave a run of the
  current build alone, and start it for anyone it is not running for. On
  a Mac it prints, for each person signed in, whether it runs, and fails
  with the reason when it does not; those lines are the pack script's
  output, so device management shows why a machine is silent. Newer
  macOS will not start an all-users LaunchAgent that device management
  has not approved, so a Mac service names itself:
  `service: {mac: {label: <LaunchAgent label>, team: <signing Team ID>}}`.
  Each pack with one gets a background services profile for its groups,
  with a rule for each label and team. Windows will not write over a program while it runs, so
  the Windows remediation renames the running copy aside first, places
  the new build, and stamps its creation time. Windows keeps reporting
  a renamed program under the name it started from, so a run of an old
  build reads as the placed file too; what tells it apart is that it
  started before the placed file was put in place (the later of the
  file's creation and write times). The remediation ends those runs,
  leaves a run of the current build alone, and deletes the set-aside
  copies. This holds for every command line, not only a service.
  Detection reports a tool with an old run alive or a set-aside copy on
  the machine, so a machine left that way is cleaned on the next
  remediation. A Mac's install writes a
  new file, so the running copy is never written over or renamed. When the pack drops the service or
  the tool, it runs `<name> uninstall --all-users` and removes the
  settings. A tool that is a service keeps that contract; Tender does.
- A **pack** names its `targets`: `laptop` for a person's own machine,
  `host` for a headless agent host, `sandbox` for the sandbox base image,
  `session` for a hosted agent session such as Sprout's. A sandbox pack's
  tools go into the image when it is built, never when a sandbox starts. A
  session pack's plugins, skills, agents, and MCP servers load when a
  session starts. A pack lists its `tools`, by name, or `kind/name` where
  two kinds share one.
- A session pack may list `shelf` tools: a tool on the agent runtime's
  shelf, by its name there, and the `level` the session holds it at
  (`{tool: catalog, level: read}`). The runtime keeps the tool's address
  and authority; the pack only says who holds it.
- **Rings** say who holds a pack, canary first. A ring lists people by
  email or `*@<domain>`, and `groups` by directory group id; a ring with
  neither is everyone. A ring of a group, such as the developers, is how
  a tool reaches only them: a laptop renderer assigns the ring to the
  group, and a session or sandbox holds it for the group's members, read
  from the directory `TOOLSHED_DIRECTORY` names. A machine's view, its
  list, and the installs view hold each laptop to the packs its person's
  groups give, read the same way; when the directory cannot be read, the
  machine says so in `packsError` and is judged against the shed alone.
  Without a directory, Toolshed refuses a session's packs rather than
  hand a group's pack to everyone, and counts a laptop in every group
  ring, since the laptop renderer assigns that ring to the group.
- An **entry hands out everything at once.** A pack is an entry of the
  shed, and beside its tools it may name a `layer` of instructions, a
  default `persona`, and its `builders`. The layer's text is the hub's, at
  `instructions/domain/<layer>`, live as an admin saves it; the shed says
  only who reads it and where it sits. Each part is said out loud: an entry
  may hand out tools and no layer, or a layer and no tools. A layer belongs
  to one entry, so a group that needs one tool of another's names that tool
  in its own entry and gets none of the other's rules.
- An entry may have a **`title`**: what people read for it where its name
  is an id. The hub's admin pages call it that. Without one they say the
  person whose own pack it is, the unit it stands for, or its name in
  words.
- An entry says what it sits **`under`**: another entry's name,
  `organization` (the same as leaving it out), or `chart`, which is as the
  estate's org chart has it. Whoever holds an entry holds everything it
  sits under, tools and layers alike, broadest first, each once. The two
  ways mix in one file, so the org chart is a source the shed may point to
  and never a rule it must follow. An entry with no ring of its own is held
  by whoever holds an entry under it.
- The **chart** is a file beside the shed, named by the top-level `chart`:
  `version: 1`, and `units`, each with the unit it is `under`. An entry
  follows the unit of its own name, or the one its `unit` names, up to the
  nearest unit that is an entry. `toolshed shed chart <hub>` prints the
  file from the hub's org chart, and the shed's digest covers it.
- A **builder** has a `name`, once in the whole shed, the agent `template`
  it runs on, and a `persona` where that differs from its entry's. It holds
  the entry it is declared in and everything that sits above it, and
  nothing of whoever starts it. The nearest entry that names a persona
  gives it.
- A **person's pack** names `person`: the one pack of that person's own
  tools and skills, even ones no one else uses. Its one ring names that
  person alone, and each person has at most one.
- `GET /v1/people/{person}/packs?target=session` (and the agent tool
  `toolshed_packs`) answers which packs a person holds on one kind of
  machine, each with its tools and shelf tools, and from the same reading
  the `entries` that are theirs wherever they work, their `layers` in
  order, and their `persona`. A hosted session loads the packs as it
  starts, and the hub works out the stack from the layers. Where the shed
  names groups and no directory is read, `unread` says so and no layer is
  guessed. `layers` is null while no entry of the shed names one, so a
  hub keeps handing layers out by pack name until the shed says.
  `GET /v1/builders/{builder}/packs` answers the same for a builder, and
  `GET /v1/entries` is the shed in outline: where each entry sits, its
  title, its unit, its layer, and its builders.

- **Installers** hold what a renderer needs. `installers.intune` names
  the tenant, the prefix of every object Toolshed owns, the publisher,
  the address tools are served from (one folder per version, with
  `SHA256SUMS`), the Claude Code managed settings every laptop gets, and
  optionally `macBin`, `windowsBin`, and `windowsTime`. With it set, every
  ring of a laptop pack names its `groups`, and every `url:` or `git:`
  marketplace its full `address`. Desktop apps and MCP servers stay with
  the estate's app catalog; plan names each tool it does not install.

- **Settings rings** give the people in some groups more managed
  settings than everyone gets, such as a move from a static key to a
  token their laptop hands out. `installers.intune.settingsRings` is an
  ordered list; each ring has a `name`, its `groups` (ids, the same kind
  of group the packs' rings use), and `settings`, `codex`, or both, with
  what differs by system beside them:

  ```yaml
  settingsRings:
    - name: gateway token
      groups: [00000000-0000-4000-8000-0000000000a1]
      settings:                     # Claude Code, layered onto `settings`
        env: {ANTHROPIC_BASE_URL: https://gateway.example.com, ANTHROPIC_API_KEY: ""}
      macSettings:                  # on a Mac alone
        apiKeyHelper: /usr/local/bin/gateway-token token https://gateway.example.com
      windowsSettings:              # on Windows alone
        apiKeyHelper: '"C:\Program Files\Toolshed\bin\gateway-token.exe" token https://gateway.example.com'
      codex:                        # Codex config: a map, or a TOML document as a string
        model_provider: gateway
        model_providers:
          gateway:
            name: Gateway
            base_url: https://gateway.example.com/v1
            auth: {args: [token, https://gateway.example.com]}
      macCodex:
        model_providers: {gateway: {auth: {command: /usr/local/bin/gateway-token}}}
      windowsCodex:
        model_providers: {gateway: {auth: {command: 'C:\Program Files\Toolshed\bin\gateway-token.exe'}}}
  ```

  A ring's Claude Code settings are layered onto `settings` the way Claude
  Code combines two sources: objects such as `env` merge key by key, a
  list adds the entries it lacks, and any other value replaces the
  base's. `fallbackModel`, `modelPicker`, and `availableModels` are taken
  whole from the ring, and `modelSettings` one model at a time. A value
  of `""` blanks an environment variable; a null is refused.

  `macSettings` and `windowsSettings` sit on `installers.intune` and on a
  ring, and are layered the same way, on that system alone. The order is
  the base, the base's own for the system, the ring, the ring's own for
  the system. `macCodex` and `windowsCodex` sit on a ring and are merged
  onto its `codex` as Codex merges two configs: table by table, and any
  other value, a list too, replaces the ring's.

  A command's path is right on one system only, so it goes there. A bare
  name is no way around it: an app started from a Mac's desktop does not
  have `/usr/local/bin` on its PATH. Claude Code hands `apiKeyHelper` to
  the system shell, `cmd` on Windows, so a Windows path with a space
  takes double quotes, inside YAML's single ones. Codex starts
  `auth.command` itself, with no shell: the path alone, with no quotes,
  and the rest in `args`.

  `toolshed shed check` and `toolshed intune` warn of each command a
  system cannot start: a Mac's path on Windows, a Windows path on a Mac,
  or a Windows path cut at a space. A warning fails nothing, so a shed
  that already holds one can be upgraded first and mended after. No
  script checks that the program is on the laptop: put it there, with a
  pack, before a person joins the ring.

  A Mac reads Claude Code's managed settings from one preference domain,
  and two profiles for it conflict, so each person gets exactly one
  policy: the base policy goes to every laptop pack's groups but is kept
  from every ring's groups, and each ring gets its whole policy (base and
  ring), assigned to its groups and kept from the groups of the rings
  before it. A person in two rings gets the first. The Windows policy
  remediation is layered the same way. A group in two rings is refused.

  A ring's `codex` is rendered as a `com.openai.codex` profile with
  `config_toml_base64` on a Mac, layered like the policy. On Windows, the
  ring's policy remediation writes the two files Codex reads for the whole
  machine, in `%ProgramData%\OpenAI\Codex`, so they reach whoever signs in
  there:

  - `requirements.toml` holds `model_provider` and `model_providers`, the
    only parts of a ring's config it is given. Codex 0.156.0 and later put
    them above a person's own config and the command line, so the provider,
    its address, and its auth command are enforced. A ring that defines a
    provider and picks none enforces the definition, not the choice.
  - `config.toml` holds the whole config, as defaults: a person's own config
    outranks it. Every other setting is a default on Windows, and so is
    the provider for a Codex older than 0.156.0.

  Both carry Toolshed's mark. Detection compares each with what the ring
  wants, and the base remediation removes them when a person leaves the
  ring. A file there that Toolshed did not write is left as it is: detection
  and remediation then fail and name it, and all else is still written. They
  fail too when the machine's policy (`RequirementsPath`) sends Codex to
  another requirements file. The `.codex\managed_config.toml` that earlier
  releases wrote in each profile, which Codex 0.149.0 and later do not read
  on Windows, is removed where it carries the mark.

  To take Codex's config off for good, leave `codex: {}` on one ring until
  every Windows laptop has run its remediation, then drop it. A shed that
  never says `codex` leaves Codex's machine files alone, so dropping the
  last one at once leaves them behind.

  Dropping a ring deletes its objects and the base's exclusions on the
  next apply. `toolshed intune plan` shows each object's groups and the
  groups it is kept from.

- **Pins** keep the versions apart from the review. A shed may name
  `pins: pins.yaml`, a file beside it that holds each tool's version or
  digest by `kind/name` (`version: 1`, then
  `pins: {plugin/atlas: {version: 2.1.0}, skill/brief: {digest: "sha256:..."}}`),
  so a machine that follows a lock writes only that file. A pin wins over
  what the shed writes; a pin for a tool the shed does not list is
  ignored. The shed's digest covers both files, and a change to either is
  read again.

- **Who a tool is for.** A tool may say `for: [everyone]`, or a list of
  directory group ids, and `ownKey: true` when it signs in with a key of
  its own rather than as the person who runs it. A top-level `shelf` list
  says the same of shelf tools, with the level each is given at
  (`{tool: hunting, level: read, for: [everyone]}`). A tool that names
  nobody is for the people its packs already name.
- **What people read.** A top-level `words` list says each tool the way a
  person who is not technical reads it, in place of its id: its `title`,
  one plain sentence on what it does for them (`about`), and the `app`
  whose logo it wears
  (`{tool: mail, title: Mail, about: Reads your mail and writes drafts., app: outlook}`).
  One entry stands for everything of that name: a plugin, a program, and a
  shelf tool. Write `about` for the person who has the tool: no product
  terms, no verbs of an API, 120 characters at most.

`toolshed shed check <file>` names every issue in a shed file, and in the
files it names, at once: a loop, an entry under one that does not exist, a
layer two entries claim. With `--hub <address>`, it also asks the Vantage
hub, with the token in `VANTAGE_TOKEN`, and refuses a layer with no text
there, a persona not in use, and a template its runtime does not run.

## Give and take

The shed says what may run. Toolshed's own database says who was given or
lost a tool by itself, on top of the packs, and keeps every press ever
made: who pressed, when, for whom, and why. A press is only ever added.
A computer Tender does not keep yet keeps what its installer gave it, and
the answer's `laptop` names the tools that are so.

A press is enough when the tool is in the shed, has no key of its own,
and is meant for that person or group. Any other give waits for a second
yes. A take never waits, and it takes back a give that still does.

A second yes is a run of an action in the estate's Orrery, asked for in
the name of whoever pressed. Its inputs are `ask`, `what`, `changes`,
`reason`, and `why`. On a yes the action calls Toolshed, which makes the
change once, after it reads from the run that somebody did say yes; a no is read from the run within a minute. A give taken back
before its yes withdraws the run, which needs Orrery 3.110.2 or newer.

Orrery judges the person who pressed, never Toolshed's key: the action's
`access` names whoever may press Give in the hub. One it does not name gets
no ask, and is told so.

```yaml
- id: give_tool
  title: Give a tool
  approval: true
  form: false
  access: { audiences: [platform] }   # who may press Give
  inputs:
    ask: { type: string, required: true }
    what: { type: string, required: true, title: What it does }
    changes: { type: string, format: textarea, title: Each change }
    reason: { type: string, format: textarea, title: Why it needs a yes }
    why: { type: string, format: textarea, title: Why it is asked }
  backend:
    type: webhook
    url: https://toolshed.example.com/v1/asks/{{ inputs.ask }}/accept
    secretRef: toolshed_decider     # a token of the decider role, which may do nothing else
    finish: answer
    body: { by: "" }
```

A tool that comes with a directory group follows the group by itself. Every
five minutes Toolshed reads the groups of the people it knows, and
`GET /v1/moves?after=<serial>` says whose changed and which tools that
gave and took, so somebody is told.

Back up the database: it is the only place this is kept. While it does not
answer, Toolshed serves what it read last and refuses a press.

## Keep a machine

The estate's pipeline makes one signed list from the shed: every tool Tender
can keep (a plugin, a skill, an agent, or a command line), its version, and
the SHA-256 of its files. Toolshed hands that list to a machine with the ids
of the tools its person holds. Tender checks the signature with the estate's
public key, which is in its own settings and never comes from Toolshed. So
Toolshed decides who holds a tool, and can never decide what a tool is.

```bash
toolshed list build shed.yaml laid out    # laid/<kind>/<name>/<version>/ holds each tool's files
toolshed list sign out --public key.pem --vault-key https://<vault>/keys/<name>
toolshed list push out <registry>/<repository>:<tag>
```

- **What is laid out.** A plugin, a skill, or an agent is its own folder. A
  command line is one program for each platform,
  `<name>-<darwin|windows|linux>-<arm64|amd64>[.exe]`, or one
  `<name>.tar.gz` that holds it, with an optional `SHA256SUMS` that build
  checks. `build` names each tool it left out for having no files; Tender
  leaves those to whatever installed them. It leaves out a Codex plugin and a
  command line that is a `service` for the same reason.
- **The key** is an EC P-256 key in a Key Vault that never lets it out, or a
  PEM file with `--key-file`. `sign` checks its own signature with `--public`
  before it writes it. A machine may hold two public keys, so a key is
  changed by adding the new one, signing with it, then dropping the old.
- **Newer only.** A list carries the time it was built, and a machine never
  goes back to an older one. To go back, build the older shed again.
- **What a machine does without Toolshed.** It goes on with what it has, and
  Claude Code starts from the machine's own disk. A file whose digest is
  wrong is not used, and the tool's last version stays.
- **Claude Code** starts with the machine's plugins as managed settings, so a
  plugin that was taken cannot be switched on again. An open conversation
  loses it about a minute after Tender does. A plugin a person added by
  themselves, from anywhere else, is left alone.

### Move Intune's laptops to Tender

`installers.intune.keeper` names the shed's own Tender (an admitted `cli`
with a `version` and a `service`), and `keep` says how laptops are kept: on
a settings ring for its groups, or on `installers.intune` for everyone no
ring lists.

- Without `keep`, the packs install everything.
- `keep: beside` has Tender keep the tools too, while the packs go on.
  Nothing a person has changes, and Claude Code still loads the packs'
  plugins: it reads a Mac's profile and a Windows machine's policy before
  anything else. A machine is ready once its Tender has kept its tools.
- `keep: alone` takes the packs off those laptops. Intune then keeps only
  Tender and the settings Claude Code starts with. What the packs installed
  goes from a machine once Tender has kept that machine's tools, and not
  before. Claude Code loads its plugins from Tender from here on, so try
  this on one person's ring first.

A ring may be `alone` only when every ring before it is, since a person in
two rings gets the first. To go back, set `beside`: the packs and the policy
return on Intune's next run. Claude Code does not start when its settings
name a helper that is missing, so each script names the helper only after it
answered on that machine.

## Run it

```bash
toolshed serve          # the machine door on :8081
toolshed migrate        # bring the database up to date, then exit
toolshed token <name> <viewer|admin|decider>
toolshed shed check <file> [--hub <address>]
toolshed shed chart <address>
toolshed shed verify <file>    # check the signature of each admitted release
toolshed intune plan <file>    # what Intune would change; changes nothing
toolshed intune apply <file>   # make Intune hold every laptop pack
toolshed list build <file> <laid> <out>    # the list Tender keeps machines by
toolshed list sign <out> --public <pem> (--vault-key <address> | --key-file <pem>)
toolshed list push <out> <ref>             # to the estate's registry
```

`toolshed list sign` signs in to the vault with `VAULT_TOKEN`, else the
workload identity, which needs the key's sign right and no more.
`toolshed list push`, and the hub that reads it, use docker's saved sign-in;
an Azure registry also takes the workload identity.

`toolshed intune` signs in to Microsoft Graph with `GRAPH_TOKEN`, or the
workload identity in `AZURE_TENANT_ID`, `AZURE_CLIENT_ID`, and
`AZURE_FEDERATED_TOKEN_FILE`, and refuses one for any tenant but the
shed's. The identity needs `DeviceManagementConfiguration.ReadWrite.All`
and `DeviceManagementScripts.ReadWrite.All`.

| Setting | What |
| --- | --- |
| `DATABASE_URL` | Toolshed's own Postgres database. Required. |
| `DATABASE_AUTH` | `password` (the default), or `azure` to sign in as the pod's workload identity. |
| `TOOLSHED_DIRECTORY` | Where rings' groups are read for sessions, sandboxes, and the machines that report: `entra`, as the pod's workload identity, which holds Graph's `User.Read.All` and `GroupMember.Read.All`. Empty reads none. |
| `PUBLIC_URL` | The hub's origin. The device door checks each post's audience against it. |
| `TOOLSHED_SHED_FILE` | The shed file, and the pins and chart files it names beside it. Empty is the empty shed, where every tool is unapproved. Read again within 30 seconds of a change to any of them; a change that does not parse keeps the last good shed. |
| `TOOLSHED_ASK_URL`, `TOOLSHED_ASK_WEB` | The Orrery a change that needs a second yes is asked for in: its machine port, and the origin people open it at. Empty refuses such a change. |
| `TOOLSHED_ASK_ACTION`, `TOOLSHED_ASK_TOKEN` | The action to run there, and a machine access token whose role holds `actions.ask` and `actions.list`. The token also takes `_FILE`. |
| `TOOLSHED_LIST` | The signed list, `<registry>/<repository>:<tag>`, read again each minute. Empty keeps no machine. Needs `DEVICE_CA_FILE`. |
| `TOOLSHED_TOKENS` | One `<name>:<role>:<sha256>` a line, from `toolshed token`. Also `TOOLSHED_TOKENS_FILE`. |
| `DEVICE_CA_FILE` | The estate's device authority, PEM. Empty turns the device door off. |
| `DEVICE_ID_FROM`, `DEVICE_PERSON_FROM` | Where the door reads a device's id and person from its certificate. |
| `TOOLSHED_REPORT_EVERY_MINUTES` | How often a device is asked to report. 60 by default. |
| `OTEL_EXPORTER_OTLP_ENDPOINT` | Where traces and metrics go. Empty sends none. |
| `CLIENT_ADDRESS_HEADER` | The header the proxy in front writes a caller's address to, such as `Cf-Connecting-Ip`. Name one only where the proxy replaces what a caller sent. Empty takes the connection's own. |
| `LOG_LEVEL` | `debug`, `info`, `warn`, or `error`. |

`deploy/helm/toolshed` is a chart with no estate in its values. The image
is `ghcr.io/orchard-suite/toolshed:<version>`, and the agent plugin
`ghcr.io/orchard-suite/toolshed:plugin-<version>`.

A machine reports once Tender holds the reader's address:

```yaml
readers:
  toolshed:
    address: https://toolshed.example.com
    settings: { clis: [hedge] }   # command lines to look for that the shed does not admit
```

## License

MIT.
