import fs from 'node:fs';
import init, { Remote } from './ts/wasm/git_remote_refs_wasm.js';
const wasm = await init({
	module_or_path: fs.readFileSync(new URL('./ts/wasm/git_remote_refs_wasm_bg.wasm', import.meta.url)),
});
const r = new Remote('https://example.com/repo');
r.acceptDiscovery(
	200,
	'application/x-git-upload-pack-advertisement',
	Buffer.from('000eversion 2\n000cls-refs\n0000'),
);
r.listRequest(['refs/tags/v1', 'refs/tags/v2']);
const type = 'application/x-git-upload-pack-result';
if (process.argv[2] === 'stream') {
	for await (const bytes of fs.createReadStream('refs', { highWaterMark: 65536 })) r.pushList(bytes);
	r.acceptList(200, type, new Uint8Array());
} else r.acceptList(200, type, fs.readFileSync('refs'));
if (r.refs().refs.size !== 22222) throw new Error('wrong count');
console.log(process.argv[2], wasm.memory.buffer.byteLength / 1048576, process.resourceUsage().maxRSS / 1024);
