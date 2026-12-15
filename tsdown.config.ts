import { defineConfig } from 'tsdown';

export default defineConfig({
	entry: ['index.ts', 'native.ts', 'workerd.ts', 'source-phase-wasm.ts', 'cli.ts'],
	clean: true,
	copy: ['wasm'],
	unbundle: true,
	fixedExtension: false,
	platform: 'neutral',
	target: 'esnext',
	deps: { neverBundle: [/^\.\/wasm\//, /^node:/, 'git-remote-refs/package.json'] },
	dts: {
		entry: ['index.ts', 'native.ts', 'workerd.ts'],
		generator: 'tsrs',
		tsrs: { runExternalCode: true },
	},
});
