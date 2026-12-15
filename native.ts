import type { InitArgument } from './client.ts';
import { createClient } from './client.ts';
import { loadWasm } from './runtime-wasm-loader.ts';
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
} from './client.ts';
export { parseAdvertisement } from './client.ts';

async function loadNativeWasm(input: InitArgument) {
	if (input !== undefined) return initWasm(input);
	let module: WebAssembly.Module;
	try {
		module = (await import('./source-phase-wasm.ts')).default;
	} catch (error) {
		if (error instanceof SyntaxError) return loadWasm(undefined);
		throw error;
	}
	return initWasm({ module_or_path: module });
}

export const { init, listRefs, getRef, resolve, resolveObject, getObject, peel } = createClient(loadNativeWasm);
