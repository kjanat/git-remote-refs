import { nativeClient } from './native-client.ts';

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
} = nativeClient;
