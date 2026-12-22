import type { InitArgument } from './client.ts';
import { initialize } from './client.ts';
import type { InitOutput } from './wasm/git_remote_refs_wasm.js';

export async function loadWasm(input: InitArgument): Promise<InitOutput> {
	if (input !== undefined) return initialize(input);
	const url = new URL('./wasm/git_remote_refs_wasm_bg.wasm', import.meta.url);
	if (url.protocol === 'file:' && globalThis.process?.versions?.node) {
		const { readFile } = await import('node:fs/promises');
		return initialize({ module_or_path: await readFile(url) });
	}
	return initialize({ module_or_path: url });
}
