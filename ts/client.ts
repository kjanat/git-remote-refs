import type {
	default as initWasm,
	Fetched,
	GitObject,
	GitRequest,
	InitOutput,
	Ref,
	RefList,
	Resolution,
} from './wasm/git_remote_refs_wasm.js';
import { candidates, parseAdvertisement, Remote } from './wasm/git_remote_refs_wasm.js';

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

export type InitArgument = Parameters<typeof initWasm>[0];

type Reply = [status: number, contentType: string | null, body: Uint8Array];
type Exchange = (request: GitRequest) => Promise<Reply>;

const MAX_TAG_CHAIN = 16;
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

export function peelCache(maxObjects = 100_000, maxBytes = 256 * 1024 * 1024) {
	const objects = new Map<string, GitObject>();
	let retained = 0;
	return {
		get: (oid: string) => objects.get(oid),
		add(pack: ReadonlyMap<string, GitObject>) {
			for (const [id, entry] of pack) {
				if (objects.has(id)) continue;
				const size = payloadBytes(entry);
				if (objects.size >= maxObjects || size > maxBytes - retained) {
					throw Object.assign(new Error('limit exceeded: retained tag objects'), {
						code: 'limit-exceeded',
					});
				}
				objects.set(id, entry);
				retained += size;
			}
		},
	};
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

	async function readResponse(
		response: Response,
		maxBytes: number,
	): Promise<Uint8Array> {
		const { body } = response;
		if (!body) return new Uint8Array();
		if (!response.ok) {
			void body.cancel().catch(() => {});
			return new Uint8Array();
		}
		const reader = body.getReader();
		let bytes = new Uint8Array();
		let length = 0;
		try {
			for (;;) {
				const { done, value } = await reader.read();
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
				if (nextLength > bytes.byteLength) {
					const expanded = new Uint8Array(
						Math.min(maxBytes, Math.max(nextLength, bytes.byteLength * 2)),
					);
					expanded.set(bytes);
					bytes = expanded;
				}
				bytes.set(value, length);
				length = nextLength;
			}
		} catch (error) {
			void reader.cancel().catch(() => {});
			throw error;
		} finally {
			reader.releaseLock();
		}
		return bytes.subarray(0, length);
	}

	async function session<T>(
		repository: string | URL,
		options: RemoteOptions | undefined,
		work: (remote: Remote, exchange: Exchange) => Promise<T>,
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
		const exchange: Exchange = async (request) => {
			const response = await fetch(request.url, {
				method: request.method,
				headers: request.headers,
				...(request.body && { body: new Uint8Array(request.body) }),
				...(signal && { signal }),
			});
			return [
				response.status,
				response.headers.get('content-type'),
				await readResponse(response, maxResponseBytes),
			];
		};
		try {
			remote.acceptDiscovery(...(await exchange(remote.discoveryRequest())));
			return await work(remote, exchange);
		} finally {
			remote.free();
		}
	}

	async function list(
		remote: Remote,
		exchange: Exchange,
		prefixes: string[],
	): Promise<RefList> {
		const request = remote.listRequest(prefixes);
		if (request !== undefined) remote.acceptList(...(await exchange(request)));
		return remote.refs();
	}

	async function fetchObjects(
		remote: Remote,
		exchange: Exchange,
		oids: string[],
	): Promise<Fetched> {
		return remote.acceptFetch(
			...(await exchange(remote.fetchRequest(oids))),
			oids,
		);
	}

	function listRefs(
		repository: string | URL,
		options?: ListRefsOptions,
	): Promise<RefList> {
		return session(repository, options, (remote, exchange) => list(remote, exchange, options?.prefixes ?? []));
	}

	function getRef(
		repository: string | URL,
		name: string,
		options?: RemoteOptions,
	): Promise<Ref | undefined> {
		return session(
			repository,
			options,
			async (remote, exchange) => (await list(remote, exchange, [name])).refs.get(name),
		);
	}

	async function resolveName(
		remote: Remote,
		exchange: Exchange,
		name: string,
	): Promise<Resolution> {
		await list(remote, exchange, candidates(name));
		return remote.resolve(name);
	}

	function resolve(
		repository: string | URL,
		name: string,
		options?: RemoteOptions,
	): Promise<Resolution> {
		return session(repository, options, (remote, exchange) => resolveName(remote, exchange, name));
	}

	/** Resolve a name and fetch its exact object in a single discovery session. */
	function resolveObject(
		repository: string | URL,
		name: string,
		options?: RemoteOptions,
	): Promise<ResolvedObject> {
		return session(repository, options, async (remote, exchange) => {
			const resolution = await resolveName(remote, exchange, name);
			if (resolution.kind !== 'ref' && resolution.kind !== 'object') {
				return { resolution, object: undefined };
			}
			const oid = resolution.kind === 'ref' ? resolution.ref.oid : resolution.oid;
			const {
				wanted: [object],
			} = await fetchObjects(remote, exchange, [oid]);
			return { resolution, object };
		});
	}

	function getObject(
		repository: string | URL,
		oid: string,
		options?: RemoteOptions,
	): Promise<GitObject> {
		return session(repository, options, async (remote, exchange) => {
			const {
				wanted: [object],
			} = await fetchObjects(remote, exchange, [oid]);
			return object;
		});
	}

	async function followTags(
		remote: Remote,
		exchange: Exchange,
		oid: string,
	): Promise<Peeled> {
		const objects = peelCache();
		const chain: GitObject[] = [];
		while (chain.length < MAX_TAG_CHAIN) {
			let object = objects.get(oid);
			if (!object) {
				const pack = await fetchObjects(remote, exchange, [oid]);
				objects.add(pack.objects);
				object = pack.wanted[0];
			}
			chain.push(object);
			if (object.kind !== 'tag') return { chain, target: object };
			oid = object.target;
		}
		throw Object.assign(
			new Error(
				`limit exceeded: tag chain longer than ${MAX_TAG_CHAIN} objects`,
			),
			{
				code: 'limit-exceeded',
			},
		);
	}

	function peel(
		repository: string | URL,
		oid: string,
		options?: RemoteOptions,
	): Promise<Peeled> {
		return session(repository, options, (remote, exchange) => followTags(remote, exchange, oid));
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
				const ref = (await list(remote, exchange, [name])).refs.get(name);
				resolution = ref
					? { kind: 'ref', name, ref, others: [] }
					: { kind: 'not-found' };
			} else {
				resolution = await resolveName(remote, exchange, name);
			}
			return use(resolution, (oid) => followTags(remote, exchange, oid));
		});
	}

	return {
		init,
		listRefs,
		getRef,
		resolve,
		resolveObject,
		getObject,
		peel,
		lookup,
	};
}
