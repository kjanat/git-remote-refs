import { createClient } from './client.ts';
import { loadWasm } from './runtime-wasm-loader.ts';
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

export const { init, listRefs, getRef, resolve, resolveObject, getObject, peel } = createClient(loadWasm);
