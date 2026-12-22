import { createClient } from './client.ts';
import { initialize } from './client.ts';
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
	Session,
	Signature,
	TreeEntry,
} from './client.ts';
export { parseAdvertisement } from './client.ts';

export const {
	init,
	withSession,
	getObjects,
	peelMany,
	listRefs,
	getRef,
	resolve,
	resolveObject,
	getObject,
	peel,
} = createClient((input) =>
	initialize(
		input ?? { module_or_path: mod },
	)
);
