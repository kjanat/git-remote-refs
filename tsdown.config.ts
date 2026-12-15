import { defineConfig, type UserConfig } from 'tsdown';

// Build separately so the browser only needs index.js and wasm/, with no shared chunks.
function entry(name: string, target = 'es2023'): UserConfig {
	return {
		entry: [name + '.ts'],
		outDir: '.',
		clean: false,
		dts: false, // tsrs emits declarations before this build.
		fixedExtension: false,
		platform: name === 'cli' ? 'node' : 'neutral',
		target,
		deps: {
			neverBundle: [/^\.\/wasm\//, /^node:/, './source-phase-wasm.js', './native.js', './package.json'],
		},
	};
}

export default defineConfig([
	entry('index'),
	entry('native'),
	entry('workerd'),
	entry('source-phase-wasm', 'esnext'),
	entry('cli', 'node22'),
]);
