import { build } from 'esbuild';

await build({
	entryPoints: ['index.ts', 'workerd.ts', 'native.ts'],
	format: 'esm',
	platform: 'neutral',
	target: 'es2023',
	bundle: true,
	minify: false,
	external: ['./wasm/*', 'node:fs/promises', './source-phase-wasm.js'],
	outdir: '.',
});

await build({
	entryPoints: ['source-phase-wasm.ts'],
	format: 'esm',
	platform: 'neutral',
	target: 'esnext',
	bundle: true,
	external: ['./wasm/*'],
	outdir: '.',
});

await build({
	entryPoints: ['cli.ts'],
	format: 'esm',
	platform: 'node',
	target: 'es2023',
	outdir: '.',
});
