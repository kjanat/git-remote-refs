#!/usr/bin/env node
import manifest from 'git-remote-refs/package.json' with { type: 'json' };
import type { Ref, Resolution } from './client.ts';
import { nativeClient } from './native-client.ts';

const { arg, cli, CLIError, command, flag } = await import(
	'@kjanat/dreamcli'
).catch((error) => {
	if (
		error.code !== 'ERR_MODULE_NOT_FOUND'
		|| !error.message.includes("Cannot find package '@kjanat/dreamcli'")
	) {
		throw error;
	}
	console.error(
		'The CLI requires DreamCLI. Reinstall with npm install --include=optional git-remote-refs.',
	);
	process.exit(1);
});

const repo = arg.string().describe('GitHub owner/repo or a Git HTTP(S) URL');
const peeled = flag
	.boolean()
	.alias('p')
	.describe('Prefer the advertised tag target over the tag ID');

function repository(value: string) {
	if (/^[\w.-]+\/[\w.-]+$/.test(value)) {
		return `https://github.com/${value.replace(/\.git$/, '')}.git`;
	}
	return value;
}

const timeout = flag.number().int().min(1).max(2_147_483_647).default(30_000)
	.describe('Shared HTTP timeout in milliseconds, including response bodies. Cannot interrupt synchronous Wasm work.');

async function runRemote<T>(milliseconds: number, work: (signal: AbortSignal) => Promise<T>) {
	const signal = AbortSignal.timeout(milliseconds);
	try {
		return await work(signal);
	} catch (error) {
		if (error instanceof CLIError) throw error;
		if (signal.aborted && (error === signal.reason || (error instanceof Error && error.name === 'AbortError'))) {
			throw new CLIError(`Git operation timed out after ${milliseconds} ms.`, { code: 'TIMEOUT', cause: error });
		}
		if (!(error instanceof Error)) throw error;
		if ('code' in error && typeof error.code === 'string') {
			const details = 'status' in error && typeof error.status === 'number' ? { status: error.status } : undefined;
			throw new CLIError(error.message, { code: error.code, cause: error, ...(details && { details }) });
		}
		if (error instanceof TypeError) throw new CLIError(error.message, { code: 'TRANSPORT_ERROR', cause: error });
		throw error;
	}
}

function selected(name: string, result: Resolution): Ref & { name: string | null } {
	switch (result.kind) {
		case 'ref':
			return { name: result.name, ...result.ref };
		case 'object':
			return { name: null, oid: result.oid };
		case 'incomplete':
			throw new CLIError(`Incomplete ref listing for ${name}`, { code: 'INCOMPLETE' });
		case 'not-found':
			throw new CLIError(`No matching ref for ${name}`, { code: 'NOT_FOUND', exitCode: 2 });
	}
}

const get = command('get')
	.description('Resolve a branch, tag or ref to an object ID')
	.arg('repo', repo)
	.flag('timeout', timeout)
	.arg(
		'name',
		arg
			.string()
			.optional()
			.describe('Branch, tag, full ref or object ID (default HEAD)'),
	)
	.flag(
		'tag',
		flag.boolean().alias('t').describe('Look up a tag by its exact short name'),
	)
	.flag(
		'branch',
		flag
			.boolean()
			.alias('b')
			.describe('Look up a branch by its exact short name'),
	)
	.flag('peeled', peeled)
	.example(
		({ name }) => `${name} get kjanat/actionlint v1.17.1 --peeled`,
		'Print the release target',
	)
	.action(async ({ args, flags, out }) => {
		if (flags.tag && flags.branch) {
			throw new CLIError('Choose either --tag or --branch.', {
				code: 'INVALID_ARGUMENT',
				exitCode: 2,
			});
		}
		if ((flags.tag || flags.branch) && !args.name) {
			throw new CLIError('Supply a name with --tag or --branch.', {
				code: 'INVALID_ARGUMENT',
				exitCode: 2,
			});
		}
		const prefix = flags.tag ? 'refs/tags/' : flags.branch ? 'refs/heads/' : '';
		const name = prefix + (args.name ?? 'HEAD');
		const ref = await runRemote(
			flags.timeout,
			signal => nativeClient.lookup(repository(args.repo), name, { signal }, result => selected(name, result)),
		);
		const id = flags.peeled ? (ref.peeled ?? ref.oid) : ref.oid;
		if (out.jsonMode) out.json({ ...ref, id });
		else out.log(id);
	});

const list = command('list')
	.alias('ls')
	.description('List remote references')
	.arg('repo', repo)
	.flag('timeout', timeout)
	.arg(
		'prefix',
		arg
			.string()
			.optional()
			.describe('Literal prefix, relative to --tags or --branches'),
	)
	.flag('tags', flag.boolean().alias('t').describe('Include tags'))
	.flag('branches', flag.boolean().alias('b').describe('Include branches'))
	.flag(
		'names',
		flag
			.boolean()
			.alias('n')
			.describe('Print names only, removing the selected namespace'),
	)
	.flag('peeled', peeled)
	.example(
		({ name }) => `${name} list kjanat/actionlint v1. --tags --names`,
		'Find v1 tags',
	)
	.action(async ({ args, flags, out }) => {
		if (flags.names && flags.peeled) {
			throw new CLIError('Choose either --names or --peeled.', { code: 'INVALID_ARGUMENT', exitCode: 2 });
		}
		const namespaces: string[] = [];
		if (flags.tags) namespaces.push('refs/tags/');
		if (flags.branches) namespaces.push('refs/heads/');
		if (!namespaces.length) namespaces.push('');
		const prefixes = namespaces
			.map((ns) => ns + (args.prefix ?? ''))
			.filter(Boolean);
		const { refs, unborn } = await runRemote(
			flags.timeout,
			signal => nativeClient.listRefs(repository(args.repo), { prefixes, signal }),
		);
		if (flags.names) {
			const skip = namespaces.length === 1 ? (namespaces[0] ?? '').length : 0;
			const names = [...refs.keys(), ...unborn.keys()].map((name) => name.slice(skip));
			if (out.jsonMode) out.json(names);
			else for (const name of names) out.log(name);
			return;
		}
		const rows = [];
		for (const [name, ref] of refs) {
			const id = flags.peeled ? (ref.peeled ?? ref.oid) : ref.oid;
			if (out.jsonMode) rows.push({ name, ...ref, id });
			else out.log(`${id}\t${name}`);
		}
		for (const [name, symrefTarget] of unborn) {
			if (out.jsonMode) rows.push({ name, symrefTarget, id: null });
			else out.log(`unborn\t${name}`);
		}
		if (out.jsonMode) out.json(rows);
	});

const follow = command('peel')
	.description('Follow annotated tags to their final target')
	.arg('repo', repo)
	.flag('timeout', timeout)
	.arg('name', arg.string().describe('Branch, tag, full ref or object ID'))
	.action(async ({ args, flags, out }) => {
		const { chain, target } = await runRemote(
			flags.timeout,
			signal =>
				nativeClient.lookup(
					repository(args.repo),
					args.name,
					{ signal },
					(result, follow) => follow(selected(args.name, result).oid),
				),
		);
		if (out.jsonMode) out.json(chain.map(({ kind, oid }) => ({ kind, oid })));
		else out.log(target.oid);
	});

await cli('git-remote-refs')
	.manifest(manifest)
	.links()
	.description('Inspect remote Git references')
	.command(get)
	.command(list)
	.command(follow)
	.completions({ as: 'flag', alias: 'hidden' })
	.run();
