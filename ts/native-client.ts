import type { InitArgument } from './client.ts';
import { createClient } from './client.ts';
import { initialize } from './client.ts';
import { loadWasm } from './runtime-wasm-loader.ts';

let retryFromFile = false;

async function loadNativeWasm(input: InitArgument) {
	if (input !== undefined) return initialize(input);
	if (retryFromFile) return loadWasm(undefined);
	let module: WebAssembly.Module;
	try {
		module = (await import('./source-phase-wasm.ts')).default;
	} catch (error) {
		// Native imports cache evaluation failures even after the file is repaired.
		retryFromFile = true;
		if (error instanceof SyntaxError) return loadWasm(undefined);
		throw error;
	}
	return initialize({ module_or_path: module });
}

export const nativeClient = createClient(loadNativeWasm);
