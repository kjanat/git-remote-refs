import { build } from 'esbuild';

await build({
	entryPoints: ['index.ts', 'workerd.ts'],
	format: 'esm',
	platform: 'neutral',
	target: 'es2023',
	bundle: true,
	minify: false,
	external: ['./wasm/*', 'node:fs/promises'],
	outdir: '.',
});
