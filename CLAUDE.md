# CLAUDE.md
## Product positioning: an Agent product for everyone

Persona is an Agent product for everyone, not a tool built only for software developers.

- **Assistant** is for everyday people: plain language, simple defaults, no engineering jargon.
- **Agents** is for people who collaborate directly with tools such as Claude Code; specialist workflows, engineering terminology, and advanced configuration belong here or in advanced settings.

Every design names its intended audience and answers "who does this serve?". Public-facing experiences stay simple; do not let
developer terminology, engineering details or accumulating options make them harder to use. Put specialist workflows in Agents or
advanced settings, and disclose details only when needed.
For example, asking Assistant to organize a trip must not require choosing an Agent runtime or a repository.

**Fast, local-first and stateful:** show local feedback immediately and Processing as soon as the hub receives a message,
not after scheduling or model output. Keep receipt, delivery and execution distinct, make failures recoverable, and measure
feedback latency separately from execution latency (`docs/design/PRINCIPLES.md`, principle 7; super rule 5).


## Highest-priority rules

Read [the super rules](docs/SUPER_RULES.md) before acting. They take precedence over this file, `AGENTS.md`, and all
other repository documentation. Changes to the super-rules file, including additions and deletions, require a
GitHub issue and explicit approval from administrator `chyroc` in that issue before editing or opening a PR.
The PR must link the approved issue. No Agent or delegated task may bypass this requirement, even to fix a failing check.

Persona is a self-hosted personal SuperAgent. A Go server, `personad`, runs as the **hub** on an always-on machine and holds all state;
the clients (iPhone, Apple Watch, Mac, Vision Pro, Android and the web) talk only to the hub. Each of your computers runs a **node**
(connected to the hub through Persona Link), where coding Agents (Claude Code, Codex, pi, opencode and other runtimes) run in an engine
(herdr, Orca, Tern or Paseo); any client can watch them live, answer their questions and approve plans and tools.
The assistant's main chat (the **Persona** tab) hands work to those Agents and draws on the knowledge base (`~/.persona/data`), the Inbox,
mail, phone data tools and extensions (connectors, channels, voice). Overview: `README.md`, `docs/server/architecture.md`.

Values specific to your machines and accounts go in `CLAUDE.local.md` (not committed); without it, set up from `docs/operations/config.md`.

**Names**: the product is Persona; the binary is `personad`, the connector `persona-link`, the runtime directory `~/.persona`, the build
config `~/.config/persona/config.json`, environment variables `PERSONA_*`. Older names still work so old and new versions interoperate,
but their literals live only in each platform's compatibility files (`docs/protocol/rolling-upgrade-compatibility.md`); everything else
uses Persona. Registered app identities (bundle IDs, App Groups, keychain groups) come from private config and never change.

## Conventions (mandatory)

### Change control

- **Every change goes issue → claim → branch → PR → merge after local verification passes**. Code, docs and config alike; never commit
  or push to `main` directly. The complete flow and copyable commands are in `docs/operations/development-workflow.md`.
- **Persona Core is controlled**: a PR that changes a path in `schema/core-paths.txt` (tests-only changes excepted) carries the
  `core-change` label and a `## Why this must change the core` section, and requests the owners' review; `scripts/hooks/merge-pr.sh`
  checks it (`CONTRIBUTING.md`, "Changing Persona Core"). Module directories are unaffected.
- **Old issue numbers**: `#N` in lines written up to 2026-11-07 (`git blame`) refers to the previous tracker; new text cites current
  numbers (`docs/operations/collaboration.md`, "Rules").
- **TestFlight feedback**: issues from crash reports or testers' feedback get the `testflight` label (or a `[TestFlight]` title prefix),
  with a scrubbed body and a dedupe marker (`docs/operations/collaboration.md`, "TestFlight feedback").
- **Write lessons down as you go**: pitfalls into `docs/lessons/<topic>.md` (index `docs/lessons/README.md`), design trade-offs into the
  module doc. The cross-module shortlist is `docs/lessons/common.md`. One-off plans, acceptance reports and audits go to `docs/archive/`
  when done. New maintained docs go into the Docs index (`scripts/test/test_doc_paths.py` checks the index and every quoted path).
- **Quality bar**: a top App Store app. Check every changed screen (watch included) in a simulator screenshot, dark and light, through
  DEBUG launch arguments + `xcrun simctl io <udid> screenshot`, and actually look at it; compiling is not enough (`docs/operations/testing.md`).
- **Screenshots go in the PR, never in the repository**: review evidence (light / dark, before / after, UI test captures) is shown in the
  PR body or a comment, not committed to `main`, docs included, and never pushed on a branch of their own (`artifacts/*`, `pr-assets/*`:
  every clone fetches them; `docs/operations/collaboration.md`, "Screenshots in PRs"). Only generated README / store images
  (`docs/assets/`) and app resources are committed. `scripts/test/test_no_committed_screenshots.py` blocks new ones.

### Public repository

This is a public open-source repository; everyone and every Agent maintains it to that standard.

- **Write as if anyone can read it**: code, docs, comments, test fixtures, file names, commit messages, issue and PR titles, bodies and
  comments. Edit history is public: changing the text later does not remove it, so don't write it in the first place.
- **No internal names**: internal company services, internal repositories, internal tools and intranet access setups never appear.
  Capabilities that need them are extensions kept in a private extension repository; this repository has only generic extension points and names.
- **Issue scope**: do not open issues here for changes to a private extension repository. If this repository also needs changes,
  describe only the work needed here in its issue, not the work in the private repository.
- **No private information**: no intranet domains / IPs / URLs, host names, real people's names or messages, personal accounts, mail
  addresses, tokens, keys or project IDs. Examples use placeholders (`<hub address>`, `me@example.com`). `scripts/privacy_check.py` checks
  (`git config core.hooksPath scripts/hooks` runs it on commit and push; `docs/operations/testing.md`, "Privacy scan").
- **Make it configurable**: machine names, domains, accounts, paths, launchers and preferences come from config (build / deploy:
  `~/.config/persona/config.json`; hub runtime: `~/.persona/hub.json`). The UI says "the hub machine" and "your computers".
- **Secrets never enter the repository**: the hub token and database password live only in `~/.persona/hub.json` (0600); mail
  credentials are AES-GCM encrypted in Postgres with the key file kept out of the database.

### Language

- **默认使用简洁中文**：代码注释、文档、提交信息（commit message）、PR 标题与正文、议题与讨论默认使用简洁自然的中文编写（代码标识符、协议字段、技术专有名词以及已有英文历史文档按需保留）。
- **README 保持双语同步**：`README.md` 与 `README.zh-CN.md` 保持内容一致并在同一 PR 中同步更新；配图由 `scripts/assets/make_readme_assets.py` 生成双语版本。
- **面向用户的文本一律走本地化资源**（`docs/protocol/i18n.md`）：Apple 使用 `apple/Shared/Localization/Localizable.xcstrings`，Web 使用 `web/src/i18n/locales/`，Android 使用 `res/values*/strings.xml`，Hub 使用 `server/internal/i18n/locales/`。每个新增词条需同步提供 `en`、`zh-Hans`、`ja` 三语；校验脚本会自动捕获遗漏。Apple 侧编写 `String(localized:)` / `Text` 后运行 `scripts/i18n/apple_l10n.py sync <DerivedData>` 并补齐 `en` / `ja`；Apple 测试运行在 `zh-Hans`。
- 代码中必须保留原样的中文字符串字面量（如匹配 Hub 或第三方输出、模型提示词、测试夹具等）在 i18n 检查脚本要求处标记 `// i18n-ignore`。

### Architecture

- **Read `docs/architecture/evolution-guide.md` before changing code on any platform**: it states the design goals and the
  constraints every change keeps (the core never references a module, a switched-off module keeps the user's data, typed core
  values clients never derive themselves, constraints in the strongest layer, baselines only go down, rolling upgrades).
- A rule goes into a type or a check where one can hold it, and a new breach is never added to a baseline.

### Domain code

- **Server domain code is strict** (`docs/server/architecture.md` "Domain model"; the short form for Agents is `server/internal/CLAUDE.md`):
  a core holds value objects, never primitives; it has no exported fields, getters or setters; it is built only through parse / new /
  restore (a staged builder past four inputs), its data leaves only through `Accept(visitor)` and `Wire()` in its adapter, and it takes the
  clock and ids as arguments and returns failures as `outcome.Of`. Every new server package declares `//persona:layer`. Start one with
  `python3 scripts/gen/new_domain_slice.py go <dir> --doc "…"`; `go test ./<pkg>/...` names each broken rule and its fix.

### Server and data

- **All server state lives in the Postgres container** `persona-postgres` on the hub machine (`docs/server/server.md`); no JSON state files
  in `~/.persona/`. The exception is the knowledge base `~/.persona/data`: files first, the database as the index (`docs/assistant/knowledge.md`);
  its full-text search index (`.search/`) is a cache built from the files that can be deleted at any time (`docs/assistant/knowledge.md`, "Search index (#1273)").
- **Register new runtime paths** in the upgrade-backup path registry and [runtime layout](docs/operations/runtime-layout.md#adding-a-new-runtime-path)
  after deciding whether Hub or Manager upgrades can change the path and whether rollback needs it.
- **The hub is only a communication center**: new business logic (endpoints, tables, model calls) goes into the managers
  (`server/internal/assistant`, `server/internal/devices`, `server/internal/extmgr`). `server/internal/hub/architecture_guard_test.go` pins the hub's routes,
  dependencies and Store; when it fails, move the logic as its hint says (`docs/server/architecture.md`).
- **Server-first logic, thin clients**: any logic that defines shared product truth, domain rules, or must agree across
  clients (state transitions, validation/idempotency, querying/windowing, projections/counts, permissions/affordances,
  orchestration, and cross-device state) belongs in the Go server; clients own presentation, local transient UI state,
  device-native capabilities, and offline/low-latency UX (`docs/architecture/server-first-logic.md`).
- **Prompts live in `server/internal/prompts/`** (MCP tool descriptions under `mcp/`): one prompt per file, composed with templates, never
  built with `fmt` / `+` in Go. Update the golden tests and read the diff (`docs/assistant/prompts.md`).
- **Prompt language**: user- and agent-facing templates carry `Language` / `Lang` from the caller and add en / zh-Hans / ja goldens. Preserve source data and existing empty-language bytes; follow `docs/assistant/prompts.md` ("Language migration"). The prompt-language CI inventory may only shrink.
- **Phones reach the hub directly over the internet** (TLS, preferring IPv6; VPNs are the user's own business), with the LAN kept
  compatible (`docs/operations/network.md`) An organization can instead keep everything on its own network
  (`security.private_network_only`, "Office network mode" there).

### Platform and UI

Before changing any UI or interaction, read `docs/design/AGENT_CHECKLIST.md` and the parts of `docs/design/PRINCIPLES.md` and
`docs/design/DESIGN_SYSTEM.md` your change touches. Read `docs/apple/performance.md` before changing `apple/` code.
The checklist holds the cross-client interaction rules and the iOS design-system token, component, style and check rules.

## Development workflow

Every change follows **issue → claim → branch → PR → verification → merge**. Never commit or push to `main`; use one
PR per issue and the detailed gate in [development-workflow.md](docs/operations/development-workflow.md#development-workflow).
The complete claim, build and verification rules are in that doc; `docs/operations/collaboration.md` has copyable commands.

## Build and verify

Run the checks for every affected area. Portable entries are `scripts/ci/server.sh`, `scripts/ci/web.sh`, `scripts/ci/android.sh`,
`scripts/ci/apple.sh`, `scripts/ci/scripts.sh`, `scripts/ci/runtimes.sh`; every change also runs `python3 scripts/privacy_check.py`.
Docs changes run the path, section, wire and Go-path tests. Exact commands and release gates are in
[development-workflow.md](docs/operations/development-workflow.md#build-and-verify).

## Most common pitfalls

The cross-module shortlist is [common.md](docs/lessons/common.md#most-common-pitfalls); read the topic file for the area you touch first
([lessons index](docs/lessons/README.md)).

## Design system (iOS)

The token table, component and style rules, tests and Android UI checks are in
[AGENT_CHECKLIST.md](docs/design/AGENT_CHECKLIST.md#design-system-ios). The cross-client contract is [DESIGN_SYSTEM.md](docs/design/DESIGN_SYSTEM.md).

## Layout

The repository map is in [docs/README.md](docs/README.md#layout).

## Docs index

Every maintained doc under `docs/` is listed in [docs/README.md](docs/README.md#docs-index); add new docs there.
