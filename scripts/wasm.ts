import { spawnSync } from 'node:child_process';
import { mkdirSync, readFileSync, renameSync, writeFileSync } from 'node:fs';
import { join } from 'node:path';

interface GoOptions {
  stdio?: 'inherit';
  env?: NodeJS.ProcessEnv;
}

function go(args: string[], options: GoOptions = {}): string {
  const result = spawnSync('go', args, { encoding: 'utf8', ...options });
  if (result.error) throw result.error;
  if (result.status !== 0) process.exit(result.status ?? 1);
  return result.stdout?.trim() ?? '';
}

mkdirSync('src/generated', { recursive: true });
const root = go(['env', 'GOROOT']);
const runtime = 'src/generated/wasm_exec.js';
const temporary = `${runtime}.${process.pid}`;
writeFileSync(temporary, readFileSync(join(root, 'lib', 'wasm', 'wasm_exec.js')));
renameSync(temporary, runtime);
go(['build', '-trimpath', '-ldflags=-s -w', '-o', 'src/generated/clipboard.wasm', './cmd/clipboard'], {
  stdio: 'inherit',
  env: { ...process.env, GOOS: 'js', GOARCH: 'wasm' },
});
