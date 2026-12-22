import type { InitArgument } from './client.ts';
import { createClient, initialize } from './client.ts';
import { loadWasm } from './runtime-wasm-loader.ts';

let retryFromFile = false;

async function loadNativeWasm(input: InitArgument) {
	if (input !== undefined) return initialize(input);
	if (retryFromFile) return loadWasm(undefined);
	try {
		const module = (await import('./source-phase-wasm.ts')).default;
		return await initialize({ module_or_path: module });
	} catch (error) {
		// Native imports cache both stale modules and evaluation failures after a file is repaired.
		retryFromFile = true;
		if (error instanceof SyntaxError) return loadWasm(undefined);
		throw error;
	}
}

export const nativeClient = createClient(loadNativeWasm);
