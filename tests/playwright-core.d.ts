// The Docker image supplies playwright-core. Only the probe uses these APIs.
declare module 'playwright-core' {
	interface Page {
		goto(url: string): Promise<unknown>;
		waitForFunction(predicate: () => boolean): Promise<unknown>;
		locator(selector: string): { textContent(): Promise<string | null> };
	}

	interface Browser {
		newPage(): Promise<Page>;
		close(): Promise<void>;
	}

	export const chromium: { launch(): Promise<Browser> };
}
