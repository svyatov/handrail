<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/assets/logo-dark.png">
    <img alt="handrail" src="docs/assets/logo-light.png" width="300">
  </picture>
</p>

<p align="center"><strong>Declare an agent guardrail once, in one neutral format, and enforce it through every harness's native hooks.</strong></p>

<p align="center">
  <a href="https://github.com/svyatov/handrail/actions/workflows/ci.yml"><img alt="CI" src="https://github.com/svyatov/handrail/actions/workflows/ci.yml/badge.svg"></a>
  <a href="https://github.com/svyatov/handrail/releases/latest"><img alt="Latest release" src="https://img.shields.io/github/v/release/svyatov/handrail"></a>
  <a href="go.mod"><img alt="Go version" src="https://img.shields.io/github/go-mod/go-version/svyatov/handrail"></a>
  <a href="LICENSE"><img alt="MIT license" src="https://img.shields.io/github/license/svyatov/handrail"></a>
</p>

<p align="center">
  <a href="#where-to-start">Quick start</a> ·
  <a href="#rule-format">Rule format</a> ·
  <a href="#commands">Commands</a> ·
  <a href="docs/spec.md">Spec</a> ·
  <a href="CHANGELOG.md">Changelog</a>
</p>

- **Four harnesses.** One rule file is enforced in Claude Code, Codex CLI, oh-my-pi, and Antigravity (`agy`), through each one's native interception mechanism.
- **One binary, nothing else.** One third-party runtime dependency, the `mvdan.cc/sh/v3/syntax` shell parser. A lint allow-list keeps it that way.
- **hookify rules come with you.** hookify runs on Claude Code alone; `handrail import hookify` converts what you already wrote.
- **Single-digit milliseconds.** An event costs a few ms end to end, whether it matches no rule, matches one and logs it, or starts a session and runs every rule's Examples. A test fails CI if any of those medians crosses 20ms.

Install the plugin in Claude Code. It downloads the binary on the next session start, verifies its checksum, and syncs once:

```bash
claude plugin marketplace add svyatov/handrail
claude plugin install handrail@handrail
```

A rule is one markdown file: a matcher in the frontmatter, the message you want the agent to read in the body. Save this as `.handrail/local/no-force-push.md`:

```markdown
---
event: PreToolUse
kind: shell
action: block
conditions:
  - field: command
    matches: git push .*--force
examples:
  match:
    - command: git push --force origin main
  no_match:
    - command: git push origin main
---
Never force-push a shared branch. Rewrite locally and open a new pull request.
```

The `examples:` are optional. `check`, `sync`, `doctor`, and every session start run them, so a rule that stops matching what you meant is reported.

Fire a synthetic event at it to prove it matches:

```bash
handrail test PreToolUse --kind shell --field command='git push --force origin main'
```

```text
payload 1 of 1: shell
  command (whole line, positive terms only)
    git push --force origin main
  command
    git push --force origin main

block  no-force-push  project-personal
  Never force-push a shared branch. Rewrite locally and open a new pull request.

outcome: block
human:
  handrail block: no-force-push (project-personal)
  Never force-push a shared branch. Rewrite locally and open a new pull request.
```

## Where to start

Run `handrail check` first. It validates every rule on disk and prints what is actually in effect in this repo, which is the answer to "why did that not fire?" nine times out of ten. With no rules yet it prints nothing and exits 0.

Adding a rule needs no re-sync, so `check` is also the command you run while writing one.

```bash
handrail check
```

```text
TIER              RULE           EVENT       KIND       ACTION  STATUS
global            no-force-push  PreToolUse  shell      block   shadowed by project-personal
global            no-secrets     PreToolUse  file_edit  block   shadowed by project-personal
project-personal  no-force-push  PreToolUse  shell      block   enabled
project-personal  no-secrets     -           *          warn    disabled
```

The rule you just wrote is the third row. The two `global` rows are rules this repo overrode: the first lost to your file, and the second was switched off by the `enabled: false` stub on the last row.

Starting from nothing, the sequence is:

1. Install the plugin, per the block above, and start a new session.
2. Run `/handrail:survey` to have handrail propose rules from what this repo states, or describe a guardrail in words to `/handrail:add`, or write the file yourself.
3. `handrail check` to confirm it loaded and is not shadowed.
4. `handrail test` to prove it matches the call you meant to catch.

Later, `/handrail:analyze` turns a session's corrections into rules, tunes a rule the log shows you overriding, and concludes rules on trial.

## Rule format

The filename without `.md` is the rule's name. The body is the message, static markdown sent to the agent as written.

| Key | Values |
|---|---|
| `event` | Required: `PreToolUse`, `PermissionRequest`, `PostToolUse`, `UserPromptSubmit`, `SessionStart`, `SessionEnd`, `Stop`, `SubagentStart`, `SubagentStop`, `PreCompact`, or `Interrupt`. |
| `kind` | Tool events only: `shell`, `file_edit`, `file_read`, `mcp`, `agent`, `network`, or `other`. Omit it to match every kind. |
| `action` | `warn`, the default, gives the agent the message and you one line. `ask` puts the call to you, on `PreToolUse` only. `block` refuses the call, and on `Stop` sends the agent back to work once. |
| `conditions` | A list that must all hold. Each entry names one field and one operator. An `any:` entry holds a list where one must hold. |
| `examples` | `match:` and `no_match:` lists of calls, as in the rule above. |
| `trial` | `true` matches and logs the action the rule would take, and delivers nothing. Use it to watch a new rule before it enforces. |
| `agent_only` | `true` on a `warn` sends you no line. Use it for coaching rules that fire often. |
| `enabled` | `false` switches the rule off. See [Rule tiers](#rule-tiers). |

The operators are `matches` (RE2), `contains`, `equals`, `starts_with`, `ends_with`, and `glob` (with `**`). A `not_` prefix negates any of them. Matching is case-sensitive, and a regex opts out with `(?i)`. The fields include `command`, `path`, `content`, `prompt`, `tool`, `url`, and `domain`.

A `command` is parsed as a shell program, and a condition tests every command the program runs. So `starts_with: rm -rf /` also fires on `cd /tmp && rm -rf /`, `echo $(rm -rf /)`, `FOO=1 sudo timeout 30 rm -rf /`, and `bash -lc 'rm -rf /'`. When handrail cannot read the code a call runs, as in `bash -c "$X"` or `curl ... | sh`, it sets the `unreadable` field, and a rule can block on that.

[`docs/spec.md`](docs/spec.md) lists every field and the events that carry it.

## Commands

| Command | Does |
|---|---|
| `check` | Validate every tier, run each rule's Examples, and print the effective ruleset, annotated with tier, shadowing, disabling, and trial. `--stats` adds each rule's history from the Decision log, and `--json` prints the ruleset as JSON. |
| `test <event>` | Dry-run one event against the rules. Build the call with `--kind` and `--field key=value`, repeated once per field, or pipe a captured harness payload with `--stdin`. `--harness` picks the harness to simulate, and `--json` prints the result as JSON. Exit 2 when the outcome is block, 3 when it is ask. |
| `sync` | Write handrail's hooks or native extension into every detected harness, or one with `--harness claude\|codex\|omp\|agy`. Claude/Codex plugins run this after a fresh install. |
| `trust` | Grant this repo's committed `.handrail/` rules permission to take effect. |
| `mode [enforce\|trial\|off] [--global]` | Read or set whether handrail enforces in this project, or machine-wide with `--global`. `on` and `off` are short for `mode enforce` and `mode off`. Every session in a project that is not enforcing opens by saying so. |
| `log [on\|off]` | Record which rules matched in this project, and read that record back: `--rule NAME`, `--all`, `-n N`, `--json`. Off until you turn it on, and a trial rule's matches are recorded either way. |
| `import hookify [dir]` | Convert upstream hookify rule files into personal rules, reporting anything the format cannot express. Reads `.claude/` unless you name another directory. |
| `doctor` | Diagnose the install offline. The first thing to run when nothing fires. |
| `survey` | Print, as JSON, the facts this repo states that a rule could guard (lockfiles, CI workflows, `.env` files, key material and more), and the instruction files either harness loads. Reads nothing but the git index and those files. |
| `version` | Version, commit, and build date. |

`handrail help <command>` prints a command's flags. `handrail hook` also exists. Sync installs it, harnesses call it, and you never type it.

## Rule tiers

Rules live in three places, and the most specific one wins.

| Tier | Location | Applies to |
|---|---|---|
| Global | `~/.config/handrail/`, or `$XDG_CONFIG_HOME/handrail/` when set | Every project on this machine. |
| Project-shared | `.handrail/` | The repo, committed for the team. Needs `handrail trust`. |
| Project-personal | `.handrail/local/` | Just you, kept out of version control. |

A rule in a higher tier replaces a lower one of the same filename outright; there is no field-by-field merge. To switch an inherited rule off, shadow it with a stub carrying only `enabled: false`, which is the `disabled` row in the `check` output above. To switch it back on, delete the stub.

One pair is excluded: a Project-shared rule never replaces a Global one. A repo can add rules but not relax yours, so a shared file named like a Global rule is dropped, and `check` names both files. To relax a Global rule in one repo, copy it into `.handrail/local/` and add the exception there. `check` tests that copy against the original's `match:` Examples, so a copy that has drifted from a changed original is reported. If your exception covers one of those calls, add the call to the copy as a `no_match:` Example, which declares the exception.

## Codex CLI

The compatibility baseline is Codex CLI 0.163.0. After updating handrail, run
`handrail sync --harness codex`, restart Codex, and review new or changed entries
in `/hooks`. Installing a plugin does not automatically trust its hooks.

Tool rules cover intercepted local calls, including calls nested in code mode.
Hosted tools, specialized paths that skip hooks, and later input sent through
`write_stdin` are outside that coverage. Keep enforcement hooks synchronous;
`handrail doctor` reports entries changed to run in the background.

The same plugin, from the same marketplace:

```bash
codex plugin marketplace add svyatov/handrail
codex plugin add handrail@handrail
```

Codex holds every non-managed hook until you approve it in its hooks screen, so expect that review before anything fires.

Where a harness cannot do what a rule asks, sync substitutes an available action and reports the substitution. On Codex, `ask` becomes `warn`, so the call proceeds without hook-enforced approval; use `block` when the call must be denied. It never degrades a rule silently.

## oh-my-pi

With the handrail binary installed and omp run at least once:

```bash
handrail sync --harness omp
handrail doctor
```

Sync owns `<agentDir>/extensions/handrail.js` (normally `~/.omp/agent/extensions/handrail.js`). For a named profile use `OMP_PROFILE=<name> handrail sync --harness omp`; the default profile follows `PI_CODING_AGENT_DIR`. No project files, user settings, package manager, bootstrap downloader, or skills are installed. Existing foreign extension files are preserved.

The extension delegates evaluation to the Go engine. Native tool calls can be blocked before execution; `ask` requires affirmative native confirmation and denies without a UI. Main-session Stop can continue once. Child-stop blocks become human warnings; `UserPromptSubmit` is unsupported and its rules skip. Tool guidance reaches the agent only after successful execution.

Doctor checks module integrity and the recorded executable, not effective discovery or enablement. `--no-extensions`, `--trusted-extension`, `disabledExtensions`, project shadows, and live source suspension can prevent enforcement. Eval internals, user shell escapes, and direct host bridges are not separately intercepted. See the [native event and field contract](docs/spec.md#omp-native-extension) for ambiguous-path and tool limits.

The source-reviewed API baseline is omp 18.6.2. Upstream Pi is a different harness, not an alias. The full add/analyze/survey plugin packages remain Claude/Codex-only.

## Antigravity

With the handrail binary installed and Antigravity (`agy`, Antigravity App, or Antigravity IDE) run at least once:

```bash
handrail sync --harness agy
handrail doctor
```

Sync writes a `"handrail"` hook entry into `~/.gemini/config/hooks.json`, preserving every other named hook in the file. That global hooks file is shared across Antigravity CLI (`agy`), Antigravity App, and Antigravity IDE; hooks in `~/.gemini/antigravity-cli/settings.json` are not loaded by Antigravity.

Five canonical events are mapped onto Antigravity's native `hooks.json` contract: `PreToolUse` (`deny`, `force_ask`, `allow`), `PostToolUse` (silent, logged in the Decision log without overwriting tool output), `UserPromptSubmit` (wired to `PreInvocation`, evaluated once per turn on `invocationNum == 0`, with `terminate` + `errorMessage` for blocks and `injectSteps` for warnings), `SessionStart` (`injectSteps`), and `Stop` (`continue` once, honoring `continuationActive`). `PermissionRequest`, `SessionEnd`, `SubagentStart`, `SubagentStop`, `PreCompact`, and `Interrupt` rules skip and are reported by `sync` and `doctor`.

`handrail doctor` checks all five entries, matcher narrowing, `enabled: false` on the global `"handrail"` block, and workspace `.agents/hooks.json` (or `.agent`, `_agents`, `_agent`) files that define `"handrail"` and can shadow the user-level hook. `handrail survey` also discovers `GEMINI.md`, `.agents/rules/**/*.md`, and user-level `~/.gemini/config/{GEMINI.md,AGENTS.md,rules/*.md}`. See the [Antigravity contract](docs/spec.md#antigravity-agy) for native tool fields and limits.

## Installing the binary yourself

The plugin fetches the binary for you, so this is for using handrail without a plugin, or for pinning your own version.

Homebrew, on macOS:

```bash
brew install svyatov/tap/handrail
handrail sync
```

On Linux, take the tarball for your architecture from [the releases page](https://github.com/svyatov/handrail/releases), or build it:

```bash
go install github.com/svyatov/handrail@latest
handrail sync
```

Prebuilt binaries cover macOS and Linux on amd64 and arm64. There is no Windows build.

## Documentation

- [`docs/spec.md`](docs/spec.md) is the behavioural source of truth: the event model, the rule format in full, every operator, and the per-harness capability matrix.
- [`GLOSSARY.md`](GLOSSARY.md) defines the vocabulary.
- [`docs/adr/`](docs/adr/) records why each decision went the way it did.
- [`CHANGELOG.md`](CHANGELOG.md) says what changed in each release.
- [`CONTRIBUTING.md`](CONTRIBUTING.md) says how to set up, test, and send a change.

## Questions and bugs

Both go to [GitHub issues](https://github.com/svyatov/handrail/issues).

handrail is maintained and pre-1.0. The rule format and the command set in the table above are settled for v1; `docs/spec.md` records what was left out and why.

## License

[MIT](LICENSE).
