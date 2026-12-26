import { execFile } from "node:child_process"
import { basename, isAbsolute, resolve } from "node:path"

const binary = "__BUILD_BRIEF__"
type ShellCall = { command: string, cwd: string, shell: string }

async function rewrite(call: ShellCall) {
  if (typeof call.command !== "string" || !/gradle/i.test(call.command)) return
  if (!call.shell || !call.cwd || !isAbsolute(call.cwd)) return

  // The hook emits PowerShell syntax on Windows and POSIX syntax elsewhere.
  const shell = basename(call.shell).toLowerCase()
  if (process.platform === "win32") {
    if (!/^(pwsh|powershell)(\.exe)?$/.test(shell)) return
  } else if (!/^(sh|dash|bash|zsh)$/.test(shell)) return

  const rewritten = await new Promise<string>((resolve) => {
    const child = execFile(binary, ["hook", "opencode"], { cwd: call.cwd, timeout: 3000 }, (error, stdout) => {
      resolve(error ? "" : stdout)
    })
    child.stdin?.on("error", () => resolve(""))
    child.stdin?.end(call.command)
  }).catch(() => "")
  if (rewritten) call.command = rewritten
}

export default {
  id: "build-brief",
  async setup(ctx: { shell: { hook(name: string, fn: typeof rewrite): Promise<unknown> } }) {
    await ctx.shell.hook("create.before", rewrite)
  },
  async server({ directory }: { directory: string }) {
    // OpenCode 1 calls the tool "bash" even when Windows uses another shell.
    if (process.platform === "win32") return {}
    let shell = process.env.SHELL || "/bin/sh"
    return {
      config(config: { shell?: string }) {
        if (config.shell) shell = config.shell
      },
      "tool.execute.before": async (event: { tool: string }, output: { args: { command?: string, workdir?: string } }) => {
        const args = output.args
        if (!/^(bash|shell)$/i.test(event.tool) || typeof args?.command !== "string") return
        if (args.workdir !== undefined && typeof args.workdir !== "string") return
        const call = { command: args.command, cwd: resolve(directory, args.workdir || "."), shell }
        await rewrite(call)
        args.command = call.command
      },
    }
  },
}
