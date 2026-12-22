import { bindRemote } from './host.ts';
import type {
	FetchDecoder,
	Fetched,
	GitObject,
	GitRequest,
	InitOutput,
	ObjectFormat,
	Ref,
	RefList,
	Resolution,
} from './wasm/git_remote_refs_wasm.js';
import initWasm, { candidates, parseAdvertisement, Remote } from './wasm/git_remote_refs_wasm.js';

export type {
	Fetched,
	GitObject,
	GitRequest,
	Method,
	ObjectFormat,
	ObjectKind,
	Ref,
	RefList,
	Resolution,
	Signature,
	TreeEntry,
} from './wasm/git_remote_refs_wasm.js';
export { parseAdvertisement };

export interface RemoteOptions {
	fetch?: (url: string, init: RequestInit) => Response | Promise<Response>;
	signal?: AbortSignal;
	/** Maximum body size in bytes for each successful HTTP response. Zero or omitted selects 264 MiB. */
	maxResponseBytes?: number;
}

export interface ListRefsOptions extends RemoteOptions {
	prefixes?: string[];
}

export interface ResolvedObject {
	resolution: Resolution;
	object: GitObject | undefined;
}

export interface Peeled {
	chain: GitObject[];
	target: GitObject;
}

/** Operations share discovery. Await each operation before starting another. */
export interface Session {
	objectFormat(): ObjectFormat;
	advertisement(): RefList | undefined;
	candidates(name: string): string[];
	listRefs(prefixes?: string[]): Promise<RefList>;
	getRef(name: string): Promise<Ref | undefined>;
	resolve(name: string): Promise<Resolution>;
	resolveObject(name: string): Promise<ResolvedObject>;
	getObject(oid: string): Promise<GitObject>;
	getObjects(oids: readonly string[]): Promise<GitObject[]>;
	peel(oid: string): Promise<Peeled>;
	peelMany(oids: readonly string[]): Promise<Peeled[]>;
}

export type InitArgument = Parameters<typeof initWasm>[0];

type Reply = [status: number, contentType: string | null, body: Uint8Array];
type Exchanges = ReturnType<typeof bindRemote<GitRequest, Reply, RefList, Fetched>>;

const MAX_TAG_CHAIN = 16;
const MAX_BATCH_OBJECTS = 100_000;
const MAX_BATCH_SPLITS = 8;
const DEFAULT_MAX_RESPONSE_BYTES = 264 * 1024 * 1024;

// Count variable-length fields across packs. The object cap bounds fixed metadata.
function payloadBytes(object: GitObject): number {
	function text(value = '', raw?: Uint8Array) {
		return 2 * value.length + (raw?.byteLength ?? 0);
	}
	function signature(
		value: import('./wasm/git_remote_refs_wasm.js').Signature,
	) {
		return (
			text(value.name, value.nameBytes) + text(value.email, value.emailBytes)
		);
	}
	switch (object.kind) {
		case 'blob':
			return object.data.byteLength;
		case 'tree':
			return object.entries.reduce(
				(size, entry) => size + text(entry.name, entry.nameBytes) + text(entry.oid),
				0,
			);
		case 'commit':
			return (
				text(object.message, object.messageBytes)
				+ text(object.encoding)
				+ signature(object.author)
				+ signature(object.committer)
				+ object.parents.length * text(object.oid)
			);
		case 'tag':
			return (
				text(object.message, object.messageBytes)
				+ text(object.name, object.nameBytes)
				+ (object.tagger ? signature(object.tagger) : 0)
			);
	}
}

export function peelCache(maxObjects = MAX_BATCH_OBJECTS, maxBytes = 256 * 1024 * 1024) {
	const objects = new Map<string, GitObject>();
	let retained = 0;
	return {
		get: (oid: string) => objects.get(oid),
		remaining: () => maxObjects - objects.size,
		add(pack: ReadonlyMap<string, GitObject>) {
			for (const [id, entry] of pack) {
				if (objects.has(id)) continue;
				const size = payloadBytes(entry);
				if (objects.size >= maxObjects || size > maxBytes - retained) {
					limit('retained batch objects');
				}
				objects.set(id, entry);
				retained += size;
			}
		},
	};
}

function limit(detail: string): never {
	throw Object.assign(new Error(`limit exceeded: ${detail}`), { code: 'limit-exceeded' });
}

// A single operation owns the cache and split budget across all peel rounds.
function batch(exchange: Exchanges) {
	const cache = peelCache();
	let splits = 0;
	async function load(ids: string[]): Promise<void> {
		const pack = await exchange.fetchBatch(ids);
		if (pack) {
			cache.add(pack.objects);
			return;
		}
		// A verified tree:0 reply may omit an explicitly wanted tree.
		if (splits >= MAX_BATCH_SPLITS) limit('batch split limit');
		splits++;
		const middle = Math.floor(ids.length / 2);
		await load(ids.slice(0, middle));
		await load(ids.slice(middle));
	}
	return {
		async fetch(oids: readonly string[]) {
			const missing = new Set<string>();
			for (const oid of oids) {
				if (!cache.get(oid)) missing.add(oid);
				if (missing.size > cache.remaining()) limit('batch object count');
			}
			if (missing.size) await load([...missing]);
		},
		get: cache.get,
	};
}

function normalize(oids: readonly string[]) {
	if (!oids.length) {
		throw Object.assign(new Error('expected a full hexadecimal object ID'), { code: 'invalid-object-id' });
	}
	return oids.map(oid => oid.toLowerCase());
}

async function fetchObjects(exchange: Exchanges, input: readonly string[]) {
	const ids = normalize(input);
	const objects = batch(exchange);
	await objects.fetch(ids);
	return ids.map(id => objects.get(id)!);
}

async function followTags(exchange: Exchanges, input: readonly string[]): Promise<Peeled[]> {
	const ids = normalize(input);
	const objects = batch(exchange);
	const chains = ids.map((): GitObject[] => []);
	let pending = ids;
	while (pending.length) {
		await objects.fetch(pending);
		pending = [];
		for (const [index, chain] of chains.entries()) {
			const last = chain.at(-1);
			if (last && last.kind !== 'tag') continue;
			let id = last?.target ?? ids[index]!;
			for (;;) {
				const object = objects.get(id);
				if (!object) {
					pending.push(id);
					break;
				}
				chain.push(object);
				if (object.kind !== 'tag') break;
				if (chain.length >= MAX_TAG_CHAIN) limit(`tag chain longer than ${MAX_TAG_CHAIN} objects`);
				id = object.target;
			}
		}
	}
	return chains.map(chain => ({ chain, target: chain.at(-1)! }));
}

// wasm-bindgen caches the first instance. Reject stale bytes before it does.
export async function initialize(input: NonNullable<InitArgument>): Promise<InitOutput> {
	let source = await (typeof input === 'object' && 'module_or_path' in input ? input.module_or_path : input);
	if (typeof source === 'string' || source instanceof URL || source instanceof Request) {
		source = await fetch(source);
	}
	let module: WebAssembly.Module;
	if (source instanceof WebAssembly.Module) {
		module = source;
	} else if (source instanceof Response) {
		module =
			source.headers.get('Content-Type') === 'application/wasm' && typeof WebAssembly.compileStreaming === 'function'
				? await WebAssembly.compileStreaming(source)
				: await WebAssembly.compile(await source.arrayBuffer());
	} else {
		module = await WebAssembly.compile(source);
	}
	const functions = new Set(WebAssembly.Module.exports(module).filter(e => e.kind === 'function').map(e => e.name));
	for (const name of [
		'remote_pushDiscovery',
		'remote_pushList',
		'remote_beginFetch',
		'fetchdecoder_push',
		'fetchdecoder_finish',
	]) {
		if (!functions.has(name)) throw new Error('Incompatible git-remote-refs Wasm module, missing ' + name);
	}
	return initWasm({ module_or_path: module });
}

export function createClient(
	loadWasm: (input?: InitArgument) => Promise<InitOutput>,
) {
	let initialization: Promise<InitOutput> | undefined;

	function init(input?: InitArgument): Promise<InitOutput> {
		initialization ??= loadWasm(input).catch((error: unknown) => {
			initialization = undefined;
			throw error;
		});
		return initialization;
	}

	async function consumeResponse(
		response: Response,
		maxBytes: number,
		consume: (chunk: Uint8Array) => void,
		signal?: AbortSignal,
	): Promise<void> {
		const { body } = response;
		if (!body) return;
		if (!response.ok) {
			void body.cancel().catch(() => {});
			return;
		}
		const reader = body.getReader();
		const cancel = () => {
			void reader.cancel(signal?.reason).catch(() => {});
		};
		signal?.addEventListener('abort', cancel, { once: true });
		let length = 0;
		try {
			for (;;) {
				signal?.throwIfAborted();
				const { done, value } = await reader.read();
				signal?.throwIfAborted();
				if (done) break;
				if (
					!(value instanceof Uint8Array)
					&& !(
						ArrayBuffer.isView(value)
						&& Object.prototype.toString.call(value) === '[object Uint8Array]'
					)
				) {
					throw new TypeError(
						'HTTP response body must yield Uint8Array chunks',
					);
				}
				const nextLength = length + value.byteLength;
				if (nextLength > maxBytes) {
					throw Object.assign(
						new Error(
							`limit exceeded: HTTP response exceeds ${maxBytes} bytes`,
						),
						{
							code: 'limit-exceeded',
						},
					);
				}
				// Bound each wasm-bindgen transfer even for a single large Response chunk.
				for (let offset = 0; offset < value.length; offset += 65536) {
					consume(value.subarray(offset, offset + 65536));
				}
				length = nextLength;
			}
		} catch (error) {
			void reader.cancel().catch(() => {});
			throw error;
		} finally {
			signal?.removeEventListener('abort', cancel);
			reader.releaseLock();
		}
	}

	async function session<T>(
		repository: string | URL,
		options: RemoteOptions | undefined,
		work: (remote: Remote, exchange: Exchanges) => Promise<T>,
	): Promise<T> {
		const {
			fetch = globalThis.fetch,
			signal,
			maxResponseBytes: requested = 0,
		} = options ?? {};
		const maxResponseBytes = requested === 0 ? DEFAULT_MAX_RESPONSE_BYTES : requested;
		if (!Number.isSafeInteger(maxResponseBytes) || maxResponseBytes < 1) {
			throw new RangeError(
				'maxResponseBytes must be zero or a positive safe integer',
			);
		}
		await init();
		const remote = new Remote(String(repository));
		const send = (request: GitRequest) => fetch(request.url, {
			method: request.method,
			headers: request.headers,
			...(request.body && { body: new Uint8Array(request.body) }),
			...(signal && { signal }),
		});
		const streamRefs = async (request: GitRequest): Promise<Reply> => {
			const response = await send(request);
			const push = request.method === 'GET' ? remote.pushDiscovery.bind(remote) : remote.pushList.bind(remote);
			await consumeResponse(response, maxResponseBytes, push, signal);
			signal?.throwIfAborted();
			// bindRemote completes the pending operation with the HTTP metadata.
			return [response.status, response.headers.get('content-type'), new Uint8Array()];
		};
		const prepareFetch = async (request: GitRequest, wants: string[]) => {
			const response = await send(request);
			let stream: FetchDecoder;
			try {
				stream = remote.beginFetch(response.status, response.headers.get('content-type'), wants);
			} catch (error) {
				void response.body?.cancel().catch(() => {});
				throw error;
			}

			try {
				await consumeResponse(response, maxResponseBytes, chunk => stream.push(chunk), signal);
				signal?.throwIfAborted();
				return () => stream.finish();
			} catch (error) {
				stream.free();
				throw error;
			}
		};
		try {
			const exchange = bindRemote<GitRequest, Reply, RefList, Fetched>(
				remote,
				streamRefs,
				[0, null, new Uint8Array()],
				prepareFetch,
			);
			await exchange.discover();
			return await work(remote, exchange);
		} finally {
			remote.free();
		}
	}

	async function resolveName(remote: Remote, exchange: Exchanges, name: string): Promise<Resolution> {
		await exchange.list(candidates(name));
		return remote.resolve(name);
	}

	function withSession<T>(
		repository: string | URL,
		work: (session: Session) => T | Promise<T>,
		options?: RemoteOptions,
	): Promise<T> {
		return session(repository, options, async (remote, exchange) => {
			let closed = false;
			let active: Promise<unknown> | undefined;
			function check() {
				if (closed) throw new Error('session has ended');
				if (active) throw new Error('a session operation is still in flight');
			}
			async function run<R>(operation: () => Promise<R>): Promise<R> {
				check();
				try {
					const pending = Promise.resolve().then(operation);
					active = pending;
					return await pending;
				} finally {
					active = undefined;
				}
			}
			const api: Session = {
				objectFormat() {
					check();
					return remote.objectFormat();
				},
				advertisement() {
					check();
					return remote.advertisement();
				},
				candidates(name) {
					check();
					return candidates(name);
				},
				listRefs: (prefixes = []) => run(() => exchange.list(prefixes)),
				getRef: name => run(async () => (await exchange.list([name])).refs.get(name)),
				resolve: name => run(() => resolveName(remote, exchange, name)),
				resolveObject: name => run(async () => {
					const resolution = await resolveName(remote, exchange, name);
					const oid = resolution.kind === 'ref'
						? resolution.ref.oid
						: resolution.kind === 'object'
						? resolution.oid
						: undefined;
					const object = oid ? (await exchange.fetch([oid])).wanted[0] : undefined;
					return { resolution, object };
				}),
				getObjects: ids => run(() => fetchObjects(exchange, ids)),
				getObject: id => run(async () => (await exchange.fetch([id])).wanted[0]),
				peelMany: ids => run(() => followTags(exchange, ids)),
				peel: async id => (await api.peelMany([id]))[0]!,
			};
			try {
				return await work(api);
			} finally {
				closed = true;
				// A callback may exit while an operation still owns the Wasm remote.
				if (active) await active;
			}
		});
	}

	function lookup<T>(
		repository: string,
		name: string,
		options: RemoteOptions,
		use: (
			resolution: Resolution,
			follow: (oid: string) => Promise<Peeled>,
		) => T,
	) {
		return session(repository, options, async (remote, exchange) => {
			let resolution: Resolution;
			const oid = remote.objectId(name);
			if (oid) {
				resolution = { kind: 'object', oid, refs: [] };
			} else if (name === 'HEAD' || name.startsWith('refs/')) {
				const ref = (await exchange.list([name])).refs.get(name);
				resolution = ref
					? { kind: 'ref', name, ref, others: [] }
					: { kind: 'not-found' };
			} else {
				resolution = await resolveName(remote, exchange, name);
			}
			return use(resolution, async oid => (await followTags(exchange, [oid]))[0]!);
		});
	}

	return {
		init,
		withSession,
		listRefs: (repo: string | URL, options?: ListRefsOptions) =>
			withSession(repo, s => s.listRefs(options?.prefixes), options),
		getRef: (repo: string | URL, name: string, options?: RemoteOptions) =>
			withSession(repo, s => s.getRef(name), options),
		resolve: (repo: string | URL, name: string, options?: RemoteOptions) =>
			withSession(repo, s => s.resolve(name), options),
		resolveObject: (repo: string | URL, name: string, options?: RemoteOptions) =>
			withSession(repo, s => s.resolveObject(name), options),
		getObject: (repo: string | URL, oid: string, options?: RemoteOptions) =>
			withSession(repo, s => s.getObject(oid), options),
		getObjects: (repo: string | URL, ids: readonly string[], options?: RemoteOptions) =>
			withSession(repo, s => s.getObjects(ids), options),
		peel: (repo: string | URL, oid: string, options?: RemoteOptions) => withSession(repo, s => s.peel(oid), options),
		peelMany: (repo: string | URL, ids: readonly string[], options?: RemoteOptions) =>
			withSession(repo, s => s.peelMany(ids), options),
		lookup,
	};
}
