# Hook guidance

Hooks are useful as optional adoption helpers, but they are still secondary to the
direct `build-brief` executable and instruction-file guidance.

Managed hooks use the canonical absolute path of the binary running
`build-brief --global`. Run it from an installation you trust and intend to keep.
Rerun `--global` after moving the binary, switching installations, or a
package-manager upgrade that removes the registered version. This refreshes the
registered path and Codex's trust hash.

Claude Code and Copilot launch the binary directly with an argument array.
Codex uses a quoted shell command; on Windows, installation rejects paths with
`%` or `!` because `cmd.exe` can expand them. Generated replacement commands use
the running binary's absolute path, including when a command overrides `PATH`.
Codex's hook prints separate Bash and PowerShell executable prefixes because its
payload does not identify the tool shell.
Multiline scripts, substitutions, compound expressions, and block comments remain
unchanged. Batch executable segments remain unchanged because the runner does
not launch batch scripts through a command interpreter. On Windows this also
applies when the executable resolves to a `.bat` or `.cmd` file through `PATH`.
Windows chains and environment-prefixed commands remain unchanged because earlier
segments can change the directory or environment used to resolve the launcher.
Explicit Windows wrapper paths that rely on an inferred executable suffix also
remain unchanged, matching the runner's literal-path resolution.
When a bare Windows name can refer to a current-directory batch launcher, the
hook leaves it unchanged because the payload does not identify the tool shell.
Hook diagnostics show only the build-brief executable, keeping command arguments
out of the output to protect credentials.
Codex only blocks a PowerShell-only match
when a native Windows wrapper path makes the command unambiguous.

Recommended use of hooks:

- remind agents to prefer `build-brief` over raw `gradle`
- archive raw log locations after command completion
- intercept routine Gradle shell commands before execution when the host supports it, including chained `&&`, `||`, and `;` segments

Why hooks are secondary:

- hook APIs vary across CLIs
- some hosts can rewrite commands in place, others can only block and suggest
- a direct executable remains the most portable integration surface

## OpenCode

OpenCode is the managed transparent-rewrite integration. `build-brief --global` writes a thin
plugin and a private copy of the executable. The plugin supports both OpenCode plugin
APIs (`create.before` and `tool.execute.before`) and sends the shell command through
standard input to:

```bash
build-brief hook opencode
```

That plugin can transparently replace routine Gradle commands before execution,
including chained commands such as `gradle test && gradle check`. On macOS and Linux it
supports `sh`, `dash`, `bash`, and `zsh`. On Windows it works only in OpenCode 2 with
PowerShell and leaves chained commands unchanged.

## Antigravity App & CLI

`build-brief --global` installs a managed plugin with its own rules under
`~/.gemini/config/plugins/build-brief`. Its `PreToolUse` hook runs
`build-brief hook antigravity` for `run_command` calls. On macOS and Linux it rewrites routine
Gradle commands, and Antigravity's normal permission checks still apply. On Windows it
blocks them and suggests a PowerShell prefix.

## GitHub Copilot CLI

GitHub Copilot CLI now has official plugin packaging plus hook support. The
managed `build-brief --global` integration installs a local Copilot plugin and
registers it with:

```bash
copilot plugin install <local-plugin-path>
```

That plugin uses a `preToolUse` hook that runs `build-brief hook copilot` to
inspect Bash commands, block routine raw Gradle usage including chained segments
such as `gradle test && gradle check`, and suggest the executable to put in front.

Like Codex and Claude Code, this is a guardrail rather than an in-place command
rewriter, so the plugin blocks and suggests instead of mutating the original
command and continuing automatically.

## Claude Code

Claude Code now has an official plugin system, so `build-brief --global` can
install a managed local plugin for Claude instead of only relying on a manual
hook setup.

That managed plugin uses Claude Code `PreToolUse` hooks under the hood. The
runtime behavior is still different from OpenCode: it can block a Bash command
and suggest the replacement, but it cannot transparently mutate the command and
continue in place the way the OpenCode plugin can.

For a manual setup, merge the `PreToolUse` snippet from
`examples/hooks/claude-code/settings.json` into your Claude Code settings. It
runs `build-brief hook claude`. Replace `build-brief` in the snippet with the
absolute path to your binary so the hook runs that installation. The `args`
array passes `hook claude` directly without shell quoting.

The managed installer also updates existing Claude plugins to refresh their
cached hooks.

The example hook and the managed Claude plugin both block routine raw Gradle
commands, including chained segments such as `gradle test && gradle check`, and
suggest the executable to put in front.

## Codex App & CLI

Codex App and Codex CLI share the `~/.codex` configuration/plugin area. Codex now has official hooks and plugin packaging, but the runtime constraint is
similar to Claude Code for this use case: `PreToolUse` can block a Bash command
and explain the replacement, but it cannot rewrite the command in place and
continue automatically.

The managed `build-brief --global` Codex App & CLI integration therefore installs:

- a local Codex plugin bundle under `~/.codex/plugins/build-brief` with `hooks.json`
- a local marketplace entry under `~/.agents/plugins/marketplace.json`
- a cached installed copy under the Codex plugin cache
- `config.toml` updates that enable `hooks`, enable plugin-bundled hooks with `plugin_hooks`, pre-trust the installed build-brief hook, remove deprecated `codex_hooks`, and turn the plugin on

That managed hook runs `build-brief hook codex`. It blocks routine raw Gradle
commands, including chained segments such as `gradle test && gradle check`, and
suggests the executable to put in front.

## Pi Coding Agent

Pi extensions can mutate Bash tool input before execution, so the managed
`build-brief --global` Pi integration installs a local extension at:

```text
~/.pi/agent/extensions/build-brief/index.ts
```

The extension listens for `tool_call` events on the Bash tool, delegates command
analysis to `build-brief rewrite`, and replaces routine raw Gradle commands —
including chained `&&`, `||`, and `;` Gradle segments — with the equivalent
`build-brief gradle ...` or `build-brief ./gradlew ...` command before Pi runs
Bash.
