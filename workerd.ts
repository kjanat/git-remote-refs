import { createClient } from './client.js';
import initWasm from './wasm/git_remote_refs_wasm.js';
import mod from './wasm/git_remote_refs_wasm_bg.wasm';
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

export const { init, listRefs, getRef, resolve, resolveObject, getObject, peel } = createClient(
	input => initWasm(input ?? { module_or_path: mod }),
);
