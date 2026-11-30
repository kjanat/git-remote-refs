import type { InitArgument } from './client.js';
import { createClient } from './client.js';
import type { InitOutput } from './wasm/git_remote_refs_wasm.js';
import initWasm from './wasm/git_remote_refs_wasm.js';
export type {
	Fetched,
	GitObject,
	GitRequest,
	InitArgument,
	ListRefsOptions,
	Method,
	ObjectFormat,
	ObjectKind,
	Peeled,
	Ref,
	RefList,
	RemoteOptions,
	Resolution,
	ResolvedObject,
	Signature,
	TreeEntry,
} from './client.js';
export { parseAdvertisement } from './client.js';

async function loadWasm(input: InitArgument): Promise<InitOutput> {
	if (input !== undefined) return initWasm(input);
	const url = new URL('./wasm/git_remote_refs_wasm_bg.wasm', import.meta.url);
	if (url.protocol === 'file:' && globalThis.process?.versions?.node) {
		const { readFile } = await import('node:fs/promises');
		return initWasm({ module_or_path: await readFile(url) });
	}
	return initWasm({ module_or_path: url });
}

export const { init, listRefs, getRef, resolve, resolveObject, getObject, peel } = createClient(loadWasm);
