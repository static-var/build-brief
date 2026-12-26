package install

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
)

func TestPiAdapterPreservesCommandWhitespace(t *testing.T) {
	bun, err := exec.LookPath("bun")
	if err != nil {
		t.Skip("Bun unavailable for executing generated TypeScript adapters")
	}
	dir := t.TempDir()
	for name, source := range map[string]string{
		"pi.ts": piExtensionSource(),
		"check.ts": `import assert from "node:assert/strict"
import pi from "./pi.ts"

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

func TestOpenCodeAdaptersUseInstalledBinary(t *testing.T) {
	bun, err := exec.LookPath("bun")
	if err != nil || runtime.GOOS == "windows" {
		t.Skip("requires Bun and a Unix shell")
	}
	dir := t.TempDir()
	binary := filepath.Join(dir, "build brief $test")
	const stub = `#!/bin/sh
[ "$1" = hook ] && [ "$2" = opencode ] && [ "$#" = 2 ] || exit 1
printf 'wrapped %s ' "$PWD"
cat
`
	if err := os.WriteFile(binary, []byte(stub), 0700); err != nil {
		t.Fatal(err)
	}
	const check = `import assert from "node:assert/strict"
import plugin from "./opencode.ts"
let before
await plugin.setup({ shell: { hook: async (name, fn) => {
  assert.equal(name, "create.before")
  before = fn
} } })
const cwd = import.meta.dir
const v1 = await plugin.server({ directory: cwd })
v1.config({ shell: "/bin/bash" })
const command = "gradle test -Pnote='a|b' value\\ "
for (const call of [
  (input) => before(input),
  (args) => v1["tool.execute.before"]({ tool: "bash" }, { args })
]) {
  const args = { command, cwd, shell: "/bin/zsh" }
  await call(args)
  assert.equal(args.command, "wrapped " + cwd + " " + command)
}
for (const args of [
  { command, cwd, shell: "pwsh" },
  { command, cwd: cwd + "/missing", shell: "bash" },
  { command, cwd, shell: "unknown" },
]) {
  await before(args)
  assert.equal(args.command, command)
}
const other = { command }
await v1["tool.execute.before"]({ tool: "read" }, { args: other })
assert.equal(other.command, command)
`
	for name, source := range map[string]string{"opencode.ts": openCodePluginSource(binary), "check.ts": check} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(source), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if output, err := exec.Command(bun, filepath.Join(dir, "check.ts")).CombinedOutput(); err != nil {
		t.Fatalf("execute OpenCode adapters: %v: %s", err, output)
	}
}
