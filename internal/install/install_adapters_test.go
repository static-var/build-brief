package install

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestRewriteAdaptersPreserveCommandWhitespace(t *testing.T) {
	bun, err := exec.LookPath("bun")
	if err != nil {
		t.Skip("Bun unavailable for executing generated TypeScript adapters")
	}
	dir := t.TempDir()
	for name, source := range map[string]string{
		"pi.ts":       piExtensionSource(),
		"opencode.ts": openCodePluginSource(),
		"check.ts": `import assert from "node:assert/strict"
import pi from "./pi.ts"
import { BuildBriefOpenCodePlugin } from "./opencode.ts"

for (const [command, rewritten] of [
  ["gradle test value\\ ", "build-brief gradle test value\\ "],
  ["echo value\\ ", "echo value\\ "],
  ["\necho unchanged\n", "\necho unchanged\n"],
]) {
  let handler
  pi({ on: (_, callback) => { handler = callback },
       exec: async () => ({ code: 0, stdout: rewritten + "\n" }) })
  const event = { toolName: "bash", input: { command } }
  await handler(event, {})
  assert.equal(event.input.command, rewritten, "Pi changed command whitespace")

  const plugin = await BuildBriefOpenCodePlugin({
    $: () => ({ quiet: () => ({ nothrow: async () => ({ exitCode: 0, stdout: rewritten + "\n" }) }) }),
  })
  const output = { args: { command } }
  await plugin["tool.execute.before"]({ tool: "bash" }, output)
  assert.equal(output.args.command, rewritten, "OpenCode changed command whitespace")
}
`,
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(source), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if output, err := exec.Command(bun, filepath.Join(dir, "check.ts")).CombinedOutput(); err != nil {
		t.Fatalf("execute generated adapters: %v: %s", err, output)
	}
}
