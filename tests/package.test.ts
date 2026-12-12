import assert from 'node:assert/strict';
import { execFileSync, spawn } from 'node:child_process';
import { once } from 'node:events';
import { mkdir, mkdtemp, readdir, readFile, rename, rm, writeFile } from 'node:fs/promises';
import { createServer } from 'node:http';
import { createRequire } from 'node:module';
import { join, resolve } from 'node:path';
import { test } from 'node:test';
import { fileURLToPath } from 'node:url';

const root = fileURLToPath(new URL('../', import.meta.url));
const consumer = `
import { getRef, init } from 'git-remote-refs';
export async function probe() {
  const packet = line => (new TextEncoder().encode(line).length + 4).toString(16).padStart(4, '0') + line;
  const discovery = packet('# service=git-upload-pack\\n') + '0000' + packet('version 2\\n') + packet('ls-refs\\n') + '0000';
  const refs = packet('aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa HEAD symref-target:refs/heads/main\\n') + '0000';
  const requests = [];
  const head = await getRef('https://github.com/example/repo.git', 'HEAD', {
    fetch: async (url, options) => {
      requests.push([url, options.method]);
      return new Response(options.method === 'GET' ? discovery : refs, {headers: {'content-type': options.method === 'GET' ? 'application/x-git-upload-pack-advertisement' : 'application/x-git-upload-pack-result'}});
    },
  });
  return {head, requests, sameInitialization: (await init()) === (await init())};
}
`;

function verifyProbe(output: string): void {
	const result: unknown = JSON.parse(output);
	assert.deepEqual(result, {
		head: { oid: 'a'.repeat(40), symrefTarget: 'refs/heads/main' },
		requests: [
			['https://github.com/example/repo.git/info/refs?service=git-upload-pack', 'GET'],
			['https://github.com/example/repo.git/git-upload-pack', 'POST'],
		],
		sameInitialization: true,
	});
}

test('packed public entry works in Node, Bun, Deno, browser and workerd', async t => {
	await mkdir(join(root, 'target'), { recursive: true });
	const directory = await mkdtemp(join(root, 'target/package-runtime-'));
	t.after(() => rm(directory, { recursive: true, force: true }));
	execFileSync('npm', ['pack', '--ignore-scripts', '--pack-destination', directory], { cwd: root, stdio: 'pipe' });
	const archive = (await readdir(directory)).find(name => name.endsWith('.tgz'));
	assert.ok(archive);
	await writeFile(join(directory, 'package.json'), JSON.stringify({ private: true, type: 'module' }));
	execFileSync('npm', [
		'install',
		'--ignore-scripts',
		'--no-package-lock',
		'--no-audit',
		'--no-fund',
		join(directory, archive),
	], {
		cwd: directory,
		stdio: 'pipe',
	});
	const installed = join(directory, 'node_modules/git-remote-refs');
	await writeFile(join(directory, 'consumer.mjs'), consumer);
	await writeFile(
		join(directory, 'automatic.mjs'),
		"import { probe } from './consumer.mjs'; console.log(JSON.stringify(await probe()));",
	);
	await writeFile(
		join(directory, 'explicit.mjs'),
		`
import { init } from 'git-remote-refs';
import { readFile } from 'node:fs/promises';
import { probe } from './consumer.mjs';
await init({module_or_path: await readFile(new URL(import.meta.resolve('git-remote-refs/wasm')))});
console.log(JSON.stringify(await probe()));
`,
	);
	for (const executable of [process.execPath, 'bun']) {
		for (const entry of ['automatic.mjs', 'explicit.mjs']) {
			await t.test(`${executable === 'bun' ? 'Bun' : 'Node'} ${entry}`, () => {
				verifyProbe(execFileSync(executable, [entry], { cwd: directory, encoding: 'utf8' }));
			});
		}
	}

	await t.test('Node native source import works without JavaScript filesystem reads', async () => {
		await writeFile(
			join(directory, 'native.mjs'),
			`
import assert from 'node:assert/strict';
import { promises } from 'node:fs';
import { syncBuiltinESMExports } from 'node:module';
promises.readFile = async () => { throw new Error('JavaScript filesystem loader was used'); };
syncBuiltinESMExports();
const {probe} = await import('./consumer.mjs');
assert.ok(import.meta.resolve('git-remote-refs').endsWith('/native.js'));
console.log(JSON.stringify(await probe()));
`,
		);
		verifyProbe(execFileSync(process.execPath, ['native.mjs'], { cwd: directory, encoding: 'utf8' }));
	});
	await t.test('Node 22 preserves loading without source-phase syntax support', async () => {
		await writeFile(
			join(directory, 'legacy.mjs'),
			"import assert from 'node:assert/strict'; import {probe} from './consumer.mjs'; assert.ok(process.versions.node.startsWith('22.')); console.log(JSON.stringify(await probe()));",
		);
		verifyProbe(
			execFileSync('mise', ['exec', 'node@22.23.3', '--', 'node', 'legacy.mjs'], {
				cwd: directory,
				encoding: 'utf8',
			}),
		);
	});

	await t.test('native loader propagates missing module errors', async () => {
		const module = join(installed, 'source-phase-wasm.js');
		await writeFile(
			join(directory, 'missing-native-module.mjs'),
			"import assert from 'node:assert/strict'; import {init} from 'git-remote-refs'; await assert.rejects(init(), {code:'ERR_MODULE_NOT_FOUND'});",
		);
		await rename(module, module + '.saved');
		try {
			execFileSync(process.execPath, ['missing-native-module.mjs'], { cwd: directory, stdio: 'inherit' });
		} finally {
			await rename(module + '.saved', module);
		}
	});
	await t.test('Deno public import initializes without filesystem permissions', async () => {
		await writeFile(
			join(directory, 'deno.mjs'),
			`
import {probe} from './consumer.mjs';
if (!import.meta.resolve('git-remote-refs').endsWith('/native.js')) throw new Error('Deno selected another entry');
console.log(JSON.stringify(await probe()));
`,
		);
		verifyProbe(
			execFileSync('deno', ['run', '--no-config', '--node-modules-dir=manual', '--no-prompt', 'deno.mjs'], {
				cwd: directory,
				encoding: 'utf8',
			}),
		);
	});

	await writeFile(
		join(directory, 'public-wasm.mjs'),
		`
import source mod from 'git-remote-refs/wasm';
import {init} from 'git-remote-refs';
import {probe} from './consumer.mjs';
if (!(mod instanceof WebAssembly.Module)) throw new Error('Public WASM export did not load a module');
await init({module_or_path: mod});
console.log(JSON.stringify(await probe()));
`,
	);
	await t.test('Node initializes from the public WASM source import', () => {
		verifyProbe(execFileSync(process.execPath, ['public-wasm.mjs'], { cwd: directory, encoding: 'utf8' }));
	});
	await t.test('Deno initializes from the public WASM source import', () => {
		verifyProbe(
			execFileSync('deno', ['run', '--no-config', '--node-modules-dir=manual', '--no-prompt', 'public-wasm.mjs'], {
				cwd: directory,
				encoding: 'utf8',
			}),
		);
	});
	await t.test('packed declarations resolve without source files', async () => {
		await writeFile(
			join(directory, 'consumer.ts'),
			`
import { init, getRef, type InitArgument, type RemoteOptions, type Ref, type RefList, type Resolution, type GitObject } from 'git-remote-refs';
const options: RemoteOptions = {};
const argument: InitArgument = undefined;
const reference: Ref | undefined = await getRef('https://github.com/example/repo.git', 'HEAD', options);
await init(argument);
export type Result = RefList | Resolution | GitObject;
export { reference };
`,
		);
		await writeFile(
			join(directory, 'tsconfig.json'),
			JSON.stringify({
				compilerOptions: {
					strict: true,
					noEmit: true,
					module: 'nodenext',
					target: 'es2023',
					lib: ['es2023', 'dom', 'esnext.disposable'],
					types: [],
				},
				files: ['consumer.ts'],
			}),
		);
		execFileSync('tsrs', ['--project', join(directory, 'tsconfig.json')], { cwd: directory, stdio: 'inherit' });
	});
	// Keep the unpinned test tools outside the packed consumer's dependencies.
	const tools = join(directory, 'tools');
	await mkdir(tools);
	await writeFile(join(tools, 'package.json'), JSON.stringify({ private: true }));
	execFileSync('npm', ['install', '--no-save', '--ignore-scripts', '--no-package-lock', '--no-audit', '--no-fund', 'playwright', 'wrangler'], {
		cwd: tools,
		stdio: 'inherit',
	});
	const { chromium } = createRequire(join(tools, 'package.json'))('playwright');
	execFileSync('npm', ['exec', '--no', '--', 'playwright', 'install', 'chromium'], { cwd: tools, stdio: 'inherit' });

	await t.test('browser serves only index.js and wasm directory', async () => {
		const requested: string[] = [];
		const server = createServer(async (request, response) => {
			const path = new URL(request.url ?? '/', 'http://localhost').pathname;
			requested.push(path);
			if (path === '/') {
				response.setHeader('content-type', 'text/html');
				response.end(
					`<script type="importmap">{"imports":{"git-remote-refs":"/index.js"}}</script><script type="module">import {probe} from '/consumer.mjs'; try {document.body.textContent=JSON.stringify(await probe());} catch(error) {document.body.textContent=String(error);}</script>`,
				);
				return;
			}
			try {
				assert.ok(path === '/consumer.mjs' || path === '/index.js' || path.startsWith('/wasm/'));
				const file = path === '/consumer.mjs' ? join(directory, 'consumer.mjs') : join(installed, path);
				assert.ok(resolve(file).startsWith(resolve(directory)));
				response.setHeader('content-type', path.endsWith('.wasm') ? 'application/wasm' : 'text/javascript');
				response.end(await readFile(file));
			} catch {
				response.writeHead(404).end();
			}
		});
		server.listen(0, '127.0.0.1');
		await once(server, 'listening');
		const address = server.address();
		assert.ok(address && typeof address !== 'string');
		try {
			const browser = await chromium.launch();
			try {
				const page = await browser.newPage();
				await page.goto(`http://127.0.0.1:${address.port}/`);
				await page.waitForFunction(() => document.body.textContent !== '');
				verifyProbe(await page.locator('body').innerText());
				assert.ok(requested.includes('/wasm/git_remote_refs_wasm_bg.wasm'));
			} finally {
				await browser.close();
			}
		} finally {
			server.closeAllConnections();
			await new Promise<void>((done, reject) => server.close(error => error ? reject(error) : done()));
		}
	});
	for (const explicitInitialization of [false, true]) {
		await t.test(`workerd ${explicitInitialization ? 'explicit' : 'automatic'} initialization without nodejs_compat`, async () => {
			await writeFile(
				join(directory, 'worker.mjs'),
				`import {probe} from './consumer.mjs';
${
	explicitInitialization
		? "import {init} from 'git-remote-refs'; import mod from 'git-remote-refs/wasm'; await init({module_or_path: mod});"
		: ''
}
export default {async fetch() {return Response.json(await probe());}};`,
			);
			await writeFile(
				join(directory, 'wrangler.json'),
				JSON.stringify({
					name: 'packed-git-test',
					main: 'worker.mjs',
					compatibility_date: '2026-10-18',
					...(explicitInitialization
						? { rules: [{ type: 'CompiledWasm', globs: ['git-remote-refs/wasm'], fallthrough: true }] }
						: {}),
				}),
			);
			const wrangler = join(tools, 'node_modules/wrangler/bin/wrangler.js');
			execFileSync(process.execPath, [
				wrangler,
				'deploy',
				'--dry-run',
				'--config',
				join(directory, 'wrangler.json'),
				'--outdir',
				'bundle',
			], { cwd: directory, stdio: 'pipe' });
			const emitted = await readdir(join(directory, 'bundle'));
			assert.ok(emitted.some(name => name.endsWith('.wasm')));
			const runtime = spawn(process.execPath, [
				wrangler,
				'dev',
				'--config',
				join(directory, 'wrangler.json'),
				'--port',
				'0',
			], { cwd: directory, stdio: ['ignore', 'pipe', 'pipe'] });
			try {
				const address = await new Promise<string>((resolve, reject) => {
					let output = '';
					const timeout = setTimeout(
						() => reject(new Error('Wrangler did not start within 30 seconds: ' + output)),
						30_000,
					);
					const inspect = (chunk: Buffer) => {
						output += chunk.toString();
						const match = /Ready on (http:\/\/[^\s]+)/.exec(output);
						if (match?.[1]) {
							clearTimeout(timeout);
							resolve(match[1]);
						}
					};
					runtime.stdout.on('data', inspect);
					runtime.stderr.on('data', inspect);
					runtime.once('exit', code => {
						clearTimeout(timeout);
						reject(new Error('Wrangler exited ' + code + ': ' + output));
					});
				});
				const response = await fetch(address);
				assert.equal(response.status, 200);
				verifyProbe(await response.text());
			} finally {
				if (runtime.exitCode === null && runtime.signalCode === null) {
					const exited = once(runtime, 'exit');
					runtime.kill();
					await exited;
				}
			}
		});
	}
});
