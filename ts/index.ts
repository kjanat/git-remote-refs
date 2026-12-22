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
	Session,
	Signature,
	TreeEntry,
} from './client.ts';
export { parseAdvertisement } from './client.ts';

const client = createClient(loadWasm);

/** Initialize Wasm once, optionally from custom bytes or a compiled module.
 * Remote calls initialize automatically. Await this before using parseAdvertisement.
 * A failed initialization can be retried.
 */
export const init = client.init;

/** List refs and unborn names matching any supplied prefix. Omit prefixes to list all advertised names. */
export const listRefs = client.listRefs;

/** Look up an exact name such as HEAD or refs/heads/master. Missing and unborn refs return undefined. */
export const getRef = client.getRef;

/** Resolve a full object ID or check Git's candidate names in order.
 * Even fully qualified names expand to candidates. Use getRef for an exact match.
 */
export const resolve = client.resolve;

/** Resolve a name and fetch the selected object in one session.
 * A missing name leaves object undefined. An annotated tag returns the tag itself.
 */
export const resolveObject = client.resolveObject;

/** Fetch and verify a full object ID using protocol v2 with shallow fetch support. */
export const getObject = client.getObject;

/** Follow annotated tags from a full object ID. The chain includes the final target and allows up to 16 objects.
 * One call keeps at most 100,000 fetched objects and 256 MiB of their payloads, whatever maxResponseBytes allows.
 * Past either limit it rejects with code limit-exceeded.
 */
export const peel = client.peel;

/** Discover once for a sequence of operations scoped to the callback. */
export const withSession = client.withSession;
/** Fetch distinct IDs together and return objects in input order. */
export const getObjects = client.getObjects;
/** Follow tags in batches, sharing verified objects within this call. */
export const peelMany = client.peelMany;
