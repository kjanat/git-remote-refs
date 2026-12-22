import fs from 'node:fs';
import { Readable } from 'node:stream';
import { run } from './run.mjs';

const [, , kind, mode] = process.argv;
const files = mode === 'file';
const client = files ? await import('./ts/index.ts') : await import('git-remote-refs');

function localFetch(_, options) {
	const ad = options.method === 'GET';
	const filename = ad ? (kind === 'legacy' ? 'refs' : 'v2') : kind;
	const stream = fs.createReadStream(filename, { highWaterMark: 65536 });
	return new Response(Readable.toWeb(stream), {
		headers: { 'content-type': 'application/x-git-upload-pack-' + (ad ? 'advertisement' : 'result') },
	});
}
console.log(await run(client, kind, files ? localFetch : fetch));
