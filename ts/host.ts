// Jco takes one WIT response record. wasm-bindgen takes the three fields separately.
interface Remote<Request, Reply extends unknown[], Refs, Fetched> {
	discoveryRequest(): Request;
	acceptDiscovery(...reply: Reply): void;
	listRequest(prefixes: string[]): Request | undefined;
	acceptList(...reply: Reply): void;
	refs(): Refs;
	fetchRequest(oids: string[]): Request;
	acceptFetch(...args: [...Reply, string[]]): Fetched;
}

const active = new WeakSet<object>();

/** Own the request and its completion together. Use one promise per HTTP exchange.
 * Reject it on timeout or cancellation. Only the first settlement reaches Wasm.
 * Pass the status-zero reply arguments for the binding as transportFailure.
 */
export function bindRemote<Request, Reply extends unknown[], Refs, Fetched>(
	remote: Remote<Request, Reply, Refs, Fetched>,
	send: (request: Request) => Promise<Reply>,
	transportFailure: Reply,
	// Keep transport errors outside the missing-object recovery path.
	prepareFetch?: (request: Request, wants: string[]) => Promise<() => Fetched>,
) {
	async function exclusive<T>(work: () => Promise<T>): Promise<T> {
		if (active.has(remote)) throw new Error('a remote exchange is still in flight');
		active.add(remote);
		try {
			return await work();
		} finally {
			active.delete(remote);
		}
	}

	async function receive(request: Request, accept: (...reply: Reply) => void) {
		let reply: Reply;
		try {
			reply = await send(request);
		} catch (error) {
			// Reporting transport failure clears discovery or consumes the listing.
			try {
				accept(...transportFailure);
			} catch (cleanup) {
				// Ignore only the expected HTTP 0 error from wasm-bindgen or Jco.
				const failure = cleanup as { code?: string; status?: number; payload?: { tag?: string; val?: number } };
				if (
					!(failure?.code === 'http' && failure.status === 0)
					&& !(failure?.payload?.tag === 'http' && failure.payload.val === 0)
				) {
					throw new AggregateError([error, cleanup], 'transport and remote cleanup failed', { cause: error });
				}
			}
			throw error;
		}
		accept(...reply);
	}

	// Only the decoder can identify an incomplete verified pack. Transport
	// errors with the same code must propagate without triggering a split.
	function fetchPack<T>(oids: string[], incomplete: (error: unknown) => T) {
		return exclusive(async () => {
			const wants = [...oids];
			const request = remote.fetchRequest(wants);
			let finish: () => Fetched;
			if (prepareFetch) {
				finish = await prepareFetch(request, wants);
			} else {
				const reply = await send(request);
				finish = () => remote.acceptFetch(...reply, wants);
			}
			try {
				return finish();
			} catch (error) {
				if (wants.length > 1 && (error as { code?: string })?.code === 'missing-object') {
					return incomplete(error);
				}
				throw error;
			}
		});
	}

	return {
		discover: () => exclusive(() => receive(remote.discoveryRequest(), (...reply) => remote.acceptDiscovery(...reply))),
		list: (prefixes: string[] = []) => exclusive(async () => {
			const request = remote.listRequest(prefixes);
			if (request !== undefined) await receive(request, (...reply) => remote.acceptList(...reply));
			return remote.refs();
		}),
		fetch: (oids: string[]) =>
			fetchPack(oids, error => {
				throw error;
			}),
		fetchBatch: (oids: string[]) => fetchPack(oids, () => undefined),
	};
}
