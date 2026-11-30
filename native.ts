import type { InitArgument } from './client.js';
import { createClient } from './client.js';
import { loadWasm } from './runtime-wasm-loader.js';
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

async function loadNativeWasm(input: InitArgument) {
	if (input !== undefined) return initWasm(input);
	let module: WebAssembly.Module;
	try {
		module = (await import('./source-phase-wasm.js')).default;
	} catch (error) {
		if (error instanceof SyntaxError) return loadWasm(undefined);
		throw error;
	}
	return initWasm({ module_or_path: module });
}

export const { init, listRefs, getRef, resolve, resolveObject, getObject, peel } = createClient(loadNativeWasm);
