import { defineConfig } from 'tsdown';

export default defineConfig({
	entry: [
		'index.ts',
		'host.ts',
		'native.ts',
		'workerd.ts',
		'source-phase-wasm.ts',
		'cli.ts',
	],
	clean: true,
	outDir: '../dist',
	copy: ['wasm'],
	unbundle: true,
	fixedExtension: false,
	platform: 'neutral',
	target: 'esnext',
	deps: {
		neverBundle: [/^\.\/wasm\//, /^node:/, 'git-remote-refs/package.json'],
	},
	dts: {
		entry: ['index.ts', 'host.ts', 'native.ts', 'workerd.ts'],
		generator: 'tsrs',
		tsrs: { runExternalCode: true },
	},
});
