import * as client from './dist/workerd.js';
import { run } from './run.mjs';
export default {
	async fetch(req, env) {
		await client.init();
		const kind = new URL(req.url).pathname.slice(1);
		if (kind !== 'init') await run(client, kind, (u, o) => env.HTTP.fetch(u, o));
		return new Response('ok');
	},
};
