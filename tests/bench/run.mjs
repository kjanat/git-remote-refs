export async function run(client, kind, fetch) {
	const url = 'http://127.0.0.1:HTTP_PORT/' + kind;
	const ids = TREE_IDS;
	await client.init();
	const start = performance.now();

	if (kind === 'trees') {
		const objs = await client.getObjects(url, ids, { fetch });
		if (objs.length !== 8 || objs.some((o) => o.entries.length !== 10000)) throw Error('tree');
	} else {
		const list = await client.listRefs(url, { fetch, prefixes: ['refs/tags/v1', 'refs/tags/v2'] });
		const { refs } = list;
		if (refs.size !== 22222 || !refs.has('refs/tags/v1') || !refs.has('refs/tags/v29999') || refs.has('refs/tags/v3')) {
			throw Error('unexpected Git refs');
		}
	}
	return performance.now() - start;
}
