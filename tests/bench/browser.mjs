import playwright from 'playwright-core';
const [, , name, url, mode, ...args] = process.argv;
const executablePath = process.env['BENCH_' + name.toUpperCase()];
const browser = await playwright[name].launch({ executablePath });
try {
	const shared = mode === 'navigation' ? await browser.newPage() : null;
	for (const [i, kind, rev] of JSON.parse(args[0])) {
		const page = shared ?? (await browser.newPage());
		await page.goto(url + '/?sample=' + i + kind + rev);
		const values = await page.evaluate(
			async ([r, k, twice]) => {
				const { run } = await import('/' + r + '/run.mjs');
				const client = await import('/' + r + '/dist/index.js');
				const times = [await run(client, k, fetch)];
				if (twice) times.push(await run(client, k, fetch));
				return times;
			},
			[rev, kind, !!shared],
		);
		console.log(JSON.stringify({ i, kind, rev, values, version: browser.version() }));
		if (!shared) await page.close();
	}
} finally {
	await browser.close();
}
