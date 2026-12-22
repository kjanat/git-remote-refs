import fs from 'node:fs';
import init, { Remote } from './ts/wasm/git_remote_refs_wasm.js';

const wasm = await init({
	module_or_path: fs.readFileSync(new URL('./ts/wasm/git_remote_refs_wasm_bg.wasm', import.meta.url)),
});
const remote = new Remote(process.argv[3]);
const discovery = remote.discoveryRequest();
const ad = await fetch(discovery.url, discovery);
remote.acceptDiscovery(ad.status, ad.headers.get('content-type'), new Uint8Array(await ad.arrayBuffer()));
const request = remote.listRequest(['refs/tags/v1', 'refs/tags/v2']);
const response = await fetch(request.url, request);
const streaming = process.argv[2] === 'stream';
if (streaming) {
	for await (const bytes of response.body) {
		for (let i = 0; i < bytes.length; i += 65536) remote.pushList(bytes.subarray(i, i + 65536));
	}
}
remote.acceptList(
	response.status,
	response.headers.get('content-type'),
	streaming ? new Uint8Array() : new Uint8Array(await response.arrayBuffer()),
);
const { refs } = remote.refs();
if (refs.size !== 22222 || !refs.has('refs/tags/v1') || !refs.has('refs/tags/v29999') || refs.has('refs/tags/v3')) {
	throw Error('unexpected Git refs');
}
console.log(wasm.memory.buffer.byteLength / 1048576);
