import assert from 'node:assert/strict';
import { once } from 'node:events';
import { readFile } from 'node:fs/promises';
import { createServer } from 'node:http';
import { createRequire } from 'node:module';
import { join, resolve } from 'node:path';

const directory = process.cwd();
const installed = join(directory, 'node_modules/git-remote-refs/dist');
const { chromium } = createRequire(join(directory, 'tools/package.json'))(
	'playwright',
);

const requested: string[] = [];
const server = createServer(async (request, response) => {
	const path = new URL(request.url ?? '/', 'http://localhost').pathname;
	requested.push(path);
	if (path === '/') {
		response.setHeader('content-type', 'text/html');
		response.end(
			`<script type="importmap">{"imports":{"git-remote-refs":"/index.js"}}</script><script type="module">import {probe} from '/consumer.mjs'; try {document.body.textContent=JSON.stringify(await probe());} catch(error) {document.body.textContent=String(error);}</script>`,
		);
		return;
	}
	try {
		assert.ok(
			path === '/consumer.mjs'
				|| path.endsWith('.js')
				|| path.startsWith('/wasm/'),
		);
		const file = path === '/consumer.mjs'
			? join(directory, 'consumer.mjs')
			: join(installed, path);
		assert.ok(resolve(file).startsWith(resolve(directory)));
		response.setHeader(
			'content-type',
			path.endsWith('.wasm') ? 'application/wasm' : 'text/javascript',
		);
		response.end(await readFile(file));
	} catch {
		response.writeHead(404).end();
	}
});
server.listen(0, '127.0.0.1');
await once(server, 'listening');
const address = server.address();
assert.ok(address && typeof address !== 'string');
try {
	const browser = await chromium.launch();
	try {
		const page = await browser.newPage();
		await page.goto(`http://127.0.0.1:${address.port}/`);
		await page.waitForFunction(() => document.body.textContent !== '');
		process.stdout.write(await page.locator('body').innerText());
		assert.equal(
			requested.filter((path) => path === '/wasm/git_remote_refs_wasm_bg.wasm')
				.length,
			1,
		);
	} finally {
		await browser.close();
	}
} finally {
	server.closeAllConnections();
	await new Promise<void>((done, reject) => server.close((error) => (error ? reject(error) : done())));
}
