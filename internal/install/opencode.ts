import { execFile } from "node:child_process"

const binary = "__BUILD_BRIEF__"
type ToolCall = { tool: string, input: unknown }

async function rewrite({ tool, input }: ToolCall) {
  if (!/^(bash|shell)$/i.test(tool)) return
  if (!input || typeof input !== "object" || !("command" in input)) return
  const command = input.command
  if (typeof command !== "string" || !/gradle/i.test(command)) return

  const rewritten = await new Promise<string>((resolve) => {
    const child = execFile(binary, ["hook", "opencode"], { timeout: 3000 }, (error, stdout) => {
      resolve(error ? "" : stdout)
    })
    child.stdin?.on("error", () => resolve(""))
    child.stdin?.end(command)
  })
  if (rewritten) input.command = rewritten
}

export default {
  id: "build-brief",
  async setup(ctx: { tool: { hook(name: string, fn: typeof rewrite): Promise<unknown> } }) {
    await ctx.tool.hook("execute.before", rewrite)
  },
  async server() {
    return {
      "tool.execute.before": (event: { tool: string }, output: { args: unknown }) =>
        rewrite({ tool: event.tool, input: output.args }),
    }
  },
}
