import assert from 'node:assert/strict';
import { execFile, execFileSync, spawnSync } from 'node:child_process';
import { createHash } from 'node:crypto';
import { readFileSync } from 'node:fs';
import { createServer } from 'node:http';
import { before, test } from 'node:test';
import { fileURLToPath } from 'node:url';
import { promisify } from 'node:util';
import { runInNewContext } from 'node:vm';
import { deflateSync } from 'node:zlib';
import { peelCache } from './client.ts';
import { bindRemote } from './host.ts';
import type { GitObject, RemoteOptions } from './index.ts';
import {
	getObject,
	getObjects,
	getRef,
	init,
	listRefs,
	parseAdvertisement,
	peel,
	peelMany,
	resolve,
	resolveObject,
	withSession,
} from './index.ts';

type Fetch = NonNullable<RemoteOptions['fetch']>;

const root = fileURLToPath(new URL('../target/js-fixtures', import.meta.url));
const environment = {
	...process.env,
	GIT_CONFIG_NOSYSTEM: '1',
	GIT_CONFIG_GLOBAL: '/dev/null',
	GIT_TERMINAL_PROMPT: '0',
};

before(() => {
	execFileSync(
		fileURLToPath(new URL('../tests/fixture.sh', import.meta.url)),
		[root],
		{ stdio: 'inherit' },
	);
});

function bytes(body: RequestInit['body']): Uint8Array {
	return body instanceof Uint8Array ? body : new Uint8Array();
}

function backend({ v2 = true }: { v2?: boolean } = {}): Fetch {
	return async (url, init) => {
		const { pathname, search } = new URL(url);
		const body = bytes(init.body);
		const headers = new Headers(init.headers);
		const contentType = headers.get('Content-Type');
		const protocol = headers.get('Git-Protocol');
		const result = spawnSync('git', ['http-backend'], {
			input: body,
			env: {
				...environment,
				GIT_PROJECT_ROOT: root,
				GIT_HTTP_EXPORT_ALL: '1',
				PATH_INFO: pathname,
				QUERY_STRING: search.slice(1),
				REQUEST_METHOD: init.method ?? 'GET',
				CONTENT_LENGTH: String(body.length),
				...(contentType === null ? {} : { CONTENT_TYPE: contentType }),
				...(v2 && protocol !== null ? { HTTP_GIT_PROTOCOL: protocol } : {}),
			},
		});
		const split = result.stdout.indexOf('\r\n\r\n');
		let status = 200;
		const responseHeaders = new Headers();
		for (
			const line of result.stdout
				.subarray(0, split)
				.toString()
				.split('\r\n')
		) {
			const separator = line.indexOf(': ');
			const name = line.slice(0, separator);
			const value = line.slice(separator + 2);
			if (name.toLowerCase() === 'status') status = Number(value.slice(0, 3));
			else responseHeaders.set(name, value);
		}
		return new Response(new Uint8Array(result.stdout.subarray(split + 4)), {
			status,
			headers: responseHeaders,
		});
	};
}

const fetch = backend();
const repo = (name: string) => `http://fixtures/${name}.git`;
const rev = (name: string, revision: string) =>
	execFileSync('git', ['-C', `${root}/${name}.git`, 'rev-parse', revision], {
		env: environment,
	})
		.toString()
		.trim();

test('listRefs returns refs with peeled tags, symrefs and coverage', async () => {
	const list = await listRefs(repo('sha1'), { fetch });
	assert.equal(list.objectFormat, 'sha1');
	assert.equal(list.prefixes, null);
	assert.deepEqual(list.refs.get('HEAD'), {
		oid: rev('sha1', 'main'),
		symrefTarget: 'refs/heads/main',
	});
	assert.deepEqual(list.refs.get('refs/tags/annotated'), {
		oid: rev('sha1', 'annotated'),
		peeled: rev('sha1', 'main'),
	});
	const tags = await listRefs(repo('sha1'), {
		fetch,
		prefixes: ['refs/tags/v'],
	});
	assert.deepEqual([...tags.refs.keys()], ['refs/tags/v2']);
	assert.deepEqual(tags.prefixes, ['refs/tags/v']);
});

test('protocol v0 servers return the same listing', async () => {
	const v0 = backend({ v2: false });
	assert.deepEqual(
		await listRefs(repo('sha1'), { fetch: v0 }),
		await listRefs(repo('sha1'), { fetch }),
	);
	const filtered = await listRefs(repo('sha1'), {
		fetch: v0,
		prefixes: ['refs/heads/'],
	});
	assert.deepEqual(
		[...filtered.refs.keys()],
		['refs/heads/heads/x', 'refs/heads/main', 'refs/heads/v2', 'refs/heads/x'],
	);
	await assert.rejects(
		getObject(repo('sha1'), rev('sha1', 'main'), { fetch: v0 }),
		{ code: 'unsupported-feature' },
	);
	await assert.rejects(resolveObject(repo('sha1'), 'main', { fetch: v0 }), {
		code: 'unsupported-feature',
	});
});

test('getRef looks up the exact name', async () => {
	assert.equal(
		(await getRef(repo('sha1'), 'refs/heads/heads/x', { fetch }))?.oid,
		rev('sha1', 'refs/heads/heads/x'),
	);
	assert.equal(await getRef(repo('sha1'), 'heads/x', { fetch }), undefined);
});

test('resolve follows Git order and reports other matches', async () => {
	assert.deepEqual(await resolve(repo('sha1'), 'v2', { fetch }), {
		kind: 'ref',
		name: 'refs/tags/v2',
		ref: { oid: rev('sha1', 'refs/tags/v2') },
		others: ['refs/heads/v2'],
	});
	const literal = await resolve(repo('sha1'), 'heads/x', { fetch });
	assert(literal.kind === 'ref');
	assert.equal(literal.name, 'refs/heads/x');
	assert.deepEqual(
		await resolve(repo('sha1'), rev('sha1', 'main'), { fetch }),
		{
			kind: 'object',
			oid: rev('sha1', 'main'),
			refs: [],
		},
	);
	assert.deepEqual(await resolve(repo('sha1'), 'missing', { fetch }), {
		kind: 'not-found',
	});
	await assert.rejects(resolve(repo('sha1'), 'v2^{}', { fetch }), {
		code: 'invalid-ref-name',
	});
});

test('resolveObject fetches the exact object using one discovery', async () => {
	const methods: string[] = [];
	const counting: Fetch = (url, init) => {
		methods.push(init.method ?? 'GET');
		return fetch(url, init);
	};
	const { resolution, object } = await resolveObject(
		repo('sha1'),
		'annotated',
		{ fetch: counting },
	);
	assert.equal(resolution.kind, 'ref');
	assert.equal(object?.kind, 'tag');
	assert.equal(object.oid, rev('sha1', 'refs/tags/annotated'));
	assert.deepEqual(methods, ['GET', 'POST', 'POST']);

	methods.length = 0;
	assert.deepEqual(
		await resolveObject(repo('sha1'), 'missing', { fetch: counting }),
		{
			resolution: { kind: 'not-found' },
			object: undefined,
		},
	);
	assert.deepEqual(methods, ['GET', 'POST']);

	const oid = rev('sha256', 'main');
	const result = await resolveObject(repo('sha256'), oid.toUpperCase(), {
		fetch,
	});
	assert.deepEqual(result.resolution, { kind: 'object', oid, refs: [] });
	assert.equal(result.object?.oid, oid);

	const ambiguous = await resolveObject(repo('sha1'), 'v2', { fetch });
	assert.deepEqual(ambiguous.resolution, {
		kind: 'ref',
		name: 'refs/tags/v2',
		ref: { oid: rev('sha1', 'refs/tags/v2') },
		others: ['refs/heads/v2'],
	});
	assert.equal(ambiguous.object?.oid, rev('sha1', 'refs/tags/v2'));
	await assert.rejects(resolveObject(repo('sha1'), '1'.repeat(40), { fetch }), {
		code: 'remote',
	});
});

test('resolveObject pins the advertised object when a branch moves', async () => {
	const replacement = rev('moving', 'main');
	for (const branch of ['moved', 'pruned']) {
		const original = rev('moving', branch);
		const git = (...args: string[]) =>
			execFileSync('git', ['-C', `${root}/moving.git`, ...args], {
				env: environment,
			});
		let listings = 0;
		const moving: Fetch = async (url, init) => {
			const response = await fetch(url, init);
			if (
				Buffer.from(bytes(init.body)).includes('command=ls-refs')
				&& ++listings === 1
			) {
				git('update-ref', `refs/heads/${branch}`, replacement);
				if (branch === 'pruned') git('prune', '--expire=now');
			}
			return response;
		};
		const pending = resolveObject(repo('moving'), branch, { fetch: moving });
		if (branch === 'pruned') {
			await assert.rejects(pending, { code: 'remote' });
		} else {
			const { resolution, object } = await pending;
			assert.equal(resolution.kind, 'ref');
			assert.equal(resolution.ref.oid, original);
			assert.equal(object?.oid, original);
		}
		assert.equal(listings, 1);
	}
});

test('resolveObject releases its remote when fetch is cancelled', async (t) => {
	const { Remote } = await import('./wasm/git_remote_refs_wasm.js');
	const free = t.mock.method(Remote.prototype, 'free');
	const controller = new AbortController();
	const aborting: Fetch = (url, init) => {
		if (Buffer.from(bytes(init.body)).includes('command=fetch')) {
			controller.abort();
			init.signal?.throwIfAborted();
		}
		return fetch(url, init);
	};
	await assert.rejects(
		resolveObject(repo('sha1'), 'main', {
			fetch: aborting,
			signal: controller.signal,
		}),
		{
			name: 'AbortError',
		},
	);
	assert.equal(free.mock.callCount(), 1);
});

test('resolveObject propagates a fetch transport failure after a ref match', async () => {
	const failure = new TypeError('connection lost');
	const disconnecting: Fetch = (url, init) => {
		if (Buffer.from(bytes(init.body)).includes('command=fetch')) throw failure;
		return fetch(url, init);
	};
	await assert.rejects(
		resolveObject(repo('sha1'), 'main', { fetch: disconnecting }),
		(error) => error === failure,
	);
});

test('getObject returns verified commits', async () => {
	const commit = await getObject(
		repo('sha1'),
		rev('sha1', 'main').toUpperCase(),
		{ fetch },
	);
	assert(commit.kind === 'commit');
	assert.equal(commit.oid, rev('sha1', 'main'));
	assert.equal(commit.tree, rev('sha1', 'main^{tree}'));
	assert.deepEqual(commit.parents, [rev('sha1', 'main~1')]);
	assert.deepEqual(commit.author, {
		name: 'Ada Lovelace',
		email: 'ada@example.com',
		time: 1767315845,
		offsetMinutes: 120,
	});
	assert.equal(commit.message, 'second\n\nwith a body\n');
	const blob = await getObject(repo('sha1'), rev('sha1', 'main:file'), {
		fetch,
	});
	assert.deepEqual(blob, {
		kind: 'blob',
		oid: rev('sha1', 'main:file'),
		data: new TextEncoder().encode('one\n'),
	});
	const tree = await getObject(repo('sha256'), rev('sha256', 'main^{tree}'), {
		fetch,
	});
	assert(tree.kind === 'tree');
	assert.deepEqual(
		tree.entries.map((entry) => entry.name),
		['empty', 'file', 'numbers', 'numbers-changed'],
	);
});

test('non-UTF-8 text keeps its original bytes', async () => {
	const commit = await getObject(repo('latin1'), rev('latin1', 'main'), {
		fetch,
	});
	assert(commit.kind === 'commit');
	assert.equal(commit.encoding, 'ISO-8859-1');
	assert.equal(commit.message, 'Caf�\n');
	assert.deepEqual(
		commit.messageBytes,
		new Uint8Array([0x43, 0x61, 0x66, 0xe9, 0x0a]),
	);
	assert.deepEqual(
		commit.author.nameBytes,
		new Uint8Array([0xc9, 0x6d, 0x69, 0x6c, 0x65]),
	);
	assert.equal(commit.committer.nameBytes, undefined);
	const tree = await getObject(repo('latin1'), commit.tree, { fetch });
	assert(tree.kind === 'tree');
	assert.deepEqual(
		tree.entries[0]?.nameBytes,
		new Uint8Array([0x63, 0x61, 0x66, 0xe9]),
	);
});

test('peel follows nested tags to their target', async () => {
	let requests = 0;
	const counting: Fetch = async (url, init) => {
		requests += 1;
		return fetch(url, init);
	};
	const { chain, target } = await peel(repo('sha1'), rev('sha1', 'nested'), {
		fetch: counting,
	});
	assert.equal(requests, 2);
	assert.deepEqual(
		chain.map((object) => object.oid),
		[rev('sha1', 'nested'), rev('sha1', 'annotated'), rev('sha1', 'main')],
	);
	assert.equal(target.kind, 'commit');
	const tree = await peel(repo('sha1'), rev('sha1', 'tree-tag'), { fetch });
	assert.equal(tree.target.kind, 'tree');
	requests = 0;
	let served = false;
	const tagOnly: Fetch = async (url, init) => {
		if (
			served
			|| init.method !== 'POST'
			|| !new TextDecoder().decode(bytes(init.body)).includes('command=fetch')
		) {
			return counting(url, init);
		}
		served = true;
		requests += 1;
		const raw = execFileSync(
			'git',
			['-C', `${root}/sha1.git`, 'cat-file', 'tag', 'annotated'],
			{ env: environment },
		);
		const header = [0x80 | (4 << 4) | (raw.length & 15)];
		for (let rest = raw.length >> 4; rest > 0; rest >>= 7) {
			header.push((rest & 0x7f) | (rest > 0x7f ? 0x80 : 0));
		}
		const body = Buffer.concat([
			Buffer.from('PACK\0\0\0\x02\0\0\0\x01', 'latin1'),
			Buffer.from(header),
			deflateSync(raw),
		]);
		const pack = Buffer.concat([
			body,
			createHash('sha1').update(body).digest(),
		]);
		const line = (data: Buffer) =>
			Buffer.concat([
				Buffer.from((data.length + 4).toString(16).padStart(4, '0')),
				data,
			]);
		const response = Buffer.concat([
			line(Buffer.from('packfile\n')),
			line(Buffer.concat([Buffer.from([1]), pack])),
			Buffer.from('0000'),
		]);
		return new Response(new Uint8Array(response), {
			headers: { 'content-type': 'application/x-git-upload-pack-result' },
		});
	};
	const split = await peel(repo('sha1'), rev('sha1', 'annotated'), {
		fetch: tagOnly,
	});
	assert.deepEqual(
		split.chain.map((object) => object.oid),
		[rev('sha1', 'annotated'), rev('sha1', 'main')],
	);
	assert.equal(requests, 3);
	const longest = await peel(repo('deep'), rev('deep', 't14'), { fetch });
	assert.equal(longest.chain.length, 16);
	await assert.rejects(peel(repo('deep'), rev('deep', 't16'), { fetch }), {
		code: 'limit-exceeded',
	});
});

test('HTTP response limit caps streaming bodies before parsing', async () => {
	const source = backend({ v2: false });
	const repository = repo('sha1');
	const response = await source(
		`${repository}/info/refs?service=git-upload-pack`,
		{ method: 'GET' },
	);
	const advertisement = new Uint8Array(await response.arrayBuffer());
	const exact: Fetch = () => {
		const chunk = new Uint8Array(1);
		let offset = 0;
		return new Response(
			new ReadableStream<Uint8Array>(
				{
					pull(controller) {
						if (offset === advertisement.byteLength) {
							controller.close();
							return;
						}
						chunk.set(advertisement.subarray(offset, offset + 1));
						offset++;
						controller.enqueue(chunk);
					},
				},
				{ highWaterMark: 0 },
			),
			{ headers: response.headers },
		);
	};
	assert(
		(
			await listRefs(repository, {
				fetch: exact,
				maxResponseBytes: advertisement.byteLength,
			})
		).refs.has('HEAD'),
	);

	let cancelled = false;
	const oversized: Fetch = () =>
		new Response(
			new ReadableStream<Uint8Array>({
				start(controller) {
					controller.enqueue(new Uint8Array(3));
					controller.enqueue(new Uint8Array(3));
				},
				cancel() {
					cancelled = true;
				},
			}),
		);
	await assert.rejects(
		listRefs(repository, { fetch: oversized, maxResponseBytes: 5 }),
		{ code: 'limit-exceeded' },
	);
	assert(cancelled);
	let errorCancelled = false;
	const httpError: Fetch = () =>
		new Response(
			new ReadableStream<Uint8Array>(
				{
					pull() {
						assert.fail('HTTP error body should not be read');
					},
					cancel() {
						errorCancelled = true;
						return Promise.reject(new Error('cancel failed'));
					},
				},
				{ highWaterMark: 0 },
			),
			{ status: 404 },
		);
	await assert.rejects(
		listRefs(repository, { fetch: httpError, maxResponseBytes: 5 }),
		{
			code: 'not-found',
			status: 404,
		},
	);
	assert(errorCancelled);
});

test('HTTP response limit accepts zero and rejects invalid values', async () => {
	const source = backend({ v2: false });
	assert(
		(
			await listRefs(repo('sha1'), { fetch: source, maxResponseBytes: 0 })
		).refs.has('HEAD'),
	);
	for (const maxResponseBytes of [
		-1,
		1.5,
		Number.NaN,
		Number.POSITIVE_INFINITY,
		Number.MAX_SAFE_INTEGER + 1,
	]) {
		await assert.rejects(
			listRefs(repo('sha1'), { fetch: source, maxResponseBytes }),
			{
				name: 'RangeError',
				message: 'maxResponseBytes must be zero or a positive safe integer',
			},
		);
	}
});

test('HTTP response bodies must be Uint8Array streams', async () => {
	const repository = repo('sha1');
	const response = await backend({ v2: false })(
		`${repository}/info/refs?service=git-upload-pack`,
		{ method: 'GET' },
	);
	const advertisement = new Uint8Array(await response.arrayBuffer());
	const foreign: Fetch = () =>
		new Response(
			new ReadableStream({
				start(controller) {
					controller.enqueue(
						runInNewContext('Uint8Array.from(bytes)', {
							bytes: Array.from(advertisement),
						}),
					);
					controller.close();
				},
			}),
			{ headers: response.headers },
		);
	assert((await listRefs(repository, { fetch: foreign })).refs.has('HEAD'));

	let cancelled = false;
	const text: Fetch = () =>
		new Response(
			new ReadableStream({
				start(controller) {
					controller.enqueue('version 2');
				},
				cancel() {
					cancelled = true;
				},
			}),
			{ headers: response.headers },
		);
	await assert.rejects(listRefs(repository, { fetch: text }), {
		name: 'TypeError',
		message: 'HTTP response body must yield Uint8Array chunks',
	});
	assert(cancelled);

	const empty: Fetch = () => new Response(null, { headers: response.headers });
	await assert.rejects(listRefs(repository, { fetch: empty }), {
		code: 'protocol',
	});
});

test('requests carry the caller signal', async () => {
	const controller = new AbortController();
	const seen: Array<AbortSignal | null | undefined> = [];
	const watching: Fetch = async (url, init) => {
		seen.push(init.signal);
		return fetch(url, init);
	};
	await listRefs(repo('sha1'), { fetch: watching, signal: controller.signal });
	assert.deepEqual(seen, [controller.signal, controller.signal]);
	controller.abort();
	const aborting: Fetch = async (url, init) => {
		init.signal?.throwIfAborted();
		return fetch(url, init);
	};
	await assert.rejects(
		listRefs(repo('sha1'), { fetch: aborting, signal: controller.signal }),
		{
			name: 'AbortError',
		},
	);
});

test('errors carry codes and statuses', async () => {
	await assert.rejects(listRefs(repo('missing'), { fetch }), {
		code: 'not-found',
		status: 404,
	});
	await assert.rejects(listRefs('ssh://example.com/repo', { fetch }), {
		code: 'invalid-url',
	});
	await assert.rejects(listRefs(repo('sha1'), { fetch, prefixes: ['a b'] }), {
		code: 'invalid-prefix',
	});
	await assert.rejects(getObject(repo('sha1'), 'abc', { fetch }), {
		code: 'invalid-object-id',
	});
	await assert.rejects(getObject(repo('sha1'), '1'.repeat(40), { fetch }), {
		code: 'remote',
	});
	const html: Fetch = async () => new Response('<html>', { headers: { 'content-type': 'text/html' } });
	await assert.rejects(listRefs(repo('sha1'), { fetch: html }), {
		code: 'not-smart-http',
	});
});

test('parseAdvertisement reads a saved v0 advertisement', async () => {
	await init();
	const response = await backend({ v2: false })(
		`${repo('sha1')}/info/refs?service=git-upload-pack`,
		{
			method: 'GET',
			headers: {},
		},
	);
	const list = parseAdvertisement(new Uint8Array(await response.arrayBuffer()));
	assert.equal(list.refs.get('refs/heads/main')?.oid, rev('sha1', 'main'));
});

test('the Wasm Remote refuses work before discovery', async () => {
	await init();
	const { Remote } = await import('./wasm/git_remote_refs_wasm.js');
	const remote = new Remote(repo('sha1'));
	try {
		assert.throws(() => remote.refs(), { code: 'protocol' });
		assert.throws(() => remote.listRequest([]), { code: 'protocol' });
		assert.throws(() => remote.fetchRequest(['1'.repeat(40)]), {
			code: 'protocol',
		});
		assert.throws(() => remote.fetchRequest([]), { code: 'invalid-object-id' });
		assert.throws(() => remote.acceptFetch(200, null, new Uint8Array(), []), {
			code: 'invalid-object-id',
		});
	} finally {
		remote.free();
	}
});

test('peel counts distinct objects and retained bytes across packs', () => {
	function pack(oid: string, size: number) {
		return new Map<string, GitObject>([[oid, { kind: 'blob', oid, data: new Uint8Array(size) }]]);
	}
	const cache = peelCache(2, 5);
	const first = pack('a', 3);
	cache.add(first);
	cache.add(pack('b', 2));
	cache.add(pack('a', 3));
	assert.equal(cache.get('a'), first.get('a'));
	assert.equal(cache.get('b')?.oid, 'b');
	assert.throws(() => cache.add(pack('c', 0)), { code: 'limit-exceeded' });
	const bytes = peelCache(3, 5);
	bytes.add(first);
	bytes.add(pack('b', 2));
	assert.throws(() => bytes.add(pack('c', 1)), { code: 'limit-exceeded' });
	assert.equal(bytes.get('c'), undefined);
});

test('peel reuses verified objects only within one chain', async () => {
	const ids = ['nested', 'annotated', 'main'].map(name => rev('sha1', name));
	const [outer, inner, target] = ids;
	assert(outer && inner && target);
	for (let attempt = 0; attempt < 2; attempt++) {
		const wants: string[] = [];
		const split: Fetch = (url, init) => {
			if (init.method === 'GET') return fetch(url, init);
			const want = Buffer.from(bytes(init.body)).toString().match(/want ([a-f0-9]+)/)?.[1];
			assert(want);
			wants.push(want);
			assert(wants.length <= 2);
			const pack = execFileSync('git', ['-C', `${root}/sha1.git`, 'pack-objects', '--stdout'], {
				input: `${want}\n${want === outer ? target : outer}\n`,
				env: environment,
			});
			const packet = Buffer.from(`${(pack.length + 5).toString(16).padStart(4, '0')}\x01`);
			return new Response(
				new Uint8Array(Buffer.concat([Buffer.from('000dpackfile\n'), packet, pack, Buffer.from('0000')])),
				{
					headers: { 'content-type': 'application/x-git-upload-pack-result' },
				},
			);
		};
		const result = await peel(repo('sha1'), outer, { fetch: split });
		assert.deepEqual(result.chain.map(object => object.oid), ids);
		assert.equal(result.target.oid, target);
		assert.deepEqual(wants, [outer, inner]);
	}
});

test('custom host owns each completion through timeouts, retries and rediscovery', async () => {
	await init();
	const { Remote } = await import('./wasm/git_remote_refs_wasm.js');
	const remote = new Remote(repo('sha1'));
	type Reply = [number, string | null, Uint8Array];
	const failure: Reply = [0, null, new Uint8Array()];
	let pending = Promise.withResolvers<Reply>();
	const host = bindRemote(remote, () => pending.promise, failure);
	const timeout = new Error('timed out');
	const listing = (digit: string): Reply => [
		200,
		'application/x-git-upload-pack-result',
		Buffer.from('003d' + digit.repeat(40) + ' refs/heads/main\n0000'),
	];
	try {
		const discovery = host.discover();
		await assert.rejects(host.discover(), /in flight/);
		pending.resolve([
			200,
			'application/x-git-upload-pack-advertisement',
			Buffer.from('000eversion 2\n000cls-refs\n0012fetch=shallow\n0000'),
		]);
		await discovery;

		pending = Promise.withResolvers<Reply>();
		const first = pending;
		const failed = host.list(['refs/heads/']);
		first.reject(timeout);
		await assert.rejects(failed, error => error === timeout);

		pending = Promise.withResolvers<Reply>();
		const retry = host.list(['refs/heads/']);
		first.resolve(listing('a')); // Late callback from the timed-out attempt.
		await assert.rejects(host.discover(), /in flight/);
		pending.resolve(listing('b'));
		assert.equal((await retry).refs.get('refs/heads/main')?.oid, 'b'.repeat(40));

		pending = Promise.withResolvers<Reply>();
		const fetch = host.fetch(['b'.repeat(40)]);
		await assert.rejects(host.discover(), /in flight/);
		pending.reject(timeout);
		await assert.rejects(fetch, error => error === timeout);

		pending = Promise.withResolvers<Reply>();
		const rediscovery = host.discover();
		pending.reject(timeout);
		await assert.rejects(rediscovery, error => error === timeout);
		assert.throws(() => remote.refs(), { code: 'protocol' });
	} finally {
		remote.free();
	}
});

test('Wasm Remote invalidates pending and stale listings and recovers on v2 and v0', async () => {
	await init();
	const { Remote } = await import('./wasm/git_remote_refs_wasm.js');
	const remote = new Remote(repo('sha1'));
	const unavailable = () => {
		assert.throws(() => remote.refs(), { code: 'protocol' });
		assert.throws(() => remote.resolve('main'), { code: 'protocol' });
	};
	async function discover(source: Fetch) {
		const request = remote.discoveryRequest();
		const response = await source(request.url, { headers: request.headers });
		remote.acceptDiscovery(200, response.headers.get('content-type'), new Uint8Array(await response.arrayBuffer()));
	}
	async function listing(prefix: string) {
		const request = remote.listRequest([prefix]);
		assert(request);
		unavailable();
		const response = await fetch(request.url, {
			method: 'POST',
			headers: request.headers,
			body: new Uint8Array(request.body ?? []),
		});
		remote.acceptList(200, response.headers.get('content-type'), new Uint8Array(await response.arrayBuffer()));
	}
	try {
		const orders: [string, string][] = [['refs/tags/', 'refs/heads/'], ['refs/heads/', 'refs/tags/']];
		for (const [first, next] of orders) {
			await discover(fetch);
			remote.listRequest([first]);
			assert.throws(() => remote.listRequest([next]), { code: 'protocol' });
			remote.acceptList(200, 'application/x-git-upload-pack-result', Buffer.from('0000'));
			assert.deepEqual(remote.refs().prefixes, [first]);
			remote.listRequest([first]);
			await discover(fetch);
			assert.throws(() => remote.listRequest([next]), { code: 'protocol' });
			assert.throws(() => remote.acceptList(200, 'application/x-git-upload-pack-result', Buffer.from('0000')), {
				code: 'protocol',
			});
			unavailable();
			await listing(next);
			assert.deepEqual(remote.refs().prefixes, [next]);
		}
		for (const status of [503, 200]) {
			for (const pending of [false, true]) {
				await discover(fetch);
				await listing('refs/tags/');
				if (pending) remote.listRequest(['refs/heads/']);
				assert.throws(() =>
					remote.acceptDiscovery(status, 'application/x-git-upload-pack-advertisement', Uint8Array.of(0))
				);
				unavailable();
				assert.throws(() => remote.fetchRequest(['1'.repeat(40)]), { code: 'protocol' });
				assert.throws(() => remote.listRequest([]), { code: 'protocol' });
				if (pending) {
					assert.throws(() => remote.acceptList(200, 'application/x-git-upload-pack-result', Buffer.from('0000')));
				}
				await discover(backend({ v2: false }));
				assert.equal(remote.listRequest([]), undefined);
				assert(remote.refs().refs.has('refs/heads/main'));
				await discover(fetch);
				await listing('refs/heads/');
				assert(remote.refs().refs.has('refs/heads/main'));
			}
		}
		await discover(fetch);
		await listing('refs/tags/');
		assert(remote.refs().refs.has('refs/tags/v2'));
		remote.listRequest(['refs/heads/']);
		unavailable();
		assert.throws(() => remote.acceptList(200, 'application/x-git-upload-pack-result', Uint8Array.of(0)));
		unavailable();
		await listing('refs/heads/');
		assert(remote.refs().refs.has('refs/heads/main'));
		await discover(fetch);
		unavailable();
		remote.listRequest(['refs/tags/']);
		await discover(fetch);
		assert.throws(() => remote.acceptList(200, 'application/x-git-upload-pack-result', Buffer.from('0000')));
		await discover(backend({ v2: false }));
		unavailable();
		assert.equal(remote.listRequest(['refs/heads/']), undefined);
		assert(remote.refs().refs.has('refs/heads/main'));
	} finally {
		remote.free();
	}
});

async function serveCLI(
	t: import('node:test').TestContext,
	server: ReturnType<typeof createServer>,
	format = 'sha1',
	nodeArgs: string[] = [],
) {
	t.after(() => new Promise<void>((done, reject) => {
		server.close(error => error ? reject(error) : done());
		server.closeAllConnections();
	}));
	await new Promise<void>(done => server.listen(0, '127.0.0.1', done));
	const address = server.address();
	assert.ok(address && typeof address !== 'string');
	const url = `http://127.0.0.1:${address.port}/${format}.git`;
	const cli = fileURLToPath(new URL('../dist/cli.js', import.meta.url));
	return async function run(command: string, ...args: string[]) {
		const { stdout } = await promisify(execFile)(process.execPath, [...nodeArgs, cli, command, url, ...args], {
			timeout: 15_000,
		});
		return stdout.trim();
	};
}

function gitServer(commands: string[], source = fetch) {
	return createServer(async (req, res) => {
		const chunks = [];
		for await (const chunk of req) chunks.push(chunk);
		const body = Buffer.concat(chunks);
		const command = req.method === 'GET' ? 'discovery' : body.toString().match(/command=([^\n]+)/)?.[1];
		assert(command);
		commands.push(command);
		const headers = new Headers();
		for (const [key, value] of Object.entries(req.headers)) {
			if (typeof value === 'string') headers.set(key, value);
		}
		const response = await source(`http://fixtures${req.url}`, {
			method: req.method ?? 'GET',
			headers,
			body: new Uint8Array(body),
		});
		res.writeHead(response.status, Object.fromEntries(response.headers));
		res.end(new Uint8Array(await response.arrayBuffer()));
	});
}

async function rejectsCLI(pending: Promise<string>, code: string, exitCode = 1, status?: number) {
	await assert.rejects(pending, error => {
		assert(error instanceof Error && 'code' in error && 'stdout' in error && typeof error.stdout === 'string');
		assert.equal(error.code, exitCode, error.message);
		const output = JSON.parse(error.stdout).error;
		assert.equal(output.code, code);
		assert.equal(output.details?.status, status);
		return true;
	});
}

test('CLI resolves and filters refs and follows nested tags', async t => {
	const commands: string[] = [];
	const invoke = await serveCLI(t, gitServer(commands));
	async function run(command: string, ...args: string[]) {
		commands.length = 0;
		const result = await invoke(command, ...args);
		const expected = ['discovery', 'ls-refs'];
		if (command === 'peel') expected.push('fetch');
		assert.deepEqual(commands, expected);
		return result;
	}
	const main = rev('sha1', 'main');
	assert.equal(JSON.parse(await run('get', 'annotated', '-p', '--json')).id, main);
	for (const command of ['list', 'ls']) {
		const rows = JSON.parse(await run(command, 'annotated', '--tags', '--peeled', '--json'));
		assert.deepEqual(rows, [{ name: 'refs/tags/annotated', oid: rev('sha1', 'annotated'), peeled: main, id: main }]);
	}

	assert.equal(await run('get'), main);
	assert.equal(await run('get', 'v2', '-b'), rev('sha1', 'refs/heads/v2'));
	assert.equal(await run('get', 'v2', '-t'), main);
	assert.equal(await run('get', 'annotated', '--peeled'), main);
	assert.deepEqual(
		JSON.parse(await run('get', 'refs/tags/annotated', '--json')),
		{
			name: 'refs/tags/annotated',
			oid: rev('sha1', 'annotated'),
			peeled: main,
			id: rev('sha1', 'annotated'),
		},
	);
	assert.equal(await run('ls', 'v', '--tags', '--names'), 'v2');
	assert.deepEqual(JSON.parse(await run('list', 'missing', '--json')), []);
	assert.equal(await run('peel', 'nested'), main);
	await assert.rejects(run('get', 'missing'), {
		code: 2,
		stdout: '',
		stderr: /No matching ref/,
	});
	await assert.rejects(run('get', '-b', '-t', 'v2'), {
		code: 2,
		stdout: '',
		stderr: /Choose either/,
	});
});

test('CLI peel discovers once and skips listing only for matching full object IDs', async t => {
	for (const format of ['sha1', 'sha256']) {
		const commands: string[] = [];
		const run = await serveCLI(t, gitServer(commands), format);
		const chain = ['nested', 'annotated', 'main'].map(name => ({
			oid: rev(format, name),
			kind: name === 'main' ? 'commit' : 'tag',
		}));
		assert.deepEqual(JSON.parse(await run('peel', 'nested', '--json')), chain);
		assert.deepEqual(commands.splice(0), ['discovery', 'ls-refs', 'fetch']);
		assert.equal(await run('peel', rev(format, 'nested').toUpperCase()), rev(format, 'main'));
		assert.deepEqual(commands.splice(0), ['discovery', 'fetch']);
		await rejectsCLI(run('peel', 'a'.repeat(format === 'sha1' ? 64 : 40), '--json'), 'NOT_FOUND', 2);
		assert.deepEqual(commands, ['discovery', 'ls-refs']);
	}
});

test('CLI peel pins the selected object when a branch moves', async t => {
	const original = rev('sha1', 'main~1');
	const branch = 'refs/heads/peel-moving';
	const update = (...args: string[]) =>
		execFileSync('git', ['-C', `${root}/sha1.git`, 'update-ref', ...args], { env: environment });
	update(branch, original);
	t.after(() => {
		update('-d', branch);
	});
	const run = await serveCLI(
		t,
		gitServer([], async (url, init) => {
			const reply = await fetch(url, init);
			if (Buffer.from(bytes(init.body)).includes('command=ls-refs')) update(branch, rev('sha1', 'main'));
			return reply;
		}),
	);
	assert.equal(await run('peel', branch), original);
	assert.equal(rev('sha1', branch), rev('sha1', 'main'));
});

test('CLI rejects conflicting selectors before discovery and reports missing names separately', async t => {
	const commands: string[] = [];
	const run = await serveCLI(t, gitServer(commands));
	await assert.rejects(run('list', '--names', '--peeled'), { code: 2, stderr: /Choose either --names or --peeled/ });
	await rejectsCLI(run('ls', '-n', '-p', '--json'), 'INVALID_ARGUMENT', 2);
	await rejectsCLI(run('get', '-b', '-t', 'main', '--json'), 'INVALID_ARGUMENT', 2);
	await rejectsCLI(run('get', '--branch', '--json'), 'INVALID_ARGUMENT', 2);
	assert.deepEqual(commands, []);
	await rejectsCLI(run('get', 'missing', '--json'), 'NOT_FOUND', 2);
});

test('CLI preserves HTTP status and separates unsupported operations from transport errors', async t => {
	for (const status of [401, 403]) {
		const run = await serveCLI(t, createServer((_req, res) => res.writeHead(status).end()));
		await rejectsCLI(run('get', '--json'), 'auth-required', 1, status);
	}
	const disconnected = await serveCLI(t, createServer(req => req.socket.destroy()));
	await rejectsCLI(disconnected('list', '--json'), 'TRANSPORT_ERROR');
	const legacy = await serveCLI(t, gitServer([], backend({ v2: false })));
	assert.equal(await legacy('get'), rev('sha1', 'main'));
	assert.equal(await legacy('list', 'annotated', '--names', '--tags'), 'annotated');
	await rejectsCLI(legacy('peel', 'annotated', '--json'), 'unsupported-feature');
});

test('CLI cancels a stalled HTTP body and closes the response', { timeout: 15_000 }, async t => {
	const closed = Promise.withResolvers<void>();
	const stalled = await serveCLI(
		t,
		createServer((_req, res) => {
			res.once('close', () => {
				if (!res.writableEnded) closed.resolve();
			});
			res.write('000e');
		}),
	);
	await rejectsCLI(stalled('get', '--timeout', '2000', '--json'), 'TIMEOUT');
	await closed.promise;
});

test('CLI shares one HTTP budget across discovery, listing and fetch', async t => {
	const commands: string[] = [];
	const clock = new URL('../tests/http-clock.ts', import.meta.url);
	const run = await serveCLI(t, gitServer(commands), 'sha1', ['--import', clock.href]);
	await assert.rejects(run('ls', '--timeout', '500'), { code: 1, stderr: /timed out/ });
	assert.deepEqual(commands.splice(0), ['discovery']);
	await rejectsCLI(run('peel', 'nested', '--timeout', '1100', '--json'), 'TIMEOUT');
	assert.deepEqual(commands.splice(0), ['discovery', 'ls-refs']);
	assert.equal(await run('peel', 'nested', '--timeout', '1201'), rev('sha1', 'main'));
	assert.deepEqual(commands, ['discovery', 'ls-refs', 'fetch']);
});

test('CLI filters refs and unborn symrefs when a Git v2 server ignores ref-prefix', async (t) => {
	const oid = 'a'.repeat(40);
	const packet = (line: string) => (Buffer.byteLength(line) + 4).toString(16).padStart(4, '0') + line;
	const server = createServer((req, res) => {
		req.resume();
		if (req.method === 'GET') {
			res.setHeader(
				'content-type',
				'application/x-git-upload-pack-advertisement',
			);
			res.end(`${packet('version 2\n') + packet('ls-refs=unborn\n')}0000`);
			return;
		}
		res.setHeader('content-type', 'application/x-git-upload-pack-result');
		res.end(
			packet(`${oid} refs/tags/v1\n`)
				+ packet(`${oid} refs/heads/main\n`)
				+ packet('unborn HEAD symref-target:refs/heads/next\n')
				+ '0000',
		);
	});
	const run = await serveCLI(t, server);
	const address = server.address();
	assert(address && typeof address !== 'string');
	const url = `http://127.0.0.1:${address.port}/sha1.git`;
	const tags = await listRefs(url, { prefixes: ['refs/tags/v'] });
	assert.deepEqual([...tags.refs.keys()], ['refs/tags/v1']);
	assert.equal(tags.unborn.size, 0);
	assert.equal(await getRef(url, 'refs/tags/v10'), undefined);
	const list = (...args: string[]) => run('list', ...args);
	assert.equal(await list('v', '--tags', '--names'), 'v1');
	assert.equal(await list('--branches'), `${oid}\trefs/heads/main`);
	assert.deepEqual(JSON.parse(await list('v', '--tags', '--json')), [
		{ name: 'refs/tags/v1', oid, id: oid },
	]);
	assert.deepEqual(
		JSON.parse(await list('--tags', '--branches', '--names', '--json')),
		['refs/heads/main', 'refs/tags/v1'],
	);
	assert.equal(await list('--names'), 'refs/heads/main\nrefs/tags/v1\nHEAD');
});

test('CLI advertises only the completion flag and keeps the legacy command working', () => {
	const cli = fileURLToPath(new URL('../dist/cli.js', import.meta.url));
	const run = (...args: string[]) =>
		execFileSync(process.execPath, [cli, ...args], {
			encoding: 'utf8',
			env: { ...process.env, SHELL: '/bin/zsh', NO_COLOR: '1' },
		});
	const help = run('--help');
	assert.match(help, /--completions/);
	assert.doesNotMatch(help, /^\s*completions\s/m);
	const zsh = run('--completions', 'zsh');
	assert.match(zsh, /^#compdef git-remote-refs/m);
	assert.doesNotMatch(zsh, /git-remote-refs completions zsh/);
	assert.equal(run('completions', 'zsh'), zsh);
	assert.equal(run('--completions'), zsh);
});

test('shared tag chains', async () => {
	for (const line of readFileSync(root + '/chains', 'utf8').trim().split('\n')) {
		const [name, ...revisions] = line.split(' ');
		assert(name);
		const ids = revisions.map(r => rev(name, r));
		const [result] = await peelMany(repo(name), [ids[0]!], { fetch });
		assert.deepEqual(result?.chain.map(obj => obj.oid), ids, line);
	}
});

test('session shares discovery, rejects overlap and expires after callback', async () => {
	let discoveries = 0;
	const saved = await withSession(repo('sha256'), async s => {
		assert.equal(s.objectFormat(), 'sha256');
		assert.equal(s.advertisement(), undefined);
		assert(s.candidates('main').includes('refs/heads/main'));
		const listing = s.listRefs();
		await assert.rejects(s.getRef('HEAD'), /in flight/);
		const head = (await listing).refs.get('HEAD')!;
		assert.deepEqual(await s.getRef('HEAD'), head);
		const objects = await s.getObjects([head.oid, head.oid.toUpperCase()]);
		assert.equal(objects.length, 2);
		assert.equal(objects[0], objects[1]);
		const [outer, inner] = await s.peelMany([rev('sha256', 'nested'), rev('sha256', 'annotated')]);
		assert.equal(outer?.chain[1], inner?.chain[0]);
		assert.equal(outer?.target, inner?.target);
		return s;
	}, {
		fetch(url, init) {
			if (init.method === 'GET') discoveries++;
			return fetch(url, init);
		},
	});
	assert.equal(discoveries, 1);
	await assert.rejects(saved.listRefs(), /ended/);
	assert.throws(() => saved.objectFormat(), /ended/);
	await withSession(repo('sha1'), s => {
		assert.equal(s.advertisement()?.refs.get('HEAD')?.oid, rev('sha1', 'main'));
	}, { fetch: backend({ v2: false }) });
});

test('batch recovery splits verified omissions only and stops after eight splits', async () => {
	const main = rev('sha1', 'main');
	const tree = rev('sha1', 'tree');
	const response = await getObjects(repo('sha1'), [main, tree, main], { fetch });
	assert.deepEqual(response.map(o => o.oid), [main, tree, main]);
	assert.equal(response[0], response[2]);
	await assert.rejects(getObjects(repo('sha1'), [], { fetch }), { code: 'invalid-object-id' });
	let posts = 0;
	const transport = Object.assign(new Error('transport'), { code: 'missing-object' });
	await assert.rejects(
		getObjects(repo('sha1'), [main, tree], {
			fetch(url, init) {
				if (init.method !== 'POST') return fetch(url, init);
				posts++;
				throw transport;
			},
		}),
		transport,
	);
	assert.equal(posts, 1);
	posts = 0;
	const ids = Array.from({ length: 512 }, (_, i) => i.toString(16).padStart(40, '0'));
	await assert.rejects(
		getObjects(repo('sha1'), ids, {
			fetch(url, init) {
				if (init.method !== 'POST') return fetch(url, init);
				posts++;
				// Ask Git for a valid pack containing only an unrelated commit.
				return fetch(url, {
					...init,
					body: new TextEncoder().encode(
						new TextDecoder().decode(bytes(init.body)).replace(/0032want [0-9a-f]{40}\n/g, '0032want ' + main + '\n'),
					),
				});
			},
		}),
		{ code: 'limit-exceeded', message: 'limit exceeded: batch split limit' },
	);
	assert.equal(posts, 9);
});

test('Wasm ordered wants reference the decoded map, including duplicate blobs', async () => {
	await init();
	const { Remote } = await import('./wasm/git_remote_refs_wasm.js');
	const remote = new Remote(repo('sha1'));
	const oid = rev('sha1', 'main:file');
	const wants = [oid, oid.toUpperCase()];
	try {
		const request = remote.discoveryRequest();
		const discovery = await fetch(request.url, { method: request.method, headers: request.headers });
		remote.acceptDiscovery(
			discovery.status,
			discovery.headers.get('content-type'),
			new Uint8Array(await discovery.arrayBuffer()),
		);
		const post = remote.fetchRequest(wants);
		const reply = await fetch(post.url, {
			method: post.method,
			headers: post.headers,
			body: new Uint8Array(post.body!),
		});
		const pack = remote.acceptFetch(
			reply.status,
			reply.headers.get('content-type'),
			new Uint8Array(await reply.arrayBuffer()),
			wants,
		);
		assert.equal(pack.wanted[0].kind, 'blob');
		assert.equal(pack.wanted[0], pack.objects.get(oid));
		assert.equal(pack.wanted[1], pack.wanted[0]);
	} finally {
		remote.free();
	}
});

test('fetch stops reading on invalid pack headers and aborts', { timeout: 5000 }, async () => {
	for (const abort of [false, true]) {
		const controller = new AbortController();
		let cancelled = false;
		let posts = 0;
		const operation = getObjects(repo('sha1'), [rev('sha1', 'main')], {
			signal: controller.signal,
			fetch(url, init) {
				if (init.method !== 'POST') return fetch(url, init);
				posts++;
				return new Response(
					new ReadableStream<Uint8Array>({
						start(stream) {
							stream.enqueue(
								abort
									? new Uint8Array()
									: Buffer.from('000dpackfile\n0011\x01PACK\x00\x00\x00\x02\x00\x01\x86\xa1', 'latin1'),
							);
						},
						pull() {
							if (abort) controller.abort();
						},
						cancel() {
							cancelled = true;
						},
					}),
					{ headers: { 'content-type': 'application/x-git-upload-pack-result' } },
				);
			},
		});
		await assert.rejects(
			operation,
			abort ? { name: 'AbortError' } : { code: 'limit-exceeded', message: 'limit exceeded: object count' },
		);
		assert.equal(cancelled, true);
		assert.equal(posts, 1);
	}
});

test('streamed listings reject bad framing and allow a fresh request', async () => {
	const id = 'a'.repeat(40);
	const line = '003d' + id + ' refs/heads/main\n';
	const replies = [line + '000', line + '0000x', line + line + '0000', line + '0000'];
	let post = 0;
	await withSession(repo('sha1'), async s => {
		for (let i = 0; i < 3; i++) await assert.rejects(s.listRefs(), { code: 'protocol' });
		assert.equal((await s.listRefs()).refs.get('refs/heads/main')?.oid, id);
	}, {
		fetch(_url, init) {
			const discovery = init.method === 'GET';
			const data = Buffer.from(discovery ? '000eversion 2\n000cls-refs\n0000' : replies[post++]!);
			return new Response(
				new ReadableStream<Uint8Array>({
					start(controller) {
						for (const byte of data) controller.enqueue(Uint8Array.of(byte));
						controller.close();
					},
				}),
				{
					headers: {
						'content-type': discovery
							? 'application/x-git-upload-pack-advertisement'
							: 'application/x-git-upload-pack-result',
					},
				},
			);
		},
	});
	assert.equal(post, 4);
});

test('streamed Wasm ref state remains private until completion', async () => {
	await init();
	const { Remote } = await import('./wasm/git_remote_refs_wasm.js');
	const remote = new Remote(repo('sha1'));
	const type = 'application/x-git-upload-pack-advertisement';
	const result = 'application/x-git-upload-pack-result';
	const caps = Buffer.from('000eversion 2\n000cls-refs\n0000');
	try {
		remote.pushDiscovery(caps);
		assert.throws(() => remote.objectFormat());
		remote.acceptDiscovery(200, type, new Uint8Array());
		remote.listRequest([]);
		remote.pushList(Buffer.from('00'));
		assert.throws(() => remote.refs());
		remote.pushDiscovery(caps);
		assert.throws(() => remote.pushList(Buffer.from('00')), { code: 'protocol' });
		remote.acceptDiscovery(200, type, new Uint8Array());
		assert.throws(() => remote.acceptList(200, result, new Uint8Array()), { code: 'protocol' });
		remote.listRequest([]);
		remote.pushList(Buffer.from('00'));
		assert.throws(() => remote.acceptList(0, null, new Uint8Array()), { code: 'http' });
		remote.listRequest([]);
		remote.pushList(Buffer.from('00'));
		remote.acceptList(200, result, Buffer.from('00'));
		assert.equal(remote.refs().refs.size, 0);
	} finally {
		remote.free();
	}
});

test('cancelled listing cannot deliver chunks or complete during a retry', async () => {
	let old: ReadableStreamDefaultController<Uint8Array> | undefined;
	const record = (digit: string) => Buffer.from('003d' + digit.repeat(40) + ' refs/heads/main\n');
	const headers = { 'content-type': 'application/x-git-upload-pack-result' };
	await withSession(repo('sha1'), async session => {
		await assert.rejects(session.listRefs(), { code: 'limit-exceeded' });
		const refs = await session.listRefs();
		assert.equal(refs.refs.get('refs/heads/main')?.oid, 'b'.repeat(40));
	}, {
		maxResponseBytes: 96,
		fetch(_url, init) {
			if (init.method === 'GET') {
				return new Response('000eversion 2\n000cls-refs\n0000', {
					headers: { 'content-type': 'application/x-git-upload-pack-advertisement' },
				});
			}
			if (old) {
				const cancelled = old;
				assert.throws(() => cancelled.enqueue(record('a')), TypeError);
				assert.throws(() => cancelled.close(), TypeError);
				return new Response(Buffer.concat([record('b'), Buffer.from('0000')]), { headers });
			}
			return new Response(
				new ReadableStream<Uint8Array>({
					start(controller) {
						old = controller;
						controller.enqueue(record('a'));
						controller.enqueue(new Uint8Array(96));
					},
				}),
				{ headers },
			);
		},
	});
});
