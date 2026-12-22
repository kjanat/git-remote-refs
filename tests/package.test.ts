import assert from 'node:assert/strict';
import { execFile, execFileSync, spawn } from 'node:child_process';
import { createHash } from 'node:crypto';
import { once } from 'node:events';
import { access, mkdir, mkdtemp, readdir, readFile, realpath, rm, writeFile } from 'node:fs/promises';
import { createServer } from 'node:http';
import { tmpdir } from 'node:os';
import { isAbsolute, join, relative, resolve, sep } from 'node:path';
import { test } from 'node:test';
import { setTimeout as delay } from 'node:timers/promises';
import { fileURLToPath } from 'node:url';
import { promisify } from 'node:util';
import * as browserAPI from '../ts/index.ts';

const root = fileURLToPath(new URL('../', import.meta.url));
const consumer = `
import * as api from 'git-remote-refs';
const { getRef, init } = api;
async function lookup(repo, digit) {
  const packet = line => (new TextEncoder().encode(line).length + 4).toString(16).padStart(4, '0') + line;
  const discovery = packet('# service=git-upload-pack\\n') + '0000' + packet('version 2\\n') + packet('ls-refs\\n') + '0000';
  const refs = packet(digit.repeat(40) + ' HEAD symref-target:refs/heads/main\\n') + '0000';
  const requests = [];
  const head = await getRef('https://github.com/example/' + repo + '.git', 'HEAD', {
    fetch: async (url, options) => {
      requests.push([url, options.method]);
      return new Response(options.method === 'GET' ? discovery : refs, {headers: {'content-type': options.method === 'GET' ? 'application/x-git-upload-pack-advertisement' : 'application/x-git-upload-pack-result'}});
    },
  });
  return {head, requests};
}
export async function probe() {
  const pending = Promise.all([lookup('one', 'a'), lookup('two', 'b')]);
  const first = init();
  if (first !== init()) throw new Error('Pending initialization was not shared');
  const results = await pending;
  if (first !== init({module_or_path: new Uint8Array()})) throw new Error('Initialization was replaced');
  return { exports: Object.keys(api).sort(), results };
}
`;

function verifyProbe(output: string): void {
	const result: unknown = JSON.parse(output);
	assert.deepEqual(result, {
		exports: Object.keys(browserAPI).sort(),
		results: ['one', 'two'].map((repo, i) => ({
			head: {
				oid: (i === 0 ? 'a' : 'b').repeat(40),
				symrefTarget: 'refs/heads/main',
			},
			requests: [
				[
					`https://github.com/example/${repo}.git/info/refs?service=git-upload-pack`,
					'GET',
				],
				[
					`https://github.com/example/${repo}.git/git-upload-pack`,
					'POST',
				],
			],
		})),
	});
}

// Wrangler launches workerd and may exit before its descendants. Wait for the
// entire process group to disappear, even when the group leader has exited.
async function stopWorker(pid: number, grace: number) {
	for (const signal of ['SIGTERM', 'SIGKILL'] as const) {
		try {
			process.kill(-pid, signal);
			const deadline = performance.now() + (signal === 'SIGTERM' ? grace : 2_000);
			do {
				await delay(25);
				process.kill(-pid, 0);
			} while (performance.now() < deadline);
		} catch (error) {
			if ((error as NodeJS.ErrnoException).code === 'ESRCH') return;
			throw error;
		}
	}
	throw new Error(`Wrangler process group ${pid} survived SIGKILL`);
}

async function workerProbe(
	args: string[],
	cwd: string,
	requestTimeout = 10_000,
	grace = 2_000,
): Promise<string> {
	const runtime = spawn(process.execPath, args, {
		cwd,
		detached: true,
		stdio: ['ignore', 'pipe', 'pipe'],
	});
	const ready = Promise.withResolvers<string>();
	const stopped = new AbortController();
	let output = '';
	const fail = (error: Error) => {
		ready.reject(error);
		stopped.abort(error);
	};
	const timeout = setTimeout(
		() => fail(new Error('Wrangler did not start within 30 seconds: ' + output)),
		30_000,
	);
	const inspect = (chunk: Buffer) => {
		output = (output + chunk.toString()).slice(-8192);
		const address = /Ready on (http:\/\/[^\s]+)/.exec(output)?.[1];
		if (address) ready.resolve(address);
	};
	runtime.stdout.on('data', inspect);
	runtime.stderr.on('data', inspect);
	runtime.on('error', fail);
	runtime.once('exit', (code, signal) => fail(new Error(`Wrangler exited ${signal ?? code}: ${output}`)));
	try {
		const address = await ready.promise;
		clearTimeout(timeout);
		const signal = AbortSignal.any([
			stopped.signal,
			AbortSignal.timeout(requestTimeout),
		]);
		const response = await fetch(address, { signal });
		assert.equal(response.status, 200);
		return await response.text();
	} finally {
		clearTimeout(timeout);
		runtime.stdout.destroy();
		runtime.stderr.destroy();
		runtime.unref();
		if (runtime.pid !== undefined) await stopWorker(runtime.pid, grace);
	}
}

test('Worker probe handles failed startup and early exit', async () => {
	await assert.rejects(workerProbe([], join(root, 'nonexistent-directory')), {
		code: 'ENOENT',
	});
	await assert.rejects(
		workerProbe(['-e', 'process.exit(7)'], root),
		/Wrangler exited 7/,
	);
});

test('Worker probe aborts a stalled response and kills a descendant that ignores SIGTERM', async (t) => {
	let descendant: number | undefined;
	const server = createServer((request, response) => {
		descendant = Number(request.url?.slice(1));
		response.write('unfinished body');
	});
	server.listen(0, '127.0.0.1');
	await once(server, 'listening');
	t.after(() => {
		server.closeAllConnections();
		server.close();
	});
	const address = server.address();
	assert.ok(address && typeof address !== 'string');
	const child = `
		process.on('SIGTERM', () => {});
		console.log('Ready on http://127.0.0.1:${address.port}/' + process.pid);
		setTimeout(() => process.exit(), 30_000);
	`;
	const parent = `require('node:child_process').spawn(process.execPath, ['-e', ${
		JSON.stringify(
			child,
		)
	}], {stdio: 'inherit'});`;
	await assert.rejects(workerProbe(['-e', parent], root, 500, 100), {
		name: 'TimeoutError',
	});
	const pid = descendant;
	assert.ok(pid);
	assert.throws(() => process.kill(pid, 0), { code: 'ESRCH' });
});

async function installConsumer(
	directory: string,
	archive: string,
	optional: '--include=optional' | '--omit=optional',
) {
	await mkdir(directory);
	await writeFile(
		join(directory, 'package.json'),
		JSON.stringify({ private: true, type: 'module' }),
	);
	execFileSync(
		'npm',
		[
			'install',
			optional,
			'--ignore-scripts',
			'--no-package-lock',
			'--no-audit',
			'--no-fund',
			archive,
		],
		{
			cwd: directory,
			stdio: 'pipe',
		},
	);
	await writeFile(join(directory, 'consumer.mjs'), consumer);
	await writeFile(
		join(directory, 'automatic.mjs'),
		"import { probe } from './consumer.mjs'; console.log(JSON.stringify(await probe()));",
	);
}

async function consumerArchive(temporary: string) {
	let archive = process.env.NPM_TEST_ARCHIVE;
	let integrity = process.env.NPM_TEST_INTEGRITY;
	if (archive === undefined) {
		const report: unknown = JSON.parse(execFileSync(
			'npm',
			['pack', '--json', '--ignore-scripts', '--pack-destination', temporary],
			{ cwd: root, encoding: 'utf8' },
		));
		assert.ok(report && typeof report === 'object');
		const entries: unknown[] = Object.values(report);
		assert.equal(entries.length, 1);
		const [entry] = entries;
		assert.ok(entry && typeof entry === 'object');
		assert.ok('filename' in entry && typeof entry.filename === 'string');
		assert.ok('integrity' in entry && typeof entry.integrity === 'string');
		archive = join(temporary, entry.filename);
		integrity = entry.integrity;
	}
	const path = resolve(archive);
	const digest = createHash('sha512').update(await readFile(path)).digest('base64');
	assert.equal(`sha512-${digest}`, integrity, 'npm archive integrity mismatch');
	return path;
}

test('packed public entry works in Node, Bun, Deno, browser and workerd', async (t) => {
	const temporary = await mkdtemp(join(tmpdir(), 'git-remote-refs-package-'));
	t.after(() => rm(temporary, { recursive: true, force: true }));
	const fromRoot = relative(await realpath(root), await realpath(temporary));
	assert.ok(
		isAbsolute(fromRoot) || fromRoot.startsWith('..' + sep),
		'Consumers must be outside the checkout',
	);
	const tarball = await consumerArchive(temporary);
	const directory = join(temporary, 'with-optional');
	const withoutOptional = join(temporary, 'without-optional');
	await installConsumer(directory, tarball, '--include=optional');
	await installConsumer(withoutOptional, tarball, '--omit=optional');

	const run = promisify(execFile);
	const cli = (cwd: string, ...args: string[]) =>
		run(join(cwd, 'node_modules', '.bin', 'git-remote-refs'), args, {
			cwd,
			encoding: 'utf8',
			timeout: 10_000,
		});
	await t.test(
		'packed CLI reports its version and renders help with DreamCLI installed',
		async () => {
			const manifest = JSON.parse(
				await readFile(join(root, 'package.json'), 'utf8'),
			);
			assert.equal(
				(await cli(directory, '--version')).stdout.trim(),
				manifest.version,
			);
			const { stdout: help } = await cli(directory, 'get', '--help');
			assert.match(help, /Resolve a branch, tag or ref to an object ID/);
			assert.match(help, /--peeled/);
		},
	);
	await t.test(
		'packed library works and the CLI explains how to reinstall DreamCLI when omitted',
		async () => {
			await assert.rejects(
				access(join(withoutOptional, 'node_modules', '@kjanat', 'dreamcli')),
				{ code: 'ENOENT' },
			);
			verifyProbe(
				execFileSync(process.execPath, ['automatic.mjs'], {
					cwd: withoutOptional,
					encoding: 'utf8',
				}),
			);
			await assert.rejects(cli(withoutOptional, '--version'), {
				code: 1,
				stdout: '',
				stderr: /The CLI requires DreamCLI\. Reinstall with npm install --include=optional git-remote-refs/,
			});
		},
	);
	await t.test(
		'packed CLI get returns the exact OID from a local Git HTTP server',
		async (t) => {
			const oid = '0123456789abcdef0123456789abcdef01234567';
			const packet = (line: string) => (Buffer.byteLength(line) + 4).toString(16).padStart(4, '0') + line;
			const server = createServer((request, response) => {
				request.resume();
				if (
					request.method === 'GET'
					&& request.url === '/fixture.git/info/refs?service=git-upload-pack'
				) {
					response.setHeader(
						'content-type',
						'application/x-git-upload-pack-advertisement',
					);
					response.end(packet('version 2\n') + packet('ls-refs\n') + '0000');
				} else if (
					request.method === 'POST'
					&& request.url === '/fixture.git/git-upload-pack'
				) {
					response.setHeader(
						'content-type',
						'application/x-git-upload-pack-result',
					);
					response.end(
						packet(oid + ' HEAD symref-target:refs/heads/main\n') + '0000',
					);
				} else {
					response.writeHead(404).end();
				}
			});
			server.listen(0, '127.0.0.1');
			await once(server, 'listening');
			t.after(() => {
				server.closeAllConnections();
				return new Promise<void>((done, reject) => server.close((error) => (error ? reject(error) : done())));
			});
			const address = server.address();
			assert.ok(address && typeof address !== 'string');
			const url = `http://127.0.0.1:${address.port}/fixture.git`;
			const { stdout } = await cli(directory, 'get', url);
			assert.equal(stdout.trim(), oid);
		},
	);
	await writeFile(
		join(directory, 'explicit.mjs'),
		`
import assert from 'node:assert/strict';
import { getRef, init } from 'git-remote-refs';
import { readFile } from 'node:fs/promises';
import { probe } from './consumer.mjs';
const bytes = await readFile(new URL(import.meta.resolve('git-remote-refs/wasm')));
const failure = init({module_or_path: Uint8Array.of(0xff)});
assert.equal(failure, init({module_or_path: bytes}));
const lookup = getRef('https://example.com/a.git', 'HEAD', {fetch: () => assert.fail('Unexpected request')});
const [first, other] = await Promise.allSettled([failure, lookup]);
assert.equal(first.status, 'rejected');
assert.ok(first.reason instanceof WebAssembly.CompileError);
assert.equal(other.status, 'rejected');
assert.equal(other.reason, first.reason);
const stale = Buffer.from(bytes);
const offset = stale.indexOf('remote_pushList');
assert.ok(offset >= 0);
stale[offset] = 120;
await assert.rejects(init({module_or_path: stale}), /missing remote_pushList/);
const retry = init({module_or_path: bytes});
assert.notEqual(retry, failure);
assert.equal(retry, init());
await retry;
console.log(JSON.stringify(await probe()));
`,
	);
	for (const executable of [process.execPath, 'bun']) {
		for (const entry of ['automatic.mjs', 'explicit.mjs']) {
			await t.test(`${executable === 'bun' ? 'Bun' : 'Node'} ${entry}`, () => {
				verifyProbe(
					execFileSync(executable, [entry], {
						cwd: directory,
						encoding: 'utf8',
					}),
				);
			});
		}
	}

	await t.test(
		'Node native source import works without JavaScript filesystem reads',
		async () => {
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
			verifyProbe(
				execFileSync(process.execPath, ['native.mjs'], {
					cwd: directory,
					encoding: 'utf8',
				}),
			);
		},
	);
	await t.test(
		'Node 22 preserves loading without source-phase syntax support',
		async () => {
			await writeFile(
				join(directory, 'legacy.mjs'),
				"import assert from 'node:assert/strict'; import {probe} from './consumer.mjs'; assert.ok(process.versions.node.startsWith('22.')); console.log(JSON.stringify(await probe()));",
			);
			verifyProbe(
				execFileSync(
					'mise',
					['exec', 'node@22.23.3', '--', 'node', 'legacy.mjs'],
					{
						cwd: directory,
						encoding: 'utf8',
					},
				),
			);
		},
	);

	await t.test(
		'native import can retry after a missing module is restored',
		async () => {
			await writeFile(
				join(directory, 'missing-native-module.mjs'),
				`
import assert from 'node:assert/strict';
import { rename } from 'node:fs/promises';
import { init } from 'git-remote-refs';
import { probe } from './consumer.mjs';
const file = new URL('./source-phase-wasm.js', import.meta.resolve('git-remote-refs'));
const saved = new URL(file.href + '.saved');
await rename(file, saved);
try {
  await assert.rejects(init(), {code: 'ERR_MODULE_NOT_FOUND'});
} finally {
  await rename(saved, file);
}
await init();
console.log(JSON.stringify(await probe()));
`,
			);
			verifyProbe(
				execFileSync(process.execPath, ['missing-native-module.mjs'], {
					cwd: directory,
					encoding: 'utf8',
				}),
			);
		},
	);
	for (const failure of ['evaluation', 'validation']) {
		await t.test(
			`init retries after a cached native module ${failure} failure`,
			async () => {
				await writeFile(
					join(directory, 'cached-failure.mjs'),
					`
import assert from 'node:assert/strict';
import { readFile, writeFile } from 'node:fs/promises';
import { init } from 'git-remote-refs';
import { probe } from './consumer.mjs';
const validation = process.argv[2] === 'validation';
const file = validation
  ? new URL(import.meta.resolve('git-remote-refs/wasm'))
  : new URL('./source-phase-wasm.js', import.meta.resolve('git-remote-refs'));
const original = await readFile(file);
// An empty Wasm module imports successfully but lacks the streaming exports.
await writeFile(file, validation ? Uint8Array.of(0, 97, 115, 109, 1, 0, 0, 0) : "throw new Error('module evaluation failed');");
try {
  await assert.rejects(init(), validation ? /missing remote_pushDiscovery/ : /module evaluation failed/);
} finally {
  await writeFile(file, original);
}
await init();
console.log(JSON.stringify(await probe()));
`,
				);
				verifyProbe(
					execFileSync(process.execPath, ['cached-failure.mjs', failure], {
						cwd: directory,
						encoding: 'utf8',
					}),
				);
			},
		);
	}
	await t.test(
		'Deno public import initializes without filesystem permissions',
		async () => {
			await writeFile(
				join(directory, 'deno.mjs'),
				`
import {probe} from './consumer.mjs';
if (!import.meta.resolve('git-remote-refs').endsWith('/native.js')) throw new Error('Deno selected another entry');
console.log(JSON.stringify(await probe()));
`,
			);
			verifyProbe(
				execFileSync(
					'deno',
					[
						'run',
						'--no-config',
						'--node-modules-dir=manual',
						'--no-prompt',
						'deno.mjs',
					],
					{
						cwd: directory,
						encoding: 'utf8',
					},
				),
			);
		},
	);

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
		verifyProbe(
			execFileSync(process.execPath, ['public-wasm.mjs'], {
				cwd: directory,
				encoding: 'utf8',
			}),
		);
	});
	await t.test('Deno initializes from the public WASM source import', () => {
		verifyProbe(
			execFileSync(
				'deno',
				[
					'run',
					'--no-config',
					'--node-modules-dir=manual',
					'--no-prompt',
					'public-wasm.mjs',
				],
				{
					cwd: directory,
					encoding: 'utf8',
				},
			),
		);
	});
	await t.test('packed declarations resolve without source files', async () => {
		await writeFile(
			join(directory, 'consumer.ts'),
			`
import { init, getRef, type InitArgument, type RemoteOptions, type Ref, type RefList, type Resolution, type GitObject } from 'git-remote-refs';
import { bindRemote } from 'git-remote-refs/host';
export { bindRemote };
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
		execFileSync(
			join(root, 'node_modules/.bin/tsrs'),
			['--project', join(directory, 'tsconfig.json')],
			{
				cwd: directory,
				stdio: 'inherit',
			},
		);
	});
	// Keep Wrangler outside the packed consumer's dependencies.
	const tools = join(directory, 'tools');
	await mkdir(tools);
	await writeFile(
		join(tools, 'package.json'),
		JSON.stringify({ private: true }),
	);
	execFileSync(
		'npm',
		[
			'install',
			'--no-save',
			'--ignore-scripts',
			'--no-package-lock',
			'--no-audit',
			'--no-fund',
			'wrangler',
		],
		{
			cwd: tools,
			stdio: 'inherit',
		},
	);
	await t.test('browser loads the packed dist directory', () => {
		const image = process.env.BROWSER_IMAGE || execFileSync('mise', ['run', '-q', 'browser:image'], {
			cwd: root,
			encoding: 'utf8',
		}).trim();
		verifyProbe(
			execFileSync(
				'docker',
				[
					'run',
					'--rm',
					'--init',
					'--network=none',
					'--shm-size=1g',
					'-v',
					`${directory}:/consumer:ro`,
					image,
				],
				{ encoding: 'utf8' },
			),
		);
	});
	for (const explicitInitialization of [false, true]) {
		await t.test(
			`workerd ${explicitInitialization ? 'explicit' : 'automatic'} initialization without nodejs_compat`,
			async () => {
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
							? {
								rules: [
									{
										type: 'CompiledWasm',
										globs: ['git-remote-refs/wasm'],
										fallthrough: true,
									},
								],
							}
							: {}),
					}),
				);
				const wrangler = join(tools, 'node_modules/wrangler/bin/wrangler.js');
				execFileSync(
					process.execPath,
					[
						wrangler,
						'deploy',
						'--dry-run',
						'--config',
						join(directory, 'wrangler.json'),
						'--outdir',
						'bundle',
					],
					{ cwd: directory, stdio: 'pipe' },
				);
				const emitted = await readdir(join(directory, 'bundle'));
				assert.ok(emitted.some((name) => name.endsWith('.wasm')));
				verifyProbe(
					await workerProbe(
						[
							wrangler,
							'dev',
							'--config',
							join(directory, 'wrangler.json'),
							'--port',
							'0',
							'--inspector-port',
							'0',
						],
						directory,
					),
				);
			},
		);
	}
});
