import { createClient } from './client.js';
import { loadWasm } from './runtime-wasm-loader.js';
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

export const { init, listRefs, getRef, resolve, resolveObject, getObject, peel } = createClient(loadWasm);
