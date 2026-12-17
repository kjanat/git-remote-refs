import assert from 'node:assert/strict';

// Preload only in the CLI subprocess. Charge each HTTP exchange 400 ms
// without relying on process startup, Git or socket scheduling.
const deadlines = new Map<AbortSignal, { controller: AbortController; expires: number }>();
let now = 0;
AbortSignal.timeout = milliseconds => {
	const controller = new AbortController();
	deadlines.set(controller.signal, { controller, expires: now + milliseconds });
	return controller.signal;
};

const request = globalThis.fetch;
globalThis.fetch = async (url, init) => {
	assert(init?.signal);
	const deadline = deadlines.get(init.signal);
	assert(deadline);
	now += 400;
	if (now >= deadline.expires) {
		deadline.controller.abort(new DOMException('Deadline reached', 'TimeoutError'));
		init.signal.throwIfAborted();
	}
	return request(url, init);
};
